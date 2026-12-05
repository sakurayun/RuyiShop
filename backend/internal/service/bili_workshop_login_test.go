package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// workshopLoginService 打桩B站商家门户：身份（两家店）、选店、订单探活。
func workshopLoginService(t *testing.T) *BiliWorkshopService {
	t.Helper()
	db := workshopTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mall-merchant-portal/user/info":
			fmt.Fprint(w, `{"code":0,"data":{"uid":"100","merchants":[{"merchantId":"200","shopName":"甲店"},{"merchantId":"201","shopName":"乙店"}]}}`)
		case "/mall-merchant-items/user/shop/login":
			fmt.Fprint(w, `{"code":0}`)
		case "/mall-merchant-order/merchant/order/list":
			fmt.Fprint(w, `{"success":true,"code":0,"data":{"orderBasicVOList":[]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	svc := NewBiliWorkshop(db, nil, nil)
	svc.client.shopURL, svc.client.mallURL = server.URL, server.URL
	return svc
}

// 回归：upsert 冲突键曾是 merchant_id，而唯一索引是 (merchant_id, shop_id)，
// 保存 Cookie / 扫码选店直接报 SQLSTATE 42P10。
func TestWorkshopSaveCookieUpsertsPerShop(t *testing.T) {
	s := workshopLoginService(t)
	ctx := context.Background()
	m := model.Merchant{Code: "m", Name: "商家", IsEnabled: true}
	mustWorkshopCreate(t, s.db, &m)

	if err := s.SaveCookie(ctx, m.ID, "SESSDATA=a1", "200"); err != nil {
		t.Fatalf("首次保存: %v", err)
	}
	first, err := s.Account(m.ID)
	if err != nil || first.ShopID != "200" || first.ShopName != "甲店" || first.Cookie == "" {
		t.Fatalf("首次保存结果 %+v %v", first, err)
	}
	mustWorkshopCreate(t, s.db, &model.BiliWorkshopBinding{AccountID: first.ID, MerchantID: m.ID, ShopID: "200", ProductID: 1, SkuID: 1, ItemID: "300", ExternalSkuID: "400"})

	// 同店重登：更新原行，账号 id 不变，绑定继续有效。
	if err := s.SaveCookie(ctx, m.ID, "SESSDATA=a2", "200"); err != nil {
		t.Fatalf("同店重登: %v", err)
	}
	countWorkshop(t, s.db, &model.BiliWorkshopAccount{}, 1)
	again, _ := s.AccountByID(first.ID)
	if again.Cookie == first.Cookie {
		t.Fatal("同店重登没有刷新 Cookie")
	}

	// 登录另一家店：新增账号，商家页显示最近登录的店。
	time.Sleep(10 * time.Millisecond)
	if err := s.SaveCookie(ctx, m.ID, "SESSDATA=b1", "201"); err != nil {
		t.Fatalf("登录新店: %v", err)
	}
	countWorkshop(t, s.db, &model.BiliWorkshopAccount{}, 2)
	if cur, _ := s.Account(m.ID); cur.ShopID != "201" {
		t.Fatalf("商家页应显示最近登录的店，实际 %s", cur.ShopID)
	}

	// 多店断开：不能撞唯一索引；重登原店命中原账号。
	if err := s.Disconnect(ctx, m.ID); err != nil {
		t.Fatalf("多店断开: %v", err)
	}
	if _, err := s.connected(m.ID); err == nil {
		t.Fatal("断开后仍可用")
	}
	if err := s.SaveCookie(ctx, m.ID, "SESSDATA=a3", "200"); err != nil {
		t.Fatalf("断开后重登: %v", err)
	}
	countWorkshop(t, s.db, &model.BiliWorkshopAccount{}, 2)
	if cur, err := s.connected(m.ID); err != nil || cur.ID != first.ID {
		t.Fatalf("重登应命中原账号 id=%d，实际 %+v %v", first.ID, cur, err)
	}
}

// 扫码链路：CreateQR 同一操作者重复取码、SelectShop 写账号，同样依赖正确的冲突键。
func TestWorkshopQRLoginUpserts(t *testing.T) {
	s := workshopLoginService(t)
	ctx := context.Background()
	m := model.Merchant{Code: "m", Name: "商家", IsEnabled: true}
	mustWorkshopCreate(t, s.db, &m)

	for _, key := range []string{"k1", "k2"} {
		row := model.BiliWorkshopQR{MerchantID: m.ID, UserID: 10, Key: key, ExpiresAt: time.Now().Add(time.Minute)}
		if err := s.db.Clauses(workshopQRUpsert).Create(&row).Error; err != nil {
			t.Fatalf("取码 %s: %v", key, err)
		}
	}
	countWorkshop(t, s.db, &model.BiliWorkshopQR{}, 1)
	if err := s.db.Model(&model.BiliWorkshopQR{}).Where("merchant_id = ?", m.ID).Update("cookie", "SESSDATA=q").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.SelectShop(ctx, 10, m.ID, "k2", "201"); err != nil {
		t.Fatalf("扫码选店: %v", err)
	}
	a, err := s.connected(m.ID)
	if err != nil || a.ShopID != "201" || a.ShopName != "乙店" {
		t.Fatalf("扫码选店结果 %+v %v", a, err)
	}
	countWorkshop(t, s.db, &model.BiliWorkshopQR{}, 0)
}

// 只开了工坊、没有小店的B站账号：扫码与 Cookie 登录一样，靠工坊商品接口认出工坊店铺并绑定。
// 回归：扫码链路曾只看小店商家门户，门户读不出来就报错 / 只能选小店。
func TestWorkshopQRLoginWorkshopOnly(t *testing.T) {
	db := workshopTestDB(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mall-merchant-portal/user/info":
			fmt.Fprint(w, `{"code":83001002,"message":"用户未登录"}`) // 没有小店商家资格
		case "/mall-up-b/items/items_list":
			fmt.Fprint(w, `{"code":0,"data":{"shop":{"shopId":699112},"itemsPageInfo":{"total":0,"list":[]},"onSaleTotal":0,"draftTotal":0,"offSaleTotal":0,"allTotal":0}}`)
		case "/mall-up-c/order/list":
			fmt.Fprint(w, `{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	s := NewBiliWorkshop(db, nil, nil)
	s.client.shopURL, s.client.mallURL = server.URL, server.URL
	ctx := context.Background()
	m := model.Merchant{Code: "m", Name: "商家", IsEnabled: true}
	mustWorkshopCreate(t, db, &m)
	qr := model.BiliWorkshopQR{MerchantID: m.ID, UserID: 10, Key: "k", ExpiresAt: time.Now().Add(time.Minute), Cookie: "SESSDATA=q"}
	mustWorkshopCreate(t, db, &qr)

	view, err := s.PollQR(ctx, 10, m.ID, "k")
	if err != nil {
		t.Fatalf("扫码成功后不能因为没有小店而报错: %v", err)
	}
	if view.Status != "success" || len(view.Shops) != 0 || view.MallShopID != "699112" {
		t.Fatalf("应列出工坊店铺: %+v", view)
	}
	if err := s.SelectShop(ctx, 10, m.ID, "k", "123"); err == nil {
		t.Fatal("不属于该账号的店铺被接受")
	}
	if err := s.SelectShop(ctx, 10, m.ID, "k", "699112"); err != nil {
		t.Fatalf("扫码绑定工坊店铺: %v", err)
	}
	a, err := s.connected(m.ID)
	if err != nil || a.ShopID != "699112" || a.MallShopID != "699112" || a.ShopMerchantID != "" {
		t.Fatalf("工坊店铺账号 %+v %v", a, err)
	}
	countWorkshop(t, db, &model.BiliWorkshopQR{}, 0)
}
