package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 专用DSN加随机schema，测试不会改动现有业务表。
func workshopTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_WORKSHOP_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_WORKSHOP_TEST_DSN unset")
	}
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("workshop_test_%d", time.Now().UnixNano())
	if err := root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		sqlDB.Close()
		root.Exec("DROP SCHEMA " + schema + " CASCADE")
		rootSQL, _ := root.DB()
		rootSQL.Close()
	})
	if err := db.AutoMigrate(&model.Merchant{}, &model.MerchantMember{}, &model.Product{}, &model.ProductAttachment{}, &model.Sku{}, &model.SkuOption{}, &model.SpecAxis{}, &model.SpecOption{}, &model.Order{}, &model.OrderItem{}, &model.OrderItemAddon{}, &model.OrderAddress{}, &model.UserAddress{}, &model.FormSchema{}, &model.FormField{}, &model.FormAttachment{}, &model.OrderFormEntry{}, &model.OrderFormSubmission{}, &model.BiliWorkshopAccount{}, &model.BiliWorkshopQR{}, &model.BiliWorkshopBinding{}, &model.BiliWorkshopRedemption{}, &model.CurrencyLedger{}, &model.CurrencyBalance{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	return db
}
func workshopFixture(t *testing.T) (*BiliWorkshopService, *model.Product, *model.Sku, *atomic.Int64) {
	t.Helper()
	db := workshopTestDB(t)
	m := model.Merchant{Code: "workshop", Name: "测试店", IsEnabled: true}
	mustWorkshopCreate(t, db, &m)
	p := model.Product{MerchantID: m.ID, Code: "workshop-product", Name: "测试商品", Status: model.ProductStatusListed, ProductType: model.ProductTypeVirtual}
	mustWorkshopCreate(t, db, &p)
	sku := model.Sku{ProductID: p.ID, Code: "workshop-sku", Status: model.SkuStatusActive, StockTotal: 20}
	mustWorkshopCreate(t, db, &sku)
	mustWorkshopCreate(t, db, &model.MerchantMember{MerchantID: m.ID, UserID: 10, Role: model.MerchantRoleOwner})
	mustWorkshopCreate(t, db, &model.MerchantMember{MerchantID: m.ID, UserID: 11, Role: model.MerchantRoleAdmin})
	acc := model.BiliWorkshopAccount{MerchantID: m.ID, BiliUID: "100", ShopID: "200", Cookie: "SESSDATA=test"}
	mustWorkshopCreate(t, db, &acc)
	// 绑定按 account_id 挂到店铺账号（逐店查单只看这些账号）。
	mustWorkshopCreate(t, db, &model.BiliWorkshopBinding{AccountID: acc.ID, MerchantID: m.ID, ShopID: "200", ProductID: p.ID, SkuID: sku.ID, ItemID: "300", ExternalSkuID: "400"})
	calls := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/mall-merchant-order/merchant/order/list" || r.Method != "POST" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		cookie, err := r.Cookie("SESSDATA")
		if err != nil || cookie.Value != "test" {
			t.Error("missing account cookie")
		}
		var body struct {
			OrderID string `json:"orderId"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid query")
		}
		fmt.Fprintf(w, `{"success":true,"code":0,"data":{"orderBasicVOList":[{"orderId":%q,"payTime":1782041935000,"realPay":100,"statusCode":5,"status":"已完成","orderSkus":[{"itemsId":"300","skuId":"400","skuNum":2,"refundStatusCode":0,"refundStatus":"-","refundId":null}]}]}}`, body.OrderID)
	}))
	t.Cleanup(server.Close)
	orders := NewMallOrder(db, nil, nil)
	orders.AttachAddresses(NewUserAddress(db, nil))
	orders.AttachOrderForms(NewOrderForm(db, NewFormSchema(db)))
	svc := NewBiliWorkshop(db, orders, nil)
	svc.client.shopURL = server.URL
	return svc, &p, &sku, calls
}
func mustWorkshopCreate(t *testing.T, db *gorm.DB, row any) {
	t.Helper()
	if err := db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
}
func countWorkshop(t *testing.T, db *gorm.DB, row any, want int64) {
	t.Helper()
	var n int64
	if err := db.Model(row).Count(&n).Error; err != nil || n != want {
		t.Fatalf("%T count=%d want=%d err=%v", row, n, want, err)
	}
}

func TestWorkshopRedeemConcurrent(t *testing.T) {
	s, p, sku, calls := workshopFixture(t)
	const id = "1234567890123456789012345"
	var wg sync.WaitGroup
	codes := make(chan string, 8)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, err := s.Redeem(context.Background(), 20, p.Code, WorkshopRedeemInput{OrderID: id})
			if err != nil {
				errs <- err
				return
			}
			codes <- o.Code
		}()
	}
	wg.Wait()
	close(errs)
	close(codes)
	for err := range errs {
		t.Error(err)
	}
	first := ""
	for code := range codes {
		if first != "" && first != code {
			t.Fatal("duplicate orders")
		}
		first = code
	}
	countWorkshop(t, s.db, &model.Order{}, 1)
	countWorkshop(t, s.db, &model.BiliWorkshopRedemption{}, 1)
	var redemption model.BiliWorkshopRedemption
	if err := s.db.First(&redemption).Error; err != nil || redemption.PurchasedAt == nil || redemption.PurchasedAt.Unix() != 1782041935 {
		t.Fatalf("purchase time was not saved with redemption: %+v %v", redemption, err)
	}
	countWorkshop(t, s.db, &model.CurrencyLedger{}, 0)
	s.db.First(sku, sku.ID)
	// 工坊已完成订单直接消耗库存，不占普通待支付订单的预留量。
	if sku.StockReserved != 0 || sku.StockTotal != 18 {
		t.Fatalf("reserved=%d total=%d", sku.StockReserved, sku.StockTotal)
	}
	before := calls.Load()
	if _, err := s.Redeem(context.Background(), 21, p.Code, WorkshopRedeemInput{OrderID: id}); err == nil {
		t.Fatal("other buyer redeemed")
	}
	if calls.Load() != before {
		t.Fatal("repeated claim queried provider")
	}
	var order model.Order
	s.db.First(&order)
	if order.Source != "bili_workshop" || order.TotalAmount != "0.00" || order.Status != model.OrderStatusCompleted {
		t.Fatalf("bad order %+v", order)
	}
}
func TestWorkshopStockRollback(t *testing.T) {
	s, p, sku, _ := workshopFixture(t)
	s.db.Model(sku).Update("stock_total", 1)
	in := WorkshopRedeemInput{OrderID: "123"}
	if _, err := s.Redeem(context.Background(), 20, p.Code, in); err == nil {
		t.Fatal("insufficient stock accepted")
	}
	countWorkshop(t, s.db, &model.Order{}, 0)
	countWorkshop(t, s.db, &model.BiliWorkshopRedemption{}, 0)
	s.db.Model(sku).Update("stock_total", 5)
	if _, err := s.Redeem(context.Background(), 20, p.Code, in); err != nil {
		t.Fatal(err)
	}
}
func TestWorkshopPhysicalAddressAndForms(t *testing.T) {
	s, p, sku, _ := workshopFixture(t)
	s.db.Model(p).Update("product_type", model.ProductTypePhysical)
	mustWorkshopCreate(t, s.db, &model.FormSchema{SubjectType: model.FormSubjectSku, SubjectID: sku.ID, Title: "交付问卷", IsRequired: true, IsEnabled: true})
	address := model.UserAddress{UserID: 20, RecipientName: "测试", Phone: "13800000000", Province: "浙江", City: "杭州", Detail: "测试地址"}
	mustWorkshopCreate(t, s.db, &address)
	in := WorkshopRedeemInput{OrderID: "124", AddressID: address.ID}
	if _, err := s.Redeem(context.Background(), 21, p.Code, in); err == nil {
		t.Fatal("foreign address accepted")
	}
	countWorkshop(t, s.db, &model.Order{}, 0)
	order, err := s.Redeem(context.Background(), 20, p.Code, in)
	if err != nil {
		t.Fatal(err)
	}
	if order.Status != model.OrderStatusPendingForm {
		t.Fatalf("status=%s", order.Status)
	}
	countWorkshop(t, s.db, &model.OrderAddress{}, 1)
	countWorkshop(t, s.db, &model.OrderFormEntry{}, 2)
	var a model.OrderAddress
	s.db.First(&a)
	if a.RecipientName != "测试" {
		t.Fatal("missing address snapshot")
	}
}
func TestWorkshopBindingScope(t *testing.T) {
	s, p, sku, _ := workshopFixture(t)
	if s.RequireOwner(10, p.MerchantID) != nil || s.RequireOwner(11, p.MerchantID) == nil || s.RequireOwner(10, 999) == nil {
		t.Fatal("owner scope")
	}
	other := model.Product{MerchantID: 999, Code: "foreign", Name: "foreign"}
	mustWorkshopCreate(t, s.db, &other)
	foreign := model.Sku{ProductID: other.ID, Code: "foreign"}
	mustWorkshopCreate(t, s.db, &foreign)
	if err := s.Bind(context.Background(), p.ID, WorkshopBindingInput{SkuID: foreign.ID, ItemID: "300", ExternalSkuID: "400"}); err == nil {
		t.Fatal("foreign sku accepted")
	}
	if err := s.Bind(context.Background(), p.ID, WorkshopBindingInput{SkuID: sku.ID, ItemID: "301", ExternalSkuID: "401"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Redeem(context.Background(), 20, p.Code, WorkshopRedeemInput{OrderID: "125"}); err == nil {
		t.Fatal("mismatched product accepted")
	}
	countWorkshop(t, s.db, &model.Order{}, 0)
	s.db.Model(&model.BiliWorkshopAccount{}).Where("merchant_id = ?", p.MerchantID).Update("shop_id", "201")
	available, err := s.Availability(p.Code)
	if err != nil || available.Enabled {
		t.Fatalf("old binding active: %+v %v", available, err)
	}
}

func TestWorkshopQRSessionScopeAndExpiry(t *testing.T) {
	s, p, _, _ := workshopFixture(t)
	qr := model.BiliWorkshopQR{MerchantID: p.MerchantID, UserID: 10, Key: "local", ExpiresAt: time.Now().Add(-time.Second)}
	mustWorkshopCreate(t, s.db, &qr)
	if _, err := s.PollQR(context.Background(), 11, p.MerchantID, "local"); err == nil {
		t.Fatal("foreign operator accepted")
	}
	view, err := s.PollQR(context.Background(), 10, p.MerchantID, "local")
	if err != nil || view.Status != "expired" {
		t.Fatalf("expiry %v %v", view, err)
	}
	if err := s.SelectShop(context.Background(), 10, p.MerchantID, "local", "200"); err == nil {
		t.Fatal("expired QR selected")
	}
	if err := s.Disconnect(context.Background(), p.MerchantID); err != nil {
		t.Fatal(err)
	}
	account, err := s.Account(p.MerchantID)
	if err != nil || account.Cookie != "" {
		t.Fatal("disconnect kept session")
	}
	if _, err := s.connected(p.MerchantID); err == nil {
		t.Fatal("disconnected account still usable")
	}
	countWorkshop(t, s.db, &model.BiliWorkshopQR{}, 0)
	countWorkshop(t, s.db, &model.BiliWorkshopBinding{}, 1)
}

func TestWorkshopOrdinaryOrderRegression(t *testing.T) {
	s, _, sku, _ := workshopFixture(t)
	if err := s.db.AutoMigrate(&model.Currency{}, &model.SkuPrice{}); err != nil {
		t.Fatal(err)
	}
	cur := model.Currency{Code: "POINTS", Name: "积分", IsEnabled: true}
	mustWorkshopCreate(t, s.db, &cur)
	mustWorkshopCreate(t, s.db, &model.SkuPrice{SkuID: sku.ID, CurrencyID: cur.ID, Price: "0", IsEnabled: true})
	orders := NewMallOrder(s.db, NewMallPricing(s.db), nil)
	orders.AttachOrderForms(s.orders.forms)
	order, _, err := orders.Create(context.Background(), 20, CreateOrderInput{SkuCode: sku.Code, Qty: 1, CurrencyCode: "POINTS"})
	if err != nil {
		t.Fatal(err)
	}
	if order.Source != "" || order.CurrencyID != cur.ID || order.CurrencyCode != "POINTS" || order.Status != model.OrderStatusCompleted {
		t.Fatalf("ordinary order changed %+v", order)
	}
	countWorkshop(t, s.db, &model.BiliWorkshopRedemption{}, 0)
	countWorkshop(t, s.db, &model.Order{}, 1)
}

func TestWorkshopRedemptionRecords(t *testing.T) {
	s, p, _, _ := workshopFixture(t)
	mustWorkshopCreate(t, s.db, &model.User{Base: model.Base{ID: 20}, Username: "alice", Email: "alice@example.com", Nickname: "爱丽丝", PasswordHash: "x"})
	for _, r := range []struct {
		user uint
		id   string
	}{{20, "900001"}, {20, "900002"}, {21, "900003"}} {
		if _, err := s.Redeem(context.Background(), r.user, p.Code, WorkshopRedeemInput{OrderID: r.id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Redeem(context.Background(), 21, p.Code, WorkshopRedeemInput{OrderID: "900001"}); err == nil {
		t.Fatal("order id reused by another buyer")
	}
	mine, total, err := s.Redemptions(WorkshopRedemptionFilter{BuyerUserID: 20})
	if err != nil || total != 2 || len(mine) != 2 {
		t.Fatalf("mine total=%d len=%d err=%v", total, len(mine), err)
	}
	if mine[0].ExternalOrderID != "900002" || mine[0].OrderCode == "" || mine[0].ProductName != p.Name || mine[0].BuyerUsername != "" {
		t.Fatalf("bad buyer view %+v", mine[0])
	}
	all, total, err := s.Redemptions(WorkshopRedemptionFilter{MerchantID: p.MerchantID})
	if err != nil || total != 3 || len(all) != 3 {
		t.Fatalf("merchant total=%d err=%v", total, err)
	}
	hit, total, err := s.Redemptions(WorkshopRedemptionFilter{MerchantID: p.MerchantID, Keyword: "爱丽"})
	if err != nil || total != 2 || hit[0].BuyerUsername != "alice" {
		t.Fatalf("keyword total=%d rows=%+v err=%v", total, hit, err)
	}
	if _, total, _ := s.Redemptions(WorkshopRedemptionFilter{MerchantID: p.MerchantID, Keyword: "900003"}); total != 1 {
		t.Fatalf("order id search total=%d", total)
	}
	if _, _, err := s.Redemptions(WorkshopRedemptionFilter{}); err == nil {
		t.Fatal("unscoped query allowed")
	}
}
