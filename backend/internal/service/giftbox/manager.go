// Package giftbox 实现"虚拟礼物·一次性加密包"异步任务管理器。
//
// 调用链：
//
//	prepare → Submit → 入队列 → worker 处理（拉文件 + 嵌入水印 + 加密 ZIP）
//	                                                ↓
//	                                         状态 ready，密钥仅内存
//	                                                ↓
//	status → Status → 首次返回 {state, key, token, filename}，密钥从内存清除
//	                                                ↓
//	download → Consume → 流式回传 archive，下载完成立即删除文件 + 标记 cleaned
//
// 关键不变量：
//   - 密钥（明文）从不入库；首次 Status 拿到密钥后内存即清除。
//   - 一旦 ready，archive 文件已是 AES-256 加密 ZIP，服务端不再需要密钥。
//   - DownloadToken 一次性，消费后立刻置空（避免重放）。
package giftbox

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
	"gorm.io/gorm"
)

const (
	defaultExpire     = 30 * time.Minute
	defaultWorkers    = 4
	defaultQueueDepth = 64
	tokenBytes        = 32 // 256 bit
	keyBytes          = 24 // 192 bit → base32 后 ~39 字符
)

// Manager 单例：在 BuildDeps 中初始化，并在 main 启动时 Start。
type Manager struct {
	db          *gorm.DB
	files       *service.FileService
	authorizer  *service.AttachmentDownloadService
	settings    *service.SettingService // 拿水印 HMAC secret
	watermark   *wmsvc.Service          // 图片类附件再嵌一层频域盲水印
	tmpRoot     string
	workerCount int
	queue       chan uint // 入队列的是 jobID
	mu          sync.Mutex
	keyCache    map[uint]string // jobID → 明文密钥（仅在 ready 后短暂持有）
	stopCh      chan struct{}
	// mux / policy 加密包放到 S3（remote.go）；nil = 一直在本地
	mux    *storage.Mux
	policy *service.StoragePolicyService
	wg     sync.WaitGroup
}

// AttachWatermark 注入频域盲水印服务；nil 表示不启用 freq 嵌入。
func (m *Manager) AttachWatermark(w *wmsvc.Service) { m.watermark = w }

// New 构造 Manager；tmpRoot 形如 backend/data/tmp/gifts。
//
// settings 用于读取水印 HMAC secret（首次自动生成）；可为 nil，此时回退到 v1 明文 trailer。
func New(db *gorm.DB, files *service.FileService, authorizer *service.AttachmentDownloadService, settings *service.SettingService, tmpRoot string, workers int) *Manager {
	if workers <= 0 {
		workers = defaultWorkers
	}
	if tmpRoot == "" {
		tmpRoot = filepath.Join("data", "tmp", "gifts")
	}
	abs, err := filepath.Abs(tmpRoot)
	if err == nil {
		tmpRoot = abs
	}
	_ = os.MkdirAll(tmpRoot, 0o755)
	return &Manager{
		db:          db,
		files:       files,
		authorizer:  authorizer,
		settings:    settings,
		tmpRoot:     tmpRoot,
		workerCount: workers,
		queue:       make(chan uint, defaultQueueDepth),
		keyCache:    make(map[uint]string),
		stopCh:      make(chan struct{}),
	}
}

// Start 启动 worker 池 + cleaner。可幂等调用一次。
func (m *Manager) Start() {
	// 收尾上次进程中断的任务 + 同一订单进行中任务的部分唯一索引（limits.go）。
	m.prepareJobTable()
	for i := 0; i < m.workerCount; i++ {
		m.wg.Add(1)
		go m.workerLoop(i)
	}
	m.wg.Add(1)
	go m.cleanerLoop()
	// 启动时把残留 archive 清掉（上次进程未完成清理）
	m.sweepOnce()
}

// Shutdown 优雅退出（main 信号触发）。
func (m *Manager) Shutdown() {
	select {
	case <-m.stopCh:
		return
	default:
	}
	close(m.stopCh)
	close(m.queue)
	m.wg.Wait()
}

// === 错误定义 ===

var (
	ErrJobNotFound      = errors.New("gift: job not found")
	ErrTokenInvalid     = errors.New("gift: token invalid or consumed")
	ErrNoAssets         = errors.New("gift: no downloadable assets")
	ErrNotPaid          = errors.New("gift: order not paid")
	ErrForbidden        = errors.New("gift: forbidden")
	ErrJobNotReady      = errors.New("gift: job not ready")
	ErrAlreadyDelivered = errors.New("gift: key already delivered")
)

// === 入口：Submit / Status / Consume ===

// SubmitInput 由 handler 组装；buyer 校验在 handler 调用前已经做过。
type SubmitInput struct {
	Order    *model.Order
	UserID   uint
	Username string
}

// Submit 创建一个 job 并入队；同一订单已有进行中的任务时直接返回它（见 limits.go）。
func (m *Manager) Submit(ctx context.Context, in SubmitInput) (*model.VirtualGiftJob, error) {
	if in.Order == nil || in.UserID == 0 {
		return nil, ErrForbidden
	}
	if in.Order.BuyerUserID != in.UserID {
		return nil, ErrForbidden
	}
	// 已付款判定与其它交付一致（S1）：关闭的订单不能再打包下载。
	if !service.OrderIsPaid(in.Order) {
		return nil, ErrNotPaid
	}

	// 收集订单可下载附件（复用 ListOrderAssets 的筛选逻辑：product_id + sku 命中）
	atts, err := m.collectAttachments(in.Order)
	if err != nil {
		return nil, err
	}
	if len(atts) == 0 {
		pids, perr := m.orderProductIDs(in.Order)
		if perr != nil {
			return nil, perr
		}
		deckHit, derr := service.AnyProductInDeckPluginCategory(m.db, pids)
		if derr != nil {
			return nil, derr
		}
		if deckHit {
			return nil, service.ErrDeckPluginClientOnly
		}
		return nil, ErrNoAssets
	}
	// 二次鉴权（Authorize 写法已经覆盖 super-admin 旁路）
	for i := range atts {
		if m.authorizer.Authorize(&atts[i], in.UserID) != service.DownloadAllow {
			return nil, ErrForbidden
		}
	}

	job, reused, err := m.createOrReuseJob(ctx, in.Order, in.UserID, len(atts))
	if err != nil {
		return nil, err
	}
	if reused {
		return job, nil
	}

	// 入队列：失败则把 job 标 failed
	select {
	case m.queue <- job.ID:
	default:
		m.markFailed(job.ID, "queue full")
		return nil, errors.New("gift: queue full, retry later")
	}
	return job, nil
}

// StatusView 给 handler 用。
type StatusView struct {
	State          string `json:"state"`
	TotalFiles     int    `json:"total_files,omitempty"`
	ProcessedFiles int    `json:"processed_files,omitempty"`
	// CurrentFile 仅在 queued/processing 阶段非空，前端可显示"正在加密 xxx.png"
	CurrentFile string `json:"current_file,omitempty"`
	Filename    string `json:"filename,omitempty"`
	Key         string `json:"key,omitempty"`   // 仅首次返回
	Token       string `json:"token,omitempty"` // 仅首次返回
	Error       string `json:"error,omitempty"`
}

// Status 查询当前状态；当首次进入 ready 时一次性返回 key + token，之后仅返回 state。
func (m *Manager) Status(jobID uint, userID uint) (*StatusView, error) {
	var job model.VirtualGiftJob
	if err := m.db.First(&job, jobID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrJobNotFound
		}
		return nil, err
	}
	if job.UserID != userID {
		return nil, ErrForbidden
	}

	view := &StatusView{
		State:          job.State,
		TotalFiles:     job.TotalFiles,
		ProcessedFiles: job.ProcessedFiles,
	}
	// 失败原因（存储路径、水印、ffmpeg 原文……）只留在任务记录里给后台看，买家只看到能自己处理的说法。
	if job.ErrorMessage != "" {
		view.Error = "打包失败，请重新打包；一直失败请联系店主"
	}
	// 仅在打包阶段透传 current_file；ready/downloaded/failed 时不再展示，避免残留干扰 UI
	if job.State == model.VirtualGiftStateQueued || job.State == model.VirtualGiftStateProcessing {
		view.CurrentFile = job.CurrentFile
	}

	if job.State != model.VirtualGiftStateReady {
		return view, nil
	}

	// ready 状态：若密钥还在 keyCache 且未 delivered，则取出并下发
	m.mu.Lock()
	key, hasKey := m.keyCache[job.ID]
	m.mu.Unlock()

	if !hasKey || job.KeyDeliveredAt != nil {
		// 已经被消费过 / 已经下发过 → 仅返回 state，不再泄露 key
		view.Filename = job.ArchiveFilename
		return view, nil
	}

	// 生成 download_token + 标记 delivered_at
	token, err := randToken()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	updates := map[string]any{
		"download_token":   token,
		"key_delivered_at": &now,
	}
	if err := m.db.Model(&job).Updates(updates).Error; err != nil {
		return nil, err
	}

	// 清掉内存中的 key（一次性）
	m.mu.Lock()
	delete(m.keyCache, job.ID)
	m.mu.Unlock()

	view.Key = key
	view.Token = token
	view.Filename = job.ArchiveFilename
	return view, nil
}

// Consume 由 download handler 调用；返回 *os.File 由调用方关闭并触发 MarkDownloaded。
// 加密包在 S3 上时文件为 nil，返回签名下载地址（调用方跳转过去）。
func (m *Manager) Consume(token string, userID uint) (*model.VirtualGiftJob, *os.File, string, error) {
	if strings.TrimSpace(token) == "" {
		return nil, nil, "", ErrTokenInvalid
	}
	var job model.VirtualGiftJob
	err := m.db.Where("download_token = ?", token).First(&job).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, "", ErrTokenInvalid
		}
		return nil, nil, "", err
	}
	if job.UserID != userID {
		return nil, nil, "", ErrForbidden
	}
	if job.State != model.VirtualGiftStateReady {
		return nil, nil, "", ErrJobNotReady
	}
	if job.ArchivePath == "" {
		return nil, nil, "", ErrJobNotReady
	}
	if time.Now().After(job.ExpiresAt) {
		return nil, nil, "", ErrTokenInvalid
	}
	// 立刻把 token 置空（一次性消费），但保留 ArchivePath 直到下载完成后由 MarkDownloaded 清理。
	if err := m.db.Model(&job).Update("download_token", "").Error; err != nil {
		return nil, nil, "", err
	}
	if strings.HasPrefix(job.ArchivePath, remotePrefix) {
		u, err := m.remoteURL(context.Background(), &job)
		if err != nil {
			return nil, nil, "", err
		}
		return &job, nil, u, nil
	}

	f, err := os.Open(job.ArchivePath)
	if err != nil {
		return nil, nil, "", err
	}
	return &job, f, "", nil
}

// MarkDownloaded 在 handler 流式发送完成后异步调用：删 archive、写 DB。
func (m *Manager) MarkDownloaded(jobID uint) {
	go func() {
		var job model.VirtualGiftJob
		if err := m.db.First(&job, jobID).Error; err != nil {
			return
		}
		now := time.Now()
		if strings.HasPrefix(job.ArchivePath, remotePrefix) {
			// S3 上的加密包：签名地址有效期内下载可能还没结束，由清理任务稍后删除。
			_ = m.db.Model(&job).Updates(map[string]any{"state": model.VirtualGiftStateDownloaded, "downloaded_at": &now}).Error
			return
		}
		if job.ArchivePath != "" {
			m.removeArchive(context.Background(), job.ArchivePath) // 空目录顺手清掉
		}
		_ = m.db.Model(&job).Updates(map[string]any{
			"state":         model.VirtualGiftStateDownloaded,
			"downloaded_at": &now,
			"cleaned_at":    &now,
			"archive_path":  "",
		}).Error
	}()
}

// === 内部辅助 ===

func (m *Manager) collectAttachments(order *model.Order) ([]model.ProductAttachment, error) {
	var items []model.OrderItem
	if err := m.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return nil, err
	}
	skuIDs := make([]uint, 0, len(items))
	for _, it := range items {
		skuIDs = append(skuIDs, it.SkuID)
	}
	// 礼物订单的订单项可跨多个商品（虚拟 + 实体混合），需汇总各订单项 SKU 所属商品，
	// 不能只看 order.ProductID（首个订单项的商品），否则其余商品的虚拟礼物素材会被漏打包。
	productIDs := service.CollectOrderProductIDs(m.db, order.ProductID, skuIDs)
	productIDs, err := service.ProductIDsOutsideDesktopClientCategories(m.db, productIDs)
	if err != nil {
		return nil, err
	}
	if len(productIDs) == 0 {
		return nil, nil
	}
	// 仅收 scope=virtual_gift 的附件：scope=attachment 的"普通附件"是直链下载用的，
	// 设计上不进加密 ZIP，否则会出现"卖家以为它只是直链附件、买家却在礼物包里拿到一份未加水印副本"。
	q := m.db.Where("product_id IN ? AND scope = ?", productIDs, model.AttachmentScopeVirtualGift)
	if len(skuIDs) > 0 {
		q = q.Where("sku_id IS NULL OR sku_id IN ?", skuIDs)
	} else {
		q = q.Where("sku_id IS NULL")
	}
	var atts []model.ProductAttachment
	if err := q.Order("sort_order asc, id asc").Find(&atts).Error; err != nil {
		return nil, err
	}
	return atts, nil
}

func (m *Manager) orderProductIDs(order *model.Order) ([]uint, error) {
	var items []model.OrderItem
	if err := m.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return nil, err
	}
	skuIDs := make([]uint, 0, len(items))
	for _, it := range items {
		skuIDs = append(skuIDs, it.SkuID)
	}
	return service.CollectOrderProductIDs(m.db, order.ProductID, skuIDs), nil
}

func (m *Manager) markFailed(jobID uint, msg string) {
	_ = m.db.Model(&model.VirtualGiftJob{}).Where("id = ?", jobID).Updates(map[string]any{
		"state":         model.VirtualGiftStateFailed,
		"error_message": truncate(msg, 500),
	}).Error
	logger.L.Warn("gift job failed", "job", jobID, "err", msg)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// randKey 生成给用户的明文密钥；base32 不区分大小写、无歧义字符。
func randKey() (string, error) {
	var b [keyBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])
	return strings.ToLower(enc), nil
}

func randToken() (string, error) {
	var b [tokenBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// fetchOriginalFile 用 file_id 在 storage 中读取原文件字节（含 sha256 / size）。
//
// 大文件下：FileService.Open 返回 ReadCloser，giftbox 处理时把它整体读到内存——这是
// 与 watermark 强一致的取舍：单文件 ≤ scene.MaxBytes（默认 2 GiB）且只是临时打包用。
// 后续如有更激进的内存约束，再切换到 io.Pipe + 流式。
func (m *Manager) fetchOriginalFile(ctx context.Context, fileID uint) (file *model.File, data []byte, err error) {
	f, _, rc, err := m.files.Open(ctx, fileID)
	if err != nil {
		return nil, nil, fmt.Errorf("open file %d: %w", fileID, err)
	}
	defer rc.Close()
	buf, err := io.ReadAll(rc)
	if err != nil {
		return nil, nil, err
	}
	return f, buf, nil
}
