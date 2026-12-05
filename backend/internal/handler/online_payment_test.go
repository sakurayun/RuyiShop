package handler

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

func TestCartUnconfiguredMerchantHTTP(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("cart-unconfigured")
	cur := e.testCurrency()
	buyer := e.user("cart-payment-buyer", "")
	e.create(&model.CurrencyBalance{UserID: buyer.ID, CurrencyID: cur.ID, Balance: "100", Frozen: "0"})
	_, skus := e.pricedProduct(shop.ID, "cart-unconfigured-product", cur, nil, "10")
	pricing := service.NewMallPricing(e.db)
	orders := service.NewMallOrder(e.db, pricing, service.NewCurrency(e.db))
	cart := service.NewCart(e.db, pricing)
	if _, err := cart.Add(buyer.ID, service.AddCartInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: cur.Code}); err != nil {
		t.Fatal(err)
	}
	secured := e.r.Group("/api/v1", middleware.AuthRequired(e.jm, e.db))
	secured.GET("/me/cart", NewCart(cart).MyList)
	secured.POST("/mall/orders/batch", NewMallOrder(pricing, orders, nil).CreateBatch)
	body := map[string]any{"currency_code": cur.Code, "checkout_allowed": true, "items": []map[string]any{{"sku_code": skus[0].Code, "qty": 1}}}
	assertBlocked := func() {
		t.Helper()
		if w := e.do(buyer.ID, http.MethodGet, "/api/v1/me/cart", nil, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"checkout_allowed":false`) {
			t.Fatalf("购物车未禁选：%d %s", w.Code, w.Body.String())
		}
		if w := e.do(buyer.ID, http.MethodPost, "/api/v1/mall/orders/batch", body, nil); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "支付服务") {
			t.Fatalf("伪造可选标记绕过：%d %s", w.Code, w.Body.String())
		}
	}
	assertBlocked()
	s := service.NewOnlinePayment(e.db, orders)
	g, err := s.SaveGateway(0, service.GatewayInput{Name: "测试网关", BaseURL: "https://pay.test", PID: "1", Key: "test-key", PayTypes: "alipay", SiteURL: "https://shop.test", IsEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizeMerchant(shop.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureMerchant(shop.ID, true, []uint{g.ID}); err != nil {
		t.Fatal(err)
	}
	if w := e.do(buyer.ID, http.MethodGet, "/api/v1/me/cart", nil, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"checkout_allowed":true`) {
		t.Fatal(w.Body.String())
	}
	if w := e.do(buyer.ID, http.MethodPost, "/api/v1/mall/orders/batch", body, nil); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if err := s.AuthorizeMerchant(shop.ID, false); err != nil {
		t.Fatal(err)
	}
	assertBlocked()
}

func TestOnlinePaymentAuthorizationHTTP(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("epay-shop")
	owner := e.user("epay-owner", "")
	e.member(owner.ID, shop.ID, model.MerchantRoleOwner)
	other := e.user("epay-other", "")
	super := e.user("epay-super", "")
	e.grant(super.ID, model.RoleSuperAdmin)
	s := service.NewOnlinePayment(e.db, nil)
	g, err := s.SaveGateway(0, service.GatewayInput{Name: "平台网关", BaseURL: "https://pay.test", PID: "1001", Key: "never-return-this-key", PayTypes: "alipay", SiteURL: "https://shop.test", IsEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	h := NewOnlinePayment(s, e.db)
	secured := e.r.Group("/api/v1", middleware.AuthRequired(e.jm, e.db))
	secured.GET("/admin/mall/payment-gateways", middleware.RequireSuperAdmin(e.db), h.Gateways)
	secured.PUT("/admin/mall/merchants/:id/online-payment", middleware.RequireSuperAdmin(e.db), h.Authorize)
	secured.GET("/admin/mall/shop/online-payment", middleware.RequirePerm(e.db, "mall:merchant:read"), h.ShopConfig)
	secured.PUT("/admin/mall/shop/online-payment", middleware.RequirePerm(e.db, "mall:merchant:write"), h.SaveShopConfig)
	secured.GET("/mall/online-payment/options", h.Options)
	authPath := fmt.Sprintf("/api/v1/admin/mall/merchants/%d/online-payment", shop.ID)
	headers := map[string]string{"X-Merchant-Id": fmt.Sprint(shop.ID)}
	for _, actor := range []uint{owner.ID, other.ID} {
		if w := e.do(actor, http.MethodPut, authPath, map[string]any{"authorized": true}, nil); w.Code != http.StatusForbidden {
			t.Fatalf("non-super enabled shop: %d %s", w.Code, w.Body.String())
		}
		if w := e.do(actor, http.MethodGet, "/api/v1/admin/mall/payment-gateways", nil, nil); w.Code != http.StatusForbidden {
			t.Fatalf("non-super read platform config: %d", w.Code)
		}
	}
	config := map[string]any{"enabled": true, "gateway_ids": []uint{g.ID}}
	if w := e.do(owner.ID, http.MethodPut, "/api/v1/admin/mall/shop/online-payment", config, headers); w.Code == http.StatusOK {
		t.Fatal("unauthorized owner configured gateway")
	}
	if w := e.do(owner.ID, http.MethodGet, "/api/v1/admin/mall/shop/online-payment", nil, headers); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "平台网关") {
		t.Fatalf("unauthorized shop leaks options: %d %s", w.Code, w.Body.String())
	}
	if w := e.do(super.ID, http.MethodPut, authPath, map[string]any{"authorized": true}, nil); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if w := e.do(owner.ID, http.MethodPut, "/api/v1/admin/mall/shop/online-payment", config, headers); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if w := e.do(owner.ID, http.MethodGet, fmt.Sprintf("/api/v1/mall/online-payment/options?merchant_ids=%d", shop.ID), nil, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "平台网关") || strings.Contains(w.Body.String(), "never-return-this-key") || strings.Contains(w.Body.String(), "1001") {
		t.Fatalf("bad public offer: %s", w.Body.String())
	}
	if w := e.do(super.ID, http.MethodGet, "/api/v1/admin/mall/payment-gateways", nil, nil); strings.Contains(w.Body.String(), "never-return-this-key") {
		t.Fatal("gateway list exposes signing key")
	}
	if w := e.do(super.ID, http.MethodPut, authPath, map[string]any{"authorized": false}, nil); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if w := e.do(owner.ID, http.MethodGet, fmt.Sprintf("/api/v1/mall/online-payment/options?merchant_ids=%d", shop.ID), nil, nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "平台网关") {
		t.Fatal("revocation did not remove offer")
	}
}
