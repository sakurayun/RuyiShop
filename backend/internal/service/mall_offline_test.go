package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestNormalizePayChannel(t *testing.T) {
	got, err := NormalizePayChannel("")
	if err != nil || got != model.PayChannelWallet {
		t.Fatalf("empty: %q %v", got, err)
	}
	got, err = NormalizePayChannel("offline")
	if err != nil || got != model.PayChannelOffline {
		t.Fatalf("offline: %q %v", got, err)
	}
	if _, err := NormalizePayChannel("alipay"); err == nil {
		t.Fatal("expected invalid channel")
	}
}

func TestJoinPhraseSnapshots(t *testing.T) {
	got := joinPhraseSnapshots([]string{" 加微信 a ", "加微信 a", "支付宝 b"})
	want := "加微信 a\n\n支付宝 b"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func newOfflineDB(t *testing.T) *gorm.DB {
	useTempDatabase(t, "offline_payment")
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
		&model.CurrencyLedger{}, &model.CurrencyBalance{},
		&model.OrderItemAddon{}, &model.OrderItem{}, &model.Order{},
		&model.SkuPrice{}, &model.SkuOption{}, &model.Sku{},
		&model.Product{}, &model.Merchant{}, &model.Currency{},
		&model.ProductMedia{},
		&model.ProductAppLicense{}, &model.ProductAppEntitlementGrant{}, &model.ProductAppEntitlement{},
		&model.OfflineTradePhrase{}, &model.User{},
	}
	if err := db.Migrator().DropTable(tables...); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uk_offline_phrase_merchant_default ` +
		`ON offline_trade_phrases (merchant_id) WHERE is_default`).Error
	_ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_skuprice_sku_currency ON sku_prices (sku_id, currency_id)`).Error
	return db
}

func TestOfflinePhraseDefaultAndDeleteFallback(t *testing.T) {
	db := newOfflineDB(t)
	svc := NewOfflineTrade(db)
	m := model.Merchant{Code: "m1", Name: "店"}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	a, err := svc.CreatePhrase(m.ID, OfflinePhraseInput{Body: "加微信 aaa"})
	if err != nil || !a.IsDefault {
		t.Fatalf("first default: %+v %v", a, err)
	}
	b, err := svc.CreatePhrase(m.ID, OfflinePhraseInput{Body: "支付宝 bbb"})
	if err != nil || b.IsDefault {
		t.Fatalf("second not default: %+v %v", b, err)
	}
	yes := true
	b, err = svc.UpdatePhrase(m.ID, b.ID, OfflinePhraseInput{IsDefault: &yes})
	if err != nil || !b.IsDefault {
		t.Fatalf("switch default: %+v %v", b, err)
	}
	var a2 model.OfflineTradePhrase
	if err := db.First(&a2, a.ID).Error; err != nil || a2.IsDefault {
		t.Fatalf("old default cleared: %+v %v", a2, err)
	}
	if err := svc.DeletePhrase(m.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&a2, a.ID).Error; err != nil || !a2.IsDefault {
		t.Fatalf("fallback default: %+v %v", a2, err)
	}
}

func TestSetSkuOfflineRequiresPhraseAndCreateOrderSkipsSpend(t *testing.T) {
	db := newOfflineDB(t)
	offline := NewOfflineTrade(db)
	m := model.Merchant{Code: "m2", Name: "店2"}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	cur := model.Currency{Code: "points", Name: "积分", DecimalPlaces: 0, IsEnabled: true}
	if err := db.Create(&cur).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "p1", Name: "商品",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	sk := model.Sku{
		ProductID: prod.ID, Code: "sku-off-1", ComboHash: "h1",
		Status: model.SkuStatusActive, ExtraMeta: "{}", StockTotal: 10,
	}
	if err := db.Create(&sk).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SkuPrice{SkuID: sk.ID, CurrencyID: cur.ID, Price: "10", IsEnabled: true}).Error; err != nil {
		t.Fatal(err)
	}

	_, err := offline.SetSkuOffline(prod.ID, sk.ID, SkuOfflineTradeInput{
		Enabled: true, CurrencyCode: "points",
	})
	if err != ErrOfflineNoPhrase {
		t.Fatalf("enable without phrase: %v", err)
	}

	view, err := offline.SetSkuOffline(prod.ID, sk.ID, SkuOfflineTradeInput{
		Enabled: true, CurrencyCode: "points",
		NewPhrase: &OfflinePhraseInput{Body: "请加微信 test"},
	})
	if err != nil || !view.OfflineEnabled {
		t.Fatalf("enable with new phrase: %+v %v", view, err)
	}

	buyer := model.User{Username: "buyer-off", Email: "off@example.com", PasswordHash: "x"}
	if err := db.Create(&buyer).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.CurrencyBalance{
		UserID: buyer.ID, CurrencyID: cur.ID, Balance: "100", Frozen: "0",
	}).Error; err != nil {
		t.Fatal(err)
	}

	pricing := NewMallPricing(db)
	currency := NewCurrency(db)
	orders := NewMallOrder(db, pricing, currency)
	order, _, err := orders.Create(context.Background(), buyer.ID, CreateOrderInput{
		SkuCode: sk.Code, Qty: 1, CurrencyCode: "points", PayChannel: model.PayChannelOffline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if order.Status != model.OrderStatusPendingPay || order.PaidAt != nil {
		t.Fatalf("offline order state: %+v", order)
	}
	if order.PayChannel != model.PayChannelOffline || order.OfflinePhraseSnapshot != "请加微信 test" {
		t.Fatalf("snapshot: %+v", order)
	}
	var n int64
	db.Model(&model.CurrencyLedger{}).Where("user_id = ?", buyer.ID).Count(&n)
	if n != 0 {
		t.Fatalf("ledger rows %d", n)
	}
	var bal model.CurrencyBalance
	if err := db.Where("user_id = ?", buyer.ID).First(&bal).Error; err != nil {
		t.Fatal(err)
	}
	if !decimal.RequireFromString(bal.Balance).Equal(decimal.NewFromInt(100)) {
		t.Fatalf("balance changed: %s", bal.Balance)
	}

	enableTestMerchantPayment(t, db, m.ID)
	batch, _, err := orders.CreateBatch(context.Background(), buyer.ID, BatchOrderInput{
		Items:        []BatchOrderItem{{SkuCode: sk.Code, Qty: 1}},
		CurrencyCode: "points",
		PayChannel:   model.PayChannelOffline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if batch.PayChannel != model.PayChannelOffline || batch.Status != model.OrderStatusPendingPay {
		t.Fatalf("batch offline: %+v", batch)
	}
	db.Model(&model.CurrencyLedger{}).Where("user_id = ?", buyer.ID).Count(&n)
	if n != 0 {
		t.Fatalf("batch ledger rows %d", n)
	}
	if err := db.Where("user_id = ?", buyer.ID).First(&bal).Error; err != nil {
		t.Fatal(err)
	}
	if !decimal.RequireFromString(bal.Balance).Equal(decimal.NewFromInt(100)) {
		t.Fatalf("batch balance changed: %s", bal.Balance)
	}

	updated, err := orders.AdminSetStatus(context.Background(), order.Code, model.OrderStatusCompleted)
	if err != nil {
		t.Fatal(err)
	}
	if updated.PaidAt == nil {
		t.Fatal("expected paid_at after confirm")
	}

	order2, _, err := orders.Create(context.Background(), buyer.ID, CreateOrderInput{
		SkuCode: sk.Code, Qty: 1, CurrencyCode: "points", PayChannel: model.PayChannelOffline,
	})
	if err != nil {
		t.Fatal(err)
	}
	var skuAfter model.Sku
	if err := db.First(&skuAfter, sk.ID).Error; err != nil {
		t.Fatal(err)
	}
	reserved := skuAfter.StockReserved
	if _, err := orders.AdminSetStatus(context.Background(), order2.Code, model.OrderStatusClosed); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&skuAfter, sk.ID).Error; err != nil {
		t.Fatal(err)
	}
	if skuAfter.StockReserved != reserved-1 {
		t.Fatalf("stock not released: before %d after %d", reserved, skuAfter.StockReserved)
	}
	_ = time.Now
}
