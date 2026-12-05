package handler

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

func TestOnlinePaymentBetaHTTP(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("beta-shop")
	buyer := e.user("beta-buyer", "")
	owner := e.user("beta-owner", "")
	e.member(owner.ID, shop.ID, model.MerchantRoleOwner)
	admin := e.user("beta-admin", "")
	e.grant(admin.ID, model.RoleAdmin)
	super := e.user("beta-super", "")
	e.grant(super.ID, model.RoleSuperAdmin)
	cur := model.Currency{Code: "cny", Name: "人民币", DecimalPlaces: 2, IsEnabled: true}
	if err := e.db.Where("UPPER(code) = ?", "CNY").FirstOrCreate(&cur).Error; err != nil {
		t.Fatal(err)
	}
	_, skus := e.pricedProduct(shop.ID, "beta-product", cur, nil, "10")
	pricing := service.NewMallPricing(e.db)
	orders := service.NewMallOrder(e.db, pricing, service.NewCurrency(e.db))
	s := service.NewOnlinePayment(e.db, orders)
	g, err := s.SaveGateway(0, service.GatewayInput{Name: "内测网关", BaseURL: "https://pay.test", PID: "1", Key: "test-key", PayTypes: "alipay", SiteURL: "https://shop.test", IsEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizeMerchant(shop.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureMerchant(shop.ID, true, []uint{g.ID}); err != nil {
		t.Fatal(err)
	}
	cart := service.NewCart(e.db, pricing)
	item, err := cart.Add(super.ID, service.AddCartInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	h := NewOnlinePayment(s, e.db)
	secured := e.r.Group("/api/v1", middleware.AuthRequired(e.jm, e.db))
	secured.GET("/mall/online-payment/access", h.Access)
	secured.GET("/mall/online-payment/options", h.Options)
	secured.POST("/mall/online-payments", h.Create)
	secured.GET("/mall/online-payments/:code", h.Get)
	secured.POST("/mall/online-payments/:code/refresh", h.Refresh)
	secured.POST("/mall/online-payments/:code/cancel", h.Cancel)
	secured.GET("/mall/orders/:code/online-payment", h.OrderRecord)
	secured.GET("/admin/mall/shop/online-payment", h.ShopConfig)
	secured.PUT("/admin/mall/shop/online-payment", h.SaveShopConfig)
	secured.GET("/admin/mall/shop/online-payment/settlements", h.Settlements)
	secured.GET("/admin/mall/online-payment/settings", middleware.RequireSuperAdmin(e.db), h.Settings)
	secured.PUT("/admin/mall/online-payment/settings", middleware.RequireSuperAdmin(e.db), h.SaveSettings)
	settingsPath := "/api/v1/admin/mall/online-payment/settings"
	optionsPath := fmt.Sprintf("/api/v1/mall/online-payment/options?merchant_ids=%d", shop.ID)
	if w := e.do(super.ID, http.MethodGet, settingsPath, nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"beta_mode":false`) {
		t.Fatal(w.Body.String())
	}
	for _, uid := range []uint{buyer.ID, owner.ID, admin.ID} {
		if w := e.do(uid, http.MethodPut, settingsPath, map[string]bool{"beta_mode": true}, nil); w.Code != 403 {
			t.Fatalf("非超管可改开关：%d", w.Code)
		}
	}
	if w := e.do(super.ID, http.MethodPut, settingsPath, map[string]bool{"beta_mode": true}, nil); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if allowed, err := s.CanUse(service.WithDelegated(context.Background()), super.ID); err != nil || allowed {
		t.Fatalf("委托令牌不应继承内测超管：%v %v", allowed, err)
	}
	for _, uid := range []uint{buyer.ID, owner.ID, admin.ID} {
		if w := e.do(uid, http.MethodGet, "/api/v1/mall/online-payment/access", nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"allowed":false`) {
			t.Fatal(w.Body.String())
		}
		if w := e.do(uid, http.MethodGet, optionsPath, nil, nil); w.Code != 200 || strings.Contains(w.Body.String(), "内测网关") {
			t.Fatal(w.Body.String())
		}
		for _, target := range []struct{ method, path string }{
			{"POST", "/mall/online-payments"}, {"GET", "/mall/online-payments/OLD"}, {"POST", "/mall/online-payments/OLD/refresh"}, {"POST", "/mall/online-payments/OLD/cancel"}, {"GET", "/mall/orders/OLD/online-payment"}, {"GET", "/admin/mall/shop/online-payment"}, {"PUT", "/admin/mall/shop/online-payment"}, {"GET", "/admin/mall/shop/online-payment/settlements"},
		} {
			w := e.do(uid, target.method, "/api/v1"+target.path, map[string]any{"is_super_admin": true}, map[string]string{"X-Merchant-Id": fmt.Sprint(shop.ID)})
			if w.Code != 403 {
				t.Fatalf("%d %s 未拦截：%d %s", uid, target.path, w.Code, w.Body.String())
			}
		}
	}
	if w := e.do(super.ID, http.MethodGet, optionsPath, nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "内测网关") {
		t.Fatal(w.Body.String())
	}
	if w := e.do(super.ID, http.MethodGet, "/api/v1/admin/mall/shop/online-payment", nil, map[string]string{"X-Merchant-Id": fmt.Sprint(shop.ID)}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := e.do(super.ID, http.MethodPost, "/api/v1/mall/online-payments", map[string]any{"item_ids": []uint{item.ID}, "gateway_id": g.ID, "pay_type": "alipay", "request_id": "super-beta-checkout"}, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "submit.php") {
		t.Fatalf("超管内测下单失败：%d %s", w.Code, w.Body.String())
	}
	if w := e.do(super.ID, http.MethodPut, settingsPath, map[string]bool{"beta_mode": false}, nil); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if w := e.do(buyer.ID, http.MethodGet, optionsPath, nil, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "内测网关") {
		t.Fatal("关闭内测未恢复")
	}
	if w := e.do(owner.ID, http.MethodGet, "/api/v1/admin/mall/shop/online-payment", nil, map[string]string{"X-Merchant-Id": fmt.Sprint(shop.ID)}); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var stored model.SystemSetting
	if err := e.db.Where("key = ?", service.SettingKeyOnlinePayment).First(&stored).Error; err != nil || stored.UpdatedBy != super.ID {
		t.Fatalf("开关未留存操作者：%+v %v", stored, err)
	}
}
