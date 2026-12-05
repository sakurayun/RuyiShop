package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	_ "golang.org/x/image/webp" // 注册 WebP DecodeConfig
	"gorm.io/gorm"
)

type FileService struct {
	db    *gorm.DB
	store storage.Storage
	scene *FileSceneService
	// mux / policy 由 AttachStorage 接上（见 file_storage.go）；为空时按改造前的本地行为。
	mux    *storage.Mux
	policy *StoragePolicyService
}

func NewFile(db *gorm.DB, store storage.Storage, scene *FileSceneService) *FileService {
	return &FileService{db: db, store: store, scene: scene}
}

// DB 暴露底层连接给同包外的辅助逻辑（如 watermark 中间件需要按 user_id 反查 bili_uid）。
func (s *FileService) DB() *gorm.DB { return s.db }

var (
	ErrFileNotFound        = errors.New("文件不存在")
	ErrFileTooLarge        = errors.New("文件过大")
	ErrMimeNotAllowed      = errors.New("不支持的文件类型")
	ErrExtNotAllowed       = errors.New("不支持的文件扩展名")
	ErrUploadForbidden     = errors.New("无权上传")
	ErrReadForbidden       = errors.New("无权读取")
	ErrAuthRequired        = errors.New("需要登录")
	ErrOAuthUseMallChannel = errors.New("请通过商城下载接口获取该商品文件")
	ErrOAuthFileScope      = errors.New("oauth scope not granted: mall:shop or mall:files")
)

type ListFilesQuery struct {
	Page      int
	Size      int
	SceneCode string
	OwnerID   uint
}

// CheckUpload 在执行 multipart 解析前校验调用方上传权限。
func (s *FileService) CheckUpload(scene *model.FileScene, userID uint) error {
	if userID == 0 {
		return ErrAuthRequired
	}
	if scene.IsSystem {
		return ErrUploadForbidden
	}
	if scene.UploadPerm == "" {
		return nil
	}
	ok, err := HasPerm(s.db, userID, scene.UploadPerm)
	if err != nil {
		return err
	}
	if !ok {
		return ErrUploadForbidden
	}
	return nil
}

// UploadRules 上传组件做客户端预检用的场景规则（只有类型和大小，不含权限 / 水印等配置）。
type UploadRules struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	AllowedMimes string `json:"allowed_mimes"`
	AllowedExts  string `json:"allowed_exts"`
	MaxBytes     int64  `json:"max_bytes"`
	// CanUpload 当前用户能不能往这个场景上传（不能时组件可以提前提示，而不是传完才报错）。
	CanUpload bool `json:"can_upload"`
}

// UploadRules 某个场景的上传规则。读「文件场景」配置要管理权限，上传组件只需要这几项。
func (s *FileService) UploadRules(code string, userID uint) (*UploadRules, error) {
	scene, err := s.scene.GetByCode(code)
	if err != nil {
		return nil, err
	}
	if scene.IsSystem {
		return nil, ErrSceneNotFound
	}
	can := true
	if err := s.CheckUpload(scene, userID); err != nil {
		if !errors.Is(err, ErrUploadForbidden) && !errors.Is(err, ErrAuthRequired) {
			return nil, err
		}
		can = false
	}
	return &UploadRules{Code: scene.Code, Name: scene.Name, AllowedMimes: scene.AllowedMimes,
		AllowedExts: scene.AllowedExts, MaxBytes: scene.MaxBytes, CanUpload: can}, nil
}

// MetaFor 文件元信息（文件名、类型、大小）：有 file:read（文件管理）的照旧；allowReaders 时，
// 能读这个文件的人（与下载同一套鉴权）也能看——上传组件靠它回显已上传文件的名字和大小，
// 店铺成员没有文件管理权限，以前编辑已有封面时每次都 403。读不了的一律当作不存在。
func (s *FileService) MetaFor(ref string, userID uint, allowReaders bool) (*model.File, error) {
	f, scene, err := s.Resolve(ref)
	if err != nil {
		return nil, err
	}
	admin, err := HasPerm(s.db, userID, "file:read")
	if err != nil {
		return nil, err
	}
	if admin {
		return f, nil
	}
	if !allowReaders || s.CheckRead(f, scene, userID) != nil {
		return nil, ErrFileNotFound
	}
	return f, nil
}

// CheckRead 用于下载接口；userID==0 表示未登录。
//
// 鉴权按 scene.Visibility 分档；额外加 owner 旁路：上传者始终可读自己的文件，
// 与 Delete 路径的 owner 判定（f.OwnerID != operatorID 才校验 file:delete）对称。
// 这样把私密场景标为 role + read_perm 后，仍不影响 owner 本人取回自己上传的文件。
func (s *FileService) CheckRead(f *model.File, scene *model.FileScene, userID uint) error {
	// 公开场景：匿名亦可读，无需身份。
	if scene.Visibility == model.SceneVisibilityPublic {
		return nil
	}
	// 任何非公开场景都至少要求登录。
	if userID == 0 {
		return ErrAuthRequired
	}
	// owner 旁路：文件归属上传者本人时直接放行（owner_id==0 表示匿名上传，不参与）。
	if f != nil && f.OwnerID != 0 && f.OwnerID == userID {
		return nil
	}
	switch scene.Visibility {
	case model.SceneVisibilityAuthenticated:
		// 登录用户共享内容（如商品图 / 富文本图片）：任意登录用户可读。
		return nil
	case model.SceneVisibilityRole:
		// 私密 / 受限内容：需场景指定的 read_perm（read_perm 为空时退化为登录可读）。
		if scene.ReadPerm != "" {
			ok, err := HasPerm(s.db, userID, scene.ReadPerm)
			if err != nil {
				return err
			}
			if !ok {
				return ErrReadForbidden
			}
		}
		// 店铺交付文件（NV-21）：read_perm 是全局的（任何一家店的管理员 / 店员都有），
		// 还要求能看文件所属的店铺。未绑定店铺的旧文件按上传者所在的店铺判定（与投递复核一致）。
		if f != nil && f.MerchantID != nil {
			ok, err := s.canReadMerchantFile(userID, *f.MerchantID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrReadForbidden
			}
		} else if f != nil && MerchantScopedScene(scene.Code) {
			ok, err := s.canReadLegacyMerchantFile(userID, f.OwnerID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrReadForbidden
			}
		}
		return nil
	}
	return ErrReadForbidden
}

// CheckOAuthFileRead 约束第三方 OAuth 令牌对 GET /files/:ref 的可读范围。
// JWT 网页登录不走这里。购买交付的 mall-virtual-gift / mall-attachment / mall-application
// 禁止走原始直链（C2），须带 mall:files 走商城下载通道。登录共享图（商品封面等）
// 至少要 mall:shop 或 mall:files。
func CheckOAuthFileRead(scene *model.FileScene, scopes []string) error {
	if scene == nil {
		return nil
	}
	switch scene.Code {
	case "mall-virtual-gift", "mall-attachment", "mall-application":
		return ErrOAuthUseMallChannel
	}
	if scene.Visibility == model.SceneVisibilityAuthenticated {
		for _, s := range scopes {
			if s == "mall:shop" || s == "mall:files" {
				return nil
			}
		}
		return ErrOAuthFileScope
	}
	return nil
}

func mimeAllowed(scene *model.FileScene, mime string) bool {
	if strings.TrimSpace(scene.AllowedMimes) == "" {
		return true
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	for _, raw := range strings.Split(scene.AllowedMimes, ",") {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		if strings.HasSuffix(p, "/*") {
			prefix := strings.TrimSuffix(p, "/*") + "/"
			if strings.HasPrefix(mime, prefix) {
				return true
			}
			continue
		}
		if p == mime {
			return true
		}
	}
	return false
}

func extAllowed(scene *model.FileScene, ext string) bool {
	if strings.TrimSpace(scene.AllowedExts) == "" {
		return true
	}
	ext = strings.ToLower(strings.TrimSpace(ext))
	for _, raw := range strings.Split(scene.AllowedExts, ",") {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, ".") {
			p = "." + p
		}
		if p == ext {
			return true
		}
	}
	return false
}

func newRandKey(ext string) (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	now := time.Now().UTC()
	return fmt.Sprintf("%04d/%02d/%02d/%s%s",
		now.Year(), now.Month(), now.Day(),
		hex.EncodeToString(b[:]),
		ext,
	), nil
}

// Upload 处理 multipart 上传：校验登录/权限后落地。opts 只能带调用方已校验过的店铺（ForMerchant）。
func (s *FileService) Upload(ctx context.Context, sceneCode string, header *multipart.FileHeader, ownerID uint, ownerType string,
	opts ...StoreOption) (*model.File, error) {
	scene, err := s.scene.GetByCode(sceneCode)
	if err != nil {
		return nil, err
	}
	if err := s.CheckUpload(scene, ownerID); err != nil {
		return nil, err
	}
	if err := s.takeUploadQuota(ctx, scene, ownerID); err != nil {
		return nil, err
	}
	return s.storeUpload(ctx, scene, header, ownerID, ownerType, collectStoreOptions(opts))
}

// UploadScoped 网页上传（POST /files）：与 Upload 相同，另按请求头 X-Merchant-Id（requestedMerchantID，0 = 没带）
// 确定店铺交付场景文件的归属店铺并校验调用者是该店写成员（S6，见 resolveUploadMerchant）。
func (s *FileService) UploadScoped(ctx context.Context, sceneCode string, header *multipart.FileHeader, ownerID uint, ownerType string,
	requestedMerchantID uint) (*model.File, error) {
	scene, err := s.scene.GetByCode(sceneCode)
	if err != nil {
		return nil, err
	}
	if err := s.CheckUpload(scene, ownerID); err != nil {
		return nil, err
	}
	mid, err := s.resolveUploadMerchant(scene, ownerID, requestedMerchantID)
	if err != nil {
		return nil, err
	}
	if err := s.takeUploadQuota(ctx, scene, ownerID); err != nil {
		return nil, err
	}
	return s.storeUpload(ctx, scene, header, ownerID, ownerType, storeOptions{merchantID: mid})
}

// UploadPublic 公开上传：跳过登录/权限校验，但场景的大小 / MIME / 扩展名白名单仍强制生效。
// 调用方必须自行硬编码 sceneCode —— 绝不能信任外部传入的任意场景。
func (s *FileService) UploadPublic(ctx context.Context, sceneCode string, header *multipart.FileHeader, ownerType string) (*model.File, error) {
	scene, err := s.scene.GetByCode(sceneCode)
	if err != nil {
		return nil, err
	}
	return s.storeUpload(ctx, scene, header, 0, ownerType, storeOptions{})
}

func sniffUploadMIME(filename string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(filename))
	// SVG 常被 http.DetectContentType 判成 text/html 或 text/xml；扩展名才是权威。
	if ext == ".svg" {
		return "image/svg+xml"
	}
	head := data
	if len(head) > 512 {
		head = head[:512]
	}
	mime := strings.SplitN(http.DetectContentType(head), ";", 2)[0]
	if mime != "application/octet-stream" && mime != "text/plain" && mime != "text/xml" && mime != "text/html" {
		return mime
	}
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	default:
		return mime
	}
}

// UploadBytes 把内存中的字节当作一次场景上传（用于插件默认封面回填商品封面）。
func (s *FileService) UploadBytes(ctx context.Context, sceneCode, filename string, data []byte, ownerID uint, ownerType string,
	opts ...StoreOption) (*model.File, error) {
	scene, err := s.scene.GetByCode(sceneCode)
	if err != nil {
		return nil, err
	}
	if err := s.CheckUpload(scene, ownerID); err != nil {
		return nil, err
	}
	if err := s.takeUploadQuota(ctx, scene, ownerID); err != nil {
		return nil, err
	}
	return s.storeBytes(ctx, scene, filename, data, ownerID, ownerType, collectStoreOptions(opts))
}

// StoreOwnedBytes 与 UploadBytes 相同，但跳过 CheckUpload。
// 仅用于已通过其它入口鉴权的内部回填（例如解析已上传的 Deck 插件包）。
func (s *FileService) StoreOwnedBytes(ctx context.Context, sceneCode, filename string, data []byte, ownerID uint, ownerType string,
	opts ...StoreOption) (*model.File, error) {
	scene, err := s.scene.GetByCode(sceneCode)
	if err != nil {
		return nil, err
	}
	return s.storeBytes(ctx, scene, filename, data, ownerID, ownerType, collectStoreOptions(opts))
}

func (s *FileService) storeBytes(ctx context.Context, scene *model.FileScene, filename string, data []byte, ownerID uint, ownerType string,
	o storeOptions) (*model.File, error) {
	size := int64(len(data))
	if size > scene.MaxBytes {
		return nil, ErrFileTooLarge
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if !extAllowed(scene, ext) {
		return nil, ErrExtNotAllowed
	}
	mime := sniffUploadMIME(filename, data)
	if !mimeAllowed(scene, mime) {
		return nil, ErrMimeNotAllowed
	}
	hasher := sha256.New()
	_, _ = hasher.Write(data)
	sum := hex.EncodeToString(hasher.Sum(nil))
	key, err := s.newFileKey(ctx, scene, ext)
	if err != nil {
		return nil, err
	}
	opts := append(s.putOptions(ctx, scene, ownerID, mime), storage.WithChecksumSHA256(sum))
	if err := s.store.Put(ctx, key, bytes.NewReader(data), size, opts...); err != nil {
		return nil, err
	}
	return s.commit(ctx, &model.File{
		SceneCode:      scene.Code,
		Filename:       filepath.Base(filename),
		Mime:           mime,
		Size:           size,
		SHA256:         sum,
		SHA256Verified: true, // 本机算的
		OwnerID:        ownerID,
		OwnerType:      ownerType,
		MerchantID:     merchantColumn(scene.Code, o.merchantID),
	}, key)
}

// storeUpload 落地上传：先 sniff 真实 MIME，校验白名单，再写存储 + DB。
func (s *FileService) storeUpload(ctx context.Context, scene *model.FileScene, header *multipart.FileHeader, ownerID uint, ownerType string,
	o storeOptions) (*model.File, error) {
	return s.storeStream(ctx, scene, header.Filename, header.Size,
		func() (io.ReadCloser, error) { return header.Open() }, ownerID, ownerType, o)
}

// StoreOwnedStream 把一个流（open 可调用两次：先嗅探 MIME，再整份写入）存成文件，与上传同一套场景校验与去重，
// 但跳过 CheckUpload —— 仅用于已通过其它入口鉴权的内部调用（例如把分块上传完成的应用安装包登记为文件）。
func (s *FileService) StoreOwnedStream(ctx context.Context, sceneCode, filename string, size int64,
	open func() (io.ReadCloser, error), ownerID uint, ownerType string, opts ...StoreOption) (*model.File, error) {
	scene, err := s.scene.GetByCode(sceneCode)
	if err != nil {
		return nil, err
	}
	return s.storeStream(ctx, scene, filename, size, open, ownerID, ownerType, collectStoreOptions(opts))
}

func (s *FileService) storeStream(ctx context.Context, scene *model.FileScene, filename string, size int64,
	open func() (io.ReadCloser, error), ownerID uint, ownerType string, o storeOptions) (*model.File, error) {
	if size > scene.MaxBytes {
		return nil, ErrFileTooLarge
	}
	src, err := open()
	if err != nil {
		return nil, err
	}
	defer src.Close()

	// 嗅探 MIME（前 512B）
	head := make([]byte, 512)
	n, _ := io.ReadFull(src, head)
	head = head[:n]
	sniffed := http.DetectContentType(head)
	mime := strings.SplitN(sniffed, ";", 2)[0]
	if !mimeAllowed(scene, mime) {
		return nil, ErrMimeNotAllowed
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if !extAllowed(scene, ext) {
		return nil, ErrExtNotAllowed
	}

	// 计算 sha256（流式，复用为内容去重键）并写入存储。
	hasher := sha256.New()
	hasher.Write(head)

	// 重新拼接成可读流：head + 剩余
	rest, err := open()
	if err != nil {
		return nil, err
	}
	defer rest.Close()
	if _, err := io.CopyN(io.Discard, rest, int64(n)); err != nil && err != io.EOF {
		return nil, err
	}
	tee := io.TeeReader(rest, hasher)
	full := io.MultiReader(bytes.NewReader(head), tee)

	key, err := s.newFileKey(ctx, scene, ext)
	if err != nil {
		return nil, err
	}
	if err := s.store.Put(ctx, key, full, size, s.putOptions(ctx, scene, ownerID, mime)...); err != nil {
		return nil, err
	}
	sum := hex.EncodeToString(hasher.Sum(nil))

	// 写后比对去重、探图片尺寸、落库见 commit（file_storage.go）。
	return s.commit(ctx, &model.File{
		SceneCode:      scene.Code,
		Filename:       filepath.Base(filename),
		Mime:           mime,
		Size:           size,
		SHA256:         sum,
		SHA256Verified: true, // 写入时边写边算
		OwnerID:        ownerID,
		OwnerType:      ownerType,
		MerchantID:     merchantColumn(scene.Code, o.merchantID),
	}, key)
}

// publicIDAlphabet base62：32 位 → ~190bit 熵，作为不可枚举对外引用 token（非密钥，模偏无害）。
const publicIDAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// newPublicID 生成 32 位 base62 随机 token。
func newPublicID() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = publicIDAlphabet[int(b[i])%len(publicIDAlphabet)]
	}
	return string(b[:]), nil
}

// assignPublicID 在事务内为 row 赋一个唯一 public_id（预检冲突重试；62^32 空间下几乎首次即得）。
func assignPublicID(tx *gorm.DB, row *model.File) error {
	for i := 0; i < 6; i++ {
		pid, err := newPublicID()
		if err != nil {
			return err
		}
		var cnt int64
		if err := tx.Model(&model.File{}).Where("public_id = ?", pid).Count(&cnt).Error; err != nil {
			return err
		}
		if cnt == 0 {
			row.PublicID = pid
			return nil
		}
	}
	return errors.New("无法生成唯一文件 public_id")
}

// fileURLOf 由 public_id 拼对外引用地址；空 token 返回空串。
func fileURLOf(publicID string) string {
	if publicID == "" {
		return ""
	}
	return "/api/v1/files/" + publicID
}

// BackfillImageDims 扫一遍历史 image files 把 Width=0 的记录补出 Width/Height，
// 同时把 products 表里 cover_width=0 的封面也按 files 反查一次。
// 设计为一次性、幂等、阻塞执行；调用方通常放到启动期的 goroutine 里跑，不阻塞主流程。
//
// 错误处理：单条失败只 log skip，不中断整批；以减少历史"野文件"对启动的影响。
func (s *FileService) BackfillImageDims(ctx context.Context) (filesUpdated int, productsUpdated int) {
	const batch = 200
	// 1) files 补维度
	var lastID uint
	for {
		var rows []model.File
		if err := s.db.
			Where("width = 0 AND mime LIKE ? AND id > ?", "image/%", lastID).
			Order("id asc").Limit(batch).Find(&rows).Error; err != nil || len(rows) == 0 {
			break
		}
		for _, r := range rows {
			lastID = r.ID
			w, h := probeImageSize(ctx, s.store, r.StorageKey)
			if w == 0 || h == 0 {
				continue
			}
			if err := s.db.Model(&model.File{}).Where("id = ?", r.ID).
				Updates(map[string]any{"width": w, "height": h}).Error; err == nil {
				filesUpdated++
			}
		}
		if len(rows) < batch {
			break
		}
	}
	// 2) products 按 cover_url 反查 files 的维度
	//    走单条 SQL 直接 join 更新，避免逐行查询。
	// cover_url 迁移后存 token（/api/v1/files/{public_id}），按 public_id join。
	res := s.db.Exec(`
		UPDATE products p
		   SET cover_width = f.width, cover_height = f.height
		  FROM files f
		 WHERE p.cover_width = 0
		   AND p.cover_url <> ''
		   AND p.cover_url ~ '/api/v1/files/[0-9A-Za-z]{32}'
		   AND f.public_id = (
		     SELECT (regexp_match(p.cover_url, '/api/v1/files/([0-9A-Za-z]{32})'))[1]
		   )
		   AND f.width > 0
	`)
	if res.Error == nil {
		productsUpdated = int(res.RowsAffected)
	}
	return
}

func (s *FileService) Get(id uint) (*model.File, error) {
	var row model.File
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFileNotFound
		}
		return nil, err
	}
	row.URL = fileURLOf(row.PublicID)
	return &row, nil
}

// GetByPublicID 按不可枚举 token 取文件行（对外下载/元数据/删除入口）。
func (s *FileService) GetByPublicID(publicID string) (*model.File, error) {
	var row model.File
	if err := s.db.Where("public_id = ?", publicID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFileNotFound
		}
		return nil, err
	}
	row.URL = fileURLOf(row.PublicID)
	return &row, nil
}

// PublicURL 由数值 id 反查对外引用地址，供仍持有数值 FileID 的构造器使用。
func (s *FileService) PublicURL(fileID uint) (string, error) {
	f, err := s.Get(fileID)
	if err != nil {
		return "", err
	}
	return fileURLOf(f.PublicID), nil
}

// DedupSweepReport 存量去重报告。
type DedupSweepReport struct {
	Groups         int   `json:"groups"`          // 命中的重复内容分组数（sha256+size）
	FilesRepointed int   `json:"files_repointed"` // 被改指向 canonical blob 的文件行数
	BlobsDeleted   int   `json:"blobs_deleted"`   // 实际删除的冗余物理 blob 数
	BytesFreed     int64 `json:"bytes_freed"`     // 释放的磁盘字节数
}

// SweepDuplicateBlobs 一次性存量去重（手动触发）：对内容相同（sha256+size）但 blob 分散的历史文件，
// 同一后端上统一指向最小 id 行的 blob（canonical），删除不再被引用的冗余 blob。幂等：无重复时为 no-op。
//
// 与 commit 同一条件（NV-22）：只合并哈希已确认的行（SHA256Verified），且只在同一后端内合并——
// 未确认的行（旧的单次 PUT 直传）记的是客户端声明的值，背后的字节不一定是它；不同后端的对象也不互相替代。
func (s *FileService) SweepDuplicateBlobs(ctx context.Context) (DedupSweepReport, error) {
	var rep DedupSweepReport
	type grp struct {
		SHA256 string
		Size   int64
	}
	var groups []grp
	if err := s.db.Model(&model.File{}).
		Select("sha256, size").
		Where("sha256 <> '' AND sha256 IS NOT NULL AND sha256_verified").
		Group("sha256, size").
		Having("COUNT(DISTINCT storage_key) > 1").
		Scan(&groups).Error; err != nil {
		return rep, err
	}

	for _, g := range groups {
		canonical := map[string]string{} // 后端 → canonical key
		oldKeys := map[string]int64{}    // key → size（待提交后回收）
		txErr := s.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?)::bigint)", g.SHA256).Error; err != nil {
				return err
			}
			var rows []model.File
			if err := tx.Where("sha256 = ? AND size = ? AND sha256_verified", g.SHA256, g.Size).
				Order("id asc").Find(&rows).Error; err != nil {
				return err
			}
			if len(rows) < 2 {
				return nil
			}
			repoint := map[string][]uint{} // canonical key → 要改指向它的行
			for _, r := range rows {
				backend := s.backendOf(ctx, r.StorageKey)
				if backend == "" {
					continue // 找不到所在后端：不动
				}
				key, ok := canonical[backend]
				if !ok {
					canonical[backend] = r.StorageKey
					continue
				}
				if r.StorageKey == key {
					continue
				}
				oldKeys[r.StorageKey] = r.Size
				repoint[key] = append(repoint[key], r.ID)
			}
			if len(repoint) == 0 {
				return nil
			}
			for key, ids := range repoint {
				if err := tx.Model(&model.File{}).Where("id IN ?", ids).Update("storage_key", key).Error; err != nil {
					return err
				}
				rep.FilesRepointed += len(ids)
			}
			rep.Groups++
			return nil
		})
		if txErr != nil {
			return rep, txErr
		}
		// 提交后回收：旧 key 已无任何行引用才删物理 blob。
		for key, size := range oldKeys {
			var refs int64
			if err := s.db.Model(&model.File{}).Where("storage_key = ?", key).Count(&refs).Error; err != nil {
				continue
			}
			if refs == 0 {
				if err := s.store.Delete(ctx, key); err == nil {
					rep.BlobsDeleted++
					rep.BytesFreed += size
				}
			}
		}
	}
	return rep, nil
}

func (s *FileService) List(q ListFilesQuery) ([]model.File, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Size < 1 || q.Size > 200 {
		q.Size = 20
	}
	tx := s.db.Model(&model.File{})
	if q.SceneCode != "" {
		tx = tx.Where("scene_code = ?", q.SceneCode)
	}
	if q.OwnerID > 0 {
		tx = tx.Where("owner_id = ?", q.OwnerID)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.File
	if err := tx.Order("id desc").Offset((q.Page - 1) * q.Size).Limit(q.Size).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	for i := range rows {
		rows[i].URL = fileURLOf(rows[i].PublicID)
	}
	return rows, total, nil
}

// openFile 共享：按已加载的文件行打开 scene + blob 流。
func (s *FileService) openFile(ctx context.Context, f *model.File) (*model.File, *model.FileScene, io.ReadCloser, error) {
	scene, err := s.scene.GetByCode(f.SceneCode)
	if err != nil {
		return nil, nil, nil, err
	}
	rc, err := s.store.Open(ctx, f.StorageKey)
	if err != nil {
		return nil, nil, nil, err
	}
	return f, scene, rc, nil
}

// Open 打开文件流和 scene（按数值 id，供内部调用方）。调用方负责关闭 ReadCloser。
func (s *FileService) Open(ctx context.Context, id uint) (*model.File, *model.FileScene, io.ReadCloser, error) {
	f, err := s.Get(id)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.openFile(ctx, f)
}

// OpenByPublicID 打开文件流和 scene（按对外 token，供下载 handler）。
func (s *FileService) OpenByPublicID(ctx context.Context, publicID string) (*model.File, *model.FileScene, io.ReadCloser, error) {
	f, err := s.GetByPublicID(publicID)
	if err != nil {
		return nil, nil, nil, err
	}
	return s.openFile(ctx, f)
}

// Delete 删除文件行（引用计数回收 blob）。
//
// 授权见 authorizeDelete：绑定了店铺的文件只有该店当前的 owner / admin（或超管、file:delete）能删，
// 上传者本人不再单独放行；未绑定的旧文件仍是上传者本人或 file:delete。
// 仍被商品引用（附件、应用制品、Deck 插件包、媒体、封面）时拒绝（ErrFileInUse），
// 否则已付款买家的下载会 404。内部调用方要先解除引用（提交后）再删。
func (s *FileService) Delete(ctx context.Context, id uint, operatorID uint) error {
	f, err := s.Get(id)
	if err != nil {
		return err
	}
	if err := s.authorizeDelete(f, operatorID); err != nil {
		return err
	}
	return s.deleteFileRow(ctx, f, nil)
}

// deleteFileRow 删除文件行（调用方已鉴权）；guard 非 nil 时在事务内、删除前再做一次检查（返回错误则不删）。
func (s *FileService) deleteFileRow(ctx context.Context, f *model.File, guard func(tx *gorm.DB) error) error {
	id := f.ID
	// 引用计数删除：去重后多行可共享同一 blob，仅当无其它行引用该 storage_key 时才删物理文件。
	// advisory lock 与上传去重串行，避免「删 canonical 时另一上传正复用它」的竞态。
	// 物理 blob 删除放在事务【提交后】：若提交失败回滚，绝不会留下「行还在但 blob 已被删」的悬挂；
	// 最坏只是一个孤儿 blob（os.Remove 幂等，可由存量去重/后续清理回收）。
	removeBlob := false
	key := f.StorageKey
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?)::bigint)", f.SHA256).Error; err != nil {
			return err
		}
		used, err := fileInUse(tx, f)
		if err != nil {
			return err
		}
		if used {
			return ErrFileInUse
		}
		if guard != nil {
			if err := guard(tx); err != nil {
				return err
			}
		}
		if err := tx.Delete(&model.File{}, id).Error; err != nil {
			return err
		}
		var others int64
		if err := tx.Model(&model.File{}).Where("storage_key = ?", key).Count(&others).Error; err != nil {
			return err
		}
		removeBlob = others == 0
		return nil
	})
	if err != nil {
		return err
	}
	if removeBlob {
		_ = s.store.Delete(ctx, key)
	}
	return nil
}
