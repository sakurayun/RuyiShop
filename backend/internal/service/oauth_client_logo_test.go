package service

import (
	"os"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// clientLogo 走的是真实的 SQL（多表回退 + 排序表达式），和 currency_test 一样需要
// Postgres；没有 POSTGRES_TEST_DSN 就跳过。
//
// 例：POSTGRES_TEST_DSN="host=localhost user=postgres password=postgres dbname=pointshop_test sslmode=disable"
func newLogoTestDB(t *testing.T) *gorm.DB {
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
		&model.Merchant{}, &model.Product{}, &model.ProductMedia{}, &model.OAuthClient{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// 同意页那张图按「离商品最近」的顺序回退：商品封面 → 商品图 → 店铺 logo → 客户端自带。
func TestClientLogoFallsBackToProductCover(t *testing.T) {
	db := newLogoTestDB(t)
	svc := NewOAuth(db, config.OAuth{})
	stamp := time.Now().Format("150405.000")

	merchant := model.Merchant{Code: "m-" + stamp, Name: "店", LogoURL: "/api/v1/files/shoplogo"}
	if err := db.Create(&merchant).Error; err != nil {
		t.Fatalf("merchant: %v", err)
	}
	prod := model.Product{
		MerchantID: merchant.ID, Code: "p-" + stamp, Name: "应用",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed,
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatalf("product: %v", err)
	}
	pid := prod.ID
	client := model.OAuthClient{
		ClientID: "psc_" + stamp, Name: "应用", IsPublic: true,
		ProductID: &pid, Status: model.OAuthClientEnabled,
		LogoURL: "/api/v1/files/clientlogo",
	}
	if err := db.Create(&client).Error; err != nil {
		t.Fatalf("client: %v", err)
	}

	// 别的用例可能 drop 过表让 id 重排，先把这个商品名下的旧图清掉再测回退
	if err := db.Where("product_id = ?", prod.ID).Delete(&model.ProductMedia{}).Error; err != nil {
		t.Fatalf("clean media: %v", err)
	}

	// 1. 商品什么图都没有 → 用店铺 logo
	if got := svc.clientLogo(&client); got != "/api/v1/files/shoplogo" {
		t.Fatalf("店铺 logo 兜底: %q", got)
	}

	// 2. 有画廊图和封面图 → 封面图优先于画廊图
	for _, m := range []model.ProductMedia{
		{ProductID: prod.ID, Kind: model.MediaKindGallery, Scope: model.MediaScopeProduct,
			URL: "/api/v1/files/gallery", SortOrder: 0},
		{ProductID: prod.ID, Kind: model.MediaKindCover, Scope: model.MediaScopeProduct,
			URL: "/api/v1/files/media-cover", SortOrder: 9},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatalf("media: %v", err)
		}
	}
	if got := svc.clientLogo(&client); got != "/api/v1/files/media-cover" {
		t.Fatalf("封面类商品图应当排在画廊图前面: %q", got)
	}

	// 3. 设了商品封面 → 封面最优先
	if err := db.Model(&model.Product{}).Where("id = ?", prod.ID).
		Update("cover_url", "/api/v1/files/cover").Error; err != nil {
		t.Fatalf("set cover: %v", err)
	}
	if got := svc.clientLogo(&client); got != "/api/v1/files/cover" {
		t.Fatalf("商品封面优先: %q", got)
	}

	// 4. 没绑商品 → 回落到客户端自己的 logo
	unbound := client
	unbound.ProductID = nil
	if got := svc.clientLogo(&unbound); got != "/api/v1/files/clientlogo" {
		t.Fatalf("未绑定商品时用客户端自带 logo: %q", got)
	}

	// 5. 什么都没有 → 空串，前端显示首字母
	bare := model.OAuthClient{ClientID: "psc_bare", Name: "x"}
	if got := svc.clientLogo(&bare); got != "" {
		t.Fatalf("无图时应当返回空串: %q", got)
	}
	if got := svc.clientLogo(nil); got != "" {
		t.Fatalf("nil client: %q", got)
	}
}
