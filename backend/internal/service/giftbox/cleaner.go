package giftbox

import (
	"context"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

// cleanerLoop 周期性清理过期 / 已下载 / 已失败的临时归档。
//
// 清理规则：
//   - state = ready 且 expires_at < now → 删除 archive，state = expired
//   - state = downloaded / failed / expired 且 archive_path 非空 → 删除 archive
func (m *Manager) cleanerLoop() {
	defer m.wg.Done()
	tick := time.NewTicker(60 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-tick.C:
			m.sweepOnce()
		}
	}
}

func (m *Manager) sweepOnce() {
	now := time.Now()

	// 过期的 ready：state=expired
	var expired []model.VirtualGiftJob
	if err := m.db.Where("state = ? AND expires_at < ?", model.VirtualGiftStateReady, now).
		Find(&expired).Error; err == nil {
		for _, j := range expired {
			if j.ArchivePath != "" {
				m.removeArchive(context.Background(), j.ArchivePath)
			}
			cleanedAt := time.Now()
			_ = m.db.Model(&model.VirtualGiftJob{}).Where("id = ?", j.ID).Updates(map[string]any{
				"state":          model.VirtualGiftStateExpired,
				"cleaned_at":     &cleanedAt,
				"archive_path":   "",
				"download_token": "",
			}).Error
			m.mu.Lock()
			delete(m.keyCache, j.ID)
			m.mu.Unlock()
			logger.L.Info("gift job expired", "job", j.ID)
		}
	}

	// 已 downloaded / failed 但 archive_path 残留：兜底删
	var stale []model.VirtualGiftJob
	if err := m.db.Where("archive_path <> '' AND state IN ?", []string{
		model.VirtualGiftStateDownloaded, model.VirtualGiftStateFailed, model.VirtualGiftStateExpired,
	}).Find(&stale).Error; err == nil {
		for _, j := range stale {
			// S3 上已下载的加密包：签名地址到期后再删（下载可能还在进行）。
			if strings.HasPrefix(j.ArchivePath, remotePrefix) && j.State == model.VirtualGiftStateDownloaded &&
				j.DownloadedAt != nil && time.Since(*j.DownloadedAt) < remoteKeep {
				continue
			}
			m.removeArchive(context.Background(), j.ArchivePath)
			cleanedAt := time.Now()
			_ = m.db.Model(&model.VirtualGiftJob{}).Where("id = ?", j.ID).
				Updates(map[string]any{"archive_path": "", "cleaned_at": &cleanedAt}).Error
		}
	}
}
