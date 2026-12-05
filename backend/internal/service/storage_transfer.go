package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync/atomic"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"gorm.io/gorm"
)

const transferRuntimeKey = "storage.cos-transfer"
const maxTransferConcurrency = 8

// COSTransferRuntime 后台转存调度参数，保存在 system_settings 的 storage.cos-transfer（独立于 COS 密钥与灰度配置）。
// 后台已不再提供修改入口：没有保存过时按默认 1 个并发；保存过的值继续生效。
type COSTransferRuntime struct {
	Concurrency int `json:"concurrency"`
}

func (s *StorageReplicationService) transferRuntime(ctx context.Context) (COSTransferRuntime, error) {
	out := COSTransferRuntime{Concurrency: 1}
	var rows []model.SystemSetting
	if e := s.db.WithContext(ctx).Where("key = ?", transferRuntimeKey).Limit(1).Find(&rows).Error; e != nil {
		return out, e
	}
	if len(rows) > 0 {
		if e := json.Unmarshal([]byte(rows[0].Value), &out); e != nil {
			return out, e
		}
	}
	if out.Concurrency < 1 || out.Concurrency > maxTransferConcurrency {
		return out, errors.New("并发数必须为 1～8 的整数")
	}
	return out, nil
}

// replicaProgress 只累计流式处理量；每三秒落库，不在每次 Read 时写数据库。
type replicaProgress struct {
	db          *gorm.DB
	job         model.StorageReplica
	phase       atomic.Int32
	size        atomic.Int64
	transferred atomic.Int64
	verified    atomic.Int64
}

func (p *replicaProgress) flush(ctx context.Context) error {
	state := "transferring"
	if p.phase.Load() == 1 {
		state = "verifying"
	}
	return p.db.WithContext(ctx).Model(&model.StorageReplica{}).Where("id = ? AND generation = ?", p.job.ID, p.job.Generation).Updates(map[string]any{"state": state, "size": p.size.Load(), "transferred_bytes": p.transferred.Load(), "verified_bytes": p.verified.Load(), "heartbeat_at": time.Now()}).Error
}

type replicaProgressReader struct {
	io.Reader
	count *atomic.Int64
}

func (r replicaProgressReader) Read(b []byte) (int, error) {
	n, e := r.Reader.Read(b)
	r.count.Add(int64(n))
	return n, e
}

// scanTransferPage 独立短锁串行更新扫描游标，不占用所有传输槽位。
func (s *StorageReplicationService) scanTransferPage(ctx context.Context, src *storage.S3Storage, target string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var held bool
		if e := tx.Raw("SELECT pg_try_advisory_xact_lock(?)", replicaLock+maxTransferConcurrency).Scan(&held).Error; e != nil {
			return e
		}
		if !held {
			return nil
		}
		return s.scanPage(ctx, src, target)
	})
}
