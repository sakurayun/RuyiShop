package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 工坊已发货时 receiveTime 可能是自动收货截止时间，不能代表收货已经发生。
func TestWorkshopReceiptRequiresCompletedStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		sub     int
		receive int64
		ok      bool
	}{
		{"真实问题订单已发货", 4, 0, 1792397133, false},
		{"已发货且截止时间在未来", 4, 0, time.Now().Add(72 * time.Hour).Unix(), false},
		{"截止已过但仍未完成", 4, 0, 1, false},
		{"未支付", 1, 0, 1, false},
		{"等待接单", 3, 31, 1, false},
		{"待交付", 5, 0, 1, false},
		{"已关闭", 6, 61, 1, false},
		{"制作中", 10, 0, 1, false},
		{"状态缺失", 0, 0, 1, false},
		{"未知状态", 99, 0, 1, false},
		{"完成但缺少收货时间", 7, 71, 0, false},
		{"完成待评价", 7, 71, 1784082083, true},
		{"完成买家已评价", 7, 72, 1784082083, true},
		{"完成卖家已评价", 7, 73, 1784082083, true},
		{"完成双方已评价", 7, 74, 1784082083, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := parseWorkshopUpOrder([]byte(workshopUpOrderBody), workshopUpOrderID)
			if err != nil {
				t.Fatal(err)
			}
			o.Status, o.SubStatus, o.ReceiveTime = tc.status, tc.sub, tc.receive
			err = eligibleWorkshopUpOrder(o)
			if (err == nil) != tc.ok {
				t.Fatalf("status=%d sub=%d receive=%d want eligible=%v, err=%v", tc.status, tc.sub, tc.receive, tc.ok, err)
			}
			if !tc.ok && !strings.Contains(err.Error(), "尚未确认收货") {
				t.Fatalf("应提示确认收货: %v", err)
			}
		})
	}
}

func TestWorkshopReceiptCannotPassThroughFallback(t *testing.T) {
	shipped := strings.Replace(workshopUpOrderBody, `"status":7,"subStatus":71`, `"status":4,"subStatus":0`, 1)
	for _, source := range []string{WorkshopSourceWorkshop, WorkshopSourceShop} {
		t.Run(source, func(t *testing.T) {
			hits := map[string]int{}
			shopBody := workshopShopOrderBody
			if source == WorkshopSourceShop {
				shopBody = `{"success":false,"code":-500}`
			}
			client := newWorkshopOrderServer(t, shipped, shopBody, hits)
			order, err := client.redeemOrder(context.Background(), "SESSDATA=test", workshopUpOrderID, source)
			if err == nil || order != nil {
				t.Fatalf("未收货不得通过工坊或回退路径: order=%+v err=%v", order, err)
			}
			if source == WorkshopSourceWorkshop && hits["/mall-merchant-order/merchant/order/list"] != 0 {
				t.Fatalf("明确未收货不得回退小店: %+v", hits)
			}
		})
	}
}

// 两个用户入口都必须在建单前拒绝，且未收货不累计失败；完成后同一订单仍可正常兑换。
func TestWorkshopReceiptRedeemEntries(t *testing.T) {
	for _, entry := range []string{"global", "product"} {
		t.Run(entry, func(t *testing.T) {
			f := newRedeemAnyFixture(t)
			db := f.svc.db
			if err := db.Model(&model.BiliWorkshopAccount{}).Where("shop_id = ?", "201").Update("is_enabled", false).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&model.BiliWorkshopBinding{}).Where("product_id = ?", f.prodA.ID).Update("source", WorkshopSourceWorkshop).Error; err != nil {
				t.Fatal(err)
			}
			completed := strings.NewReplacer(`"itemsId":1108314104`, `"itemsId":300`, `"skuId":11010761104`, `"skuId":400`).Replace(workshopUpOrderBody)
			shipped := strings.NewReplacer(`"status":7,"subStatus":71`, `"status":4,"subStatus":0`,
				`"receiveTime":1784082083`, fmt.Sprintf(`"receiveTime":%d`, time.Now().Add(72*time.Hour).Unix())).Replace(completed)
			f.svc.client = newWorkshopOrderServer(t, shipped, workshopShopOrderBody, nil)
			redeem := func() error {
				if entry == "global" {
					_, err := f.any(t, 20, workshopUpOrderID)
					return err
				}
				_, err := f.svc.RedeemGuarded(context.Background(), 20, f.prodA.Code, WorkshopRedeemInput{OrderID: workshopUpOrderID}, WorkshopRedeemMeta{})
				return err
			}
			for i := 0; i <= model.WorkshopRedeemMaxFailures; i++ {
				if err := redeem(); err == nil || !strings.Contains(err.Error(), "尚未确认收货") {
					t.Fatalf("attempt %d: %v", i, err)
				}
			}
			countWorkshop(t, db, &model.Order{}, 0)
			countWorkshop(t, db, &model.BiliWorkshopRedemption{}, 0)
			var sku model.Sku
			if err := db.Where("product_id = ?", f.prodA.ID).First(&sku).Error; err != nil || sku.StockTotal != 20 || sku.StockReserved != 0 || sku.StockVersion != 0 {
				t.Fatalf("未收货不得扣库存: sku=%+v err=%v", sku, err)
			}
			if st := f.status(t, 20); st.Failures != 0 || st.Blocked {
				t.Fatalf("未收货不得累计失败: %+v", st)
			}
			var attempts []model.WorkshopRedeemAttempt
			if err := db.Find(&attempts).Error; err != nil || len(attempts) != model.WorkshopRedeemMaxFailures+1 {
				t.Fatalf("attempts=%d err=%v", len(attempts), err)
			}
			for _, a := range attempts {
				if a.Counted || a.OrderID != 0 || a.Result != model.WorkshopRedeemResultError {
					t.Fatalf("未收货记录应为未计入失败: %+v", a)
				}
			}
			f.svc.client = newWorkshopOrderServer(t, completed, workshopShopOrderBody, nil)
			if err := redeem(); err != nil {
				t.Fatalf("确认完成后应允许兑换: %v", err)
			}
			countWorkshop(t, db, &model.Order{}, 1)
			countWorkshop(t, db, &model.BiliWorkshopRedemption{}, 1)
		})
	}
}
