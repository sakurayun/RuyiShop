package database

import (
	"fmt"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/secretbox"
	"gorm.io/gorm"
)

// migratePhoneStorage 启动期间原子迁移；重复启动验证密钥，错误密钥不会覆盖既有数据。
func migratePhoneStorage(db *gorm.DB) error {
	p, err := model.PhoneProtectionFor(db)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// 多实例串行迁移，部署期间应停止旧版本写入。
		if err := tx.Exec("SELECT pg_advisory_xact_lock(73492611021)").Error; err != nil {
			return err
		}
		// GORM 不自动扩展主键列；日额度的 phone 属于复合主键，需显式扩容。
		columns, err := tx.Migrator().ColumnTypes(&model.SMSDailyCount{})
		if err != nil {
			return err
		}
		for _, column := range columns {
			if column.Name() == "phone" {
				if size, ok := column.Length(); ok && size < 64 {
					if err := tx.Exec("ALTER TABLE sms_daily_counts ALTER COLUMN phone TYPE varchar(64)").Error; err != nil {
						return err
					}
				}
			}
		}
		type row struct {
			ID        uint
			Phone     *string
			PhoneHash *string
		}
		var last uint
		for {
			var rows []row
			if err := tx.Table("users").Select("id", "phone", "phone_hash").Where("id > ?", last).Order("id").Limit(500).Scan(&rows).Error; err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			for _, r := range rows {
				last = r.ID
				if r.Phone == nil && r.PhoneHash == nil {
					continue
				}
				if r.Phone == nil || *r.Phone == "" {
					if err := tx.Table("users").Where("id = ?", r.ID).Updates(map[string]any{"phone": nil, "phone_hash": nil}).Error; err != nil {
						return err
					}
					continue
				}
				if secretbox.IsSealed(*r.Phone) {
					plain, err := p.Open(*r.Phone)
					if err != nil {
						return fmt.Errorf("用户 %d 手机号密钥验证失败", r.ID)
					}
					if r.PhoneHash == nil || *r.PhoneHash != p.Digest(plain) {
						return fmt.Errorf("用户 %d 手机号摘要不一致", r.ID)
					}
					continue
				}
				updates, err := model.PhoneUpdates(tx, r.Phone)
				if err != nil {
					return fmt.Errorf("用户 %d 手机号迁移失败: %w", r.ID, err)
				}
				if err := tx.Table("users").Where("id = ?", r.ID).Updates(updates).Error; err != nil {
					return err
				}
			}
		}
		// 日额度只需要相等性，无需保存可还原号码；转换时合并已有计数。
		for {
			var rows []model.SMSDailyCount
			if err := tx.Where("length(phone) <> 64").Limit(500).Find(&rows).Error; err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			for _, r := range rows {
				if !model.MainlandPhonePattern.MatchString(r.Phone) {
					return fmt.Errorf("短信日额度中存在无效号码，迁移已回滚")
				}
				if err := tx.Exec(`INSERT INTO sms_daily_counts (phone, day, count, updated_at) VALUES (?, ?, ?, ?)
     ON CONFLICT (phone, day) DO UPDATE SET count = sms_daily_counts.count + EXCLUDED.count,
     updated_at = GREATEST(sms_daily_counts.updated_at, EXCLUDED.updated_at)`, p.Digest(r.Phone), r.Day, r.Count, r.UpdatedAt).Error; err != nil {
					return err
				}
				if err := tx.Where("phone = ? AND day = ?", r.Phone, r.Day).Delete(&model.SMSDailyCount{}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
