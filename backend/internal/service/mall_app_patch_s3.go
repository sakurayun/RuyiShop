package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 补丁文件的 S3 直传（系统场景 sys-app-blob 存 S3 且允许直传时）：
//   POST …/app-blobs/uploads 返回 transport=s3 → POST …/uploads/:uid/urls 取分块的签名地址 → 发布端直接 PUT 到 S3
//   → POST …/complete：S3 内合并、复制到 app-blobs/<商品>/<sha256> 并校验整文件 SHA-256。
// 旧的 PUT …/chunks/:idx 照样可用（服务端代传到 S3），旧版发布工具不受影响。

// putBlobChunkS3 服务端代传一块到 S3（发布端连不上 S3，或旧版发布工具）。S3 按声明的 SHA-256 校验。
func (s *AppPatchService) putBlobChunkS3(ctx context.Context, u *model.ProductAppBlobUpload, idx int, want int64, sha string, body io.Reader) error {
	st, err := s.s3Of()
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = st.UploadPart(ctx, u.StagingKey, u.S3UploadID, int32(idx+1), io.TeeReader(body, h), want, sha)
	if errors.Is(err, storage.ErrChecksumMismatch) {
		return appPatchErr("分块大小或校验值不符")
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sha {
		// 兼容存储不校验时才会走到这里：错误的分块会被整文件校验拦下，发布端重传这一块即可覆盖。
		return appPatchErr("分块大小或校验值不符")
	}
	return s.touchBlobUpload(ctx, u)
}

func (s *AppPatchService) touchBlobUpload(ctx context.Context, u *model.ProductAppBlobUpload) error {
	return s.db.WithContext(ctx).Model(u).Updates(map[string]any{
		"updated_at": time.Now(), "expires_at": time.Now().Add(s.uploadTTL),
	}).Error
}

// AppBlobChunkSign 要直传的一块：序号（从 0 开始）与这一块的 SHA-256。
type AppBlobChunkSign struct {
	Idx    int    `json:"idx"`
	SHA256 string `json:"sha256"`
}

// AppBlobChunkURL 一块的签名上传地址：PUT url，带上 headers。
type AppBlobChunkURL struct {
	Idx       int               `json:"idx"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresIn int               `json:"expires_in"`
}

// SignBlobChunks 给直传会话的若干分块签发上传地址（一次最多 100 块）。
func (s *AppPatchService) SignBlobChunks(ctx context.Context, productID uint, id string, chunks []AppBlobChunkSign) ([]AppBlobChunkURL, error) {
	if len(chunks) == 0 || len(chunks) > 100 {
		return nil, appPatchErr("一次签发 1～100 个分块")
	}
	u, err := s.loadBlobUpload(ctx, productID, id)
	if err != nil {
		return nil, err
	}
	if u.Transport != appBlobTransportS3 {
		return nil, appPatchErr("这个上传会话不是直传，请用分块上传接口")
	}
	if u.State != appBlobUploadUploading {
		return nil, appPatchErr("上传会话已结束（%s）", u.State)
	}
	if u.ExpiresAt.Before(time.Now()) {
		return nil, appPatchErr("上传会话已过期，请重新开始")
	}
	st, err := s.s3Of()
	if err != nil {
		return nil, err
	}
	ttl := s.blobPolicy(ctx).UploadURLTTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	out := make([]AppBlobChunkURL, 0, len(chunks))
	var bytes int64
	for _, c := range chunks {
		sha := strings.ToLower(strings.TrimSpace(c.SHA256))
		if c.Idx < 0 || c.Idx >= u.ChunkCount {
			return nil, appPatchErr("分块序号越界")
		}
		if !ValidContentHash(sha) {
			return nil, appPatchErr("缺少分块校验值")
		}
		n := appBlobChunkLen(u, c.Idx)
		r, err := st.PresignPart(ctx, u.StagingKey, u.S3UploadID, int32(c.Idx+1), n, sha, ttl)
		if err != nil {
			return nil, err
		}
		bytes += n
		out = append(out, AppBlobChunkURL{Idx: c.Idx, URL: r.URL, Headers: r.Headers, ExpiresIn: int(r.ExpiresIn.Seconds())})
	}
	if err := s.touchBlobUpload(ctx, u); err != nil {
		return nil, err
	}
	return out, nil
}

// assembleS3 直传会话：S3 内合并、复制到最终 key 并校验整文件 SHA-256，登记对象后标记就绪。
func (s *AppPatchService) assembleS3(ctx context.Context, u *model.ProductAppBlobUpload, b *model.ProductAppBlob) error {
	finalKey := appBlobKey(b.ProductID, b.SHA256)
	st, err := s.s3Of()
	if err == nil {
		pol := s.blobPolicy(ctx)
		opts := append(pol.PutOptions(), storage.WithContentType("application/octet-stream"))
		if _, err = completeStaged(ctx, st, s.staged(u, finalKey), b.SHA256, opts); err == nil {
			err = s.mux.Register(ctx, storage.ObjectRecord{Key: finalKey, Backend: storage.BackendS3, Size: b.Size, SHA256: b.SHA256,
				ContentType: "application/octet-stream", StorageClass: pol.StorageClass, Subsystem: storage.SubsystemAppBlob,
				Scene: SystemSceneCode(storage.SubsystemAppBlob), OwnerID: u.UserID})
		}
	}
	now := time.Now()
	if errors.Is(err, ErrUploadParts) {
		// 分块不全（完成前检查过，只在服务中断等意外时出现）：回到上传中，发布端补传后再完成。
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(b).UpdateColumn("status", model.AppBlobUploading).Error; err != nil {
				return err
			}
			return tx.Model(u).Updates(map[string]any{"state": appBlobUploadUploading, "updated_at": now}).Error
		})
	}
	if err != nil && !errors.Is(err, ErrUploadSHA256) {
		logger.L.Warn("app-patch: assemble s3", "upload", u.ID, "err", err)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err == nil {
			if err := tx.Model(b).Updates(map[string]any{"status": model.AppBlobReady, "ready_at": now}).Error; err != nil {
				return err
			}
			return tx.Model(u).Updates(map[string]any{"state": appBlobUploadDone, "updated_at": now}).Error
		}
		msg := "整文件校验失败，请重新上传"
		if !errors.Is(err, ErrUploadSHA256) {
			msg = trimRunes("合并失败："+err.Error(), 255)
		}
		if err := tx.Model(b).UpdateColumn("status", model.AppBlobFailed).Error; err != nil {
			return err
		}
		return tx.Model(u).Updates(map[string]any{"state": appBlobUploadFailed, "error": msg, "updated_at": now}).Error
	})
}

// cdnBlobTemplate 这份清单引用的文件全部在 S3、补丁文件的下发方式是 CDN 签名时，返回 CloudFront 通配签名的下载地址模板
// （{sha256} 换成文件摘要；所有版本的客户端都只做替换，Range 续传照常）。否则 ok=false，用商城转发的地址。
func (s *AppPatchService) cdnBlobTemplate(ctx context.Context, productID, manifestID uint) (string, time.Time, bool) {
	if s.mux != nil && s.mux.ReplicaCohort(ctx) {
		return "", time.Time{}, false
	}
	if s.mux == nil || s.blobPolicy(ctx).Delivery != model.DeliveryCDNSigned {
		return "", time.Time{}, false
	}
	st := s.mux.S3()
	if st == nil || st.CDN() == nil {
		return "", time.Time{}, false
	}
	var outside int64
	if err := s.db.WithContext(ctx).Table("product_app_manifest_blobs mb").
		Joins("JOIN product_app_blobs b ON b.id = mb.blob_id").
		Where("mb.manifest_id = ?", manifestID).
		Where("NOT EXISTS (SELECT 1 FROM storage_objects o WHERE o.key = 'app-blobs/' || b.product_id || '/' || b.sha256 AND o.backend = ?)",
			storage.BackendS3).
		Count(&outside).Error; err != nil || outside > 0 {
		return "", time.Time{}, false
	}
	base, query, exp, err := st.SignPrefix(ctx, fmt.Sprintf("app-blobs/%d/", productID), appBlobLinkTTL)
	if err != nil {
		logger.L.Warn("app-patch: sign blob prefix", "product", productID, "err", err)
		return "", time.Time{}, false
	}
	return base + "{sha256}?" + query, exp, true
}
