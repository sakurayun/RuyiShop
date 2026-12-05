package service

import (
	"context"
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

type AppDownloadMeta struct{ IP, UserAgent string }

// webInstallerLink 每个点击独立记账，签名及记录都成功后才把链接交给浏览器。
func (s *AppService) webInstallerLink(ctx context.Context, userID, assetID uint, publicBase, entry, orderCode string,
	meta []AppDownloadMeta, resolve func() (*model.ProductAppAsset, string, error)) (link string, err error) {
	row := model.ProductAppDownloadLog{UserID: userID, AssetID: assetID, Entry: entry, OrderCode: truncateRunes(orderCode, 80), Status: "requested"}
	if len(meta) > 0 {
		row.IP = truncateRunes(meta[0].IP, 64)
		row.UserAgent = truncateRunes(meta[0].UserAgent, 500)
	}
	if err = s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return "", fmt.Errorf("记录下载请求失败：%w", err)
	}
	stage := "authorization"
	defer func() {
		row.Status = "issued"
		if err != nil {
			row.Status = "failed"
			row.FailureStage = stage
		}
		// 浏览器取消请求也要留下结果；不保存签名地址或凭据。
		logCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if saveErr := s.db.WithContext(logCtx).Save(&row).Error; saveErr != nil {
			link = ""
			err = fmt.Errorf("保存下载记录失败：%w", saveErr)
		}
	}()
	asset, code, err := resolve()
	if err != nil {
		return "", err
	}
	row.ProductID, row.ReleaseID, row.FileID = asset.ProductID, asset.ReleaseID, asset.FileID
	row.Filename = asset.OriginalFilename
	stage = "file"
	var release model.ProductAppRelease
	if err = s.db.WithContext(ctx).Select("version").First(&release, asset.ReleaseID).Error; err != nil {
		return "", err
	}
	row.Version = release.Version
	f, err := s.assetFile(ctx, asset)
	if err != nil {
		return "", err
	}
	if row.Filename == "" {
		row.Filename = f.Filename
	}
	stage = "signing"
	// Web 安装包始终使用短期 S3 签名，不受场景的公开 CDN 地址配置影响。
	pol := StoragePolicy{Delivery: model.DeliveryS3Presigned, DownloadURLTTL: appArtifactTTL}
	u, ok, err := signObjectURL(ctx, s.files.mux, pol, storage.Scope{Subsystem: storage.SubsystemFiles, Scene: f.SceneCode},
		f.StorageKey, f.PublicID, row.Filename, f.Mime, f.Size, true)
	if err != nil {
		return "", err
	}
	if ok {
		return u.URL, nil
	}
	// 本地文件沿用商城短期签名下载，不把大文件读入浏览器内存。
	return s.signedArtifactURL(ctx, code, asset.ID, publicBase)
}
