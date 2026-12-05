package service

import (
	"context"
	"os"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestFinalizeSubmissionReusesExistingRow(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := db.AutoMigrate(&model.OrderFormSubmission{}, &model.OrderFormEntry{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const oid uint = 980000001
	t.Cleanup(func() {
		_ = db.Where("order_id = ?", oid).Delete(&model.OrderFormSubmission{}).Error
		_ = db.Where("order_id = ?", oid).Delete(&model.OrderFormEntry{}).Error
	})
	if err := db.Where("order_id = ?", oid).Delete(&model.OrderFormSubmission{}).Error; err != nil {
		t.Fatalf("pre-clean: %v", err)
	}
	if err := db.Where("order_id = ?", oid).Delete(&model.OrderFormEntry{}).Error; err != nil {
		t.Fatalf("pre-clean entries: %v", err)
	}

	leftover := model.OrderFormSubmission{
		OrderID: oid, OrderCode: "OLD", TotalRequired: 3, SubmittedRequired: 1,
	}
	if err := db.Create(&leftover).Error; err != nil {
		t.Fatalf("seed leftover: %v", err)
	}

	svc := NewOrderForm(db, nil)
	first, err := svc.FinalizeSubmission(context.Background(), db, oid, "NEW-1")
	if err != nil {
		t.Fatalf("first finalize: %v", err)
	}
	if first.OrderCode != "NEW-1" || first.TotalRequired != 0 || first.SubmittedRequired != 0 {
		t.Fatalf("first row not reset: %+v", first)
	}
	if first.FilledAt == nil {
		t.Fatal("no required forms should mark filled")
	}

	second, err := svc.FinalizeSubmission(context.Background(), db, oid, "NEW-2")
	if err != nil {
		t.Fatalf("second finalize: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected reuse id=%d got %d", first.ID, second.ID)
	}
	if second.OrderCode != "NEW-2" {
		t.Fatalf("code=%s", second.OrderCode)
	}

	var n int64
	if err := db.Model(&model.OrderFormSubmission{}).Where("order_id = ?", oid).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("want 1 submission, got %d", n)
	}
}
