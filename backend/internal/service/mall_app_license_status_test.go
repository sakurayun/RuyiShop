package service

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// LicenseStatus 走真实 SQL（订单快照 UNION、分类校验），和 currency_test 一样需要 Postgres；
// 没有 POSTGRES_TEST_DSN 就跳过。
//
// 例：POSTGRES_TEST_DSN="host=localhost user=postgres password=postgres dbname=pointshop_test sslmode=disable"
func newLicenseTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := db.AutoMigrate(
		&model.ProductCategory{}, &model.Product{}, &model.Sku{},
		&model.Order{}, &model.OrderItem{}, &model.ProductAppLicense{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// mkAppProduct 建一个「应用程序」分类下的商品，并返回它。
func mkAppProduct(t *testing.T, db *gorm.DB, code string) model.Product {
	t.Helper()
	var cat model.ProductCategory
	if err := db.Where("code = ?", ReservedApplicationCategoryCode).First(&cat).Error; err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("category: %v", err)
		}
		cat = model.ProductCategory{Code: ReservedApplicationCategoryCode, Name: "应用程序"}
		if err := db.Create(&cat).Error; err != nil {
			t.Fatalf("create category: %v", err)
		}
	}
	prod := model.Product{
		Code: code, Name: code, CategoryID: &cat.ID,
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed,
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatalf("create product: %v", err)
	}
	return prod
}

// mkPaidOrder 造一单已付款、带时长快照的订单，返回订单与许可证 token。
func mkPaidOrder(t *testing.T, db *gorm.DB, prod model.Product, userID uint, validity time.Duration) string {
	t.Helper()
	paid := time.Now().Add(-time.Hour)
	order := model.Order{
		Code: "T" + time.Now().Format("20060102150405.000000"), ProductID: prod.ID,
		BuyerUserID: userID, Status: model.OrderStatusCompleted,
		PlacedAt: paid, PaidAt: &paid,
		// 金额列是 numeric，空串进不去（建表时没有默认值的库会直接报 22P02）
		CurrencyCode: "CNY", Subtotal: "0", AddonAmount: "0", TotalAmount: "0",
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}
	sku := model.Sku{ProductID: prod.ID, Code: order.Code + "-sku"}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatalf("create sku: %v", err)
	}
	item := model.OrderItem{
		OrderID: order.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: prod.Name, Qty: 1,
		UnitBasePrice: "0", UnitPriceFinal: "0", LineTotal: "0",
		PluginLicensePermanent: false,
		PluginValiditySeconds:  int64(validity / time.Second),
	}
	if err := db.Create(&item).Error; err != nil {
		t.Fatalf("create order item: %v", err)
	}
	lic := model.ProductAppLicense{
		ProductID: prod.ID, UserID: userID, OrderID: order.ID,
		Token: model.AppLicenseTokenPrefix + order.Code,
	}
	if err := db.Create(&lic).Error; err != nil {
		t.Fatalf("create license: %v", err)
	}
	return lic.Token
}

// 兑换码（psapp_）能查到自己的授权期限；吊销后立刻失效。
func TestLicenseStatusByToken(t *testing.T) {
	db := newLicenseTestDB(t)
	svc := NewMallApp(db, nil, nil)
	ctx := context.Background()
	prod := mkAppProduct(t, db, "test-app-"+time.Now().Format("150405.000"))
	token := mkPaidOrder(t, db, prod, 4242, 30*24*time.Hour)

	view, err := svc.LicenseStatus(ctx, prod.Code, 0, token, "https://shop.example")
	if err != nil {
		t.Fatalf("by token: %v", err)
	}
	if !view.Purchased || !view.Active || view.Status != AppLicenseStatusActive {
		t.Fatalf("%+v", view)
	}
	if view.ExpiresAt == nil || !view.ExpiresAt.After(time.Now()) {
		t.Fatalf("expires=%v", view.ExpiresAt)
	}
	if view.UpdateEndpoint == "" {
		t.Fatalf("应带上更新接口模板: %+v", view)
	}

	// 同一份数据用 userID 查，结果应当一致
	byUser, err := svc.LicenseStatus(ctx, prod.Code, 4242, "", "")
	if err != nil {
		t.Fatalf("by user: %v", err)
	}
	if byUser.Active != view.Active || byUser.OrderCode != view.OrderCode {
		t.Fatalf("%+v vs %+v", byUser, view)
	}

	// 吊销后不再认这张票
	now := time.Now()
	if err := db.Model(&model.ProductAppLicense{}).
		Where("token = ?", token).Update("revoked_at", &now).Error; err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := svc.LicenseStatus(ctx, prod.Code, 0, token, ""); !errors.Is(err, ErrAppLicenseRequired) {
		t.Fatalf("吊销后应当拒绝: %v", err)
	}
}

// 别家商品的兑换码不能查本商品；过期订单照实返回 expired 而不是报错。
func TestLicenseStatusWrongProductAndExpired(t *testing.T) {
	db := newLicenseTestDB(t)
	svc := NewMallApp(db, nil, nil)
	ctx := context.Background()
	stamp := time.Now().Format("150405.000")
	a := mkAppProduct(t, db, "app-a-"+stamp)
	b := mkAppProduct(t, db, "app-b-"+stamp)
	tokenA := mkPaidOrder(t, db, a, 777, 30*24*time.Hour)

	if _, err := svc.LicenseStatus(ctx, b.Code, 0, tokenA, ""); !errors.Is(err, ErrAppNotPurchased) {
		t.Fatalf("跨商品应当拒绝: %v", err)
	}

	// 1 秒有效期、1 小时前付款 → 已过期
	mkPaidOrder(t, db, b, 778, time.Second)
	view, err := svc.LicenseStatus(ctx, b.Code, 778, "", "")
	if err != nil {
		t.Fatalf("expired: %v", err)
	}
	if !view.Purchased || view.Active || view.Status != AppLicenseStatusExpired {
		t.Fatalf("%+v", view)
	}

	// 没有任何凭据
	if _, err := svc.LicenseStatus(ctx, a.Code, 0, "", ""); !errors.Is(err, ErrAppLicenseRequired) {
		t.Fatalf("无凭据应当 401: %v", err)
	}
}
