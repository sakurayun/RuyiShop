package service

import (
	"os"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestUniquePositiveIDs(t *testing.T) {
	got := uniquePositiveIDs([]uint{0, 3, 1, 3, 1, 0})
	if len(got) != 2 || got[0] != 3 || got[1] != 1 {
		t.Fatalf("got %#v", got)
	}
	if uniquePositiveIDs(nil) != nil {
		t.Fatal("nil")
	}
}

func TestDecodeJSONStrings(t *testing.T) {
	if got := decodeJSONStrings(""); got != nil {
		t.Fatalf("empty: %#v", got)
	}
	if got := decodeJSONStrings("[]"); len(got) != 0 {
		t.Fatalf("array: %#v", got)
	}
	got := decodeJSONStrings(`["a","b"]`)
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("got %#v", got)
	}
}

func TestHashAddonComboStable(t *testing.T) {
	a := hashAddonCombo(normalizeAddonCodes([]string{"b", "a"}))
	b := hashAddonCombo(normalizeAddonCodes([]string{"a", "b"}))
	if a != b || a == "" {
		t.Fatalf("%s vs %s", a, b)
	}
}

func newCartDB(t *testing.T) *gorm.DB {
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
		&model.CartItem{}, &model.SkuPrice{}, &model.Sku{},
		&model.Product{}, &model.Merchant{}, &model.Currency{},
		&model.ProductMedia{},
		&model.PaymentGateway{}, &model.MerchantPaymentConfig{},
	}
	if err := db.Migrator().DropTable(tables...); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestCartListPreservesOfflinePayChannel(t *testing.T) {
	db := newCartDB(t)
	m := model.Merchant{Code: "cart-m", Name: "店"}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "cart-p", Name: "商品",
		ProductType: model.ProductTypePhysical, Status: model.ProductStatusListed,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	item := model.CartItem{
		UserID: 7, MerchantID: m.ID, ProductID: prod.ID, ProductCode: prod.Code,
		SkuID: 99, SkuCode: "sku-off", ProductName: prod.Name, Qty: 2,
		CurrencyID: 3, CurrencyCode: "points", PayChannel: model.PayChannelOffline,
		UnitPriceSnapshot: "10.00", LineTotalSnapshot: "20.00",
		AddonOptionCodes: "[]", AddonLabels: "[]", AddonComboHash: "empty",
	}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}

	rows, err := NewCart(db, nil).List(7)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("len=%d", len(rows))
	}
	if rows[0].PayChannel != model.PayChannelOffline {
		t.Fatalf("pay_channel dropped: %+v", rows[0].CartItem)
	}
	if rows[0].ProductType != model.ProductTypePhysical {
		t.Fatalf("product_type: %q", rows[0].ProductType)
	}
}

func newCartPayDB(t *testing.T) *gorm.DB {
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
		&model.CartItem{}, &model.SkuPrice{}, &model.Sku{},
		&model.Product{}, &model.Merchant{}, &model.Currency{},
		&model.OfflineTradePhrase{},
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

func seedCartPayFixture(t *testing.T, db *gorm.DB) (uid uint, sku model.Sku, points, cny model.Currency) {
	t.Helper()
	m := model.Merchant{Code: "cart-pay-m", Name: "店"}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	points = model.Currency{Code: "points", Name: "积分", DecimalPlaces: 0, IsEnabled: true, SortOrder: 1}
	cny = model.Currency{Code: "cny", Name: "人民币", DecimalPlaces: 2, IsEnabled: true, SortOrder: 2}
	if err := db.Create(&points).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&cny).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "cart-pay-p", Name: "商品",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed,
		SpecSnapshot: "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	sku = model.Sku{
		ProductID: prod.ID, Code: "sku-cart-pay", ComboHash: "h",
		Status: model.SkuStatusActive, ExtraMeta: "{}", StockTotal: 20,
	}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SkuPrice{SkuID: sku.ID, CurrencyID: points.ID, Price: "10", IsEnabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SkuPrice{SkuID: sku.ID, CurrencyID: cny.ID, Price: "20", IsEnabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	offline := NewOfflineTrade(db)
	view, err := offline.SetSkuOffline(prod.ID, sku.ID, SkuOfflineTradeInput{
		Enabled: true, CurrencyCode: "points",
		NewPhrase: &OfflinePhraseInput{Body: "请加微信 cart"},
	})
	if err != nil || !view.OfflineEnabled {
		t.Fatalf("enable offline: %+v %v", view, err)
	}
	if err := db.First(&sku, sku.ID).Error; err != nil {
		t.Fatal(err)
	}
	return 11, sku, points, cny
}

func TestCartListExposesPaymentOptions(t *testing.T) {
	db := newCartPayDB(t)
	uid, sku, points, _ := seedCartPayFixture(t, db)
	var prod model.Product
	if err := db.First(&prod, sku.ProductID).Error; err != nil {
		t.Fatal(err)
	}
	item := model.CartItem{
		UserID: uid, MerchantID: prod.MerchantID, ProductID: prod.ID,
		ProductCode: prod.Code, SkuID: sku.ID, SkuCode: sku.Code,
		ProductName: prod.Name, Qty: 1, CurrencyID: points.ID, CurrencyCode: points.Code,
		PayChannel: model.PayChannelWallet, UnitPriceSnapshot: "10.00", LineTotalSnapshot: "10.00",
		AddonOptionCodes: "[]", AddonLabels: "[]", AddonComboHash: hashAddonCombo(nil),
	}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}

	rows, err := NewCart(db, NewMallPricing(db)).List(uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("len=%d", len(rows))
	}
	got := rows[0]
	if !got.OfflineEnabled || got.OfflineCurrencyCode != points.Code {
		t.Fatalf("offline offer: enabled=%v code=%q", got.OfflineEnabled, got.OfflineCurrencyCode)
	}
	if len(got.AvailableCurrencyCodes) != 2 {
		t.Fatalf("currencies=%v", got.AvailableCurrencyCodes)
	}
}

func TestCartUpdateSwitchesToOfflineAndMergesWalletRow(t *testing.T) {
	db := newCartPayDB(t)
	uid, sku, points, cny := seedCartPayFixture(t, db)
	var prod model.Product
	if err := db.First(&prod, sku.ProductID).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewCart(db, NewMallPricing(db))
	walletPts, err := svc.Add(uid, AddCartInput{
		SkuCode: sku.Code, Qty: 1, CurrencyCode: points.Code, PayChannel: model.PayChannelWallet,
	})
	if err != nil {
		t.Fatal(err)
	}
	walletCny, err := svc.Add(uid, AddCartInput{
		SkuCode: sku.Code, Qty: 2, CurrencyCode: cny.Code, PayChannel: model.PayChannelWallet,
	})
	if err != nil {
		t.Fatal(err)
	}

	switched, err := svc.Update(uid, walletPts.ID, UpdateCartInput{
		CurrencyCode: points.Code, PayChannel: model.PayChannelOffline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if switched.PayChannel != model.PayChannelOffline || switched.CurrencyCode != points.Code {
		t.Fatalf("switched: %+v", switched)
	}

	merged, err := svc.Update(uid, walletCny.ID, UpdateCartInput{
		CurrencyCode: points.Code, PayChannel: model.PayChannelOffline,
	})
	if err != nil {
		t.Fatal(err)
	}
	if merged.ID != switched.ID {
		t.Fatalf("expected merge into %d got %d", switched.ID, merged.ID)
	}
	if merged.Qty != 3 {
		t.Fatalf("merged qty=%d", merged.Qty)
	}
	var n int64
	db.Model(&model.CartItem{}).Where("user_id = ?", uid).Count(&n)
	if n != 1 {
		t.Fatalf("remaining rows=%d", n)
	}
}
