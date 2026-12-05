package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 应用程序的增量补丁发布（见 model/mall_app_patch.go）。
//
// 发布端（Unity 菜单「发布版本」，OAuth 令牌带 mall:app-publish）：
//   POST /admin/mall/products/:id/app-blobs/missing       哪些文件商城还没有
//   POST /admin/mall/products/:id/app-blobs/uploads       声明一个文件 → ready 或分块上传会话
//   PUT  …/uploads/:uid/chunks/:idx（X-Chunk-Sha256）      逐块上传，重复上传同一块幂等
//   POST …/uploads/:uid/complete，GET …/uploads/:uid        后台合并 + 整文件 sha256 校验
//   PUT  /admin/mall/products/:id/app-releases/:rid/manifests/:target/:arch   上传签名清单（仅草稿版本）
// 客户端（桌面端，与 Tauri 更新同一套授权）：
//   GET /mall/apps/:code/patch/:target/:arch?channel=&current=   比 current 新的最新清单 + 签名 + 文件直链模板
//   GET /mall/apps/:code/blobs/:sha256?expires=&sig=            下载一个文件（支持 Range 断点续传）

const (
	appBlobChunkSize  = 16 << 20
	appBlobMaxSize    = 8 << 30
	appBlobUploadTTL  = 7 * 24 * time.Hour
	appBlobGrace      = 7 * 24 * time.Hour // 没有清单引用的文件保留多久才回收
	appBlobLinkTTL    = 6 * time.Hour
	appManifestFormat = 1
	appManifestMaxRaw = 16 << 20
	appManifestMaxN   = 50000
	appMissingMaxN    = 50000

	appBlobUploadUploading  = "uploading"
	appBlobUploadAssembling = "assembling"
	appBlobUploadDone       = "done"
	appBlobUploadFailed     = "failed"
	appBlobUploadExpired    = "expired"
)

var (
	ErrAppPatchInput   = errors.New("补丁参数无效")
	ErrAppManifestLock = errors.New("已发布的版本不能再修改清单，请新建一个版本")
)

type appPatchInputError struct{ msg string }

func (e appPatchInputError) Error() string        { return e.msg }
func (e appPatchInputError) Is(target error) bool { return target == ErrAppPatchInput }

func appPatchErr(format string, args ...any) error {
	return appPatchInputError{msg: fmt.Sprintf(format, args...)}
}

// AppPatchService 补丁发布与下载。许可检查、商品 / 版本查询复用 AppService。
type AppPatchService struct {
	db       *gorm.DB
	store    storage.Storage
	settings *SettingService
	app      *AppService
	asm      assembleGuard
	// uploadTTL / blobGrace 测试里可以调短。
	uploadTTL time.Duration
	blobGrace time.Duration
	// blobs 清单写到对象存储（app-manifests/<商品>/<sha256>.gz）；nil = 存数据库
	blobs *BlobStore
	// mux / policy 系统场景 sys-app-blob 存 S3 且允许直传时，发布端把分块直接传到 S3。
	mux    *storage.Mux
	policy *StoragePolicyService
}

// AttachBlobs 接上 BlobStore（router 装配时调用）。
func (s *AppPatchService) AttachBlobs(b *BlobStore) { s.blobs = b }

// AttachStorage 接上存储路由与策略（router 装配时调用）；不接时分块都经服务端写本地。
func (s *AppPatchService) AttachStorage(mux *storage.Mux, policy *StoragePolicyService) {
	s.mux, s.policy = mux, policy
}

const appBlobTransportS3 = "s3"

// blobPolicy 补丁文件（sys-app-blob）的生效存储策略。
func (s *AppPatchService) blobPolicy(ctx context.Context) StoragePolicy {
	if s.policy == nil {
		return StoragePolicy{Subsystem: storage.SubsystemAppBlob, Backend: storage.BackendLocal}
	}
	return s.policy.Effective(ctx, storage.Scope{Subsystem: storage.SubsystemAppBlob})
}

// s3Direct 新的上传会话是否走 S3 直传：返回 S3 后端（nil = 经服务端）。
func (s *AppPatchService) s3Direct(ctx context.Context) *storage.S3Storage {
	if s.mux == nil {
		return nil
	}
	pol := s.blobPolicy(ctx)
	if pol.Backend != storage.BackendS3 || !pol.DirectUpload {
		return nil
	}
	return s.mux.S3()
}

// s3Of 直传会话用的 S3 后端（S3 现在没配置时返回错误）。
func (s *AppPatchService) s3Of() (*storage.S3Storage, error) {
	if s.mux != nil {
		if st := s.mux.S3(); st != nil {
			return st, nil
		}
	}
	return nil, appPatchErr("S3 未启用，这个上传会话无法继续，请重新开始")
}

// staged 直传会话的暂存分片（合并后复制到 final）。
func (s *AppPatchService) staged(u *model.ProductAppBlobUpload, final string) stagedUpload {
	return stagedUpload{Staging: u.StagingKey, UploadID: u.S3UploadID, Final: final, Size: u.Size, Count: u.ChunkCount,
		PartLen: func(n int) int64 { return appBlobChunkLen(u, n-1) }}
}

func appManifestKey(productID uint, gz []byte) string {
	return fmt.Sprintf("app-manifests/%d/%s.gz", productID, ContentHash(gz))
}

func NewAppPatch(db *gorm.DB, store storage.Storage, settings *SettingService, app *AppService) *AppPatchService {
	return &AppPatchService{db: db, store: store, settings: settings, app: app,
		uploadTTL: appBlobUploadTTL, blobGrace: appBlobGrace}
}

func appBlobKey(productID uint, sha string) string {
	return fmt.Sprintf("app-blobs/%d/%s", productID, sha)
}

func appBlobChunkKey(uploadID string, idx int) string {
	return fmt.Sprintf("app-blobs/tmp/%s/%06d", uploadID, idx)
}

// ---------- 清单 ----------

// AppPatchFile 清单里的一个文件；Path 相对安装目录（热更文件相对热更目录），只用正斜杠。
type AppPatchFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// AppPatchManifest 发布者签名的清单。签名覆盖上传的原始字节，服务端原样保存、原样返回。
type AppPatchManifest struct {
	Format  int    `json:"format"`
	Product string `json:"product"`
	Version string `json:"version"`
	Target  string `json:"target"`
	Arch    string `json:"arch"`
	// Exe 启动程序（相对安装目录），换完文件后客户端用它重新启动。
	Exe string `json:"exe"`
	// AotID AOT 部分（引擎 + 原生代码 + AOT 元数据）的摘要：与本机相同就只需要热更文件。
	AotID string         `json:"aot_id"`
	Files []AppPatchFile `json:"files"`
	Hot   []AppPatchFile `json:"hot"`
}

// validAppPatchPath 相对路径：正斜杠分隔、不能越出目录、不能带盘符或控制字符。
func validAppPatchPath(p string) bool {
	if p == "" || len(p) > 512 || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\:*?\"<>|") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return false
		}
	}
	return true
}

func checkAppPatchFiles(kind string, files []AppPatchFile, sizes map[string]int64) (int64, error) {
	seen := make(map[string]bool, len(files))
	var total int64
	for i, f := range files {
		if !validAppPatchPath(f.Path) {
			return 0, appPatchErr("%s[%d] 路径无效：%q", kind, i, f.Path)
		}
		key := strings.ToLower(f.Path)
		if seen[key] {
			return 0, appPatchErr("%s 里路径重复：%s", kind, f.Path)
		}
		seen[key] = true
		if !ValidContentHash(f.SHA256) {
			return 0, appPatchErr("%s 的 sha256 无效：%s", kind, f.Path)
		}
		if f.Size < 0 || f.Size > appBlobMaxSize {
			return 0, appPatchErr("%s 的大小无效：%s", kind, f.Path)
		}
		if prev, ok := sizes[f.SHA256]; ok && prev != f.Size {
			return 0, appPatchErr("同一 sha256 的大小不一致：%s", f.Path)
		}
		sizes[f.SHA256] = f.Size
		total += f.Size
	}
	return total, nil
}

// parseAppPatchManifest 解析并校验清单；返回清单与其中每个 sha256 的大小。
func parseAppPatchManifest(raw []byte) (*AppPatchManifest, map[string]int64, error) {
	if len(raw) == 0 || len(raw) > appManifestMaxRaw {
		return nil, nil, appPatchErr("清单为空或过大")
	}
	var m AppPatchManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, nil, appPatchErr("清单不是有效的 JSON：%v", err)
	}
	if m.Format != appManifestFormat {
		return nil, nil, appPatchErr("不支持的清单格式 %d", m.Format)
	}
	if !semverLooksValid(m.Version) {
		return nil, nil, appPatchErr("清单版本号无效")
	}
	if len(m.Files) == 0 || len(m.Files)+len(m.Hot) > appManifestMaxN {
		return nil, nil, appPatchErr("清单文件数无效")
	}
	if m.AotID != "" && !ValidContentHash(m.AotID) {
		return nil, nil, appPatchErr("aot_id 无效")
	}
	sizes := map[string]int64{}
	if _, err := checkAppPatchFiles("files", m.Files, sizes); err != nil {
		return nil, nil, err
	}
	if _, err := checkAppPatchFiles("hot", m.Hot, sizes); err != nil {
		return nil, nil, err
	}
	exeFound := false
	for _, f := range m.Files {
		if strings.EqualFold(f.Path, m.Exe) {
			exeFound = true
			break
		}
	}
	if !exeFound {
		return nil, nil, appPatchErr("清单里找不到启动程序 %q", m.Exe)
	}
	return &m, sizes, nil
}

func sumAppPatchSize(files []AppPatchFile) int64 {
	var n int64
	for _, f := range files {
		n += f.Size
	}
	return n
}

func gzipBytes(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gunzipBytes(gz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return io.ReadAll(io.LimitReader(zr, appManifestMaxRaw+1))
}

type AppManifestInput struct {
	// Manifest 清单 JSON 原文（签名覆盖的就是这些字节）。
	Manifest string `json:"manifest"`
	// Signature 发布者对原文的签名（base64，RSA-PKCS#1 v1.5 + SHA-256）；服务端不验签，客户端用内置公钥验。
	Signature string `json:"signature"`
}

// PutManifest 给草稿版本上传（或替换）某平台的清单。清单引用的每个文件都必须已经上传完成。
func (s *AppPatchService) PutManifest(ctx context.Context, productID, releaseID uint, target, arch string, in AppManifestInput) (*AppReleaseListView, error) {
	rel, err := s.app.releaseInProduct(ctx, productID, releaseID)
	if err != nil {
		return nil, err
	}
	if rel.Status != model.AppReleaseStatusDraft {
		return nil, ErrAppManifestLock
	}
	if !model.AppTargetAllowed(target) || !model.AppArchAllowed(arch) {
		return nil, ErrAppPlatformInvalid
	}
	prod, err := s.app.product(productID)
	if err != nil {
		return nil, err
	}
	raw := []byte(in.Manifest)
	m, sizes, err := parseAppPatchManifest(raw)
	if err != nil {
		return nil, err
	}
	if m.Product != prod.Code {
		return nil, appPatchErr("清单属于商品 %q，不是 %q", m.Product, prod.Code)
	}
	if CompareSemver(m.Version, rel.Version) != 0 {
		return nil, appPatchErr("清单版本 %s 与版本 %s 不一致", m.Version, rel.Version)
	}
	if m.Target != target || m.Arch != arch {
		return nil, appPatchErr("清单平台 %s-%s 与上传路径不一致", m.Target, m.Arch)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.Signature))
	if err != nil || len(sig) < 128 || len(sig) > 1024 {
		return nil, appPatchErr("签名无效")
	}
	gz, err := gzipBytes(raw)
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0, len(sizes))
	for h := range sizes {
		hashes = append(hashes, h)
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// FOR SHARE：与回收任务的 FOR UPDATE SKIP LOCKED 互斥，被引用的文件不会同时被删。
		var blobs []model.ProductAppBlob
		for start := 0; start < len(hashes); start += 1000 {
			end := min(start+1000, len(hashes))
			var part []model.ProductAppBlob
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
				Where("product_id = ? AND sha256 IN ? AND status = ?", productID, hashes[start:end], model.AppBlobReady).
				Find(&part).Error; err != nil {
				return err
			}
			blobs = append(blobs, part...)
		}
		found := make(map[string]model.ProductAppBlob, len(blobs))
		for _, b := range blobs {
			found[b.SHA256] = b
		}
		for h, size := range sizes {
			b, ok := found[h]
			if !ok {
				return appPatchErr("文件 %s 还没有上传", h)
			}
			if b.Size != size {
				return appPatchErr("文件 %s 的大小与清单不一致", h)
			}
		}
		var old model.ProductAppManifest
		err := tx.Where("release_id = ? AND target = ? AND arch = ?", releaseID, target, arch).First(&old).Error
		if err == nil {
			if err := tx.Where("manifest_id = ?", old.ID).Delete(&model.ProductAppManifestBlob{}).Error; err != nil {
				return err
			}
			if err := tx.Delete(&old).Error; err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		inline, mkey, msize, err := s.blobs.Save(txCtx(tx), storage.SubsystemAppManifest, appManifestKey(productID, gz), gz, "application/gzip", 0)
		if err != nil {
			return err
		}
		row := model.ProductAppManifest{ReleaseID: releaseID, ProductID: productID, Target: target, Arch: arch,
			AotID: m.AotID, ManifestGZ: inline, ManifestKey: mkey, ManifestSize: msize, Signature: base64.StdEncoding.EncodeToString(sig),
			FileCount: len(m.Files), TotalSize: sumAppPatchSize(m.Files),
			HotCount: len(m.Hot), HotSize: sumAppPatchSize(m.Hot)}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		links := make([]model.ProductAppManifestBlob, 0, len(blobs))
		for _, b := range blobs {
			links = append(links, model.ProductAppManifestBlob{ManifestID: row.ID, BlobID: b.ID})
		}
		return tx.CreateInBatches(links, 1000).Error
	})
	if err != nil {
		return nil, err
	}
	return s.app.List(ctx, productID)
}

// deleteReleaseManifests 删版本 / 删商品时一起删清单（文件由回收任务按引用处理）。
func deleteReleaseManifests(tx *gorm.DB, where string, args ...any) error {
	var ids []uint
	if err := tx.Model(&model.ProductAppManifest{}).Where(where, args...).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if err := tx.Where("manifest_id IN ?", ids).Delete(&model.ProductAppManifestBlob{}).Error; err != nil {
		return err
	}
	return tx.Where("id IN ?", ids).Delete(&model.ProductAppManifest{}).Error
}

// ---------- 客户端：检查更新与下载 ----------

// AppPatchView 客户端拿到的更新。BlobURL 里的 {sha256} 换成文件摘要即是下载地址（有效期 ExpiresAt）。
type AppPatchView struct {
	Version   string    `json:"version"`
	Channel   string    `json:"channel"`
	Notes     string    `json:"notes"`
	PubDate   time.Time `json:"pub_date"`
	Manifest  string    `json:"manifest"`
	Signature string    `json:"signature"`
	BlobURL   string    `json:"blob_url"`
	ExpiresAt time.Time `json:"expires_at"`
	FileCount int       `json:"file_count"`
	TotalSize int64     `json:"total_size"`
	HotSize   int64     `json:"hot_size"`
}

// channelsFor 测试版用户也收到更新的正式版。
func channelsFor(ch string) []string {
	if ch == model.AppChannelBeta {
		return []string{model.AppChannelStable, model.AppChannelBeta}
	}
	return []string{model.AppChannelStable}
}

// CheckPatch 找 channel 上比 current 新的最新版本（有该平台清单的）。没有返回 ErrAppNoUpdate。
func (s *AppPatchService) CheckPatch(ctx context.Context, productCode, target, arch, channel, current, publicBase string,
	userID uint, licenseToken string) (*AppPatchView, error) {
	prod, err := s.app.entitledApp(ctx, productCode, userID, licenseToken, false)
	if err != nil {
		return nil, err
	}
	if !model.AppTargetAllowed(target) || !model.AppArchAllowed(arch) {
		return nil, ErrAppNoUpdate
	}
	channel = strings.TrimSpace(channel)
	if channel == "" {
		channel = model.AppChannelStable
	}
	if !model.AppChannelAllowed(channel) {
		return nil, appPatchErr("通道只能是 stable 或 beta")
	}
	current = strings.TrimSpace(current)
	if !semverLooksValid(current) {
		current = "0.0.0"
	}
	type hit struct {
		ManifestID uint
		Version    string
		Channel    string
		Notes      string
		PubDate    time.Time
	}
	var rows []hit
	if err := s.db.WithContext(ctx).Table("product_app_manifests m").
		Select("m.id AS manifest_id, r.version, r.channel, r.notes, r.pub_date").
		Joins("JOIN product_app_releases r ON r.id = m.release_id").
		Where("m.product_id = ? AND m.target = ? AND m.arch = ? AND r.status = ? AND r.channel IN ?",
			prod.ID, target, arch, model.AppReleaseStatusPublished, channelsFor(channel)).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	var best *hit
	for i := range rows {
		r := &rows[i]
		if CompareSemver(r.Version, current) <= 0 {
			continue
		}
		if best == nil || CompareSemver(r.Version, best.Version) > 0 {
			best = r
		}
	}
	if best == nil {
		return nil, ErrAppNoUpdate
	}
	var m model.ProductAppManifest
	if err := s.db.WithContext(ctx).First(&m, best.ManifestID).Error; err != nil {
		return nil, err
	}
	gzData, err := s.blobs.Load(ctx, m.ManifestGZ, m.ManifestKey)
	if err != nil {
		return nil, err
	}
	raw, err := gunzipBytes(gzData)
	if err != nil {
		return nil, err
	}
	secret, err := s.settings.GetAppUpdaterSecret(ctx)
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(appBlobLinkTTL)
	sig := signAppBlobLink(secret, prod.ID, expires.Unix())
	url := strings.TrimRight(publicBase, "/") + fmt.Sprintf("/api/v1/mall/apps/%s/blobs/{sha256}?expires=%d&sig=%s",
		prod.Code, expires.Unix(), sig)
	if tpl, exp, ok := s.cdnBlobTemplate(ctx, prod.ID, m.ID); ok {
		url, expires = tpl, exp
	}
	return &AppPatchView{
		Version: best.Version, Channel: best.Channel, Notes: best.Notes, PubDate: best.PubDate,
		Manifest: string(raw), Signature: m.Signature, BlobURL: url, ExpiresAt: expires,
		FileCount: m.FileCount, TotalSize: m.TotalSize, HotSize: m.HotSize,
	}, nil
}

func signAppBlobLink(secret []byte, productID uint, expires int64) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte("blob."))
	_, _ = mac.Write([]byte(strconv.FormatUint(uint64(productID), 10)))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write([]byte(strconv.FormatInt(expires, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// OpenBlob 凭直链打开一个文件（handler 用 http.ServeContent 支持 Range）。
func (s *AppPatchService) OpenBlob(ctx context.Context, productCode, sha string, expires int64, sig string) (io.ReadCloser, *model.ProductAppBlob, error) {
	if time.Now().Unix() > expires {
		return nil, nil, ErrAppArtifactExpired
	}
	// 直链本身就是授权凭证（签发时已检查过购买与有效期），不再要求商品在售。
	prod, err := s.app.resolveApplicationProduct(productCode)
	if err != nil {
		return nil, nil, err
	}
	secret, err := s.settings.GetAppUpdaterSecret(ctx)
	if err != nil {
		return nil, nil, err
	}
	if !hmac.Equal([]byte(signAppBlobLink(secret, prod.ID, expires)), []byte(strings.TrimSpace(sig))) {
		return nil, nil, ErrAppArtifactBadSig
	}
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !ValidContentHash(sha) {
		return nil, nil, ErrAppAssetNotFound
	}
	var b model.ProductAppBlob
	err = s.db.WithContext(ctx).Where("product_id = ? AND sha256 = ? AND status = ?", prod.ID, sha, model.AppBlobReady).First(&b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, ErrAppAssetNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	r, err := storage.OpenSeekable(ctx, s.store, appBlobKey(prod.ID, sha), b.Size)
	if err != nil {
		return nil, nil, err
	}
	return r, &b, nil
}

// ---------- 发布端：分块上传 ----------

type AppBlobUploadInput struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type AppBlobUploadView struct {
	State    string `json:"state"` // ready | uploading | assembling | failed
	UploadID string `json:"upload_id,omitempty"`
	// Transport s3 = 分块可以直接传到 S3：POST …/uploads/:uid/urls 取签名地址（PUT 分块接口照样可用，由服务端代传）。
	Transport  string `json:"transport,omitempty"`
	ChunkSize  int64  `json:"chunk_size,omitempty"`
	ChunkCount int    `json:"chunk_count,omitempty"`
	Received   []int  `json:"received,omitempty"`
	Error      string `json:"error,omitempty"`
}

// MissingBlobs 这些文件里商城还没有（未就绪）的。
func (s *AppPatchService) MissingBlobs(ctx context.Context, productID uint, hashes []string) ([]string, error) {
	if err := s.app.requireApplicationProduct(productID); err != nil {
		return nil, err
	}
	if len(hashes) > appMissingMaxN {
		return nil, appPatchErr("一次最多查询 %d 个文件", appMissingMaxN)
	}
	want := make([]string, 0, len(hashes))
	seen := map[string]bool{}
	for _, h := range hashes {
		h = strings.ToLower(strings.TrimSpace(h))
		if !ValidContentHash(h) {
			return nil, appPatchErr("sha256 无效：%q", h)
		}
		if !seen[h] {
			seen[h] = true
			want = append(want, h)
		}
	}
	have := map[string]bool{}
	for start := 0; start < len(want); start += 1000 {
		end := min(start+1000, len(want))
		var ready []string
		if err := s.db.WithContext(ctx).Model(&model.ProductAppBlob{}).
			Where("product_id = ? AND sha256 IN ? AND status = ?", productID, want[start:end], model.AppBlobReady).
			Pluck("sha256", &ready).Error; err != nil {
			return nil, err
		}
		for _, h := range ready {
			have[h] = true
		}
		// 刚确认「已有」的文件接下来会被清单引用：刷新时间，回收任务在宽限期内不会动它。
		if len(ready) > 0 {
			if err := s.db.WithContext(ctx).Model(&model.ProductAppBlob{}).
				Where("product_id = ? AND sha256 IN ?", productID, ready).
				UpdateColumn("updated_at", time.Now()).Error; err != nil {
				return nil, err
			}
		}
	}
	out := make([]string, 0)
	for _, h := range want {
		if !have[h] {
			out = append(out, h)
		}
	}
	return out, nil
}

func appBlobChunkCount(size int64) int {
	if size == 0 {
		return 1 // 空文件也走一个（空）分块，流程统一
	}
	return int((size + appBlobChunkSize - 1) / appBlobChunkSize)
}

func appBlobChunkLen(u *model.ProductAppBlobUpload, idx int) int64 {
	if idx == u.ChunkCount-1 {
		return u.Size - int64(idx)*u.ChunkSize
	}
	return u.ChunkSize
}

func (s *AppPatchService) blobUploadView(db *gorm.DB, u *model.ProductAppBlobUpload) (*AppBlobUploadView, error) {
	v := &AppBlobUploadView{State: u.State, UploadID: u.ID, Transport: u.Transport, ChunkSize: u.ChunkSize, ChunkCount: u.ChunkCount, Error: u.Error}
	if u.State == appBlobUploadDone {
		v.State = "ready"
	}
	if u.State == appBlobUploadUploading && u.Transport == appBlobTransportS3 {
		st, err := s.s3Of()
		if err != nil {
			return nil, err
		}
		got, err := receivedParts(txCtx(db), st, u.StagingKey, u.S3UploadID)
		if err != nil {
			return nil, err
		}
		v.Received = make([]int, 0, len(got))
		for _, n := range got {
			v.Received = append(v.Received, n-1) // 分块序号从 0 开始
		}
		return v, nil
	}
	if u.State == appBlobUploadUploading {
		if err := db.Model(&model.ProductAppBlobChunk{}).Where("upload_id = ?", u.ID).Order("idx").Pluck("idx", &v.Received).Error; err != nil {
			return nil, err
		}
	}
	return v, nil
}

// InitBlobUpload 声明一个文件：已有就 ready；有进行中的会话就续传；否则开新会话。
func (s *AppPatchService) InitBlobUpload(ctx context.Context, productID, userID uint, in AppBlobUploadInput) (*AppBlobUploadView, error) {
	if err := s.app.requireApplicationProduct(productID); err != nil {
		return nil, err
	}
	sha := strings.ToLower(strings.TrimSpace(in.SHA256))
	if !ValidContentHash(sha) {
		return nil, appPatchErr("sha256 无效")
	}
	if in.Size < 0 || in.Size > appBlobMaxSize {
		return nil, appPatchErr("文件大小无效（最大 %d GiB）", appBlobMaxSize>>30)
	}
	var view *AppBlobUploadView
	var err error
	// 两个发布端同时声明同一个文件：后插入的一方撞唯一键，整笔重来即可复用对方那一行。
	for attempt := 0; attempt < 3; attempt++ {
		view, err = s.initBlobUploadTx(ctx, productID, userID, sha, in.Size)
		if !isUniqueViolation(err) {
			break
		}
	}
	return view, err
}

func (s *AppPatchService) initBlobUploadTx(ctx context.Context, productID, userID uint, sha string, size int64) (*AppBlobUploadView, error) {
	var view *AppBlobUploadView
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		var b model.ProductAppBlob
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("product_id = ? AND sha256 = ?", productID, sha).First(&b).Error
		switch {
		case err == nil:
			if b.Size != size {
				return appPatchErr("同一 sha256 的文件大小不一致")
			}
			if b.Status == model.AppBlobReady {
				view = &AppBlobUploadView{State: "ready"}
				return tx.Model(&b).UpdateColumn("updated_at", now).Error
			}
			if b.Status == model.AppBlobFailed {
				if err := tx.Model(&b).UpdateColumn("status", model.AppBlobUploading).Error; err != nil {
					return err
				}
			}
		case errors.Is(err, gorm.ErrRecordNotFound):
			b = model.ProductAppBlob{ProductID: productID, SHA256: sha, Size: size, Status: model.AppBlobUploading}
			if err := tx.Create(&b).Error; err != nil {
				return err
			}
		default:
			return err
		}
		var u model.ProductAppBlobUpload
		err = tx.Where("blob_id = ? AND state IN ?", b.ID, []string{appBlobUploadUploading, appBlobUploadAssembling}).First(&u).Error
		if err == nil && u.State == appBlobUploadUploading && u.ExpiresAt.Before(now) {
			if err := tx.Model(&u).UpdateColumn("state", appBlobUploadExpired).Error; err != nil {
				return err
			}
			err = gorm.ErrRecordNotFound
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			u = model.ProductAppBlobUpload{ID: uuid.NewString(), ProductID: productID, BlobID: b.ID, UserID: userID,
				Size: size, ChunkSize: appBlobChunkSize, ChunkCount: appBlobChunkCount(size),
				State: appBlobUploadUploading, ExpiresAt: now.Add(s.uploadTTL)}
			if st := s.s3Direct(ctx); st != nil && size > 0 {
				// 分块直接传到 S3：暂存在 tmp/app-up/<会话>，合并后复制到 app-blobs/<商品>/<sha256>。
				u.Transport, u.StagingKey = appBlobTransportS3, "tmp/app-up/"+u.ID
				id, err := st.CreateMultipart(ctx, u.StagingKey, storage.WithContentType("application/octet-stream"))
				if err != nil {
					return err
				}
				u.S3UploadID = id
			}
			if err := tx.Create(&u).Error; err != nil {
				if u.S3UploadID != "" {
					_ = s.mux.S3().AbortMultipart(context.WithoutCancel(ctx), u.StagingKey, u.S3UploadID)
				}
				return err
			}
		} else if err != nil {
			return err
		}
		view, err = s.blobUploadView(tx, &u)
		return err
	})
	return view, err
}

func (s *AppPatchService) loadBlobUpload(ctx context.Context, productID uint, id string) (*model.ProductAppBlobUpload, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, gorm.ErrRecordNotFound
	}
	var u model.ProductAppBlobUpload
	err := s.db.WithContext(ctx).Where("id = ? AND product_id = ?", id, productID).First(&u).Error
	return &u, err
}

func (s *AppPatchService) GetBlobUpload(ctx context.Context, productID uint, id string) (*AppBlobUploadView, error) {
	u, err := s.loadBlobUpload(ctx, productID, id)
	if err != nil {
		return nil, err
	}
	return s.blobUploadView(s.db.WithContext(ctx), u)
}

// ExpectedBlobChunkLen 供 handler 设置请求体上限。
func (s *AppPatchService) ExpectedBlobChunkLen(ctx context.Context, productID uint, id string, idx int) (int64, error) {
	u, err := s.loadBlobUpload(ctx, productID, id)
	if err != nil {
		return 0, err
	}
	if idx < 0 || idx >= u.ChunkCount {
		return 0, appPatchErr("分块序号越界")
	}
	return appBlobChunkLen(u, idx), nil
}

// PutBlobChunk 写入一块：边写边算 sha256，与声明值不符就丢弃。
func (s *AppPatchService) PutBlobChunk(ctx context.Context, productID uint, id string, idx int, sha string, body io.Reader) error {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !ValidContentHash(sha) {
		return appPatchErr("缺少分块校验值")
	}
	u, err := s.loadBlobUpload(ctx, productID, id)
	if err != nil {
		return err
	}
	if u.State != appBlobUploadUploading {
		return appPatchErr("上传会话已结束（%s）", u.State)
	}
	if u.ExpiresAt.Before(time.Now()) {
		return appPatchErr("上传会话已过期，请重新开始")
	}
	if idx < 0 || idx >= u.ChunkCount {
		return appPatchErr("分块序号越界")
	}
	want := appBlobChunkLen(u, idx)
	if u.Transport == appBlobTransportS3 {
		return s.putBlobChunkS3(ctx, u, idx, want, sha, body)
	}
	h := sha256.New()
	counter := &countingReader{r: io.TeeReader(io.LimitReader(body, want+1), h)}
	key := appBlobChunkKey(u.ID, idx)
	if err := s.store.Put(ctx, key, counter, want); err != nil {
		return err
	}
	if counter.n != want || hex.EncodeToString(h.Sum(nil)) != sha {
		_ = s.store.Delete(ctx, key)
		return appPatchErr("分块大小或校验值不符")
	}
	row := model.ProductAppBlobChunk{UploadID: u.ID, Idx: idx, Size: want, SHA256: sha}
	if err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "upload_id"}, {Name: "idx"}},
		DoUpdates: clause.AssignmentColumns([]string{"size", "sha256"}),
	}).Create(&row).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(u).Updates(map[string]any{
		"updated_at": time.Now(), "expires_at": time.Now().Add(s.uploadTTL),
	}).Error
}

// CompleteBlobUpload 所有分块到齐后开始后台合并；客户端轮询 GetBlobUpload。
func (s *AppPatchService) CompleteBlobUpload(ctx context.Context, productID uint, id string) (*AppBlobUploadView, error) {
	var view *AppBlobUploadView
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var u model.ProductAppBlobUpload
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND product_id = ?", id, productID).First(&u).Error; err != nil {
			return err
		}
		if u.State == appBlobUploadUploading {
			var n int64
			if u.Transport == appBlobTransportS3 {
				st, err := s.s3Of()
				if err != nil {
					return err
				}
				parts, err := st.ListParts(ctx, u.StagingKey, u.S3UploadID)
				if err != nil {
					return err
				}
				if err := s.staged(&u, "").verifyParts(parts); err != nil {
					return appPatchErr("还有 %d 个分块未上传或大小不对", max(u.ChunkCount-len(parts), 1))
				}
				n = int64(len(parts))
			} else if err := tx.Model(&model.ProductAppBlobChunk{}).Where("upload_id = ?", u.ID).Count(&n).Error; err != nil {
				return err
			}
			if int(n) != u.ChunkCount {
				return appPatchErr("还有 %d 个分块未上传", u.ChunkCount-int(n))
			}
			if err := tx.Model(&u).UpdateColumn("state", appBlobUploadAssembling).Error; err != nil {
				return err
			}
			if err := tx.Model(&model.ProductAppBlob{}).Where("id = ?", u.BlobID).UpdateColumn("status", model.AppBlobAssembling).Error; err != nil {
				return err
			}
			u.State = appBlobUploadAssembling
		}
		var err error
		view, err = s.blobUploadView(tx, &u)
		return err
	})
	if err != nil {
		return nil, err
	}
	if view.State == appBlobUploadAssembling {
		go s.assemble(id)
	}
	return view, nil
}

// RecoverAssembling 服务重启后继续合并被打断的会话。
func (s *AppPatchService) RecoverAssembling(ctx context.Context) {
	var ids []string
	if err := s.db.WithContext(ctx).Model(&model.ProductAppBlobUpload{}).Where("state = ?", appBlobUploadAssembling).Pluck("id", &ids).Error; err != nil {
		logger.L.Warn("app-patch: recover assembling", "err", err)
		return
	}
	for _, id := range ids {
		go s.assemble(id)
	}
}

func (s *AppPatchService) assemble(id string) {
	if !s.asm.try(id) {
		return
	}
	defer s.asm.done(id)
	if err := s.assembleOnce(context.Background(), id); err != nil {
		logger.L.Warn("app-patch: assemble", "upload", id, "err", err)
	}
}

func (s *AppPatchService) assembleOnce(ctx context.Context, id string) error {
	var u model.ProductAppBlobUpload
	if err := s.db.WithContext(ctx).First(&u, "id = ?", id).Error; err != nil {
		return err
	}
	if u.State != appBlobUploadAssembling {
		return nil
	}
	var b model.ProductAppBlob
	if err := s.db.WithContext(ctx).First(&b, u.BlobID).Error; err != nil {
		return err
	}
	if u.Transport == appBlobTransportS3 {
		return s.assembleS3(ctx, &u, &b)
	}
	h := sha256.New()
	pr, pw := io.Pipe()
	go func() {
		for i := 0; i < u.ChunkCount; i++ {
			r, err := s.store.Open(ctx, appBlobChunkKey(u.ID, i))
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
			_, err = io.Copy(pw, r)
			_ = r.Close()
			if err != nil {
				_ = pw.CloseWithError(err)
				return
			}
		}
		_ = pw.Close()
	}()
	counter := &countingReader{r: io.TeeReader(pr, h)}
	finalKey := appBlobKey(b.ProductID, b.SHA256)
	putErr := s.store.Put(ctx, finalKey, counter, u.Size)
	_ = pr.Close()
	ok := putErr == nil && counter.n == u.Size && hex.EncodeToString(h.Sum(nil)) == b.SHA256
	if !ok {
		_ = s.store.Delete(ctx, finalKey)
	}
	s.deleteBlobChunks(ctx, &u)
	now := time.Now()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if ok {
			if err := tx.Model(&b).Updates(map[string]any{"status": model.AppBlobReady, "ready_at": now}).Error; err != nil {
				return err
			}
			return tx.Model(&u).Updates(map[string]any{"state": appBlobUploadDone, "updated_at": now}).Error
		}
		msg := "整文件校验失败，请重新上传"
		if putErr != nil {
			msg = trimRunes("合并失败："+putErr.Error(), 255)
		}
		if err := tx.Model(&b).UpdateColumn("status", model.AppBlobFailed).Error; err != nil {
			return err
		}
		return tx.Model(&u).Updates(map[string]any{"state": appBlobUploadFailed, "error": msg, "updated_at": now}).Error
	})
}

func (s *AppPatchService) deleteBlobChunks(ctx context.Context, u *model.ProductAppBlobUpload) {
	if u.Transport == appBlobTransportS3 {
		if st, err := s.s3Of(); err == nil {
			bg := context.WithoutCancel(ctx)
			_ = st.AbortMultipart(bg, u.StagingKey, u.S3UploadID)
			_ = st.Delete(bg, u.StagingKey)
		}
		return
	}
	for i := 0; i < u.ChunkCount; i++ {
		_ = s.store.Delete(ctx, appBlobChunkKey(u.ID, i))
	}
	_ = s.db.WithContext(ctx).Where("upload_id = ?", u.ID).Delete(&model.ProductAppBlobChunk{}).Error
}

// ---------- 安装包：分块上传后登记为版本制品 ----------

// AppAssetFromBlobInput 把已上传完成的文件（分块上传，绕开单请求体积上限）登记为版本的安装包 / 更新包。
type AppAssetFromBlobInput struct {
	SHA256   string `json:"sha256"`
	Filename string `json:"filename"`
	AppAssetInput
}

// AddAssetFromBlob 复制一份到文件库（与网页上传的安装包完全一样：订单页下载、直链、去重都照旧），再挂到版本上。
func (s *AppPatchService) AddAssetFromBlob(ctx context.Context, productID, releaseID, userID uint, in AppAssetFromBlobInput) (*AppReleaseListView, error) {
	if s.app.files == nil {
		return nil, appPatchErr("文件服务不可用")
	}
	if _, err := s.app.releaseInProduct(ctx, productID, releaseID); err != nil {
		return nil, err
	}
	sha := strings.ToLower(strings.TrimSpace(in.SHA256))
	name := strings.TrimSpace(in.Filename)
	if !ValidContentHash(sha) || name == "" || strings.ContainsAny(name, "/\\") {
		return nil, appPatchErr("文件摘要或文件名无效")
	}
	var b model.ProductAppBlob
	err := s.db.WithContext(ctx).Where("product_id = ? AND sha256 = ? AND status = ?", productID, sha, model.AppBlobReady).First(&b).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, appPatchErr("文件还没有上传完成")
	}
	if err != nil {
		return nil, err
	}
	key := appBlobKey(productID, sha)
	mid, err := productMerchantID(s.db.WithContext(ctx), productID)
	if err != nil {
		return nil, err
	}
	f, err := s.app.files.CopyObjectAsFile(ctx, s.store, appFileScene, name, key, b.Size, sha, userID, appOwnerType, ForMerchant(mid))
	if errors.Is(err, storage.ErrChecksumMismatch) {
		return nil, appPatchErr("文件校验失败")
	}
	if err != nil {
		return nil, err
	}
	if f.SHA256 != sha {
		return nil, appPatchErr("文件校验失败")
	}
	in.AppAssetInput.FileID = f.ID
	return s.app.AddAsset(ctx, productID, releaseID, in.AppAssetInput, userID)
}

// ---------- 回收 ----------

var appPatchSweepOnce sync.Once

// StartSweeper 定期回收过期的上传会话和没有任何清单引用的文件（ctx 取消即停）。
func (s *AppPatchService) StartSweeper(ctx context.Context, interval time.Duration) {
	appPatchSweepOnce.Do(func() {
		s.RecoverAssembling(ctx)
		go func() {
			t := time.NewTicker(interval)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if err := s.Sweep(ctx); err != nil {
						logger.L.Warn("app-patch: sweep", "err", err)
					}
				}
			}
		}()
	})
}

// Sweep 执行一轮回收，返回首个错误。
func (s *AppPatchService) Sweep(ctx context.Context) error {
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	// 旧版本的安装包 / 更新包 / 热更清单按保留策略清理，并回收删掉版本后留下的孤儿文件（见 mall_app_retention.go）；
	// 清单删掉后不再被引用的热更文件由下面的 sweepBlobs 回收。
	if s.app != nil {
		res, err := s.app.PruneAllPackages(ctx)
		keep(err)
		if res.Assets+res.Manifests+res.Files > 0 {
			logger.L.Info("app-patch: pruned old packages", "assets", res.Assets, "manifests", res.Manifests,
				"files", res.Files, "bytes", res.Bytes)
		}
	}
	keep(s.sweepBlobUploads(ctx))
	keep(s.sweepBlobs(ctx))
	return first
}

func (s *AppPatchService) sweepBlobUploads(ctx context.Context) error {
	var ups []model.ProductAppBlobUpload
	if err := s.db.WithContext(ctx).
		Where("(state = ? AND expires_at < ?) OR state IN ?", appBlobUploadUploading, time.Now(),
			[]string{appBlobUploadExpired, appBlobUploadFailed, appBlobUploadDone}).
		Limit(200).Find(&ups).Error; err != nil {
		return err
	}
	for i := range ups {
		u := &ups[i]
		s.deleteBlobChunks(ctx, u)
		if err := s.db.WithContext(ctx).Delete(u).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *AppPatchService) sweepBlobs(ctx context.Context) error {
	cutoff := time.Now().Add(-s.blobGrace)
	for batch := 0; batch < 20; batch++ {
		var victims []model.ProductAppBlob
		err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
				Where("updated_at < ? AND status <> ?", cutoff, model.AppBlobAssembling).
				Where("NOT EXISTS (SELECT 1 FROM product_app_manifest_blobs mb WHERE mb.blob_id = product_app_blobs.id)").
				Where("NOT EXISTS (SELECT 1 FROM product_app_blob_uploads u WHERE u.blob_id = product_app_blobs.id AND u.state IN ?)",
					[]string{appBlobUploadUploading, appBlobUploadAssembling}).
				Limit(100).Find(&victims).Error; err != nil {
				return err
			}
			if len(victims) == 0 {
				return nil
			}
			ids := make([]uint, 0, len(victims))
			for _, b := range victims {
				ids = append(ids, b.ID)
			}
			return tx.Where("id IN ?", ids).Delete(&model.ProductAppBlob{}).Error
		})
		if err != nil {
			return err
		}
		for _, b := range victims {
			if err := s.store.Delete(ctx, appBlobKey(b.ProductID, b.SHA256)); err != nil {
				logger.L.Warn("app-patch: delete blob", "sha256", b.SHA256, "err", err)
			}
		}
		if len(victims) < 100 {
			return nil
		}
	}
	return nil
}
