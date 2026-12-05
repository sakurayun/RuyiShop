package service

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// StorageRegistry 对象登记表的数据库实现（storage.Registry）。
type StorageRegistry struct {
	db          *gorm.DB
	replication *StorageReplicationService
}

func NewStorageRegistry(db *gorm.DB) *StorageRegistry { return &StorageRegistry{db: db} }

func (r *StorageRegistry) Lookup(ctx context.Context, key string) (storage.ObjectRecord, bool, error) {
	var rows []model.StorageObject
	if err := r.db.WithContext(ctx).Where("key = ?", key).Limit(1).Find(&rows).Error; err != nil {
		return storage.ObjectRecord{}, false, err
	}
	if len(rows) == 0 {
		return storage.ObjectRecord{}, false, nil
	}
	o := rows[0]
	return storage.ObjectRecord{Key: o.Key, Backend: o.Backend, Size: o.Size, SHA256: o.SHA256, ETag: o.ETag,
		ContentType: o.ContentType, StorageClass: o.StorageClass, Subsystem: o.Subsystem, Scene: o.SceneCode, OwnerID: o.OwnerID}, true, nil
}

// Save 按 key 插入或更新；新值为空的 sha256 / etag / content_type 保留旧值。
func (r *StorageRegistry) Save(ctx context.Context, rec storage.ObjectRecord) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`
INSERT INTO storage_objects (key, backend, size, sha256, etag, content_type, storage_class, subsystem, scene_code, owner_id, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(), NOW())
ON CONFLICT (key) DO UPDATE SET
  backend = excluded.backend,
  size = excluded.size,
  sha256 = COALESCE(NULLIF(excluded.sha256, ''), storage_objects.sha256),
  etag = COALESCE(NULLIF(excluded.etag, ''), storage_objects.etag),
  content_type = COALESCE(NULLIF(excluded.content_type, ''), storage_objects.content_type),
  storage_class = excluded.storage_class,
  subsystem = excluded.subsystem,
  scene_code = COALESCE(NULLIF(excluded.scene_code, ''), storage_objects.scene_code),
  owner_id = CASE WHEN excluded.owner_id <> 0 THEN excluded.owner_id ELSE storage_objects.owner_id END,
  updated_at = NOW()`,
			rec.Key, rec.Backend, rec.Size, rec.SHA256, rec.ETag, rec.ContentType, rec.StorageClass, rec.Subsystem, rec.Scene, rec.OwnerID).Error; err != nil {
			return err
		}
		if r.replication != nil && rec.Backend == storage.BackendS3 {
			return r.replication.enqueue(tx, rec.Key)
		}
		return nil
	})
}

// Touch key 已登记在 backend 上、sha256 与大小都一致时刷新登记时间，返回 true（storage.Toucher）。
// 与对账的删除（同样按 updated_at 判断、行锁内复核）互斥：刷新成功的对象这一轮不会被清理；先被清理的返回 false，调用方照常重写。
func (r *StorageRegistry) Touch(ctx context.Context, key, backend, sha256 string, size int64) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.StorageObject{}).
		Where("key = ? AND backend = ? AND sha256 = ? AND size = ?", key, backend, sha256, size).
		Update("updated_at", time.Now())
	return res.RowsAffected > 0, res.Error
}

func (r *StorageRegistry) Remove(ctx context.Context, key string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("key = ?", key).Delete(&model.StorageObject{}).Error; err != nil {
			return err
		}
		if r.replication != nil {
			_, target, _ := r.replication.snapshot()
			if target == "" {
				return nil
			}
			return tx.Model(&model.StorageReplica{}).Where("key = ?", key).Updates(map[string]any{"state": "deleted", "generation": gorm.Expr("generation + 1")}).Error
		}
		return nil
	})
}
