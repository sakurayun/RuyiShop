package giftbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

// giftLimitsDB 一次性临时库（只建 virtual_gift_jobs 表），测试结束删库。
func giftLimitsDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset")
	}
	if applog.L == nil {
		applog.Init("test")
	}
	quiet := &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)}
	admin, err := gorm.Open(postgres.Open(dsn), quiet)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("gift_limits_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	parts := strings.Fields(dsn)
	for i, p := range parts {
		if strings.HasPrefix(p, "dbname=") {
			parts[i] = "dbname=" + name
		}
	}
	db, err := gorm.Open(postgres.Open(strings.Join(parts, " ")), quiet)
	if err != nil {
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
		admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		if s, err := admin.DB(); err == nil {
			s.Close()
		}
	})
	if err := db.AutoMigrate(&model.VirtualGiftJob{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// NV-59：同一订单进行中的任务被复用；每个买家最多 2 个进行中任务；其他买家不受影响；
// 数据库部分唯一索引保证同一订单最多一个进行中任务。
func TestGiftJobReuseAndBuyerCap(t *testing.T) {
	db := giftLimitsDB(t)
	// 先放一条历史重复数据：建索引前要能自动收拾。
	for i := 0; i < 2; i++ {
		if err := db.Create(&model.VirtualGiftJob{OrderID: 99, OrderCode: "OLD", UserID: 9, State: model.VirtualGiftStateQueued,
			ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsureActiveJobIndex(db); err != nil {
		t.Fatalf("ensure index with legacy duplicates: %v", err)
	}
	m := New(db, nil, nil, nil, t.TempDir(), 1)
	ctx := context.Background()
	orderA1 := &model.Order{Base: model.Base{ID: 1}, Code: "A1", BuyerUserID: 10}
	orderA2 := &model.Order{Base: model.Base{ID: 2}, Code: "A2", BuyerUserID: 10}
	orderA3 := &model.Order{Base: model.Base{ID: 3}, Code: "A3", BuyerUserID: 10}
	orderB := &model.Order{Base: model.Base{ID: 4}, Code: "B1", BuyerUserID: 20}

	first, reused, err := m.createOrReuseJob(ctx, orderA1, 10, 1)
	if err != nil || reused {
		t.Fatalf("first job: reused=%v err=%v", reused, err)
	}
	again, reused, err := m.createOrReuseJob(ctx, orderA1, 10, 1)
	if err != nil || !reused || again.ID != first.ID {
		t.Fatalf("same order not reused: id=%d/%d reused=%v err=%v", again.ID, first.ID, reused, err)
	}
	if _, _, err := m.createOrReuseJob(ctx, orderA2, 10, 1); err != nil {
		t.Fatalf("second order: %v", err)
	}
	if _, _, err := m.createOrReuseJob(ctx, orderA3, 10, 1); !errors.Is(err, ErrTooManyJobs) {
		t.Fatalf("buyer cap not enforced: %v", err)
	}
	if _, _, err := m.createOrReuseJob(ctx, orderB, 20, 1); err != nil {
		t.Fatalf("other buyer blocked: %v", err)
	}
	var rows int64
	db.Model(&model.VirtualGiftJob{}).Where("user_id = ?", 10).Count(&rows)
	if rows != 2 {
		t.Fatalf("buyer 10 has %d job rows, want 2", rows)
	}

	// 部分唯一索引：同一订单不能再插第二个进行中任务。
	err = db.Create(&model.VirtualGiftJob{OrderID: 1, OrderCode: "A1", UserID: 10, State: model.VirtualGiftStateQueued,
		ExpiresAt: time.Now().Add(time.Hour)}).Error
	if err == nil || !strings.Contains(err.Error(), activeJobIndexName) {
		t.Fatalf("partial unique index missing: %v", err)
	}

	// 密钥已取走的 ready 任务不算进行中：买家可以重新打包；旧包被新包取代（立即到期，由清理器删除）。
	now := time.Now()
	db.Model(&model.VirtualGiftJob{}).Where("id = ?", first.ID).Updates(map[string]any{"state": model.VirtualGiftStateReady, "key_delivered_at": &now})
	again, reused, err = m.createOrReuseJob(ctx, orderA1, 10, 1)
	if err != nil || reused || again.ID == first.ID {
		t.Fatalf("re-prepare after key delivered: id=%d reused=%v err=%v", again.ID, reused, err)
	}
	var old model.VirtualGiftJob
	db.First(&old, first.ID)
	if old.ExpiresAt.After(time.Now()) {
		t.Fatal("superseded ready job not expired")
	}

	// 重启：排队中的任务标失败、密钥丢失的 ready 任务标过期，不会再被复用。
	if err := m.failInterruptedJobs(); err != nil {
		t.Fatal(err)
	}
	if _, reused, err := m.createOrReuseJob(ctx, orderA1, 10, 1); err != nil || reused {
		t.Fatalf("interrupted job reused after restart: reused=%v err=%v", reused, err)
	}
}
