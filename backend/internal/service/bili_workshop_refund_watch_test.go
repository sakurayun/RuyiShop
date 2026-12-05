package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

func parseUpFixture(t *testing.T, body string) *workshopUpOrder {
	t.Helper()
	o, err := parseWorkshopUpOrder([]byte(body), workshopUpOrderID)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestUpOrderRefundVerdict(t *testing.T) {
	if v := upOrderRefundVerdict(parseUpFixture(t, workshopUpOrderBody)); !v.Known || v.Refunded {
		t.Fatalf("normal order: %+v", v)
	}
	// 与真实已退款订单一致：订单级 refundStatus=2、售后单 refundStatus=3。
	refunded := strings.Replace(workshopUpOrderBody, `"refundStatus":0,"refundType":null`, `"refundStatus":2,"refundType":1`, 1)
	refunded = strings.Replace(refunded, `"refundId":null,"refundStatus":0`, `"refundId":501164769280,"refundStatus":3`, 1)
	if v := upOrderRefundVerdict(parseUpFixture(t, refunded)); !v.Known || !v.Refunded || !strings.Contains(v.Reason, "退款") {
		t.Fatalf("refunded order: %+v", v)
	}
	// 只有仲裁、没有退款：不撤销（仲裁可能驳回退款）。
	arb := strings.Replace(workshopUpOrderBody, `"arbitrationStatus":0`, `"arbitrationStatus":1`, 1)
	if v := upOrderRefundVerdict(parseUpFixture(t, arb)); v.Refunded {
		t.Fatalf("arbitration alone must not revoke: %+v", v)
	}
	// 售后字段全缺：查不清，不能当作「正常」也不能撤销。
	missing := strings.Replace(workshopUpOrderBody, `"refundStatus":0,"refundType":null`, `"refundType":null`, 1)
	missing = strings.Replace(missing, `"refundStatus":0,"arbitrationStatus":0`, `"arbitrationStatus":0`, 1)
	if v := upOrderRefundVerdict(parseUpFixture(t, missing)); v.Known || v.Refunded {
		t.Fatalf("missing fields must be unknown: %+v", v)
	}
}

func TestShopOrderRefundVerdict(t *testing.T) {
	o, err := parseWorkshopOrder([]byte(workshopShopOrderBody), "7001691443809466")
	if err != nil {
		t.Fatal(err)
	}
	if v := shopOrderRefundVerdict(o, "1108314104", "11010761104"); !v.Known || v.Refunded {
		t.Fatalf("normal: %+v", v)
	}
	// 订单里没有兑换对应的那一行：查不清。
	if v := shopOrderRefundVerdict(o, "1", "2"); v.Known {
		t.Fatalf("unmatched line must be unknown: %+v", v)
	}
	refunded := strings.Replace(workshopShopOrderBody, `"refundStatusCode":0,"refundStatus":"-"`, `"refundStatusCode":3,"refundStatus":"退款成功"`, 1)
	o, err = parseWorkshopOrder([]byte(refunded), "7001691443809466")
	if err != nil {
		t.Fatal(err)
	}
	if v := shopOrderRefundVerdict(o, "1108314104", "11010761104"); !v.Refunded {
		t.Fatalf("refunded line: %+v", v)
	}
}

// 以下需要 Postgres（POSTGRES_WORKSHOP_TEST_DSN）。

func TestSweepRefundsRevokesRefundedRedemption(t *testing.T) {
	s, p, sku, _ := workshopFixture(t)
	if logger.L == nil {
		logger.Init("dev")
	}
	if err := s.db.AutoMigrate(&model.ProductAppEntitlementGrant{}, &model.ProductAppLicense{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var acct model.BiliWorkshopAccount
	if err := s.db.First(&acct).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	mk := func(ext, code string, created time.Time, status string) (*model.Order, *model.BiliWorkshopRedemption) {
		o := model.Order{Code: code, ProductID: p.ID, BuyerUserID: 20, MerchantID: p.MerchantID, CurrencyCode: "BILI_WORKSHOP", Subtotal: "0", TotalAmount: "0", Status: status, PaidAt: &now}
		mustWorkshopCreate(t, s.db, &o)
		r := model.BiliWorkshopRedemption{ExternalOrderID: ext, MerchantID: p.MerchantID, BuyerUserID: 20, ProductID: p.ID,
			OrderID: o.ID, AccountID: acct.ID, ShopID: acct.ShopID, ItemID: "300", ExternalSkuID: "400", Qty: 1, Source: WorkshopSourceShop}
		mustWorkshopCreate(t, s.db, &r)
		s.db.Model(&r).Update("created_at", created)
		return &o, &r
	}
	refundedOrder, refunded := mk("900001", "ws-refunded", now, model.OrderStatusCompleted)
	_, clean := mk("900002", "ws-clean", now, model.OrderStatusCompleted)
	previousPurchase := now.Add(-72 * time.Hour).Truncate(time.Second)
	if err := s.db.Model(clean).Update("purchased_at", previousPurchase).Error; err != nil {
		t.Fatal(err)
	}
	_, old := mk("900003", "ws-old", now.Add(-workshopRefundWatchWindow-time.Hour), model.OrderStatusCompleted)
	// 已过期的授权：不在有效期内，不巡检。
	expiredOrder, expired := mk("900004", "ws-expired", now, model.OrderStatusCompleted)
	mustWorkshopCreate(t, s.db, &model.ProductAppEntitlementGrant{UserID: 20, ProductID: p.ID, RefType: "order", RefID: "ws-expired",
		OrderID: expiredOrder.ID, Seconds: 60, EffectiveAt: now.Add(-time.Hour)})
	_ = sku

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mall-merchant-refund/refund/assetDetail" {
			fmt.Fprint(w, refundAssetBody("900001", refundCompleteEvent))
			return
		}
		var body strings.Builder
		buf := make([]byte, 512)
		n, _ := r.Body.Read(buf)
		body.Write(buf[:n])
		code := 0
		if strings.Contains(body.String(), "900001") {
			code = 3 // 退款成功
		}
		id := "900002"
		if code != 0 {
			id = "900001"
		}
		w.Write([]byte(`{"success":true,"code":0,"data":{"orderBasicVOList":[{"orderId":` + id + `,"payTime":1782041935,"realPay":100,"statusCode":5,"status":"已完成","orderSkus":[{"itemsId":"300","skuId":"400","skuNum":1,"refundStatusCode":` +
			map[bool]string{true: "3", false: "0"}[code != 0] + `,"refundStatus":"-","refundId":1234567890123456789012345}]}]}}`))
	}))
	t.Cleanup(server.Close)
	s.client.shopURL, s.client.mallURL = server.URL, server.URL

	cands, err := s.workshopRefundCandidates(ctx, now, 50)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[uint]bool{}
	for _, c := range cands {
		ids[c.ID] = true
	}
	if !ids[refunded.ID] || !ids[clean.ID] || ids[old.ID] || ids[expired.ID] {
		t.Fatalf("candidates=%v", ids)
	}

	res, err := s.SweepRefunds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Revoked != 1 {
		t.Fatalf("result %+v", res)
	}
	var got model.Order
	s.db.First(&got, refundedOrder.ID)
	if got.Status != model.OrderStatusClosed {
		t.Fatalf("refunded mall order must be closed, status=%s", got.Status)
	}
	var rr model.BiliWorkshopRedemption
	s.db.First(&rr, refunded.ID)
	if rr.RevokedAt == nil || !strings.Contains(rr.RevokeReason, "退款") {
		t.Fatalf("redemption not marked: %+v", rr)
	}
	if rr.PurchasedAt == nil || rr.PurchasedAt.Unix() != 1782041935 {
		t.Fatalf("missing purchase time not backfilled: %+v", rr)
	}
	if res.RefundTimesUpdated != 1 || rr.RefundedAt == nil || rr.RefundedAt.UTC().Format(time.RFC3339) != "2026-10-14T08:30:00Z" || rr.RefundedAt.Equal(*rr.RevokedAt) {
		t.Fatalf("actual refund time must differ from detection: result=%+v redemption=%+v", res, rr)
	}
	var cr model.BiliWorkshopRedemption
	s.db.First(&cr, clean.ID)
	if cr.RevokedAt != nil || cr.RefundCheckedAt == nil {
		t.Fatalf("clean redemption: %+v", cr)
	}
	if cr.PurchasedAt == nil || !cr.PurchasedAt.Equal(previousPurchase) {
		t.Fatalf("existing purchase time overwritten: %+v", cr)
	}
	// 刚查过的不会在复查间隔内再被选中。
	cands, _ = s.workshopRefundCandidates(ctx, time.Now(), 50)
	if len(cands) != 0 {
		t.Fatalf("recheck interval not honoured: %d", len(cands))
	}
}
