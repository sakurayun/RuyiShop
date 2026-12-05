package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

func TestWorkshopUpOrderCarriesBuyer(t *testing.T) {
	o, err := parseWorkshopUpOrder([]byte(workshopUpOrderBody), workshopUpOrderID)
	if err != nil {
		t.Fatal(err)
	}
	n := o.normalize()
	if n.BuyerMid != "10730962" || n.BuyerName != "全科学弱老朱" {
		t.Fatalf("buyer = %q %q", n.BuyerMid, n.BuyerName)
	}
	// mid 缺失 / null / 0：兑换照常，只是没有买家信息
	for _, repl := range []string{`"mid":null,`, `"mid":0,`, `"mid":"abc",`, ``} {
		body := strings.Replace(workshopUpOrderBody, `"mid":10730962,`, repl, 1)
		o, err := parseWorkshopUpOrder([]byte(body), workshopUpOrderID)
		if err != nil {
			t.Fatalf("mid %q must not break parsing: %v", repl, err)
		}
		if got := o.normalize().BuyerMid; got != "" {
			t.Fatalf("mid %q → %q", repl, got)
		}
	}
	if v := biliMid([]byte(`"10730962"`)); v != "10730962" {
		t.Fatalf("string mid = %q", v)
	}
}

func TestNormalizeBiliFace(t *testing.T) {
	cases := map[string]string{
		"https://i0.hdslb.com/bfs/face/a.jpg": "https://i0.hdslb.com/bfs/face/a.jpg",
		"http://i1.hdslb.com/bfs/face/b.jpg":  "https://i1.hdslb.com/bfs/face/b.jpg",
		"//i2.hdslb.com/bfs/face/c.jpg":       "https://i2.hdslb.com/bfs/face/c.jpg",
		"https://evil.example.com/x.jpg":      "",
		"https://hdslb.com.evil.com/x.jpg":    "",
		"javascript:alert(1)":                 "",
		"":                                    "",
	}
	for in, want := range cases {
		if got := normalizeBiliFace(in); got != want {
			t.Fatalf("normalizeBiliFace(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBiliUserCard(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/card" || r.URL.Query().Get("mid") != "42" {
			fmt.Fprint(w, `{"code":-404,"message":"啥都木有"}`)
			return
		}
		fmt.Fprint(w, `{"code":0,"data":{"card":{"mid":"42","name":" 买家甲 ","face":"http://i0.hdslb.com/bfs/face/42.jpg"}}}`)
	}))
	defer server.Close()
	c := newWorkshopClient()
	c.apiURL = server.URL
	name, face, err := c.biliUserCard(context.Background(), "42")
	if err != nil || name != "买家甲" || face != "https://i0.hdslb.com/bfs/face/42.jpg" {
		t.Fatalf("card = %q %q %v", name, face, err)
	}
	if _, _, err := c.biliUserCard(context.Background(), "7"); err == nil {
		t.Fatal("non-zero code must be an error")
	}
}

// 补头像 / 补买家：巡检批量补头像并限频；列表带回买家信息，可按 mid / 昵称搜索。
func TestWorkshopRedemptionBuyerInfo(t *testing.T) {
	s, p, _, _ := workshopFixture(t)
	var cardCalls atomic.Int64
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cardCalls.Add(1)
		mid := r.URL.Query().Get("mid")
		if mid == "500" {
			fmt.Fprint(w, `{"code":-412,"message":"请求被拦截"}`)
			return
		}
		fmt.Fprintf(w, `{"code":0,"data":{"card":{"mid":%q,"name":"名片昵称%s","face":"https://i0.hdslb.com/bfs/face/%s.jpg"}}}`, mid, mid, mid)
	}))
	defer api.Close()
	s.client.apiURL = api.URL

	mk := func(ext string, orderID uint, mid, name string) model.BiliWorkshopRedemption {
		r := model.BiliWorkshopRedemption{ExternalOrderID: ext, MerchantID: p.MerchantID, BuyerUserID: 10, ProductID: p.ID,
			OrderID: orderID, AccountID: 1, ShopID: "200", ItemID: "300", ExternalSkuID: "400", Qty: 1, BuyerMid: mid, BuyerName: name}
		mustWorkshopCreate(t, s.db, &r)
		return r
	}
	withMid := mk("9001", 1, "123", "订单昵称")
	blocked := mk("9002", 2, "500", "被拦截")
	legacy := mk("9003", 3, "", "")

	ctx := context.Background()
	if n := s.fillMissingBuyerFaces(ctx, 10); n != 2 {
		t.Fatalf("filled %d rows, want 2 (legacy row has no mid yet)", n)
	}
	var got model.BiliWorkshopRedemption
	load := func(id uint) {
		got = model.BiliWorkshopRedemption{}
		s.db.First(&got, id)
	}
	load(withMid.ID)
	if got.BuyerFace != "https://i0.hdslb.com/bfs/face/123.jpg" || got.BuyerName != "名片昵称123" || got.BuyerInfoAt == nil {
		t.Fatalf("filled row = %+v", got)
	}
	load(blocked.ID)
	if got.BuyerFace != "" || got.BuyerName != "被拦截" || got.BuyerInfoAt == nil {
		t.Fatalf("failed lookup must keep data and record the attempt: %+v", got)
	}
	// 失败的在 24 小时内不再重试
	calls := cardCalls.Load()
	if n := s.fillMissingBuyerFaces(ctx, 10); n != 0 || cardCalls.Load() != calls {
		t.Fatalf("retried too soon: n=%d calls=%d→%d", n, calls, cardCalls.Load())
	}
	s.db.Model(&model.BiliWorkshopRedemption{}).Where("id = ?", blocked.ID).Update("buyer_info_at", time.Now().Add(-25*time.Hour))
	if n := s.fillMissingBuyerFaces(ctx, 10); n != 1 {
		t.Fatalf("should retry after the window, n=%d", n)
	}

	// 巡检补齐旧记录的 mid / 昵称；已有的不覆盖
	s.recordBuyer(ctx, &legacy, "777", "巡检查到的昵称")
	s.recordBuyer(ctx, &withMid, "999", "不应覆盖")
	load(legacy.ID)
	if got.BuyerMid != "777" || got.BuyerName != "巡检查到的昵称" {
		t.Fatalf("legacy backfill = %+v", got)
	}
	load(withMid.ID)
	if got.BuyerMid != "123" {
		t.Fatalf("existing buyer overwritten: %+v", got)
	}

	rows, total, err := s.Redemptions(WorkshopRedemptionFilter{MerchantID: p.MerchantID, Keyword: "123"})
	if err != nil || total != 1 || rows[0].BiliMid != "123" || rows[0].BiliFace == "" || rows[0].BiliName != "名片昵称123" {
		t.Fatalf("search by mid = %+v %d %v", rows, total, err)
	}
	if _, total, _ = s.Redemptions(WorkshopRedemptionFilter{MerchantID: p.MerchantID, Keyword: "巡检查到"}); total != 1 {
		t.Fatalf("search by bili name total=%d", total)
	}
}
