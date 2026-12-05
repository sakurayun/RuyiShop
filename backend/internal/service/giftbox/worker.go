package giftbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
	"github.com/pointshop/backend/internal/service/watermark/binarytag"
	yekazip "github.com/yeka/zip"
)

// 解析附件 URL 中的文件 public_id token（与 mall_product_content.go 同样规则）
var fileIDPattern = regexp.MustCompile(`/api/v1/files/([0-9A-Za-z]{32})`)

func (m *Manager) workerLoop(idx int) {
	defer m.wg.Done()
	for {
		select {
		case <-m.stopCh:
			return
		case jobID, ok := <-m.queue:
			if !ok {
				return
			}
			m.process(jobID)
		}
	}
}

func (m *Manager) process(jobID uint) {
	var job model.VirtualGiftJob
	if err := m.db.First(&job, jobID).Error; err != nil {
		return
	}
	now := time.Now()
	_ = m.db.Model(&job).Updates(map[string]any{
		"state":      model.VirtualGiftStateProcessing,
		"started_at": &now,
	}).Error

	if err := m.runJob(&job); err != nil {
		m.markFailed(job.ID, err.Error())
		return
	}
}

func (m *Manager) runJob(job *model.VirtualGiftJob) error {
	ctx := context.Background()

	// 重新加载订单 + 用户信息（用作水印 payload）
	var order model.Order
	if err := m.db.First(&order, job.OrderID).Error; err != nil {
		return fmt.Errorf("load order: %w", err)
	}
	var user model.User
	if err := m.db.First(&user, job.UserID).Error; err != nil {
		return fmt.Errorf("load user: %w", err)
	}

	atts, err := m.collectAttachments(&order)
	if err != nil {
		return fmt.Errorf("collect attachments: %w", err)
	}
	if len(atts) == 0 {
		return ErrNoAssets
	}

	// 生成密钥（明文仅在内存）
	key, err := randKey()
	if err != nil {
		return fmt.Errorf("randKey: %w", err)
	}
	keyHash := sha256.Sum256([]byte(key))

	// 准备临时目录与归档路径
	jobDir := filepath.Join(m.tmpRoot, strconv.FormatUint(uint64(job.ID), 10))
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		return fmt.Errorf("mkdir job tmp: %w", err)
	}
	archiveName := key + ".zip"
	archivePath := filepath.Join(jobDir, archiveName)

	// 创建加密 ZIP
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		return fmt.Errorf("create archive: %w", err)
	}
	zipWriter := yekazip.NewWriter(archiveFile)

	// 单次打包内场景标志缓存：file.SceneCode → (blind, binary)。
	// 大多数礼物全部走 mall-virtual-gift 场景，缓存避免每个附件都查一次表。
	sceneFlagsCache := map[string]sceneFlags{}

	processed := 0
	for _, att := range atts {
		// 把当前文件名写库，前端轮询 status 时会展示"正在加密 xxx.png"
		_ = m.db.Model(job).Update("current_file", clipFileName(att.Name, 300)).Error

		// 解析附件 URL → public_id token → file_id
		// 日志不写附件 URL：里面是文件的不可枚举 token。
		mm := fileIDPattern.FindStringSubmatch(att.URL)
		if mm == nil {
			// 历史数据可能直接是外链；本期跳过这类
			logger.L.Warn("gift: skip non-file-id attachment", "att", att.ID)
			continue
		}
		var fr model.File
		if err := m.db.Where("public_id = ?", mm[1]).First(&fr).Error; err != nil {
			logger.L.Warn("gift: attachment file not found by token", "att", att.ID)
			continue
		}
		// NV-23：只打包属于商品所在店铺的文件（历史数据里可能存着别家店文件的地址）。
		owned, err := service.FileBelongsToProduct(m.db, &fr, att.ProductID)
		if err != nil {
			_ = zipWriter.Close()
			_ = archiveFile.Close()
			_ = os.Remove(archivePath)
			return fmt.Errorf("check attachment %d file owner: %w", att.ID, err)
		}
		if !owned {
			logger.L.Warn("gift: skip attachment whose file is not owned by the product shop",
				"att", att.ID, "product_id", att.ProductID, "file_id", fr.ID)
			continue
		}
		f, raw, err := m.fetchOriginalFile(ctx, fr.ID)
		if err != nil {
			_ = zipWriter.Close()
			_ = archiveFile.Close()
			_ = os.Remove(archivePath)
			return fmt.Errorf("read original file %d: %w", fr.ID, err)
		}

		mime := att.ContentType
		if mime == "" {
			mime = f.Mime
		}
		flags := m.sceneFlagsFor(f.SceneCode, sceneFlagsCache)
		packed, err := m.watermarkGiftBytes(ctx, f, raw, mime, &user, &order, job, att.ID, map[string]any{
			"order_code":    order.Code,
			"order_id":      order.ID,
			"job_id":        job.ID,
			"attachment_id": att.ID,
			"source":        "gift_pack",
		}, flags)
		if err != nil {
			_ = zipWriter.Close()
			_ = archiveFile.Close()
			_ = os.Remove(archivePath)
			return fmt.Errorf("embed watermark for att %d: %w", att.ID, err)
		}

		// 写入加密 ZIP（使用一次性 key 做 AES-256）
		// att.RelativePath 已在写入时被 sanitizeRelativePath 清洗过；这里只做最后一道字符过滤，
		// 防止历史脏数据带入 ../ 等路径穿越。
		entryName := safeZipEntryPath(att.RelativePath, att.Name, f.Filename)
		if err := m.writeEncryptedZipEntry(zipWriter, key, entryName, packed.out); err != nil {
			_ = zipWriter.Close()
			_ = archiveFile.Close()
			_ = os.Remove(archivePath)
			return err
		}

		if err := m.recordGiftFile(job.ID, att.ID, f.ID, f.SHA256, f.Size, packed); err != nil {
			_ = zipWriter.Close()
			_ = archiveFile.Close()
			_ = os.Remove(archivePath)
			return fmt.Errorf("write virtual_gift_file: %w", err)
		}

		processed++
		_ = m.db.Model(job).Update("processed_files", processed).Error
	}

	if err := zipWriter.Close(); err != nil {
		_ = archiveFile.Close()
		_ = os.Remove(archivePath)
		return fmt.Errorf("zip close: %w", err)
	}
	if err := archiveFile.Close(); err != nil {
		_ = os.Remove(archivePath)
		return fmt.Errorf("archive close: %w", err)
	}

	// archive sha256 + size
	archSum, archSize, err := hashFile(archivePath)
	if err != nil {
		return fmt.Errorf("hash archive: %w", err)
	}
	// 存储策略是 S3 时传上去（下载走签名地址）；失败时留在本地照常发送。
	archivePath = m.offload(ctx, job, archivePath, archSum, archSize)

	// 缓存密钥（直到首次 Status 调用取走）
	m.mu.Lock()
	m.keyCache[job.ID] = key
	m.mu.Unlock()

	now := time.Now()
	if err := m.db.Model(job).Updates(map[string]any{
		"state":            model.VirtualGiftStateReady,
		"archive_filename": archiveName,
		"archive_path":     archivePath,
		"archive_sha256":   archSum,
		"archive_size":     archSize,
		"key_sha256":       hex.EncodeToString(keyHash[:]),
		"ready_at":         &now,
		"processed_files":  processed,
		"current_file":     "",
	}).Error; err != nil {
		return fmt.Errorf("update job ready: %w", err)
	}

	logger.L.Info("gift job ready", "job", job.ID, "files", processed, "size", archSize)
	return nil
}

func randNonce() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// clipFileName 把文件名按字节安全截断到 ≤ max 字节，不会切断多字节 utf-8 字符。
func clipFileName(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	// 从 max 处反向走，找到合法 utf-8 起始字节边界
	cut := max
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}

func coalesceUsername(u *model.User) string {
	if u.Nickname != "" {
		return u.Nickname
	}
	return u.Username
}

// sceneFlags 是 worker 关心的水印开关三元组。
type sceneFlags struct {
	visible bool // 礼物链路目前不跑明水印；保留字段供将来扩展
	blind   bool
	binary  bool
}

// sceneFlagsFor 按 file.SceneCode 查 file_scenes 的三个水印开关。
//   - cache 在单次打包内复用结果，避免每个附件查一次
//   - 查不到（空 sceneCode 或场景被删）→ 三层全 false 并 logger.Warn；
//     宁可漏水印也不要因为查不到 scene 而崩 job
func (m *Manager) sceneFlagsFor(sceneCode string, cache map[string]sceneFlags) sceneFlags {
	if v, ok := cache[sceneCode]; ok {
		return v
	}
	if sceneCode == "" {
		logger.L.Warn("gift: empty scene_code, skip watermark layers")
		cache[sceneCode] = sceneFlags{}
		return sceneFlags{}
	}
	var sc model.FileScene
	if err := m.db.Where("code = ?", sceneCode).First(&sc).Error; err != nil {
		logger.L.Warn("gift: load scene failed, skip watermark layers", "scene", sceneCode, "err", err)
		cache[sceneCode] = sceneFlags{}
		return sceneFlags{}
	}
	v := sceneFlags{
		visible: sc.WatermarkVisibleEnabled,
		blind:   sc.WatermarkBlindEnabled,
		binary:  sc.WatermarkBinaryEnabled,
	}
	cache[sceneCode] = v
	return v
}

// encryptUTF8 等价于 yekazip.Writer.Encrypt，但额外把通用标志位 bit 11 (0x800) 置上，
// 声明 Name 是 UTF-8 编码。
//
// 不加这个标志的话，Windows 资源管理器、7-Zip 老版本等解压器会按系统 OEM 代码页（中文 Windows
// 默认 CP936/GBK）解码文件名，UTF-8 的中文字节就会变成乱码。yekazip 的便捷方法 Encrypt()
// 没有暴露 Flags 字段，因此这里手动构造 FileHeader。
func encryptUTF8(w *yekazip.Writer, name, password string, enc yekazip.EncryptionMethod) (io.Writer, error) {
	fh := &yekazip.FileHeader{
		Name:   name,
		Method: yekazip.Deflate,
		Flags:  0x800,
	}
	fh.SetPassword(password)
	fh.SetEncryptionMethod(enc)
	return w.CreateHeader(fh)
}

// safeZipEntryPath 把 ProductAttachment 的相对目录 + 文件名拼成 zip 条目路径。
//   - relPath 已被 service.sanitizeRelativePath 清洗，这里再做一次最小化保护：
//     按 / 拆段、丢弃 ""/"."/".."、剥掉每段控制字符与路径分隔符
//   - 文件名段直接复用 safeZipEntryName 逻辑
//   - 最终用 / 拼接（zip 规范要求 forward slash），主流解压器会自动建目录
func safeZipEntryPath(relPath, name, fallback string) string {
	leaf := safeZipEntryName(name, fallback)
	if relPath == "" {
		return leaf
	}
	relPath = strings.ReplaceAll(relPath, "\\", "/")
	segs := strings.Split(relPath, "/")
	clean := make([]string, 0, len(segs)+1)
	for _, raw := range segs {
		s := strings.TrimSpace(raw)
		if s == "" || s == "." || s == ".." {
			continue
		}
		// 复用文件名清洗（同样会把 / \ 控制字符替换成 _，对单段安全）
		s = safeZipEntryName(s, "")
		if s == "" {
			continue
		}
		clean = append(clean, s)
	}
	if len(clean) == 0 {
		return leaf
	}
	clean = append(clean, leaf)
	return strings.Join(clean, "/")
}

// safeZipEntryName 保证 zip 内文件名不含路径分隔符与控制字符。
func safeZipEntryName(name, fallback string) string {
	if name == "" {
		name = fallback
	}
	if name == "" {
		name = "file.bin"
	}
	out := make([]byte, 0, len(name))
	for _, r := range name {
		switch r {
		case '/', '\\', 0:
			out = append(out, '_')
		default:
			if r < 0x20 {
				out = append(out, '_')
			} else {
				// utf-8 编码
				var buf [4]byte
				cnt := encodeRune(buf[:], r)
				out = append(out, buf[:cnt]...)
			}
		}
	}
	return string(out)
}

func encodeRune(p []byte, r rune) int {
	switch {
	case r < 0x80:
		p[0] = byte(r)
		return 1
	case r < 0x800:
		p[0] = 0xC0 | byte(r>>6)
		p[1] = 0x80 | byte(r&0x3F)
		return 2
	case r < 0x10000:
		p[0] = 0xE0 | byte(r>>12)
		p[1] = 0x80 | byte((r>>6)&0x3F)
		p[2] = 0x80 | byte(r&0x3F)
		return 3
	default:
		p[0] = 0xF0 | byte(r>>18)
		p[1] = 0x80 | byte((r>>12)&0x3F)
		p[2] = 0x80 | byte((r>>6)&0x3F)
		p[3] = 0x80 | byte(r&0x3F)
		return 4
	}
}

type giftPacked struct {
	out      []byte
	strategy string
	sumHex   string
	sz       int64
	payload  binarytag.Payload
}

// watermarkGiftBytes 对虚拟礼物素材套用 mall-virtual-gift 场景的盲水印 + 二进制 trailer。
func (m *Manager) watermarkGiftBytes(
	ctx context.Context,
	f *model.File,
	raw []byte,
	mime string,
	user *model.User,
	order *model.Order,
	job *model.VirtualGiftJob,
	attachmentID uint,
	extra map[string]any,
	flags sceneFlags,
) (giftPacked, error) {
	nonce, _ := randNonce()
	payload := binarytag.Payload{
		UID:          user.ID,
		Username:     coalesceUsername(user),
		OrderCode:    order.Code,
		OrderID:      order.ID,
		JobID:        job.ID,
		AttachmentID: attachmentID,
		Timestamp:    time.Now().UTC(),
		Nonce:        nonce,
		Version:      1,
	}
	if mime == "" && f != nil {
		mime = f.Mime
	}
	freqAuditID := ""
	freqMime := mime
	freqBytes := raw
	if flags.blind && m.watermark != nil && wmsvc.IsImageMime(mime) {
		ob, om, aid, _ := m.watermark.EmbedForVirtualGift(ctx,
			raw, mime,
			wmsvc.Accessor{
				UserID:   user.ID,
				Username: coalesceUsername(user),
			},
			extra,
			f,
		)
		freqBytes = ob
		freqMime = om
		freqAuditID = aid
	}
	videoAuditID := ""
	if flags.blind && m.watermark != nil && wmsvc.IsVideoMime(mime) {
		vid, _ := m.watermark.EmbedForVideoVirtualGift(ctx,
			raw, mime,
			wmsvc.Accessor{
				UserID:   user.ID,
				Username: coalesceUsername(user),
			},
			extra,
			f,
		)
		videoAuditID = vid
	}
	var (
		out      []byte
		strategy string
		sumHex   string
		sz       int64
	)
	if flags.binary {
		var secret []byte
		if m.settings != nil {
			if s, serr := m.settings.GetVirtualGiftSecret(ctx); serr == nil {
				secret = s
			}
		}
		if freqAuditID != "" {
			payload.Nonce = freqAuditID + "/" + payload.Nonce
		}
		if videoAuditID != "" {
			payload.Nonce = videoAuditID + "/" + payload.Nonce
		}
		o, strat, sum, n, eerr := binarytag.EmbedSigned(bytes.NewReader(freqBytes), freqMime, payload, secret)
		if eerr != nil {
			return giftPacked{}, eerr
		}
		out, strategy, sumHex, sz = o, strat, sum, n
	} else {
		h := sha256.Sum256(freqBytes)
		out = freqBytes
		strategy = "none"
		sumHex = hex.EncodeToString(h[:])
		sz = int64(len(freqBytes))
	}
	_ = freqMime
	strategyFull := strategy
	if freqAuditID != "" {
		strategyFull = "freq+" + strategyFull
	}
	if videoAuditID != "" {
		strategyFull = "vphash+" + strategyFull
	}
	return giftPacked{out: out, strategy: strategyFull, sumHex: sumHex, sz: sz, payload: payload}, nil
}

func (m *Manager) writeEncryptedZipEntry(zipWriter *yekazip.Writer, key, name string, body []byte) error {
	fw, err := encryptUTF8(zipWriter, name, key, yekazip.AES256Encryption)
	if err != nil {
		return fmt.Errorf("zip encrypt entry: %w", err)
	}
	if _, err := io.Copy(fw, bytes.NewReader(body)); err != nil {
		return fmt.Errorf("zip write entry: %w", err)
	}
	return nil
}

func (m *Manager) recordGiftFile(jobID, attachmentID, originalFileID uint, originalSHA string, originalSize int64, packed giftPacked) error {
	payloadJSON, _ := json.Marshal(packed.payload)
	rec := &model.VirtualGiftFile{
		JobID:             jobID,
		AttachmentID:      attachmentID,
		OriginalFileID:    originalFileID,
		OriginalSHA256:    originalSHA,
		OriginalSize:      originalSize,
		WatermarkedSHA256: packed.sumHex,
		WatermarkedSize:   packed.sz,
		WatermarkPayload:  string(payloadJSON),
		EmbedStrategy:     packed.strategy,
	}
	return m.db.Create(rec).Error
}
