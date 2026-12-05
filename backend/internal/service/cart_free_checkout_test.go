package service

import (
	"context"
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 免费商品无须支付网关；付费商品与停用店铺仍保持原来的限制。
func TestCartFreeCheckoutWithoutPaymentService(t *testing.T) {
	for _, state := range []string{"missing", "unauthorized", "disabled", "no_gateway", "gateway_disabled"} {
		t.Run(state, func(t *testing.T) {
			f, payments, uid, gateway, _ := onlineFixture(t)
			if err := f.db.AutoMigrate(&model.ProductMedia{}); err != nil {
				t.Fatal(err)
			}
			_, skus := f.product(t, "free-cart", model.Product{}, "0", "5")
			item, err := f.cart.Add(uid, AddCartInput{SkuCode: skus[0].Code, Qty: 2, CurrencyCode: "CNY"})
			if err != nil {
				t.Fatal(err)
			}
			q := f.db.Model(&model.MerchantPaymentConfig{}).Where("merchant_id = ?", f.merchant.ID)
			switch state {
			case "missing":
				err = q.Delete(&model.MerchantPaymentConfig{}).Error
			case "unauthorized":
				err = payments.AuthorizeMerchant(f.merchant.ID, false)
			case "disabled":
				err = q.Update("enabled", false).Error
			case "no_gateway":
				err = q.Update("gateway_ids", "[]").Error
			case "gateway_disabled":
				err = f.db.Model(&gateway).Update("is_enabled", false).Error
			}
			if err != nil {
				t.Fatal(err)
			}
			rows, err := f.cart.List(uid)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, row := range rows {
				if row.ID == item.ID {
					found = true
					if !row.CheckoutAllowed || row.CheckoutBlockedReason != "" {
						t.Fatalf("免费商品被禁选: %+v", row)
					}
				} else if row.MerchantID == f.merchant.ID && row.CheckoutAllowed {
					t.Fatal("付费商品绕过支付配置")
				}
			}
			if !found {
				t.Fatal("免费商品不在购物车中")
			}
			in := BatchOrderInput{CurrencyCode: "CNY", Items: []BatchOrderItem{{SkuCode: skus[0].Code, Qty: 2}}}
			order, _, err := f.orders.CreateBatch(context.Background(), uid, in)
			if err != nil {
				t.Fatal(err)
			}
			if order.PaidAt == nil || order.Status != model.OrderStatusCompleted || !amountIsZero(order.TotalAmount) {
				t.Fatalf("免费订单未完成: %+v", order)
			}
			in.PayChannel = model.PayChannelOffline
			freeOffline, _, err := f.orders.CreateBatch(context.Background(), uid, in)
			if err != nil || freeOffline.PaidAt == nil || freeOffline.PayChannel != model.PayChannelWallet {
				t.Fatalf("零元不能停留在待线下付款状态: %+v %v", freeOffline, err)
			}
			in.PayChannel = model.PayChannelWallet
			var charges int64
			if err := f.db.Model(&model.CurrencyLedger{}).Where("user_id = ? AND kind = ?", uid, model.LedgerKindSpend).Count(&charges).Error; err != nil {
				t.Fatal(err)
			}
			if charges != 0 {
				t.Fatal("免费订单产生扣款")
			}
			in.Items = append(in.Items, BatchOrderItem{SkuCode: skus[1].Code, Qty: 1})
			if _, _, err := f.orders.CreateBatch(context.Background(), uid, in); !errors.Is(err, ErrMerchantPaymentUnavailable) {
				t.Fatalf("免费付费混合订单应拦截: %v", err)
			}
		})
	}
}

func TestCartFreeCheckoutIncludesAddonPrice(t *testing.T) {
	f, _, uid, _, _ := onlineFixture(t)
	if err := f.db.AutoMigrate(&model.ProductMedia{}, &model.ProductAddon{}, &model.ProductAddonOption{}); err != nil {
		t.Fatal(err)
	}
	p, skus := f.product(t, "free-with-addon", model.Product{}, "0")
	addon := model.ProductAddon{ProductID: p.ID, Code: "extras", Name: "增项"}
	if err := f.db.Create(&addon).Error; err != nil {
		t.Fatal(err)
	}
	option := model.ProductAddonOption{AddonID: addon.ID, Code: "extra-five", Label: "付费增项", PriceDeltaMode: model.AddonDeltaFixed, PriceDeltaAmount: `{"CNY":5}`, PriceDeltaRate: "0"}
	if err := f.db.Create(&option).Error; err != nil {
		t.Fatal(err)
	}
	item, err := f.cart.Add(uid, AddCartInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: "CNY", AddonOptionCodes: []string{option.Code}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Where("merchant_id = ?", f.merchant.ID).Delete(&model.MerchantPaymentConfig{}).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := f.cart.List(uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == item.ID && row.CheckoutAllowed {
			t.Fatal("零价 SKU 的付费增项被当成免费")
		}
	}
	in := BatchOrderInput{CurrencyCode: "CNY", Items: []BatchOrderItem{{SkuCode: skus[0].Code, Qty: 1, AddonOptionCodes: []string{option.Code}}}}
	if _, _, err := f.orders.CreateBatch(context.Background(), uid, in); !errors.Is(err, ErrMerchantPaymentUnavailable) {
		t.Fatalf("增项应要求支付服务: %v", err)
	}
}

func TestCartFreeCheckoutUsesCurrentPrice(t *testing.T) {
	f, _, uid, _, _ := onlineFixture(t)
	if err := f.db.AutoMigrate(&model.ProductMedia{}); err != nil {
		t.Fatal(err)
	}
	_, skus := f.product(t, "changed-price", model.Product{}, "5")
	item, err := f.cart.Add(uid, AddCartInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Where("merchant_id = ?", f.merchant.ID).Delete(&model.MerchantPaymentConfig{}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(price string, allowed bool) {
		t.Helper()
		if err := f.db.Model(&model.SkuPrice{}).Where("sku_id = ?", skus[0].ID).Update("price", price).Error; err != nil {
			t.Fatal(err)
		}
		rows, err := f.cart.List(uid)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			if row.ID == item.ID {
				if row.CheckoutAllowed != allowed || amountIsZero(row.LineTotalSnapshot) != (price == "0") {
					t.Fatalf("未按当前价格判断: %+v", row)
				}
				return
			}
		}
		t.Fatal("缺少购物车商品")
	}
	check("0", true)
	check("5", false)
	in := BatchOrderInput{CurrencyCode: "CNY", Items: []BatchOrderItem{{SkuCode: skus[0].Code, Qty: 1}}}
	if _, _, err := f.orders.CreateBatch(context.Background(), uid, in); !errors.Is(err, ErrMerchantPaymentUnavailable) {
		t.Fatalf("涨价后仍免费结算: %v", err)
	}
	check("0", true)
	if err := f.db.Model(&model.Merchant{}).Where("id = ?", f.merchant.ID).Update("is_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := f.cart.List(uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == item.ID && row.CheckoutAllowed {
			t.Fatal("停用店铺仍可结算")
		}
	}
	if _, _, err := f.orders.CreateBatch(context.Background(), uid, in); !errors.Is(err, ErrOrderInvalid) {
		t.Fatalf("停用店铺应拒绝免费单: %v", err)
	}
}
