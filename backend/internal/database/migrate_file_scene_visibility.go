package database

import (
	"time"

	"github.com/pointshop/backend/internal/logger"
	"gorm.io/gorm"
)

// migrateFileSceneVisibility 把三个「私密 / 受限」文件场景从不安全的 authenticated
// 收紧为 role + read_perm，修复 GET /api/v1/files/:id 的越权读取（任意登录用户枚举自增
// id 即可下载他人私密文件）。
//
//	mall-virtual-gift  → role / mall:order:read   （原文件永不直链外发，仅加密通道投递）
//	mall-attachment    → role / mall:product:read （付费素材，买家走购买校验下载通道）
//
// seed_files.go 已对全新库生效；本迁移负责把既有库中仍处 authenticated 的这三条就地升级。
// 幂等：在 system_settings 写 key=filescene.visibility_hardened_at，存在即跳过；
// 且 UPDATE 仅命中 visibility='authenticated' 的行，绝不覆盖管理员已自定义的可见性 / read_perm。
const fileSceneVisibilityMarkerKey = "filescene.visibility_hardened_at"

func migrateFileSceneVisibility(db *gorm.DB) error {
	var count int64
	if err := db.Table("system_settings").
		Where("key = ?", fileSceneVisibilityMarkerKey).
		Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	hardened := []struct {
		code     string
		readPerm string
	}{
		{"mall-virtual-gift", "mall:order:read"},
		{"mall-attachment", "mall:product:read"},
	}
	for _, h := range hardened {
		if err := db.Exec(
			`UPDATE file_scenes
			    SET visibility = 'role',
			        read_perm  = ?
			  WHERE code = ?
			    AND visibility = 'authenticated'`,
			h.readPerm, h.code,
		).Error; err != nil {
			return err
		}
	}

	// 写入 marker（jsonb 字符串值，结构与其它 setting 一致）。
	val := `"` + time.Now().UTC().Format(time.RFC3339) + `"`
	if err := db.Exec(
		`INSERT INTO system_settings (created_at, updated_at, key, value, description, updated_by)
		 VALUES (NOW(), NOW(), ?, ?::jsonb, ?, 0)
		 ON CONFLICT (key) DO NOTHING`,
		fileSceneVisibilityMarkerKey, val,
		"文件私密场景可见性收紧（authenticated→role）完成时间；存在即跳过",
	).Error; err != nil {
		return err
	}
	logger.L.Info("file_scene visibility hardened", "marker", fileSceneVisibilityMarkerKey)
	return nil
}
