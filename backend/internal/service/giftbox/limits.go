package giftbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 打包任务的并发约束（NV-59）：队列和 worker 全站共享，不能让一个买家占满。
//   - 同一订单已有进行中的任务时，Submit 直接返回它（不新建、不重复入队）；
//   - 每个买家同时最多 maxActiveJobsPerBuyer 个进行中的任务；
//   - 数据库部分唯一索引保证同一订单最多一个进行中的任务（EnsureActiveJobIndex）。
//
// 「进行中」= 排队 / 打包中，或已打好但密钥还没取走（ready 且 key_delivered_at 为空）。
// 密钥已取走的 ready 任务不算：买家丢了密钥要能重新打包。
const maxActiveJobsPerBuyer = 2

// ErrTooManyJobs 买家进行中的打包任务已达上限。
var ErrTooManyJobs = errors.New("gift: too many packing jobs in progress")

// activeJobSQL 「进行中」的 SQL 条件（与部分唯一索引的谓词一致）。
const activeJobSQL = "(state IN ('queued', 'processing') OR (state = 'ready' AND key_delivered_at IS NULL))"

// activeJobIndexName 同一订单最多一个进行中任务的部分唯一索引。
const activeJobIndexName = "uniq_virtual_gift_jobs_active_order"

// EnsureActiveJobIndex 建立「同一订单最多一个进行中任务」的部分唯一索引（幂等）。
// 建索引前把历史上重复的进行中任务（每个订单只留最新一个）标为失败，否则建索引会失败。
// 由 Manager.Start 在启动时调用（迁移不放在 database.Init 里：索引约束的是本包的任务语义）。
func EnsureActiveJobIndex(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`UPDATE virtual_gift_jobs SET state = ?, error_message = ? WHERE id IN (
			SELECT id FROM (
				SELECT id, ROW_NUMBER() OVER (PARTITION BY order_id ORDER BY id DESC) AS rn
				FROM virtual_gift_jobs WHERE `+activeJobSQL+`
			) t WHERE t.rn > 1)`,
			model.VirtualGiftStateFailed, "duplicate job superseded").Error; err != nil {
			return err
		}
		return tx.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ` + activeJobIndexName +
			` ON virtual_gift_jobs (order_id) WHERE ` + activeJobSQL).Error
	})
}

// failInterruptedJobs 启动时收尾上次进程留下的任务：队列和密钥都只在内存里，
// 排队 / 打包中的任务不会再被处理，已打好但密钥没取走的也取不到密钥了 —— 不收尾的话它们会一直被复用。
func (m *Manager) failInterruptedJobs() error {
	if err := m.db.Model(&model.VirtualGiftJob{}).
		Where("state IN ?", []string{model.VirtualGiftStateQueued, model.VirtualGiftStateProcessing}).
		Updates(map[string]any{"state": model.VirtualGiftStateFailed, "error_message": "interrupted by restart"}).Error; err != nil {
		return err
	}
	return m.db.Model(&model.VirtualGiftJob{}).
		Where("state = ? AND key_delivered_at IS NULL", model.VirtualGiftStateReady).
		Updates(map[string]any{"state": model.VirtualGiftStateExpired, "download_token": ""}).Error
}

// prepareJobTable Start 时调用：收尾中断的任务、确保部分唯一索引。失败只记日志（代码层仍有事务 + 锁约束）。
func (m *Manager) prepareJobTable() {
	if err := m.failInterruptedJobs(); err != nil {
		logger.L.Warn("gift: reset interrupted jobs", "err", err)
	}
	if err := EnsureActiveJobIndex(m.db); err != nil {
		logger.L.Warn("gift: ensure active job index", "err", err)
	}
}

// createOrReuseJob 在买家级事务锁内：复用同一订单进行中的任务，否则检查买家的进行中任务数后新建。
// reused=true 时任务已在队列 / 已打好，调用方不要再入队。
func (m *Manager) createOrReuseJob(ctx context.Context, order *model.Order, userID uint, totalFiles int) (*model.VirtualGiftJob, bool, error) {
	var (
		job    model.VirtualGiftJob
		reused bool
	)
	now := time.Now()
	err := m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 同一买家的提交串行：计数与插入之间不会插进别的提交。
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?)::bigint)", fmt.Sprintf("vgift-buyer:%d", userID)).Error; err != nil {
			return err
		}
		// 已打好但过期没取的：按过期处理（清理器随后删包），不再复用。
		if err := tx.Model(&model.VirtualGiftJob{}).
			Where("order_id = ? AND state = ? AND key_delivered_at IS NULL AND expires_at < ?", order.ID, model.VirtualGiftStateReady, now).
			Updates(map[string]any{"state": model.VirtualGiftStateExpired, "download_token": ""}).Error; err != nil {
			return err
		}
		err := tx.Where("order_id = ? AND user_id = ? AND "+activeJobSQL, order.ID, userID).Order("id DESC").First(&job).Error
		if err == nil {
			reused = true
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		// 这个订单之前打好、密钥已取走的包：新包取代它，让清理器尽快删掉旧包（每个订单最多留一份）。
		if err := tx.Model(&model.VirtualGiftJob{}).
			Where("order_id = ? AND user_id = ? AND state = ? AND key_delivered_at IS NOT NULL AND expires_at > ?",
				order.ID, userID, model.VirtualGiftStateReady, now).
			Update("expires_at", now).Error; err != nil {
			return err
		}
		var active int64
		if err := tx.Model(&model.VirtualGiftJob{}).Where("user_id = ? AND "+activeJobSQL, userID).Count(&active).Error; err != nil {
			return err
		}
		if active >= maxActiveJobsPerBuyer {
			return ErrTooManyJobs
		}
		job = model.VirtualGiftJob{
			OrderID:    order.ID,
			OrderCode:  order.Code,
			UserID:     userID,
			State:      model.VirtualGiftStateQueued,
			TotalFiles: totalFiles,
			ExpiresAt:  now.Add(defaultExpire),
		}
		return tx.Create(&job).Error
	})
	if err != nil {
		return nil, false, err
	}
	return &job, reused, nil
}
