package service

import (
	"os"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newGetFullDB(t *testing.T) *gorm.DB {
	t.Helper()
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
	tables := []any{
		&model.ProductDeckPluginRelease{}, &model.BiliWorkshopBinding{},
		&model.ProductDeliveryStep{}, &model.ProductAttribute{},
		&model.ProductMedia{}, &model.SkuPrice{}, &model.SkuOption{}, &model.Sku{},
		&model.SpecOption{}, &model.SpecAxis{}, &model.Product{}, &model.Merchant{},
		&model.Currency{},
	}
	if err := db.Migrator().DropTable(tables...); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestGetFullOmitsHiddenSKUAndItsSpecOption(t *testing.T) {
	db := newGetFullDB(t)
	m := model.Merchant{Code: "full-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "full-p", Name: "商品",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	axis := model.SpecAxis{
		ProductID: prod.ID, Code: "plan", Name: "方案",
		IsRequired: true, IsEnabled: true,
	}
	if err := db.Create(&axis).Error; err != nil {
		t.Fatal(err)
	}
	optA := model.SpecOption{AxisID: axis.ID, Code: "a", Label: "方案A", IsEnabled: true}
	optB := model.SpecOption{AxisID: axis.ID, Code: "b", Label: "方案B", IsEnabled: true}
	if err := db.Create(&optA).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&optB).Error; err != nil {
		t.Fatal(err)
	}

	skA := model.Sku{
		ProductID: prod.ID, Code: "sku-a", ComboHash: "ha",
		Status: model.SkuStatusActive, ExtraMeta: "{}", StockTotal: 5,
	}
	skB := model.Sku{
		ProductID: prod.ID, Code: "sku-b", ComboHash: "hb",
		Status: model.SkuStatusHidden, ExtraMeta: "{}", StockTotal: 5,
	}
	if err := db.Create(&skA).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&skB).Error; err != nil {
		t.Fatal(err)
	}
	oidA, oidB := optA.ID, optB.ID
	if err := db.Create(&model.SkuOption{SkuID: skA.ID, AxisID: axis.ID, OptionID: &oidA}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SkuOption{SkuID: skB.ID, AxisID: axis.ID, OptionID: &oidB}).Error; err != nil {
		t.Fatal(err)
	}

	full, err := NewMallProduct(db).GetFull(m.Code, prod.Code)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.Skus) != 1 || full.Skus[0].ID != skA.ID {
		t.Fatalf("skus: %+v", full.Skus)
	}
	if full.Skus[0].Status != model.SkuStatusActive {
		t.Fatalf("status: %s", full.Skus[0].Status)
	}
	if len(full.Axes) != 1 || len(full.Axes[0].Options) != 1 || full.Axes[0].Options[0].ID != optA.ID {
		t.Fatalf("axes options leaked: %+v", full.Axes)
	}
}
