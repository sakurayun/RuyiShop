package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func onlineFixture(t *testing.T) (*limitFixture, *OnlinePaymentService, uint, model.PaymentGateway, []uint) {
	t.Helper()
	f := newLimitFixture(t)
	for _, m := range []any{&model.PaymentGateway{}, &model.MerchantPaymentConfig{}, &model.OnlinePayment{}, &model.PaymentAllocation{}, &model.OrderPaymentEvent{}, &model.FormSchema{}, &model.FormField{}, &model.OrderFormEntry{}, &model.OrderFormSubmission{}, &model.ProductAppLicense{}, &model.ProductAppEntitlementGrant{}, &model.ProductAppEntitlement{}} {
		if err := f.db.AutoMigrate(m); err != nil {
			t.Fatal(err)
		}
	}
	s := NewOnlinePayment(f.db, f.orders)
	u := f.buyer(t, "online-buyer", "0")
	g, err := s.SaveGateway(0, GatewayInput{Name: "测试网关", BaseURL: "https://pay.test", PID: "1001", Key: "test-key", PayTypes: "alipay,wxpay", SiteURL: "https://shop.test", IsEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	ids := []uint{}
	for i := 0; i < 2; i++ {
		if i > 0 {
			f.merchant = model.Merchant{Code: "second", Name: "第二家店"}
			if err := f.db.Create(&f.merchant).Error; err != nil {
				t.Fatal(err)
			}
		}
		_, skus := f.product(t, fmt.Sprintf("online-%d", i), model.Product{}, "12.30")
		if err := s.AuthorizeMerchant(f.merchant.ID, true); err != nil {
			t.Fatal(err)
		}
		if err := s.ConfigureMerchant(f.merchant.ID, true, []uint{g.ID}); err != nil {
			t.Fatal(err)
		}
		item, err := f.cart.Add(u, AddCartInput{SkuCode: skus[0].Code, Qty: i + 1, CurrencyCode: "CNY"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, item.ID)
	}
	return f, s, u, *g, ids
}

func onlineNotify(p *OnlinePaymentView) url.Values {
	v := url.Values{"pid": {p.GatewayPID}, "type": {p.PayType}, "out_trade_no": {p.Code}, "money": {p.Amount}, "trade_no": {"TRADE-001"}, "trade_status": {"TRADE_SUCCESS"}, "sign_type": {"MD5"}}
	v.Set("sign", epaySign(v, p.GatewayKey))
	return v
}

func TestOnlineCheckoutSettlementAndIdempotency(t *testing.T) {
	f, s, uid, g, ids := onlineFixture(t)
	in := OnlineCheckoutInput{ItemIDs: ids, GatewayID: g.ID, PayType: "alipay", RequestID: "checkout-unique-1"}
	p, err := s.Create(context.Background(), uid, in)
	if err != nil {
		t.Fatal(err)
	}
	if p.Amount != "36.90" || len(p.Allocations) != 2 || p.Status != "pending" || p.PayURL == "" {
		t.Fatalf("payment: %+v", p)
	}
	for _, a := range p.Allocations {
		var o model.Order
		f.db.First(&o, a.OrderID)
		if o.PaidAt != nil || o.Status != model.OrderStatusPendingPay || o.PayChannel != model.PayChannelOnline {
			t.Fatalf("premature fulfillment: %+v", o)
		}
	}
	duplicate, err := s.Create(context.Background(), uid, in)
	if err != nil || duplicate.Code != p.Code {
		t.Fatalf("retry: %+v %v", duplicate, err)
	}
	bad := onlineNotify(p)
	bad.Set("money", "0.01")
	bad.Set("sign", epaySign(bad, p.GatewayKey))
	if s.Notify(context.Background(), bad) == nil {
		t.Fatal("accepted wrong amount")
	}
	var wg sync.WaitGroup
	failures := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); failures <- s.Notify(context.Background(), onlineNotify(p)) }()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	p, err = s.Get(context.Background(), uid, p.Code)
	if err != nil || p.Status != "paid" || p.PayURL != "" {
		t.Fatalf("paid: %+v %v", p, err)
	}
	for _, a := range p.Allocations {
		if a.Status != "payable" {
			t.Fatal(a.Status)
		}
		var o model.Order
		f.db.First(&o, a.OrderID)
		if o.PaidAt == nil || o.Status != model.OrderStatusCompleted {
			t.Fatalf("not fulfilled: %+v", o)
		}
	}
	var count int64
	f.db.Model(&model.OrderPaymentEvent{}).Where("kind = ?", "payment_paid").Count(&count)
	if count != 2 {
		t.Fatalf("duplicate settlement events: %d", count)
	}
	f.db.Model(&model.CurrencyLedger{}).Where("user_id = ?", uid).Count(&count)
	if count != 0 {
		t.Fatal("online payment debited wallet")
	}
	f.db.Model(&model.CartItem{}).Where("user_id = ?", uid).Count(&count)
	if count != 0 {
		t.Fatal("cart not cleared")
	}
	if _, err := s.Get(context.Background(), uid+1, p.Code); err == nil {
		t.Fatal("other buyer accessed payment")
	}
	if _, err := f.orders.AdminSetStatus(context.Background(), p.Allocations[0].OrderCode, model.OrderStatusClosed); err != nil {
		t.Fatal(err)
	}
	r, err := s.OrderRecord(p.Allocations[0].OrderID)
	if err != nil || r.Allocation.Status != "review" {
		t.Fatalf("close paid: %+v %v", r, err)
	}
}

func TestOnlineAuthorizationCurrencyAndRollback(t *testing.T) {
	f, s, uid, g, ids := onlineFixture(t)
	in := OnlineCheckoutInput{ItemIDs: ids, GatewayID: g.ID, PayType: "alipay", RequestID: "checkout-boundary"}
	mid := f.merchant.ID
	if err := s.AuthorizeMerchant(mid, false); err != nil {
		t.Fatal(err)
	}
	opts, err := s.AvailableGateways([]uint{mid})
	if err != nil || len(opts) != 0 {
		t.Fatalf("unauthorized leak: %+v %v", opts, err)
	}
	if err := s.ConfigureMerchant(mid, true, []uint{g.ID}); err == nil {
		t.Fatal("unauthorized shop configured itself")
	}
	if _, err := s.Create(context.Background(), uid, in); err == nil {
		t.Fatal("unauthorized checkout")
	}
	if err := s.AuthorizeMerchant(mid, true); err != nil {
		t.Fatal(err)
	}
	opts, err = s.AvailableGateways([]uint{mid})
	if err != nil || len(opts) != 0 {
		t.Fatal("authorization alone enabled payments")
	}
	if err := s.ConfigureMerchant(mid, true, []uint{g.ID}); err != nil {
		t.Fatal(err)
	}
	f.db.Model(&model.CartItem{}).Where("id = ?", ids[1]).Update("currency_code", "USD")
	if _, err := s.Create(context.Background(), uid, in); err != ErrOnlineCurrency {
		t.Fatalf("USD: %v", err)
	}
	f.db.Model(&model.CartItem{}).Where("id = ?", ids[1]).Update("currency_code", "CNY")
	var second model.CartItem
	f.db.First(&second, ids[1])
	f.db.Model(&model.Sku{}).Where("id = ?", second.SkuID).Update("stock_total", 0)
	if _, err := s.Create(context.Background(), uid, in); err == nil {
		t.Fatal("sold out item accepted")
	}
	var count int64
	f.db.Model(&model.Order{}).Count(&count)
	if count != 0 {
		t.Fatal("failed checkout left orders")
	}
	f.db.Model(&model.OnlinePayment{}).Count(&count)
	if count != 0 {
		t.Fatal("failed checkout left payments")
	}
}

func TestOnlineCancelLateNotificationAndQuery(t *testing.T) {
	f, s, uid, g, ids := onlineFixture(t)
	p, err := s.Create(context.Background(), uid, OnlineCheckoutInput{ItemIDs: ids, GatewayID: g.ID, PayType: "alipay", RequestID: "checkout-cancel"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.orders.AdminSetStatus(context.Background(), p.Allocations[0].OrderCode, model.OrderStatusCompleted); err == nil {
		t.Fatal("manual payment forgery")
	}
	if err := s.Cancel(context.Background(), uid, p.Code); err != nil {
		t.Fatal(err)
	}
	var skus []model.Sku
	f.db.Find(&skus)
	for _, sk := range skus {
		if sk.StockReserved != 0 {
			t.Fatal("stock not released")
		}
	}
	if err := s.Notify(context.Background(), onlineNotify(p)); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(context.Background(), uid, p.Code)
	if err != nil || got.Status != "review" {
		t.Fatalf("late payment: %+v %v", got, err)
	}
	for _, a := range got.Allocations {
		var o model.Order
		f.db.First(&o, a.OrderID)
		if o.Status != model.OrderStatusClosed || o.PaidAt != nil || a.Status != "review" {
			t.Fatal("late payment reopened order")
		}
	}
}

func TestOnlineQueryConfirmsPayment(t *testing.T) {
	_, s, uid, g, ids := onlineFixture(t)
	var p *OnlinePaymentView
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "test-key" || r.URL.Query().Get("act") != "order" {
			t.Error("bad query")
		}
		fmt.Fprintf(w, `{"code":1,"pid":1001,"type":"alipay","status":1,"out_trade_no":%q,"trade_no":"QUERY-001","money":"36.90"}`, p.Code)
	}))
	defer server.Close()
	if err := s.db.Model(&model.PaymentGateway{}).Where("id = ?", g.ID).Update("base_url", server.URL).Error; err != nil {
		t.Fatal(err)
	}
	var err error
	p, err = s.Create(context.Background(), uid, OnlineCheckoutInput{ItemIDs: ids, GatewayID: g.ID, PayType: "alipay", RequestID: "checkout-query"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Refresh(context.Background(), uid, p.Code)
	if err != nil || got.Status != "paid" {
		t.Fatalf("query: %+v %v", got, err)
	}
}

func TestOnlinePhysicalFormAndShippingLifecycle(t *testing.T) {
	f, s, uid, g, ids := onlineFixture(t)
	if err := f.db.AutoMigrate(&model.UserAddress{}, &model.OrderAddress{}, &model.OrderShipment{}, &model.FormAttachment{}, &model.ProductAttachment{}); err != nil {
		t.Fatal(err)
	}
	address := model.UserAddress{UserID: uid, RecipientName: "测试买家", Phone: "13800138000", Province: "浙江", City: "杭州", Detail: "测试地址"}
	if err := f.db.Create(&address).Error; err != nil {
		t.Fatal(err)
	}
	f.orders.AttachAddresses(NewUserAddress(f.db, nil))
	f.orders.AttachOrderForms(NewOrderForm(f.db, NewFormSchema(f.db)))
	var cart model.CartItem
	f.db.First(&cart, ids[1])
	f.db.Model(&model.Product{}).Where("id = ?", cart.ProductID).Update("product_type", model.ProductTypePhysical)
	schema := model.FormSchema{SubjectType: model.FormSubjectSku, SubjectID: cart.SkuID, Title: "交付要求", IsRequired: true, IsEnabled: true}
	if err := f.db.Create(&schema).Error; err != nil {
		t.Fatal(err)
	}
	in := OnlineCheckoutInput{ItemIDs: ids, GatewayID: g.ID, PayType: "alipay", RequestID: "checkout-physical"}
	if _, err := s.Create(context.Background(), uid, in); err == nil {
		t.Fatal("physical checkout without address accepted")
	}
	in.AddressID = address.ID
	p, err := s.Create(context.Background(), uid, in)
	if err != nil {
		t.Fatal(err)
	}
	var order model.Order
	f.db.First(&order, p.Allocations[1].OrderID)
	logistics := NewLogisticsService(f.db, nil)
	if _, err := logistics.EnsureShipment(context.Background(), &order, DispatchInput{TrackingNumber: "TEST-001"}); err == nil {
		t.Fatal("unpaid online order shipped")
	}
	if err := s.Notify(context.Background(), onlineNotify(p)); err != nil {
		t.Fatal(err)
	}
	f.db.First(&order, order.ID)
	if order.Status != model.OrderStatusPendingForm {
		t.Fatalf("wanted pending_form: %+v", order)
	}
	var entries []model.OrderFormEntry
	f.db.Where("order_id = ?", order.ID).Find(&entries)
	if len(entries) != 2 {
		t.Fatalf("required forms per quantity: %d", len(entries))
	}
	for _, entry := range entries {
		if _, _, err := f.orders.forms.SubmitEntry(context.Background(), &order, model.ProductTypePhysical, entry.ID, map[string]any{}); err != nil {
			t.Fatal(err)
		}
	}
	f.db.First(&order, order.ID)
	if order.Status != model.OrderStatusInProgress {
		t.Fatalf("forms did not progress: %s", order.Status)
	}
	if _, err := logistics.EnsureShipment(context.Background(), &order, DispatchInput{CarrierCode: "test", TrackingNumber: "TEST-001"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.orders.AdminSetStatus(context.Background(), order.Code, model.OrderStatusCompleted); err != nil {
		t.Fatal(err)
	}
	r, err := s.OrderRecord(order.ID)
	if err != nil || len(r.Events) < 7 {
		t.Fatalf("missing lifecycle events: %+v %v", r, err)
	}
}

func TestOnlineBatchRepeatedSkuTotals(t *testing.T) {
	f := newLimitFixture(t)
	_, skus := f.product(t, "repeated-price", model.Product{}, "12.30")
	u := f.buyer(t, "repeated-buyer", "0")
	o, _, err := f.orders.CreateBatch(context.Background(), u, BatchOrderInput{Items: []BatchOrderItem{{SkuCode: skus[0].Code, Qty: 1}, {SkuCode: skus[0].Code, Qty: 2}}, CurrencyCode: "CNY", online: true})
	if err != nil {
		t.Fatal(err)
	}
	if o.Subtotal != "36.9" || o.TotalAmount != "36.9" {
		t.Fatalf("repeated SKU quantity mismatch: %+v", o)
	}
}
