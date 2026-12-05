package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// newMultiShopService 构造一个只接了 HTTP 打桩的服务，用于验证逐店查单的分流逻辑。
// 不碰数据库：accountsForProduct 的结果由调用方直接传进 redeemAcrossShops。
func newMultiShopService(t *testing.T, handler http.HandlerFunc) *BiliWorkshopService {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := newWorkshopClient()
	c.mallURL, c.shopURL = server.URL, server.URL
	return &BiliWorkshopService{client: c}
}

func acct(id uint, label string) model.BiliWorkshopAccount {
	return model.BiliWorkshopAccount{
		Base:      model.Base{ID: id},
		ShopID:    "70011" + string(rune('0'+id)),
		Label:     label,
		Cookie:    "SESSDATA=s",
		IsEnabled: true,
	}
}

// TestRedeemAcrossShopsFindsInAnyShop 订单只存在于其中一家店时必须能命中它。
//
// 并发查询下无法按调用次数断言，改为按 Cookie 区分店铺、断言命中的是正确那家。
func TestRedeemAcrossShopsFindsInAnyShop(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		// 只有乙店（cookie 含 shop2）有这张单。
		if strings.Contains(r.Header.Get("Cookie"), "shop2") {
			w.Write([]byte(workshopUpOrderBody))
			return
		}
		w.Write([]byte(`{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`))
	})
	a, b := acct(1, "甲店"), acct(2, "乙店")
	a.Cookie, b.Cookie = "SESSDATA=shop1", "SESSDATA=shop2"
	hit, err := svc.redeemAcrossShops(context.Background(),
		[]model.BiliWorkshopAccount{a, b}, nil, workshopUpOrderID, WorkshopSourceWorkshop)
	if err != nil {
		t.Fatalf("应当命中乙店: %v", err)
	}
	if hit.Account.ID != 2 {
		t.Fatalf("命中的应是乙店，实际 account_id=%d", hit.Account.ID)
	}
}

// TestRedeemAcrossShopsIneligibleBeatsMisses 订单找到了但不合格时，
// 必须上报「未收货」这个准确原因，而不能被其它店的「找不到」盖掉。
//
// 这是并发化后最容易错的地方：miss 通常比命中更快返回，
// 若按先到先得就会把有用的原因丢掉。
func TestRedeemAcrossShopsIneligibleBeatsMisses(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		// 只有丙店持有这张单，且它未收货；甲乙两店都查不到。
		if strings.Contains(r.Header.Get("Cookie"), "shop3") {
			w.Write([]byte(strings.Replace(workshopUpOrderBody,
				`"receiveTime":1784082083`, `"receiveTime":0`, 1)))
			return
		}
		w.Write([]byte(`{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`))
	})
	a, b, c := acct(1, "甲店"), acct(2, "乙店"), acct(3, "丙店")
	a.Cookie, b.Cookie, c.Cookie = "SESSDATA=shop1", "SESSDATA=shop2", "SESSDATA=shop3"
	_, err := svc.redeemAcrossShops(context.Background(),
		[]model.BiliWorkshopAccount{a, b, c}, nil, workshopUpOrderID, WorkshopSourceWorkshop)
	if err == nil || !strings.Contains(err.Error(), "尚未确认收货") {
		t.Fatalf("不合格原因必须优先于「找不到」，实际: %v", err)
	}
}

// TestRedeemAcrossShopsHitBeatsIneligible 命中优先于任何错误。
func TestRedeemAcrossShopsHitBeatsIneligible(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Cookie"), "shop2") {
			w.Write([]byte(workshopUpOrderBody))
			return
		}
		w.Write([]byte(strings.Replace(workshopUpOrderBody,
			`"receiveTime":1784082083`, `"receiveTime":0`, 1)))
	})
	a, b := acct(1, "甲店"), acct(2, "乙店")
	a.Cookie, b.Cookie = "SESSDATA=shop1", "SESSDATA=shop2"
	hit, err := svc.redeemAcrossShops(context.Background(),
		[]model.BiliWorkshopAccount{a, b}, nil, workshopUpOrderID, WorkshopSourceWorkshop)
	if err != nil || hit == nil || hit.Account.ID != 2 {
		t.Fatalf("有命中时不应上报不合格: hit=%+v err=%v", hit, err)
	}
}

// TestRedeemAcrossShopsAggregatesMisses 全部未命中：兑换记录里要有各店的失败原因，给用户看的说法里不能有店铺信息。
func TestRedeemAcrossShopsAggregatesMisses(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`))
	})
	_, err := svc.redeemAcrossShops(context.Background(),
		[]model.BiliWorkshopAccount{acct(1, "甲店"), acct(2, "乙店")}, nil,
		workshopUpOrderID, WorkshopSourceWorkshop)
	if err == nil {
		t.Fatal("全部未命中应当报错")
	}
	if msg := err.Error(); strings.Contains(msg, "甲店") || strings.Contains(msg, "乙店") || !strings.Contains(msg, "核对订单号") {
		t.Fatalf("给用户看的说法不该带店铺信息: %s", msg)
	}
	logged := redeemLogMessage(err)
	for _, want := range []string{"2 个B站店铺", "甲店", "乙店"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("兑换记录应含 %q，实际: %s", want, logged)
		}
	}
}

// TestRedeemAcrossShopsHidesShopLoginState 店铺的B站登录失效：用户只看到「暂时无法查询」，不计入失败次数；
// 店铺号与「登录已失效」只进兑换记录。
func TestRedeemAcrossShopsHidesShopLoginState(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":-101,"message":"账号未登录"}`))
	})
	_, err := svc.redeemAcrossShops(context.Background(),
		[]model.BiliWorkshopAccount{acct(1, "甲店")}, nil, workshopUpOrderID, WorkshopSourceWorkshop)
	if err == nil {
		t.Fatal("店铺登录失效应当报错")
	}
	msg := err.Error()
	for _, leak := range []string{"甲店", "登录", "店主重新", "接口"} {
		if strings.Contains(msg, leak) {
			t.Fatalf("给用户看的说法不该含 %q: %s", leak, msg)
		}
	}
	if countsAsFailure(err) {
		t.Fatal("店铺的问题不该计入用户的失败次数")
	}
	if logged := redeemLogMessage(err); !strings.Contains(logged, "甲店") || !strings.Contains(logged, "登录已失效") {
		t.Fatalf("兑换记录应含店铺与原因，实际: %s", logged)
	}
}

// TestRedeemAcrossShopsNoAccounts 商品一个店铺都没绑时给出明确提示。
func TestRedeemAcrossShopsNoAccounts(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("不该发起任何请求")
	})
	_, err := svc.redeemAcrossShops(context.Background(), nil, nil, workshopUpOrderID, WorkshopSourceWorkshop)
	if err == nil || !strings.Contains(err.Error(), "暂时不能用B站订单兑换") || countsAsFailure(err) ||
		!strings.Contains(redeemLogMessage(err), "尚未绑定任何可用的B站店铺") {
		t.Fatalf("实际: %v / %s", err, redeemLogMessage(err))
	}
	// 绑定的店铺都没登录B站：同样不算用户的错，兑换记录里写明是哪家店。
	_, err = svc.redeemAcrossShops(context.Background(), nil, []model.BiliWorkshopAccount{acct(2, "乙店")},
		workshopUpOrderID, WorkshopSourceWorkshop)
	if err == nil || strings.Contains(err.Error(), "乙店") || countsAsFailure(err) || !strings.Contains(redeemLogMessage(err), "乙店") {
		t.Fatalf("全部未登录: %v / %s", err, redeemLogMessage(err))
	}
}

// TestRedeemAcrossShopsOfflineShopIsNotAMiss 有店铺B站登录失效时，另一家店「查无此单」也要提示可能是店铺查不了；
// 兑换记录里列出没查的店。
func TestRedeemAcrossShopsOfflineShopIsNotAMiss(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`))
	})
	_, err := svc.redeemAcrossShops(context.Background(), []model.BiliWorkshopAccount{acct(1, "甲店")},
		[]model.BiliWorkshopAccount{acct(2, "乙店")}, workshopUpOrderID, WorkshopSourceWorkshop)
	if err == nil || !strings.Contains(err.Error(), "店铺暂时无法查询") || strings.Contains(err.Error(), "乙店") {
		t.Fatalf("实际: %v", err)
	}
	if logged := redeemLogMessage(err); !strings.Contains(logged, "2 个B站店铺") || !strings.Contains(logged, "乙店：B站登录已失效") {
		t.Fatalf("兑换记录: %s", logged)
	}
}

// TestRedeemAcrossShopsRespectsContext 总预算耗尽时不再继续往下查。
func TestRedeemAcrossShopsRespectsContext(t *testing.T) {
	svc := newMultiShopService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("ctx 已取消，不该发起请求")
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.redeemAcrossShops(ctx,
		[]model.BiliWorkshopAccount{acct(1, "甲店")}, nil,
		workshopUpOrderID, WorkshopSourceWorkshop); err == nil ||
		!strings.Contains(err.Error(), "超时") {
		t.Fatalf("实际: %v", err)
	}
}

func TestWorkshopAccountLabel(t *testing.T) {
	if got := workshopAccountLabel(model.BiliWorkshopAccount{Label: "甲店", ShopName: "X"}); got != "甲店" {
		t.Fatalf("备注优先: %q", got)
	}
	if got := workshopAccountLabel(model.BiliWorkshopAccount{ShopName: "某某小店"}); got != "某某小店" {
		t.Fatalf("回落店名: %q", got)
	}
	if got := workshopAccountLabel(model.BiliWorkshopAccount{ShopID: "699112"}); got != "店铺 699112" {
		t.Fatalf("最终回落ID: %q", got)
	}
}
