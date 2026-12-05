package service

import (
	"context"
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 存储对账：按内容寻址写成对象的数据库内容（补丁清单）没有单独的删除路径——
// 行删掉、或内容变了换成新 key 以后，旧对象就没人引用了。这里定期找出「S3 上、登记超过宽限期、没有任何行引用」的对象删掉。
// 先删登记（条件里再核对一次时间与引用，期间有人重新写入同一 key 会更新登记时间而被跳过），再删 S3 对象；
// 删 S3 失败时对象只是留在桶里（不再登记），不会出现「登记了但内容没了」。

// orphanRules 每个子系统「被引用」的判断（o 是 storage_objects）。
var orphanRules = map[string]string{
	storage.SubsystemAppManifest: `EXISTS (SELECT 1 FROM product_app_manifests r WHERE r.manifest_key = o.key)`,
}

// OrphanSweepResult 一轮对账的结果。
type OrphanSweepResult struct {
	Subsystem string `json:"subsystem"`
	Count     int64  `json:"count"`
	Bytes     int64  `json:"bytes"`
}

// ReconcileOrphans 删掉没有引用、登记早于 now-grace 的对象；dryRun 只统计。
func (s *StorageMigrationService) ReconcileOrphans(ctx context.Context, grace time.Duration, dryRun bool) ([]OrphanSweepResult, error) {
	cutoff := time.Now().Add(-grace)
	var out []OrphanSweepResult
	for _, sub := range []string{storage.SubsystemAppManifest} {
		rule := orphanRules[sub]
		where := fmt.Sprintf("o.subsystem = ? AND o.backend = ? AND o.updated_at < ? AND NOT (%s)", rule)
		res := OrphanSweepResult{Subsystem: sub}
		if dryRun {
			row := s.db.WithContext(ctx).Raw("SELECT COUNT(*), COALESCE(SUM(o.size), 0) FROM storage_objects o WHERE "+where,
				sub, storage.BackendS3, cutoff).Row()
			if err := row.Scan(&res.Count, &res.Bytes); err != nil {
				if isMissingRelation(err) {
					continue
				}
				return nil, err
			}
			out = append(out, res)
			continue
		}
		for batch := 0; batch < 50; batch++ {
			var gone []struct {
				Key  string
				Size int64
			}
			err := s.db.WithContext(ctx).Raw(fmt.Sprintf(`DELETE FROM storage_objects WHERE id IN (
	SELECT o.id FROM storage_objects o WHERE %s ORDER BY o.id LIMIT 200 FOR UPDATE SKIP LOCKED)
	AND updated_at < ? RETURNING key, size`, where), sub, storage.BackendS3, cutoff, cutoff).Scan(&gone).Error
			if isMissingRelation(err) {
				break
			}
			if err != nil {
				return out, err
			}
			st := s.mux.S3()
			for _, g := range gone {
				s.mux.Forget(g.Key)
				if st != nil {
					if err := st.Delete(ctx, g.Key); err != nil {
						logger.L.Warn("storage: delete orphan", "key", g.Key, "err", err)
					}
				}
				res.Count++
				res.Bytes += g.Size
			}
			if len(gone) < 200 {
				break
			}
		}
		out = append(out, res)
	}
	return out, nil
}

// orphanGrace 对象没有引用多久以后才清理。
const orphanGrace = 7 * 24 * time.Hour

// StartReconciler 每天对账一次（启动 10 分钟后第一次）。
func (s *StorageMigrationService) StartReconciler(ctx context.Context) {
	go func() {
		timer := time.NewTimer(10 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if s.mux.S3() != nil {
				if res, err := s.ReconcileOrphans(ctx, orphanGrace, false); err != nil {
					logger.L.Warn("storage: reconcile", "err", err)
				} else {
					for _, r := range res {
						if r.Count > 0 {
							logger.L.Info("storage: orphans removed", "subsystem", r.Subsystem, "count", r.Count, "bytes", r.Bytes)
						}
					}
				}
			}
			timer.Reset(24 * time.Hour)
		}
	}()
}
