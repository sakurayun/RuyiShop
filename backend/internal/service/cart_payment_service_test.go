package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// enableTestMerchantPayment 为既有购物车回归夹具提供满足新规则的支付配置。
func enableTestMerchantPayment(t *testing.T, db *gorm.DB, mid uint) {
	t.Helper()
	if err := db.AutoMigrate(&model.PaymentGateway{}, &model.MerchantPaymentConfig{}, &model.SystemSetting{}); err != nil {
		t.Fatal(err)
	}
	s := NewOnlinePayment(db, nil)
	g, err := s.SaveGateway(0, GatewayInput{Name: "购物车测试网关", BaseURL: "https://pay.test", PID: "1001", Key: "test-key", PayTypes: "alipay", SiteURL: "https://shop.test", IsEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AuthorizeMerchant(mid, true); err != nil {
		t.Fatal(err)
	}
	if err := s.ConfigureMerchant(mid, true, []uint{g.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestCartPaymentServiceSelection(t *testing.T) {
	f, s, uid, gateway, ids := onlineFixture(t)
	if err := f.db.AutoMigrate(&model.ProductMedia{}); err != nil {
		t.Fatal(err)
	}
	var item model.CartItem
	if err := f.db.First(&item, ids[1]).Error; err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		rows, err := f.cart.List(uid)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(rows)
		var views []map[string]any
		if err := json.Unmarshal(raw, &views); err != nil {
			t.Fatal(err)
		}
		if len(views) != 2 {
			t.Fatalf("购物车商品必须保留：%s", raw)
		}
		for _, row := range views {
			expected := true
			if uint(row["id"].(float64)) == item.ID {
				expected = want
			}
			if row["checkout_allowed"] != expected {
				t.Fatalf("商家支付服务可选状态错误：%s", raw)
			}
			if reason, _ := row["checkout_blocked_reason"].(string); !expected && reason == "" {
				t.Fatal("缺少禁选原因")
			}
		}
	}
	check(true)
	if err := s.AuthorizeMerchant(item.MerchantID, false); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := s.AuthorizeMerchant(item.MerchantID, true); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := s.ConfigureMerchant(item.MerchantID, true, []uint{gateway.ID}); err != nil {
		t.Fatal(err)
	}
	check(true)
	if err := f.db.Model(&model.MerchantPaymentConfig{}).Where("merchant_id = ?", item.MerchantID).Update("gateway_ids", "[]").Error; err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestCartPaymentServiceRejectsBypassedCheckout(t *testing.T) {
	for _, state := range []string{"missing", "unauthorized", "disabled", "no_gateway", "gateway_disabled", "merchant_disabled"} {
		t.Run(state, func(t *testing.T) {
			f, s, uid, gateway, ids := onlineFixture(t)
			if err := f.db.Model(&model.CurrencyBalance{}).Where("user_id = ?", uid).Update("balance", "100").Error; err != nil {
				t.Fatal(err)
			}
			var item model.CartItem
			if err := f.db.First(&item, ids[1]).Error; err != nil {
				t.Fatal(err)
			}
			q := f.db.Model(&model.MerchantPaymentConfig{}).Where("merchant_id = ?", item.MerchantID)
			var err error
			switch state {
			case "missing":
				err = q.Delete(&model.MerchantPaymentConfig{}).Error
			case "unauthorized":
				err = q.Update("authorized", false).Error
			case "disabled":
				err = q.Update("enabled", false).Error
			case "no_gateway":
				err = q.Update("gateway_ids", "[]").Error
			case "gateway_disabled":
				err = f.db.Model(&gateway).Update("is_enabled", false).Error
			case "merchant_disabled":
				err = f.db.Model(&model.Merchant{}).Where("id = ?", item.MerchantID).Update("is_enabled", false).Error
			}
			if err != nil {
				t.Fatal(err)
			}
			for _, channel := range []string{"wallet", "offline"} {
				_, _, err := f.orders.CreateBatch(context.Background(), uid, BatchOrderInput{CurrencyCode: "CNY", PayChannel: channel, Items: []BatchOrderItem{{SkuCode: item.SkuCode, Qty: 1}}})
				if state == "merchant_disabled" && err == ErrOrderInvalid {
					continue
				}
				if err == nil || !strings.Contains(err.Error(), "支付服务") {
					t.Fatalf("%s 绕过商家校验：%v", channel, err)
				}
			}
			if _, err := s.Create(context.Background(), uid, OnlineCheckoutInput{ItemIDs: ids, GatewayID: gateway.ID, PayType: "alipay", RequestID: "blocked-checkout"}); err == nil {
				t.Fatal("线上接口未拦截")
			}
			var orders, payments, cart int64
			f.db.Model(&model.Order{}).Count(&orders)
			f.db.Model(&model.OnlinePayment{}).Count(&payments)
			f.db.Model(&model.CartItem{}).Where("user_id = ?", uid).Count(&cart)
			if orders != 0 || payments != 0 || cart != 2 {
				t.Fatalf("拦截后出现副作用：%d %d %d", orders, payments, cart)
			}
		})
	}
}

func TestCartPaymentServiceConfiguredWalletCheckout(t *testing.T) {
	f, _, _, _, ids := onlineFixture(t)
	uid := f.buyer(t, "funded-cart-buyer", "100")
	var item model.CartItem
	if err := f.db.First(&item, ids[0]).Error; err != nil {
		t.Fatal(err)
	}
	order, _, err := f.orders.CreateBatch(context.Background(), uid, BatchOrderInput{CurrencyCode: "CNY", Items: []BatchOrderItem{{SkuCode: item.SkuCode, Qty: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if order.PaidAt == nil {
		t.Fatal("可用店铺仍须正常扣余额并完成订单")
	}
}
