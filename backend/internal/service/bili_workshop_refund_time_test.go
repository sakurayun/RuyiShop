package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

const refundCompleteEvent = `{"time":"2026-10-14 16:30:00","refundMoneyDetailList":[{"refundStatus":3},{"refundStatus":5}]}`

func refundAssetBody(orderID, events string) string {
	return fmt.Sprintf(`{"code":0,"data":{"orderId":%q,"refundProcessList":[%s]}}`, orderID, events)
}

func TestWorkshopRefundCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, events string
		complete     bool
	}{
		{"completed", refundCompleteEvent, true},
		{"sorted by time not array order", refundCompleteEvent + `,{"time":"2026-10-13 12:00:00","refundMoneyDetailList":[{"refundStatus":2}]}`, true},
		{"later pending", refundCompleteEvent + `,{"time":"2026-10-15 12:00:00","refundMoneyDetailList":[{"refundStatus":2}]}`, false},
		{"partial refund", strings.Replace(refundCompleteEvent, `"refundStatus":5`, `"refundStatus":2`, 1), false},
		{"failed payment", strings.Replace(refundCompleteEvent, `"refundStatus":5`, `"refundStatus":4`, 1), false},
		{"unknown status", strings.Replace(refundCompleteEvent, `"refundStatus":5`, `"refundStatus":99`, 1), false},
		{"missing status", strings.Replace(refundCompleteEvent, `"refundStatus":5`, `"other":5`, 1), false},
		{"all exempt", strings.ReplaceAll(refundCompleteEvent, `"refundStatus":3`, `"refundStatus":5`), false},
		{"no details", `{"time":"2026-10-14 16:30:00","content":"退款成功"}`, false},
		{"invalid time", strings.Replace(refundCompleteEvent, "2026-10-14 16:30:00", "invalid", 1), false},
		{"undated event prevents stale success", refundCompleteEvent + `,{"refundMoneyDetailList":[{"refundStatus":2}]}`, false},
		{"same time conflicting events", refundCompleteEvent + `,` + strings.ReplaceAll(refundCompleteEvent, `"refundStatus":3`, `"refundStatus":2`), false},
		{"empty", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at, err := parseWorkshopRefundCompletion([]byte(refundAssetBody("1234567890123456789012345", tc.events)), "1234567890123456789012345")
			if err != nil || (at != nil) != tc.complete {
				t.Fatalf("at=%v err=%v", at, err)
			}
			if at != nil && at.Format(time.RFC3339) != "2026-10-14T08:30:00Z" {
				t.Fatalf("incorrect completion time/timezone: %v", at)
			}
		})
	}
	for _, raw := range []string{`{`, `{"code":-101}`, `{"data":{}}`, `{"code":0,"data":null}`, refundAssetBody("456", refundCompleteEvent)} {
		if at, err := parseWorkshopRefundCompletion([]byte(raw), "123"); err == nil || at != nil {
			t.Fatalf("invalid envelope or wrong order accepted: %s", raw)
		}
	}
}

func TestWorkshopRefundID(t *testing.T) {
	for _, raw := range []string{`1234567890123456789012345`, `"1234567890123456789012345"`} {
		if got := workshopRefundID(json.RawMessage(raw)); got != "1234567890123456789012345" {
			t.Fatalf("lost refund ID precision: %q", got)
		}
	}
	for _, raw := range []string{"", "null", "0", `"0"`, "-1", "1.5", "{}"} {
		if got := workshopRefundID(json.RawMessage(raw)); got != "" {
			t.Fatalf("invalid refund ID accepted: %q", got)
		}
	}
}

func TestWorkshopRefundCompletionRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/mall-merchant-refund/refund/assetDetail" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		cookie, err := r.Cookie("SESSDATA")
		if err != nil || cookie.Value != "refund-test" {
			t.Error("missing correct merchant session")
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["afterSaleId"] != "1234567890123456789012345" || len(body) != 1 {
			t.Errorf("unexpected body: %v", body)
		}
		fmt.Fprint(w, refundAssetBody("123", refundCompleteEvent))
	}))
	defer server.Close()
	c := newWorkshopClient()
	c.shopURL = server.URL
	if at, err := c.refundCompletionTime(context.Background(), "SESSDATA=refund-test", "123", "1234567890123456789012345"); err != nil || at == nil {
		t.Fatalf("at=%v err=%v", at, err)
	}
}

func TestWorkshopRefundIDFromUpOrder(t *testing.T) {
	body := strings.Replace(workshopUpOrderBody, `"refundId":null,"refundStatus":0`, `"refundId":501164769280,"refundStatus":3`, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	c := newWorkshopClient()
	c.mallURL, c.shopURL = server.URL, server.URL
	v, err := c.refundVerdict(context.Background(), "SESSDATA=test", &model.BiliWorkshopRedemption{Source: WorkshopSourceWorkshop, ExternalOrderID: workshopUpOrderID})
	if err != nil || !v.Refunded || v.RefundID != "501164769280" {
		t.Fatalf("workshop refund reference: %+v %v", v, err)
	}
}

func TestWorkshopRefundTimeBackfill(t *testing.T) {
	s, product, _, _ := workshopFixture(t)
	if logger.L == nil {
		logger.Init("dev")
	}
	var account model.BiliWorkshopAccount
	if err := s.db.First(&account).Error; err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-200 * 24 * time.Hour).Truncate(time.Second)
	order := model.Order{Code: "refund-time-history", ProductID: product.ID, MerchantID: product.MerchantID, BuyerUserID: 20, Status: model.OrderStatusClosed, CurrencyCode: "BILI_WORKSHOP", Subtotal: "0", TotalAmount: "0", ClosedAt: &old}
	mustWorkshopCreate(t, s.db, &order)
	r := model.BiliWorkshopRedemption{ExternalOrderID: "900001", MerchantID: product.MerchantID, BuyerUserID: 20, ProductID: product.ID, OrderID: order.ID, AccountID: account.ID, ShopID: account.ShopID, ItemID: "300", ExternalSkuID: "400", Qty: 1, Source: WorkshopSourceShop, RevokedAt: &old, RefundCheckedAt: &old}
	mustWorkshopCreate(t, s.db, &r)
	if err := s.db.Model(&r).Update("created_at", old).Error; err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int64
	var fail atomic.Bool
	fail.Store(true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		if req.URL.Path == "/mall-merchant-refund/refund/assetDetail" {
			if fail.Load() {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			fmt.Fprint(w, refundAssetBody("900001", refundCompleteEvent))
			return
		}
		fmt.Fprint(w, `{"success":true,"code":0,"data":{"orderBasicVOList":[{"orderId":"900001","orderSkus":[{"itemsId":"999","skuId":"888","refundStatusCode":3,"refundId":"111"},{"itemsId":"300","skuId":"400","refundStatusCode":3,"refundId":"1234567890123456789012345"}]}]}}`)
	}))
	defer server.Close()
	s.client.shopURL, s.client.mallURL = server.URL, server.URL
	ctx := context.Background()
	if n, err := s.fillMissingRefundTimes(ctx, 0); err != nil || n != 0 || requests.Load() != 0 {
		t.Fatalf("zero limit: %d %v", n, err)
	}
	if n, err := s.fillMissingRefundTimes(ctx, 1); err != nil || n != 0 {
		t.Fatalf("failed API: %d %v", n, err)
	}
	var failed model.BiliWorkshopRedemption
	s.db.First(&failed, r.ID)
	if failed.RefundedAt != nil || failed.RefundCheckedAt == nil || !failed.RevokedAt.Equal(old) {
		t.Fatalf("failure invented a refund time: %+v", failed)
	}
	if failed.ExternalRefundID != "1234567890123456789012345" {
		t.Fatalf("wrong SKU refund ID: %s", failed.ExternalRefundID)
	}
	before := requests.Load()
	if n, err := s.fillMissingRefundTimes(ctx, 1); err != nil || n != 0 || requests.Load() != before {
		t.Fatalf("retry interval not respected: %d %v", n, err)
	}
	fail.Store(false)
	s.db.Model(&r).Update("refund_checked_at", old)
	if n, err := s.fillMissingRefundTimes(ctx, 1); err != nil || n != 1 {
		t.Fatalf("history backfill: %d %v", n, err)
	}
	var got model.BiliWorkshopRedemption
	s.db.First(&got, r.ID)
	if got.RefundedAt == nil || got.RefundedAt.UTC().Format(time.RFC3339) != "2026-10-14T08:30:00Z" || !got.RevokedAt.Equal(old) {
		t.Fatalf("incorrect times: %+v", got)
	}
	var savedOrder model.Order
	s.db.First(&savedOrder, order.ID)
	if savedOrder.Status != model.OrderStatusClosed || !savedOrder.ClosedAt.Equal(old) {
		t.Fatalf("backfill changed order: %+v", savedOrder)
	}
	before = requests.Load()
	s.db.Model(&r).Update("refund_checked_at", old)
	if n, err := s.fillMissingRefundTimes(ctx, 1); err != nil || n != 0 || requests.Load() != before {
		t.Fatalf("completed record queried again: %d %v", n, err)
	}
	// 即便调用者持有旧快照，也不能覆盖已经保存的实际时间。
	if s.recordRefundCompletion(ctx, &r, account.Cookie, "1234567890123456789012345") {
		t.Fatal("existing completion overwritten")
	}
}
