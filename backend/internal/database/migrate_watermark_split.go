package database

import (
	"time"

	"github.com/pointshop/backend/internal/logger"
	"gorm.io/gorm"
)

// migrateWatermarkSplit 把 file_scenes.watermark_enabled 一次性铺到三个新列：
//
//	watermark_visible_enabled / watermark_blind_enabled / watermark_binary_enabled
//
// 旧语义：watermark_enabled=true 时同时控制频域 + 明水印（图片下载链路）；
// 礼物链路里 binary trailer 不受场景门控，永远开。
// 为了升级"零能力丢失"，旧 true 直接把三个新字段全部置 true，让运营升级后再按需关层。
//
// 幂等：在 system_settings 中写一行 key=watermark.scene_split_migrated_at，
// value 为执行时间（jsonb 字符串）；存在即跳过。
const watermarkSplitMarkerKey = "watermark.scene_split_migrated_at"

func migrateWatermarkSplit(db *gorm.DB) error {
	var count int64
	if err := db.Table("system_settings").
		Where("key = ?", watermarkSplitMarkerKey).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	// 旧 true → 三个全部 true（仅在新字段当前仍为 false 时覆盖，防止重复执行/手工调整被冲掉）
	if err := db.Exec(
		`UPDATE file_scenes
		   SET watermark_visible_enabled = true,
		       watermark_blind_enabled   = true,
		       watermark_binary_enabled  = true
		 WHERE watermark_enabled = true
		   AND watermark_visible_enabled = false
		   AND watermark_blind_enabled   = false
		   AND watermark_binary_enabled  = false`,
	).Error; err != nil {
		return err
	}

	// 写入 marker（用 jsonb 字符串值，结构与其它 setting 一致）
	val := `"` + time.Now().UTC().Format(time.RFC3339) + `"`
	if err := db.Exec(
		`INSERT INTO system_settings (created_at, updated_at, key, value, description, updated_by)
		 VALUES (NOW(), NOW(), ?, ?::jsonb, ?, 0)
		 ON CONFLICT (key) DO NOTHING`,
		watermarkSplitMarkerKey, val,
		"水印三层拆分迁移完成时间；存在即跳过迁移",
	).Error; err != nil {
		return err
	}
	logger.L.Info("watermark scene_split_migrated", "marker", watermarkSplitMarkerKey)
	return nil
}
