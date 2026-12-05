package giftbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
)

// 加密包放到 S3（系统场景 sys-gift-archive 存 S3、下发方式不是服务端转发时）：
// 本地打包、算好 SHA-256 后上传（S3 校验），删掉本地文件；下载时一次性 token 换一个短时效的签名地址。
// 注意：文件名就是解压密码，所以对象 key 用随机名、签名地址不带文件名（网页端自己给下载的文件命名）。
// ArchivePath 以 "s3:" 开头表示在 S3 上。

const (
	remotePrefix = "s3:"
	// remoteKeep 已下载的加密包在 S3 上再留多久才删（签名地址的有效期内下载可能还没结束）。
	remoteKeep = 15 * time.Minute
)

// AttachStorage 接上存储路由与策略（router 装配时调用）；不接时加密包一直在本地。
func (m *Manager) AttachStorage(mux *storage.Mux, policy *service.StoragePolicyService) {
	m.mux, m.policy = mux, policy
}

func giftScope(userID uint) storage.Scope {
	return storage.Scope{Subsystem: storage.SubsystemGiftArchive, Scene: service.SystemSceneCode(storage.SubsystemGiftArchive), OwnerID: userID}
}

func (m *Manager) remotePolicy(ctx context.Context) (service.StoragePolicy, *storage.S3Storage, bool) {
	if m.mux == nil || m.policy == nil {
		return service.StoragePolicy{}, nil, false
	}
	pol := m.policy.Effective(ctx, storage.Scope{Subsystem: storage.SubsystemGiftArchive})
	st := m.mux.S3()
	if st == nil || pol.Backend != storage.BackendS3 || pol.Delivery == model.DeliveryProxy {
		return pol, nil, false
	}
	return pol, st, true
}

// offload 把打好的加密包传到 S3；返回新的 ArchivePath（失败时保留本地，照常由服务端发送）。
func (m *Manager) offload(ctx context.Context, job *model.VirtualGiftJob, localPath, sum string, size int64) string {
	pol, st, ok := m.remotePolicy(ctx)
	if !ok {
		return localPath
	}
	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return localPath
	}
	key := fmt.Sprintf("gift/%d/%s.zip", job.ID, hex.EncodeToString(rnd[:]))
	f, err := os.Open(localPath)
	if err != nil {
		return localPath
	}
	opts := append(pol.PutOptions(), storage.WithScope(giftScope(job.UserID)), storage.WithChecksumSHA256(sum),
		storage.WithContentType("application/zip"))
	err = st.Put(ctx, key, f, size, opts...)
	f.Close()
	if err == nil {
		err = m.mux.Register(ctx, storage.ObjectRecord{Key: key, Backend: storage.BackendS3, Size: size, SHA256: sum,
			ContentType: "application/zip", StorageClass: pol.StorageClass, Subsystem: storage.SubsystemGiftArchive,
			Scene: service.SystemSceneCode(storage.SubsystemGiftArchive), OwnerID: job.UserID})
	}
	if err != nil {
		logger.L.Warn("gift: upload archive to s3, keep local", "job", job.ID, "err", err)
		_ = st.Delete(context.WithoutCancel(ctx), key)
		return localPath
	}
	_ = os.Remove(localPath)
	_ = os.Remove(filepath.Dir(localPath))
	return remotePrefix + key
}

// remoteURL 加密包在 S3 上时的签名下载地址。
func (m *Manager) remoteURL(ctx context.Context, job *model.VirtualGiftJob) (string, error) {
	key := strings.TrimPrefix(job.ArchivePath, remotePrefix)
	pol, _, _ := m.remotePolicy(ctx)
	if pol.Delivery == "" || pol.Delivery == model.DeliveryProxy || pol.Delivery == model.DeliveryCDNPublic {
		pol.Delivery = model.DeliveryCDNSigned
	}
	if pol.DownloadURLTTL <= 0 || pol.DownloadURLTTL > 10*time.Minute {
		pol.DownloadURLTTL = 10 * time.Minute
	}
	pol.URLQuantize = 0 // 一次性下载，不需要为缓存取整
	u, ok, err := service.SignObjectURL(ctx, m.mux, pol, giftScope(job.UserID), key, fmt.Sprintf("gift:%d", job.ID),
		"", "application/zip", job.ArchiveSize, false)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("加密包所在的存储不能签发下载地址")
	}
	return u.URL, nil
}

// removeArchive 删掉加密包（本地文件或 S3 对象）。
func (m *Manager) removeArchive(ctx context.Context, path string) {
	if strings.HasPrefix(path, remotePrefix) {
		if m.mux != nil {
			if err := m.mux.Delete(ctx, strings.TrimPrefix(path, remotePrefix)); err != nil {
				logger.L.Warn("gift: delete s3 archive", "key", path, "err", err)
			}
		}
		return
	}
	_ = os.Remove(path)
	_ = os.Remove(filepath.Dir(path))
}
