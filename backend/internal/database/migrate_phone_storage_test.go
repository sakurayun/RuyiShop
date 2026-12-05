package database

import (
	"bytes"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMigratePhoneStorage(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("phone_migration_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if conn, err := db.DB(); err == nil {
			conn.Close()
		}
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if conn, err := admin.DB(); err == nil {
			conn.Close()
		}
	})
	p, _ := model.NewPhoneProtection(bytes.Repeat([]byte{7}, 32))
	if err := db.Use(p); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.SMSDailyCount{}); err != nil {
		t.Fatal(err)
	}
	// 还原旧版字段后再执行真实 AutoMigrate，验证密文长度扩展和摘要唯一索引创建。
	for _, ddl := range []string{"ALTER TABLE users ALTER COLUMN phone TYPE varchar(16)", "ALTER TABLE users DROP COLUMN phone_hash", "ALTER TABLE sms_daily_counts ALTER COLUMN phone TYPE varchar(20)"} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	phone := "13800138000"
	if err := db.Exec("INSERT INTO users (username, password_hash, phone) VALUES ('legacy', 'x', ?), ('unbound', 'x', NULL)", phone).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.SMSDailyCount{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SMSDailyCount{Phone: phone, Day: "2026-10-21", Count: 2, UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migratePhoneStorage(db); err != nil {
		t.Fatal(err)
	}
	var stored struct {
		Phone     string
		PhoneHash string
	}
	if err := db.Table("users").Where("id = 1").Take(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := p.Open(stored.Phone); err != nil || got != phone || stored.PhoneHash != p.Digest(phone) {
		t.Fatal("迁移未保护号码")
	}
	before := stored.Phone
	// 模拟部分已有摘要额度的重复迁移，旧额度必须合并而不是覆盖。
	if err := db.Create(&model.SMSDailyCount{Phone: phone, Day: "2026-10-21", Count: 1, UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migratePhoneStorage(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Table("users").Where("id = 1").Take(&stored).Error; err != nil || stored.Phone != before {
		t.Fatal("重复迁移改动密文")
	}
	var quota model.SMSDailyCount
	if err := db.Where("phone = ?", p.Digest(phone)).First(&quota).Error; err != nil || quota.Count != 3 {
		t.Fatal("迁移丢失额度")
	}
	var n int64
	db.Model(&model.SMSDailyCount{}).Count(&n)
	if n != 1 {
		t.Fatal("明文额度行未移除")
	}
	wrong, _ := model.NewPhoneProtection(bytes.Repeat([]byte{8}, 32))
	db.Config.Plugins[p.Name()] = wrong
	if err := migratePhoneStorage(db); err == nil {
		t.Fatal("错误密钥未阻止启动")
	}
	db.Config.Plugins[p.Name()] = p
	// 后一行无效应使前一行的转换一起回滚。
	if err := db.Exec("INSERT INTO users (username, password_hash, phone) VALUES ('rollback-good', 'x', '13900138000'), ('rollback-bad', 'x', 'invalid')").Error; err != nil {
		t.Fatal(err)
	}
	if err := migratePhoneStorage(db); err == nil {
		t.Fatal("无效号码迁移未失败")
	}
	db.Table("users").Where("phone = ?", "13900138000").Count(&n)
	if n != 1 {
		t.Fatal("失败迁移没有回滚")
	}
}
