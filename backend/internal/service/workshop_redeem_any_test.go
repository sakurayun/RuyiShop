package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// redeemAnyFixture 两家B站店铺（各绑一个商城商品）+ 打桩的B站订单接口：
//
//	订单 111 只在乙店（商品 B），222 只在甲店（商品 A），999 = B站接口故障，其余查无此单。
type redeemAnyFixture struct {
	svc        *BiliWorkshopService
	prodA      model.Product
	prodB      model.Product
	mu         sync.Mutex
	orderCalls map[string]int
}

func (f *redeemAnyFixture) calls(order string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.orderCalls[order]
}

func newRedeemAnyFixture(t *testing.T) *redeemAnyFixture {
	t.Helper()
	db := workshopTestDB(t)
	if err := db.AutoMigrate(&model.WorkshopRedeemAttempt{}, &model.WorkshopRedeemGuard{}, &model.ProductCategory{}); err != nil {
		t.Fatal(err)
	}
	f := &redeemAnyFixture{orderCalls: map[string]int{}}
	m := model.Merchant{Code: "redeem-any", Name: "店", IsEnabled: true}
	mustWorkshopCreate(t, db, &m)
	for _, u := range []uint{20, 21, 30, 31, 1} {
		mustWorkshopCreate(t, db, &model.User{Base: model.Base{ID: u}, Username: fmt.Sprintf("u%d", u), Email: fmt.Sprintf("u%d@example.com", u), PasswordHash: "x", Status: model.UserStatusActive})
	}
	type shop struct {
		prod   *model.Product
		code   string
		shopID string
		cookie string
		item   string
		ext    string
	}
	for _, s := range []shop{
		{&f.prodA, "redeem-a", "200", "SESSDATA=shop1", "300", "400"},
		{&f.prodB, "redeem-b", "201", "SESSDATA=shop2", "301", "401"},
	} {
		*s.prod = model.Product{MerchantID: m.ID, Code: s.code, Name: "商品 " + s.code, Status: model.ProductStatusListed, ProductType: model.ProductTypeVirtual}
		mustWorkshopCreate(t, db, s.prod)
		sku := model.Sku{ProductID: s.prod.ID, Code: s.code + "-sku", Status: model.SkuStatusActive, StockTotal: 20}
		mustWorkshopCreate(t, db, &sku)
		acc := model.BiliWorkshopAccount{MerchantID: m.ID, BiliUID: "1" + s.shopID, ShopID: s.shopID, Cookie: s.cookie, IsEnabled: true}
		mustWorkshopCreate(t, db, &acc)
		mustWorkshopCreate(t, db, &model.BiliWorkshopBinding{AccountID: acc.ID, MerchantID: m.ID, ShopID: s.shopID, ProductID: s.prod.ID,
			SkuID: sku.ID, ItemID: s.item, ExternalSkuID: s.ext, Source: WorkshopSourceShop})
	}
	owned := map[string]struct{ cookie, item, sku string }{
		"111": {"shop2", "301", "401"},
		"222": {"shop1", "300", "400"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			OrderID string `json:"orderId"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.orderCalls[body.OrderID]++
		f.mu.Unlock()
		if body.OrderID == "999" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/mall-up-c/order/list" {
			w.Write([]byte(`{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`))
			return
		}
		o, ok := owned[body.OrderID]
		if !ok || !strings.Contains(r.Header.Get("Cookie"), o.cookie) {
			w.Write([]byte(`{"success":true,"code":0,"data":{"orderBasicVOList":[]}}`))
			return
		}
		fmt.Fprintf(w, `{"success":true,"code":0,"data":{"orderBasicVOList":[{"orderId":%q,"realPay":100,"statusCode":5,"status":"已完成","orderSkus":[{"itemsId":%q,"skuId":%q,"skuNum":1,"refundStatusCode":0,"refundStatus":"-","refundId":null}]}]}}`,
			body.OrderID, o.item, o.sku)
	}))
	t.Cleanup(server.Close)
	f.svc = NewBiliWorkshop(db, NewMallOrder(db, nil, nil), nil)
	f.svc.client.shopURL, f.svc.client.mallURL = server.URL, server.URL
	return f
}

func (f *redeemAnyFixture) any(t *testing.T, user uint, order string) (*WorkshopRedeemResult, error) {
	t.Helper()
	return f.svc.RedeemAnyGuarded(context.Background(), user, WorkshopRedeemAnyInput{OrderID: order}, WorkshopRedeemMeta{ClientID: "psc_owl_filter", IP: "127.0.0.1"})
}

func (f *redeemAnyFixture) status(t *testing.T, user uint) *WorkshopRedeemStatus {
	t.Helper()
	st, err := f.svc.RedeemStatus(user)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// 只输订单号：在全部店铺里找到它并兑换成对应商品；失败计数，成功清零；本人重复兑换返回原订单，别人的算失败。
func TestRedeemAnyFindsTheOrderInAnyShop(t *testing.T) {
	f := newRedeemAnyFixture(t)
	if _, err := f.any(t, 20, "123456"); err == nil || !strings.Contains(err.Error(), "没有找到这笔B站订单") || !strings.Contains(err.Error(), "连续失败 1 次") ||
		strings.Contains(err.Error(), "店铺 20") {
		t.Fatalf("unknown order: %v", err)
	}
	if st := f.status(t, 20); st.Failures != 1 || st.Blocked || st.Remaining != 4 {
		t.Fatalf("status after a miss: %+v", st)
	}
	res, err := f.any(t, 20, "111")
	if err != nil {
		t.Fatalf("redeem 111: %v", err)
	}
	if res.Order == nil || res.Product == nil || res.Product.Code != f.prodB.Code || res.Already || res.NeedAddress {
		t.Fatalf("result: %+v product=%+v", res, res.Product)
	}
	if st := f.status(t, 20); st.Failures != 0 {
		t.Fatalf("success must reset the count: %+v", st)
	}
	again, err := f.any(t, 20, "111")
	if err != nil || !again.Already || again.Order.ID != res.Order.ID {
		t.Fatalf("same user again: %+v %v", again, err)
	}
	if _, err := f.any(t, 21, "111"); err == nil || !strings.Contains(err.Error(), "已经兑换") {
		t.Fatalf("someone else's order: %v", err)
	}
	if st := f.status(t, 21); st.Failures != 1 {
		t.Fatalf("redeeming another user's order counts: %+v", st)
	}
	rows, total, err := f.svc.AdminRedeemAttempts(WorkshopRedeemAttemptFilter{UserID: 20})
	if err != nil || total != 3 {
		t.Fatalf("attempts of user 20: %d %v", total, err)
	}
	if rows[0].Result != model.WorkshopRedeemResultSuccess || rows[2].Result != model.WorkshopRedeemResultFailed || !rows[2].Counted ||
		rows[1].ProductCode != f.prodB.Code || rows[1].OrderCode == "" || rows[1].ClientID != "psc_owl_filter" {
		t.Fatalf("attempt log: %+v", rows)
	}
}

// 快捷兑换与商品页兑换共用 5 次：满 5 次禁用（订单对了也不再查），超管解除后恢复。
func TestRedeemGuardBlocksAfterFiveFailuresAcrossEntries(t *testing.T) {
	f := newRedeemAnyFixture(t)
	ctx := context.Background()
	for i, order := range []string{"123", "abc", "124"} {
		if _, err := f.any(t, 30, order); err == nil {
			t.Fatalf("global miss %d succeeded", i)
		}
	}
	// 商品页：别的商品的订单（111 属于商品 B）与查无此单都计入。
	if _, err := f.svc.RedeemGuarded(ctx, 30, f.prodA.Code, WorkshopRedeemInput{OrderID: "111"}, WorkshopRedeemMeta{}); err == nil {
		t.Fatal("order of another product redeemed on product A")
	}
	if st := f.status(t, 30); st.Failures != 4 || st.Blocked {
		t.Fatalf("after four: %+v", st)
	}
	_, err := f.svc.RedeemGuarded(ctx, 30, f.prodA.Code, WorkshopRedeemInput{OrderID: "125"}, WorkshopRedeemMeta{})
	if !errors.Is(err, ErrWorkshopRedeemBlocked) {
		t.Fatalf("fifth failure must block: %v", err)
	}
	if st := f.status(t, 30); !st.Blocked || st.Remaining != 0 {
		t.Fatalf("blocked status: %+v", st)
	}
	calls := f.calls("222")
	if _, err := f.any(t, 30, "222"); !errors.Is(err, ErrWorkshopRedeemBlocked) {
		t.Fatalf("blocked user redeemed: %v", err)
	}
	if f.calls("222") != calls {
		t.Fatal("a blocked user's order must not be looked up")
	}

	guards, total, err := f.svc.AdminRedeemGuards(WorkshopRedeemGuardFilter{Status: "blocked"})
	if err != nil || total != 1 || guards[0].UserID != 30 || guards[0].Attempts != 6 {
		t.Fatalf("blocked list: %+v %d %v", guards, total, err)
	}
	stats, err := f.svc.AdminRedeemStats()
	if err != nil || stats.BlockedUsers != 1 || stats.All.Blocked != 1 || stats.All.Failures != 5 {
		t.Fatalf("stats: %+v %v", stats, err)
	}

	if _, err := f.svc.AdminResetRedeemGuard(1, 30, "核实为本人"); err != nil {
		t.Fatal(err)
	}
	if st := f.status(t, 30); st.Blocked || st.Failures != 0 {
		t.Fatalf("after reset: %+v", st)
	}
	if _, err := f.any(t, 30, "222"); err != nil {
		t.Fatalf("redeem after reset: %v", err)
	}
	rows, _, err := f.svc.AdminRedeemAttempts(WorkshopRedeemAttemptFilter{UserID: 30, Result: model.WorkshopRedeemResultReset})
	if err != nil || len(rows) != 1 || rows[0].OperatorUsername != "u1" || !strings.Contains(rows[0].Message, "核实为本人") {
		t.Fatalf("reset audit: %+v %v", rows, err)
	}

	// 手动禁用。
	if _, err := f.svc.AdminBlockRedeemGuard(1, 31, "测试"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.any(t, 31, "111"); !errors.Is(err, ErrWorkshopRedeemBlocked) {
		t.Fatalf("manually blocked user: %v", err)
	}
}

// 同一张B站订单被多个用户同时兑换（快捷兑换与商品页兑换混合）：只能有一个人成功，
// 只产生一条兑换记录、一个商城订单；其余人都失败。
func TestRedeemSameOrderConcurrentlyByManyUsers(t *testing.T) {
	f := newRedeemAnyFixture(t)
	db := f.svc.db
	users := []uint{}
	for u := uint(100); u < 110; u++ {
		mustWorkshopCreate(t, db, &model.User{Base: model.Base{ID: u}, Username: fmt.Sprintf("race%d", u), Email: fmt.Sprintf("race%d@example.com", u), PasswordHash: "x", Status: model.UserStatusActive})
		users = append(users, u)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := []uint{}
	for i, u := range users {
		wg.Add(1)
		go func(i int, u uint) {
			defer wg.Done()
			var err error
			if i%2 == 0 {
				_, err = f.any(t, u, "111")
			} else {
				_, err = f.svc.RedeemGuarded(context.Background(), u, f.prodB.Code, WorkshopRedeemInput{OrderID: "111"}, WorkshopRedeemMeta{})
			}
			if err == nil {
				mu.Lock()
				winners = append(winners, u)
				mu.Unlock()
			}
		}(i, u)
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("exactly one user may redeem the order, got %v", winners)
	}
	countWorkshop(t, db, &model.BiliWorkshopRedemption{}, 1)
	countWorkshop(t, db, &model.Order{}, 1)
	var r model.BiliWorkshopRedemption
	if err := db.First(&r).Error; err != nil || r.BuyerUserID != winners[0] || r.ExternalOrderID != "111" {
		t.Fatalf("redemption %+v %v", r, err)
	}
	// 之后任何人（包括胜者以外的人换入口）都不能再兑换它；胜者再次兑换只拿回原订单。
	for _, u := range users {
		res, err := f.any(t, u, "111")
		if u == winners[0] {
			if err != nil || !res.Already {
				t.Fatalf("winner again: %+v %v", res, err)
			}
			continue
		}
		if err == nil {
			t.Fatalf("user %d redeemed an already redeemed order", u)
		}
	}
	countWorkshop(t, db, &model.BiliWorkshopRedemption{}, 1)
	countWorkshop(t, db, &model.Order{}, 1)
}

// B站接口故障不是用户的错：不计入，永远不会因此被禁用。
func TestRedeemOutageDoesNotCount(t *testing.T) {
	f := newRedeemAnyFixture(t)
	for i := 0; i < model.WorkshopRedeemMaxFailures+1; i++ {
		_, err := f.any(t, 20, "999")
		if err == nil || errors.Is(err, ErrWorkshopRedeemBlocked) || strings.Contains(err.Error(), "连续失败") {
			t.Fatalf("outage %d: %v", i, err)
		}
	}
	if st := f.status(t, 20); st.Failures != 0 || st.Blocked {
		t.Fatalf("outages counted: %+v", st)
	}
	rows, _, _ := f.svc.AdminRedeemAttempts(WorkshopRedeemAttemptFilter{UserID: 20, Result: model.WorkshopRedeemResultError})
	if len(rows) != model.WorkshopRedeemMaxFailures+1 {
		t.Fatalf("outage attempts logged as error: %d", len(rows))
	}
	// 用户只看到「暂时无法查询」；哪家店、什么故障只在兑换记录里。
	_, err := f.any(t, 21, "999")
	if err == nil || strings.Contains(err.Error(), "店铺 20") || strings.Contains(err.Error(), "接口") || !strings.Contains(err.Error(), "暂时无法查询") {
		t.Fatalf("outage message shown to the user: %v", err)
	}
	rows, _, _ = f.svc.AdminRedeemAttempts(WorkshopRedeemAttemptFilter{UserID: 21})
	if len(rows) != 1 || !strings.Contains(rows[0].Message, "店铺 20") || !strings.Contains(rows[0].Message, "用户看到") {
		t.Fatalf("outage detail should stay in the attempt log: %+v", rows)
	}
}
