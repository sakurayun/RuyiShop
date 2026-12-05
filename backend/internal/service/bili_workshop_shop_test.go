package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 小店商家后台 items/list 的真实响应（店主提供的样例，删去了与解析无关的字段）。
const shopItemsBody = `{"code":0,"message":"success","data":{"total":1,"list":[{"merchantId":10927647,"itemsId":42273325,
"name":"「首发三百单优惠」Owl 直播滤镜软件","img":"//i0.hdslb.com/bfs/mall/mall/63/86/8e9dbb3540865c65fcc3d2bba2a9a67f.png",
"cateId":28720,"cateName":"计算机/互联网/人工智能","status":1,"banStatus":0,"saleType":10,"skuList":[
{"itemsId":42273325,"skuId":4013160953,"price":25.0,"skuImg":"","specs":[{"specId":84907,"specValue":7333439}],
 "specList":[{"specKeyId":84907,"specKeyName":"开售首发","specValueId":7333439,"specValueName":"包月"}],"stock":150,"sales":0,"fansPrice":20.00},
{"itemsId":42273325,"skuId":4013160954,"price":198.0,"skuImg":"","specList":[{"specKeyId":84907,"specKeyName":"开售首发","specValueId":7333440,"specValueName":"包年"}],
 "stock":150,"sales":3,"fansPrice":138.00},
{"itemsId":42273325,"skuId":4013161011,"price":0.01,"skuImg":"","specList":[{"specKeyId":84907,"specKeyName":"开售首发","specValueId":7333441,"specValueName":"一天体验"}],
 "stock":150,"sales":0,"fansPrice":null}]}],"pageNum":1,"pageSize":10,"pages":1},"errtag":0}`

// 小店商家后台订单接口的真实响应（店主提供的样例）。
const shopOrderID = "8001449267008431"
const shopOrderBody = `{"success":true,"data":{"orderBasicVOList":[{"orderId":8001449267008431,"realPay":0.01,"status":"已完成",
"statusCode":5,"orderType":"虚拟成品订单","orderCreateTime":"2026-10-04 01:35:13","orderSkus":[{"skuOrderId":8001449267008431,
"orderId":8001449267008431,"skuId":4013161011,"skuNum":1,"itemsId":42273325,"itemsName":"「首发三百单优惠」Owl 直播滤镜软件",
"price":0.01,"skuSpec":"开售首发:一天体验","refundStatus":"-","refundStatusCode":0,"refundId":null}],
"mid":3493271472966575,"nick":"云儿真的好累"}],"total":1},"header":null,"code":0,"message":"success"}`

func TestParseShopItemsSample(t *testing.T) {
	page, err := parseShopItems([]byte(shopItemsBody), 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || page.ShopID != "10927647" || len(page.Items) != 1 {
		t.Fatalf("page = %+v", page)
	}
	it := page.Items[0]
	if it.ItemID != "42273325" || !it.OnSale || it.StatusText != "出售中" || it.SkuCount != 3 || !it.MultiSku {
		t.Fatalf("item = %+v", it)
	}
	if it.Cover != "https://i0.hdslb.com/bfs/mall/mall/63/86/8e9dbb3540865c65fcc3d2bba2a9a67f.png" {
		t.Fatalf("cover = %q", it.Cover)
	}
	// 价格是「元」：25.0 → 2500 分，0.01 → 1 分；最低价 / 最低粉丝价 / 库存合计 / 销量合计。
	if it.Price != 1 || it.DiscountPrice != 2000 || it.Stock != 450 || it.Sales != 3 {
		t.Fatalf("item totals = %+v", it)
	}
	want := []struct {
		id, label   string
		price, fans int64
	}{
		{"4013160953", "开售首发：包月", 2500, 2000},
		{"4013160954", "开售首发：包年", 19800, 13800},
		{"4013161011", "开售首发：一天体验", 1, 0},
	}
	for i, w := range want {
		s := it.Skus[i]
		if s.SkuID != w.id || s.Label != w.label || s.Price != w.price || s.DiscountPrice != w.fans || s.Stock != 150 || s.Image != it.Cover || s.ItemID != "42273325" {
			t.Fatalf("sku %d = %+v, want %+v", i, s, w)
		}
	}
	if len(it.Skus[0].Specs) != 1 || it.Skus[0].Specs[0].SpecName != "开售首发" || it.Skus[0].Specs[0].ValueID != "7333439" {
		t.Fatalf("specs = %+v", it.Skus[0].Specs)
	}
}

func TestParseShopItemsErrors(t *testing.T) {
	if _, err := parseShopItems([]byte(`{"code":83000005,"message":"登录状态异常, 请刷新页面"}`), 1, 10); !errors.Is(err, errShopSession) {
		t.Fatalf("登录状态异常 err = %v", err)
	}
	if _, err := parseShopItems([]byte(`{"code":83001002,"message":"用户未登录"}`), 1, 10); !errors.Is(err, errShopSession) {
		t.Fatalf("未登录 err = %v", err)
	}
	if _, err := parseShopItems([]byte(`{"code":500,"message":"系统繁忙"}`), 1, 10); err == nil || !strings.Contains(err.Error(), "系统繁忙") {
		t.Fatalf("其它错误应带上B站提示: %v", err)
	}
}

func TestShopOrderSampleBuyerAndSpec(t *testing.T) {
	row, err := parseWorkshopOrder([]byte(shopOrderBody), shopOrderID)
	if err != nil {
		t.Fatal(err)
	}
	if err := eligibleWorkshopOrder(row); err != nil {
		t.Fatalf("已完成、实付 0.01 的订单应可兑换: %v", err)
	}
	o := row.normalize()
	if o.Source != WorkshopSourceShop || o.BuyerMid != "3493271472966575" || o.BuyerName != "云儿真的好累" || len(o.SKUs) != 1 {
		t.Fatalf("order = %+v", o)
	}
	l := o.SKUs[0]
	if l.ItemID != "42273325" || l.SkuID != "4013161011" || l.Qty != 1 || l.SpecDesc != "开售首发:一天体验" || l.Ineligible != nil {
		t.Fatalf("line = %+v", l)
	}
	if _, err := parseWorkshopOrder([]byte(`{"code":83000005,"message":"登录状态异常"}`), shopOrderID); !errors.Is(err, errShopSession) {
		t.Fatalf("会话失效应返回 errShopSession: %v", err)
	}
}

// shopStub 小店商家后台的打桩：选店前（Cookie 里没有 mms=1）商品 / 订单接口回 83000005；
// expired 时 user/info 也回未登录（SESSDATA 过期）。
func shopStub(t *testing.T, expired bool, calls *atomic.Int64, onItems func(body map[string]any) string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		selected := strings.Contains(r.Header.Get("Cookie"), "mms=1")
		switch r.URL.Path {
		case "/mall-merchant-portal/user/info":
			if expired {
				fmt.Fprint(w, `{"code":83001002,"message":"用户未登录"}`)
				return
			}
			fmt.Fprint(w, `{"code":0,"data":{"uid":"9","merchants":[{"merchantId":10927647,"shopName":"Owl 小店"}]}}`)
		case "/mall-merchant-items/user/shop/login":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["bindShopId"] != "10927647" {
				t.Errorf("selected shop = %v", body)
			}
			http.SetCookie(w, &http.Cookie{Name: "mms", Value: "1", Path: "/"})
			fmt.Fprint(w, `{"code":0}`)
		case "/mall-merchant-items/items/list":
			if !selected {
				fmt.Fprint(w, `{"code":83000005,"message":"登录状态异常, 请刷新页面"}`)
				return
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			fmt.Fprint(w, onItems(body))
		case "/mall-merchant-order/merchant/order/list":
			if !selected {
				fmt.Fprint(w, `{"code":83000005,"message":"登录状态异常, 请刷新页面"}`)
				return
			}
			fmt.Fprint(w, shopOrderBody)
		case "/mall-up-c/order/list":
			fmt.Fprint(w, `{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func stubClient(server *httptest.Server) *workshopClient {
	c := newWorkshopClient()
	c.shopURL, c.mallURL = server.URL, server.URL
	return c
}

// 小店接口回「登录状态异常」时自动重新选店、重试一次，并把新 Cookie 交给 OnRefresh 存回账号。
func TestShopSessionReselectsAndRetries(t *testing.T) {
	calls := &atomic.Int64{}
	server := shopStub(t, false, calls, func(map[string]any) string { return shopItemsBody })
	c := stubClient(server)
	var refreshed, merchant string
	sess := &shopSession{Cookie: "SESSDATA=s", OnRefresh: func(cookie, m string) { refreshed, merchant = cookie, m }}
	page, err := c.shopItems(context.Background(), sess, shopItemQuery{Status: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || !strings.Contains(refreshed, "mms=1") || !strings.Contains(refreshed, "SESSDATA=s") || merchant != "10927647" {
		t.Fatalf("page=%d refreshed=%q merchant=%q", len(page.Items), refreshed, merchant)
	}
	if sess.Cookie != refreshed || sess.MerchantID != "10927647" {
		t.Fatalf("session not updated: %+v", sess)
	}
	// 选过店之后直接可用，不再重新选店。
	before := calls.Load()
	if _, err := c.orderS(context.Background(), sess, shopOrderID); err != nil {
		t.Fatal(err)
	}
	if calls.Load()-before != 1 {
		t.Fatalf("选店后的查单应只打一次接口，实际 %d", calls.Load()-before)
	}
}

// SESSDATA 过期：重新选店也救不回来，报「需要重新登录」，且只尝试一次。
func TestShopSessionExpiredLogin(t *testing.T) {
	calls := &atomic.Int64{}
	server := shopStub(t, true, calls, func(map[string]any) string { return shopItemsBody })
	c := stubClient(server)
	refreshes := 0
	sess := &shopSession{Cookie: "SESSDATA=old", OnRefresh: func(string, string) { refreshes++ }}
	if _, err := c.shopItems(context.Background(), sess, shopItemQuery{}); !errors.Is(err, errShopSession) {
		t.Fatalf("err = %v", err)
	}
	if refreshes != 0 || calls.Load() != 2 { // items/list + user/info
		t.Fatalf("refreshes=%d calls=%d", refreshes, calls.Load())
	}
}

// 按商品编号找小店商品：有已知规格编号时按 skuIdList 精确查，否则翻页。
func TestShopItemDetailByHintsAndScan(t *testing.T) {
	calls := &atomic.Int64{}
	other := strings.Replace(strings.Replace(shopItemsBody, "42273325", "50000001", -1), `"total":1`, `"total":60`, 1)
	server := shopStub(t, false, calls, func(body map[string]any) string {
		if ids, _ := body["skuIdList"].([]any); len(ids) > 0 {
			if fmt.Sprint(ids[0]) != "4.013160954e+09" && fmt.Sprint(ids[0]) != "4013160954" {
				t.Errorf("skuIdList = %v", ids)
			}
			return shopItemsBody
		}
		if _, has := body["status"]; has {
			t.Errorf("翻页找商品时不应限定状态: %v", body)
		}
		if body["pageNum"] == float64(1) {
			return other
		}
		return strings.Replace(shopItemsBody, `"total":1`, `"total":60`, 1)
	})
	c := stubClient(server)
	sess := &shopSession{Cookie: "SESSDATA=s; mms=1"}
	d, err := c.shopItemDetail(context.Background(), sess, "42273325", []string{"4013160954"})
	if err != nil || d.Name != "「首发三百单优惠」Owl 直播滤镜软件" || len(d.SKUs) != 3 {
		t.Fatalf("by hint: %+v %v", d, err)
	}
	d, err = c.shopItemDetail(context.Background(), sess, "42273325", nil)
	if err != nil || d.ItemID != "42273325" {
		t.Fatalf("by scan: %+v %v", d, err)
	}
}

// ---------- 走数据库的兑换 / 绑定 ----------

type shopFixture struct {
	svc     *BiliWorkshopService
	product *model.Product
	skus    map[string]*model.Sku // 月卡 / 年卡 / 体验
	account *model.BiliWorkshopAccount
}

func newShopFixture(t *testing.T, expired bool) *shopFixture {
	t.Helper()
	db := workshopTestDB(t)
	m := model.Merchant{Code: "owl", Name: "Owl", IsEnabled: true}
	mustWorkshopCreate(t, db, &m)
	p := model.Product{MerchantID: m.ID, Code: "owl-filter", Name: "Owl 滤镜", Status: model.ProductStatusListed, ProductType: model.ProductTypeVirtual}
	mustWorkshopCreate(t, db, &p)
	skus := map[string]*model.Sku{}
	for _, code := range []string{"month", "year", "trial"} {
		k := model.Sku{ProductID: p.ID, Code: "owl-" + code, Status: model.SkuStatusActive, StockTotal: 100}
		mustWorkshopCreate(t, db, &k)
		skus[code] = &k
	}
	// 只登记了工坊编号的旧账号（粘贴 Cookie 选了工坊店铺），Cookie 还没选过小店。
	acc := model.BiliWorkshopAccount{MerchantID: m.ID, ShopID: "699112", MallShopID: "699112", Cookie: "SESSDATA=s", IsEnabled: true}
	mustWorkshopCreate(t, db, &acc)
	calls := &atomic.Int64{}
	server := shopStub(t, expired, calls, func(body map[string]any) string { return shopItemsBody })
	orders := NewMallOrder(db, nil, nil)
	orders.AttachAddresses(NewUserAddress(db, nil))
	orders.AttachOrderForms(NewOrderForm(db, NewFormSchema(db)))
	svc := NewBiliWorkshop(db, orders, nil)
	svc.client.shopURL, svc.client.mallURL = server.URL, server.URL
	return &shopFixture{svc: svc, product: &p, skus: skus, account: &acc}
}

// 从小店商品列表绑定（三个规格分别对到月卡 / 年卡 / 体验），再用小店订单兑换：
// 自动重新选店并存回 Cookie，按订单里的规格兑换到绑定的商城规格，兑换记录带买家与规格名。
func TestShopOrderRedeemsBoundSku(t *testing.T) {
	f := newShopFixture(t, false)
	ctx := context.Background()
	res, err := f.svc.BindItem(ctx, f.product.ID, WorkshopItemBindInput{AccountID: f.account.ID, Source: WorkshopSourceShop, ItemID: "42273325",
		Rows: []WorkshopItemBindRow{
			{ExternalSkuID: "4013160953", SkuID: f.skus["month"].ID},
			{ExternalSkuID: "4013160954", SkuID: f.skus["year"].ID},
			{ExternalSkuID: "4013161011", SkuID: f.skus["trial"].ID},
		}})
	if err != nil || res.Bound != 3 {
		t.Fatalf("bind: %+v %v", res, err)
	}
	var b model.BiliWorkshopBinding
	if err := f.svc.db.Where("external_sku_id = ?", "4013161011").First(&b).Error; err != nil {
		t.Fatal(err)
	}
	if b.ItemName != "「首发三百单优惠」Owl 直播滤镜软件" || b.SpecLabel != "开售首发：一天体验" || b.Price != 1 || b.Source != WorkshopSourceShop ||
		!strings.HasPrefix(b.Image, "https://i0.hdslb.com/") {
		t.Fatalf("binding = %+v", b)
	}
	var acc model.BiliWorkshopAccount
	f.svc.db.First(&acc, f.account.ID)
	if !strings.Contains(acc.Cookie, "mms=1") || acc.ShopMerchantID != "10927647" {
		t.Fatalf("重新选店后的 Cookie 应存回账号: %+v", acc)
	}

	order, err := f.svc.Redeem(ctx, 42, f.product.Code, WorkshopRedeemInput{OrderID: shopOrderID})
	if err != nil {
		t.Fatal(err)
	}
	var item model.OrderItem
	if err := f.svc.db.Where("order_id = ?", order.ID).First(&item).Error; err != nil {
		t.Fatal(err)
	}
	if item.SkuID != f.skus["trial"].ID || item.Qty != 1 {
		t.Fatalf("兑换到的规格 = sku %d × %d，want 体验 %d × 1", item.SkuID, item.Qty, f.skus["trial"].ID)
	}
	var r model.BiliWorkshopRedemption
	if err := f.svc.db.Where("external_order_id = ?", shopOrderID).First(&r).Error; err != nil {
		t.Fatal(err)
	}
	if r.Source != WorkshopSourceShop || r.BuyerMid != "3493271472966575" || r.BuyerName != "云儿真的好累" ||
		r.ExternalLabel != "「首发三百单优惠」Owl 直播滤镜软件 · 开售首发：一天体验" || r.ExternalSkuID != "4013161011" {
		t.Fatalf("redemption = %+v", r)
	}
}

// 多个小店规格可以对应同一个商城规格（首发款与常规款都对应「月卡」）；一个小店规格不能被两个商品占用。
func TestShopBindingManyToOne(t *testing.T) {
	f := newShopFixture(t, false)
	ctx := context.Background()
	month := f.skus["month"].ID
	if _, err := f.svc.BindItem(ctx, f.product.ID, WorkshopItemBindInput{AccountID: f.account.ID, Source: WorkshopSourceShop, ItemID: "42273325",
		Rows: []WorkshopItemBindRow{{ExternalSkuID: "4013160953", SkuID: month}, {ExternalSkuID: "4013160954", SkuID: month}}}); err != nil {
		t.Fatalf("同一商品内两个规格对同一个商城规格: %v", err)
	}
	var n int64
	f.svc.db.Model(&model.BiliWorkshopBinding{}).Where("sku_id = ? AND account_id = ?", month, f.account.ID).Count(&n)
	if n != 2 {
		t.Fatalf("月卡应有 2 条绑定，实际 %d", n)
	}
	// 再存一次（以本次提交为准）：一个改成年卡、一个不绑。
	if _, err := f.svc.BindItem(ctx, f.product.ID, WorkshopItemBindInput{AccountID: f.account.ID, Source: WorkshopSourceShop, ItemID: "42273325",
		Rows: []WorkshopItemBindRow{{ExternalSkuID: "4013160953", SkuID: f.skus["year"].ID}, {ExternalSkuID: "4013160954", SkuID: 0}}}); err != nil {
		t.Fatal(err)
	}
	var rows []model.BiliWorkshopBinding
	f.svc.db.Where("product_id = ?", f.product.ID).Find(&rows)
	if len(rows) != 1 || rows[0].ExternalSkuID != "4013160953" || rows[0].SkuID != f.skus["year"].ID {
		t.Fatalf("rows = %+v", rows)
	}
	// 另一个商品不能把同一个小店规格抢过去。
	other := model.Product{MerchantID: f.product.MerchantID, Code: "other", Name: "别的商品", Status: model.ProductStatusListed, ProductType: model.ProductTypeVirtual}
	mustWorkshopCreate(t, f.svc.db, &other)
	otherSku := model.Sku{ProductID: other.ID, Code: "other-sku", Status: model.SkuStatusActive, StockTotal: 1}
	mustWorkshopCreate(t, f.svc.db, &otherSku)
	if _, err := f.svc.BindItem(ctx, other.ID, WorkshopItemBindInput{AccountID: f.account.ID, Source: WorkshopSourceShop, ItemID: "42273325",
		Rows: []WorkshopItemBindRow{{ExternalSkuID: "4013160953", SkuID: otherSku.ID}}}); err == nil || !strings.Contains(err.Error(), "已绑定到其它商品") {
		t.Fatalf("抢占别的商品的规格应报错: %v", err)
	}
	// 不属于该商品的规格编号会被拒绝。
	if _, err := f.svc.BindItem(ctx, f.product.ID, WorkshopItemBindInput{AccountID: f.account.ID, Source: WorkshopSourceShop, ItemID: "42273325",
		Rows: []WorkshopItemBindRow{{ExternalSkuID: "999", SkuID: month}}}); err == nil || !strings.Contains(err.Error(), "不属于商品") {
		t.Fatalf("外来规格应报错: %v", err)
	}
}

// 重新登录（小店编号与登记的工坊编号不同）要认出是同一家店：更新原账号行，而不是新建一个让绑定失效。
func TestReloginMatchesExistingAccount(t *testing.T) {
	f := newShopFixture(t, false)
	db := f.svc.db
	existing, err := f.svc.matchExistingAccount(db, f.account.MerchantID, "10927647", "699112")
	if err != nil || existing == nil || existing.ID != f.account.ID {
		t.Fatalf("existing = %+v %v", existing, err)
	}
	fresh := model.BiliWorkshopAccount{MerchantID: f.account.MerchantID, ShopID: "10927647", ShopMerchantID: "10927647", ShopName: "Owl 小店", Cookie: "SESSDATA=new; mms=1"}
	adoptExisting(&fresh, existing)
	if err := db.Clauses(workshopAccountUpsert).Create(&fresh).Error; err != nil {
		t.Fatal(err)
	}
	var rows []model.BiliWorkshopAccount
	db.Where("merchant_id = ?", f.account.MerchantID).Find(&rows)
	if len(rows) != 1 || rows[0].ID != f.account.ID || rows[0].Cookie != "SESSDATA=new; mms=1" || rows[0].ShopMerchantID != "10927647" ||
		rows[0].MallShopID != "699112" || rows[0].ShopID != "699112" {
		t.Fatalf("rows = %+v", rows)
	}
	if other, _ := f.svc.matchExistingAccount(db, f.account.MerchantID, "123"); other != nil {
		t.Fatalf("别的店不应命中: %+v", other)
	}
}

// 体检：工坊可用、小店登录过期时分别标出，并存回账号。
func TestCheckAccountReportsBothBackends(t *testing.T) {
	f := newShopFixture(t, true)
	v, err := f.svc.CheckAccount(context.Background(), f.account.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !v.WorkshopOK || v.ShopOK || v.CheckedAt == nil || !strings.Contains(v.CheckNote, "小店未登录") {
		t.Fatalf("view = %+v", v)
	}
	ok := newShopFixture(t, false)
	v, err = ok.svc.CheckAccount(context.Background(), ok.account.ID)
	if err != nil || !v.WorkshopOK || !v.ShopOK || v.ShopMerchantID != "10927647" || v.CheckNote != "" {
		t.Fatalf("view = %+v %v", v, err)
	}
}
