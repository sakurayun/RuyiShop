package service

import (
	"fmt"
	"os"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/model"
)

// 订单列表的商品概要（item_*）与订单详情的买家概要（需要 POSTGRES_TEST_DSN；临时 schema）。

func newOrderSummaryDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	schema := fmt.Sprintf("order_summary_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if adminSQL, err := admin.DB(); err == nil {
			adminSQL.Close()
		}
	})
	tables := []any{
		&model.Merchant{}, &model.Product{}, &model.User{},
		&model.Order{}, &model.OrderItem{}, &model.OrderShipment{}, &model.OrderAddress{},
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestOrderListItemSummaryAndBuyer(t *testing.T) {
	db := newOrderSummaryDB(t)
	merchant := model.Merchant{Code: "sum", Name: "概要店"}
	buyer := model.User{Username: "buyer1", Nickname: "小明", Avatar: "/a.png", BiliUID: "12345", PasswordHash: "x"}
	for _, row := range []any{&merchant, &buyer} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	product := model.Product{MerchantID: merchant.ID, Code: "p1", Name: "当前商品名", CoverURL: "/cover.png"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	mkOrder := func(code string) model.Order {
		o := model.Order{
			Code: code, MerchantID: merchant.ID, ProductID: product.ID, BuyerUserID: buyer.ID,
			CurrencyID: 1, CurrencyCode: "CNY", Subtotal: "10", TotalAmount: "10",
			Status: "in_progress", PlacedAt: time.Now(),
		}
		if err := db.Create(&o).Error; err != nil {
			t.Fatal(err)
		}
		return o
	}
	one := mkOrder("O-ONE")
	multi := mkOrder("O-MULTI")
	empty := mkOrder("O-EMPTY")
	items := []model.OrderItem{
		{OrderID: one.ID, SkuID: 1, SkuCode: "s1", ProductName: "下单时的名字", SkuSpecText: "颜色：黑", Qty: 2,
			UnitBasePrice: "5", UnitAddonAmount: "0", UnitPriceFinal: "5", LineTotal: "10"},
		{OrderID: multi.ID, SkuID: 2, SkuCode: "s2", ProductName: "礼物 A", Qty: 1,
			UnitBasePrice: "5", UnitAddonAmount: "0", UnitPriceFinal: "5", LineTotal: "5"},
		{OrderID: multi.ID, SkuID: 3, SkuCode: "s3", ProductName: "礼物 B", Qty: 3,
			UnitBasePrice: "5", UnitAddonAmount: "0", UnitPriceFinal: "5", LineTotal: "15"},
	}
	if err := db.Create(&items).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewMallOrder(db, nil, nil)
	rows, total, err := svc.ListEnriched(OrderListInput{MerchantID: merchant.ID})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(rows) != 3 {
		t.Fatalf("total=%d rows=%d, want 3", total, len(rows))
	}
	byCode := map[string]OrderListRow{}
	for _, r := range rows {
		byCode[r.Code] = r
	}
	if r := byCode[one.Code]; r.ItemName != "下单时的名字" || r.ItemSpec != "颜色：黑" || r.ItemLines != 1 || r.ItemQty != 2 || r.ItemCoverURL != "/cover.png" {
		t.Errorf("single-item summary = %+v", r)
	}
	if r := byCode[multi.Code]; r.ItemName != "礼物 A" || r.ItemLines != 2 || r.ItemQty != 4 {
		t.Errorf("multi-item summary: name=%q lines=%d qty=%d", r.ItemName, r.ItemLines, r.ItemQty)
	}
	if r := byCode[empty.Code]; r.ItemName != "" || r.ItemLines != 0 || r.ItemQty != 0 {
		t.Errorf("order without items: name=%q lines=%d qty=%d", r.ItemName, r.ItemLines, r.ItemQty)
	}

	b, err := svc.BuyerSummary(buyer.ID)
	if err != nil || b == nil {
		t.Fatalf("BuyerSummary: %v %v", b, err)
	}
	if b.Nickname != "小明" || b.Username != "buyer1" || b.BiliUID != "12345" || b.Avatar != "/a.png" {
		t.Errorf("buyer = %+v", b)
	}
	if b, err := svc.BuyerSummary(buyer.ID + 999); err != nil || b != nil {
		t.Errorf("missing buyer: %v %v", b, err)
	}
}
