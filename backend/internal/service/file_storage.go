package service

import (
	"context"
	"image"
	"io"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 通用文件接入存储策略：写到场景策略指定的后端、按策略签下载地址。没有接上（测试 / 旧装配）时行为与改造前一致。

// AttachStorage 接上多后端路由与存储策略（router 装配时调用）。
func (s *FileService) AttachStorage(mux *storage.Mux, policy *StoragePolicyService) {
	s.mux, s.policy = mux, policy
}

func fileScope(scene *model.FileScene, ownerID uint) storage.Scope {
	return storage.Scope{Subsystem: storage.SubsystemFiles, Scene: scene.Code, OwnerID: ownerID}
}

// policyOf 场景的生效策略（没接存储策略时返回本地 + 转发）。
func (s *FileService) policyOf(ctx context.Context, scene *model.FileScene) StoragePolicy {
	if s.policy == nil {
		return StoragePolicy{Scene: scene.Code, Subsystem: storage.SubsystemFiles, Backend: storage.BackendLocal, Delivery: model.DeliveryProxy}
	}
	return s.policy.Effective(ctx, fileScope(scene, 0))
}

// putOptions 写入参数：场景、内容类型、存储类别等。
func (s *FileService) putOptions(ctx context.Context, scene *model.FileScene, ownerID uint, mime string) []storage.PutOption {
	var opts []storage.PutOption
	if s.policy != nil {
		opts = s.policyOf(ctx, scene).PutOptions()
	}
	return append(opts, storage.WithScope(fileScope(scene, ownerID)), storage.WithContentType(mime))
}

// newFileKey 新对象的 key：场景设置了 key 前缀时放在前缀下。
func (s *FileService) newFileKey(ctx context.Context, scene *model.FileScene, ext string) (string, error) {
	key, err := newRandKey(ext)
	if err != nil {
		return "", err
	}
	if s.policy != nil {
		if p := s.policyOf(ctx, scene).KeyPrefix; p != "" {
			key = p + "/" + key
		}
	}
	return key, nil
}

// backendOf key 现在所在的后端（没接路由时都是本地）。
func (s *FileService) backendOf(ctx context.Context, key string) string {
	if s.mux == nil {
		return storage.BackendLocal
	}
	name, _, _, err := s.mux.Locate(ctx, key)
	if err != nil {
		return ""
	}
	return name
}

// commit 对象已经写在 key 之后：探图片尺寸、按内容去重、分配 public id 并落库。
// 失败或复用了已有对象时删掉刚写的对象。
//
// 去重（NV-22）：(sha256, size) 是跨用户、跨店铺的内容身份，只在两边的哈希都确认过（SHA256Verified）、
// 且在同一后端上时才复用已有对象——否则客户端随口声明的哈希就能拿到别人的文件，或让别人的上传落到自己的对象上。
func (s *FileService) commit(ctx context.Context, row *model.File, key string) (*model.File, error) {
	row.StorageKey = key
	if strings.HasPrefix(row.Mime, "image/") {
		row.Width, row.Height = probeImageSize(ctx, s.store, key)
	}
	newBackend := s.backendOf(ctx, key)
	dedup := false
	txErr := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?)::bigint)", row.SHA256).Error; err != nil {
			return err
		}
		var same []model.File
		if row.SHA256Verified && newBackend != "" {
			if err := tx.Where("sha256 = ? AND size = ? AND sha256_verified", row.SHA256, row.Size).
				Order("id asc").Find(&same).Error; err != nil {
				return err
			}
		}
		for _, existing := range same {
			if existing.StorageKey != key && s.backendOf(ctx, existing.StorageKey) == newBackend {
				row.StorageKey = existing.StorageKey // 复用 canonical blob
				dedup = true
				break
			}
		}
		if err := assignPublicID(tx, row); err != nil {
			return err
		}
		return tx.Create(row).Error
	})
	if txErr != nil {
		_ = s.store.Delete(context.WithoutCancel(ctx), key)
		return nil, txErr
	}
	if dedup {
		_ = s.store.Delete(context.WithoutCancel(ctx), key)
	}
	row.URL = fileURLOf(row.PublicID)
	return row, nil
}

// probeImageSize 用 image.DecodeConfig 读出图片宽高（只读文件头 1 MiB）。失败返回 0,0。
func probeImageSize(ctx context.Context, store storage.Storage, key string) (int, int) {
	rc, err := store.OpenRange(ctx, key, 0, 1<<20)
	if err != nil {
		return 0, 0
	}
	defer rc.Close()
	cfg, _, err := image.DecodeConfig(rc)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// Resolve 按 public id 取文件与场景（不打开内容）。
func (s *FileService) Resolve(publicID string) (*model.File, *model.FileScene, error) {
	f, err := s.GetByPublicID(publicID)
	if err != nil {
		return nil, nil, err
	}
	scene, err := s.scene.GetByCode(f.SceneCode)
	if err != nil {
		return nil, nil, err
	}
	return f, scene, nil
}

// cdnPublicTTL 「CDN 公开地址」：长有效期、按天取整的签名地址，浏览器与 CDN 可以长期缓存。
const (
	cdnPublicTTL      = 7 * 24 * time.Hour
	cdnPublicQuantize = 24 * time.Hour
)

// DownloadURL 文件可以直接从存储 / CDN 取时返回签名地址；需要服务端处理（本地文件、转发策略）时 ok=false。
// 调用方负责先做读权限检查，并排除需要按查看者加水印的情况。
func (s *FileService) DownloadURL(ctx context.Context, f *model.File, scene *model.FileScene, download bool) (storage.SignedURL, bool, error) {
	if s.mux == nil || s.policy == nil {
		return storage.SignedURL{}, false, nil
	}
	return signObjectURL(ctx, s.mux, s.policyOf(ctx, scene), fileScope(scene, 0), f.StorageKey, f.PublicID,
		f.Filename, f.Mime, f.Size, download)
}

// SignObjectURL 按存储策略给对象签下载地址（给其它包用，如礼物加密包）；ok=false 表示应由服务端转发。
func SignObjectURL(ctx context.Context, mux *storage.Mux, pol StoragePolicy, sc storage.Scope, key, label, filename, mime string,
	size int64, download bool) (storage.SignedURL, bool, error) {
	return signObjectURL(ctx, mux, pol, sc, key, label, filename, mime, size, download)
}

// inlineSafeMIME 签名下载地址可以按场景策略 inline 打开的类型：栅格图片、音视频、PDF、纯文本。
// 其余类型（SVG、HTML、XML、脚本、未知）一律 attachment。<img> / <video> 不看 Content-Disposition，不受影响。
func inlineSafeMIME(mt string) bool {
	switch mt {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/bmp",
		"application/pdf", "text/plain":
		return true
	}
	return strings.HasPrefix(mt, "video/") || strings.HasPrefix(mt, "audio/")
}

// InlineSafeMIME 服务端转发下载时用：mime 可带参数（"text/plain; charset=utf-8"），规则同 inlineSafeMIME。
func InlineSafeMIME(mime string) bool {
	return inlineSafeMIME(strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0])))
}

// directUploadObjectMIME 直传时写进对象（预签名 PUT / 分片创建 / 分片合并复制）的 Content-Type：
// 由服务端按扩展名决定，只给能安全 inline 的常见类型，其余一律 application/octet-stream；
// 不用客户端声明的值。下载时签名地址再按记录的 MIME 覆盖响应类型（signObjectURL），
// 即使 CDN 没放行 response-* 参数，对象上的类型也不会是能执行脚本的类型。
func directUploadObjectMIME(ext string) string {
	switch strings.ToLower(ext) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".pdf":
		return "application/pdf"
	case ".zip":
		return "application/zip"
	}
	return "application/octet-stream"
}

// signObjectURL 按存储策略给对象签下载地址。ok=false：应由服务端转发（策略是转发、对象不在 S3、后端不能签名）。
// sc、label、size 目前不参与签名（原先用于存储统计，保留参数以免改动调用方）。
func signObjectURL(ctx context.Context, mux *storage.Mux, pol StoragePolicy, sc storage.Scope, key, label, filename, mime string,
	size int64, download bool) (storage.SignedURL, bool, error) {
	if mux == nil || pol.Delivery == model.DeliveryProxy {
		return storage.SignedURL{}, false, nil
	}
	name, st, _, err := mux.LocateRead(ctx, key)
	if err != nil || (name != storage.BackendS3 && name != storage.BackendCOS) {
		return storage.SignedURL{}, false, err
	}
	signer, ok := storage.AsURLSigner(st)
	if !ok {
		return storage.SignedURL{}, false, nil
	}
	opts := pol.SignOptions(filename, download)
	switch pol.Delivery {
	case model.DeliveryCDNPublic:
		opts.TTL, opts.Quantize = cdnPublicTTL, cdnPublicQuantize
	case model.DeliveryS3Presigned:
		opts.ForceS3 = true
	}
	mt := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	if mt != "" {
		// 响应类型以记录的 MIME（服务端按内容嗅探）为准，不用对象上存的那个
		// （直传的对象类型来自上传时的签名，旧对象可能是客户端当时声明的）。
		opts.ContentType = mime
	}
	if !inlineSafeMIME(mt) {
		// 能执行脚本（SVG / HTML / XML 等）或未知的类型：CDN / S3 域名上也强制下载，不在浏览器里直接打开。
		opts.Disposition = "attachment"
	}
	u, err := signer.SignGet(ctx, key, opts)
	if err != nil {
		return storage.SignedURL{}, false, err
	}
	return u, true, nil
}

// OpenForProxy 服务端转发时打开内容。
func (s *FileService) OpenForProxy(ctx context.Context, f *model.File, scene *model.FileScene) (io.ReadCloser, error) {
	rc, err := s.store.Open(ctx, f.StorageKey)
	if err != nil {
		return nil, err
	}
	return rc, nil
}

// SignedURLFor 与 DownloadURL 相同，但下载文件名用 filename（安装包等按版本命名下载）。
func (s *FileService) SignedURLFor(ctx context.Context, f *model.File, filename string, download bool) (storage.SignedURL, bool, error) {
	scene, err := s.scene.GetByCode(f.SceneCode)
	if err != nil {
		return storage.SignedURL{}, false, err
	}
	named := *f
	if filename != "" {
		named.Filename = filename
	}
	return s.DownloadURL(ctx, &named, scene, download)
}

// CopyObjectAsFile 把存储里已有的对象（如补丁上传完成的安装包）登记成文件库里的文件：
// 同一存储内由存储自己复制（S3 为服务端复制），不经过本机；与上传同一套场景校验与去重。
// src 是对象所在的存储（与文件库同一个存储时由存储自己复制，否则经本机转写）。
// sha 必须是已经确认过的整文件 SHA-256（例如补丁文件组装 / 合并时服务端或存储算出的值）：
// 它会被记为已确认（SHA256Verified），参与跨用户去重。不要传客户端声明、没人核对过的值。
func (s *FileService) CopyObjectAsFile(ctx context.Context, src storage.Storage, sceneCode, filename, srcKey string, size int64, sha string,
	ownerID uint, ownerType string, storeOpts ...StoreOption) (*model.File, error) {
	o := collectStoreOptions(storeOpts)
	if src == nil {
		src = s.store
	}
	scene, err := s.scene.GetByCode(sceneCode)
	if err != nil {
		return nil, err
	}
	if size > scene.MaxBytes {
		return nil, ErrFileTooLarge
	}
	ext := strings.ToLower(filepath.Ext(filename))
	if !extAllowed(scene, ext) {
		return nil, ErrExtNotAllowed
	}
	head, err := src.OpenRange(ctx, srcKey, 0, 512)
	if err != nil {
		return nil, err
	}
	sniff, _ := io.ReadAll(head)
	head.Close()
	mime := sniffUploadMIME(filename, sniff)
	if !mimeAllowed(scene, mime) {
		return nil, ErrMimeNotAllowed
	}
	key, err := s.newFileKey(ctx, scene, ext)
	if err != nil {
		return nil, err
	}
	opts := append(s.putOptions(ctx, scene, ownerID, mime), storage.WithChecksumSHA256(sha))
	var info storage.ObjectInfo
	if src == s.store {
		info, err = s.store.Copy(ctx, srcKey, key, opts...)
	} else {
		var rc io.ReadCloser
		if rc, err = src.Open(ctx, srcKey); err == nil {
			err = s.store.Put(ctx, key, rc, size, opts...)
			rc.Close()
			if err == nil {
				info, err = s.store.Stat(ctx, key)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if info.Size != size || (info.ChecksumSHA256 != "" && !strings.EqualFold(info.ChecksumSHA256, sha)) {
		_ = s.store.Delete(context.WithoutCancel(ctx), key)
		return nil, storage.ErrChecksumMismatch
	}
	return s.commit(ctx, &model.File{SceneCode: scene.Code, Filename: filepath.Base(filename), Mime: mime, Size: size,
		SHA256: strings.ToLower(sha), SHA256Verified: true, OwnerID: ownerID, OwnerType: ownerType,
		MerchantID: merchantColumn(scene.Code, o.merchantID)}, key)
}
