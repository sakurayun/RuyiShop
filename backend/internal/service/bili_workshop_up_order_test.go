package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// workshopUpOrderBody 是 mall-up-c/order/list 的真实响应（已裁剪无关字段）。
const workshopUpOrderBody = `{"code":0,"message":"success","data":{"sellerOrderPage":{"pageNum":1,"pageSize":10,"total":1,"list":[
{"orderId":7001691443809466,"bizOrderType":4,"itemsTotalMoney":19800,"payedPrice":16800,
 "payTime":1782041935,"receiveTime":1784082083,"mid":10730962,"nickName":"全科学弱老朱",
 "status":7,"subStatus":71,"refundStatus":0,"refundType":null,
 "orderSku":{"itemsId":1108314104,"itemsName":"一周年痛衣",
   "itemsImg":"//i0.hdslb.com/bfs/mallup/718519c586bf9a1dd7f8b637a5f35a645f605ca1.png",
   "price":19800,"skuNum":1,"specDesc":"黑色"},
 "discountList":[{"skuId":11010761104,"discountName":"粉丝优惠","discountMoney":3000,"promotionType":21}],
 "orderRefundDetail":{"refundId":null,"refundStatus":0,"arbitrationStatus":0},
 "deliverEndTime":1783251535,"isCanComment":1}],"isLastPage":true},"buyerOrderPage":null,"view":2},"errtag":0}`

const workshopUpOrderID = "7001691443809466"

func TestParseWorkshopUpOrder(t *testing.T) {
	o, err := parseWorkshopUpOrder([]byte(workshopUpOrderBody), workshopUpOrderID)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// 16 位订单号经过 float64 会丢精度，必须原样保留。
	if string(o.ID) != workshopUpOrderID {
		t.Fatalf("orderId %q", o.ID)
	}
	if o.ReceiveTime != 1784082083 || o.Status != 7 || o.SubStatus != 71 {
		t.Fatalf("status %+v", o)
	}
	if string(o.OrderSku.ItemID) != "1108314104" || o.OrderSku.Qty != 1 || o.OrderSku.SpecDesc != "黑色" {
		t.Fatalf("orderSku %+v", o.OrderSku)
	}
	if err := eligibleWorkshopUpOrder(o); err != nil {
		t.Fatalf("eligible: %v", err)
	}
	n := o.normalize()
	if n.Source != WorkshopSourceWorkshop || len(n.SKUs) != 1 {
		t.Fatalf("normalize %+v", n)
	}
	// orderSku 不带 skuId，只能从 discountList 取。
	if n.SKUs[0].SkuID != "11010761104" || n.SKUs[0].ItemID != "1108314104" || n.SKUs[0].Qty != 1 {
		t.Fatalf("row %+v", n.SKUs[0])
	}
}

func TestWorkshopUpOrderEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"正常", workshopUpOrderBody, true},
		{"未收货", strings.Replace(workshopUpOrderBody, `"receiveTime":1784082083`, `"receiveTime":0`, 1), false},
		{"零实付", strings.Replace(workshopUpOrderBody, `"payedPrice":16800`, `"payedPrice":0`, 1), false},
		{"退款中", strings.Replace(workshopUpOrderBody, `"refundStatus":0,"refundType":null`, `"refundStatus":2,"refundType":null`, 1), false},
		{"售后单存在", strings.Replace(workshopUpOrderBody, `"refundId":null`, `"refundId":"991"`, 1), false},
		{"仲裁中", strings.Replace(workshopUpOrderBody, `"arbitrationStatus":0`, `"arbitrationStatus":1`, 1), false},
		{"缺售后状态", strings.Replace(workshopUpOrderBody, `"refundStatus":0,"arbitrationStatus":0`, `"arbitrationStatus":0`, 1), false},
		{"数量无效", strings.Replace(workshopUpOrderBody, `"skuNum":1`, `"skuNum":0`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o, err := parseWorkshopUpOrder([]byte(tc.body), workshopUpOrderID)
			if err == nil {
				err = eligibleWorkshopUpOrder(o)
			}
			if (err == nil) != tc.ok {
				t.Fatalf("ok=%v err=%v", tc.ok, err)
			}
		})
	}
}

// TestWorkshopUpOrderFullyRefunded 复现真实的已退款订单（7006776493593280）：
// 从未收货、整单退款完成、订单状态 6/66。必须拒绝，且原因要说退款，不能说「未收货」——
// 后者会让用户以为等一等就能兑换。
func TestWorkshopUpOrderFullyRefunded(t *testing.T) {
	body := workshopUpOrderBody
	for _, r := range [][2]string{
		{`"receiveTime":1784082083`, `"receiveTime":null`},
		{`"status":7,"subStatus":71`, `"status":6,"subStatus":66`},
		{`"refundStatus":0,"refundType":null`, `"refundStatus":2,"refundType":1`},
		{`"refundId":null,"refundStatus":0`, `"refundId":501164769280,"refundStatus":3`},
	} {
		if !strings.Contains(body, r[0]) {
			t.Fatalf("fixture missing %s", r[0])
		}
		body = strings.Replace(body, r[0], r[1], 1)
	}
	o, err := parseWorkshopUpOrder([]byte(body), workshopUpOrderID)
	if err != nil {
		t.Fatal(err)
	}
	err = eligibleWorkshopUpOrder(o)
	if err == nil || !strings.Contains(err.Error(), "退款") {
		t.Fatalf("refunded order must be rejected with a refund reason, err=%v", err)
	}
}

func TestParseWorkshopUpOrderRejects(t *testing.T) {
	for _, tc := range []struct{ name, body, wanted string }{
		{"订单号不符", workshopUpOrderBody, "7001691443809467"},
		{"非零 code", `{"code":-101,"data":{}}`, workshopUpOrderID},
		{"缺 sellerOrderPage", `{"code":0,"data":{"sellerOrderPage":null}}`, workshopUpOrderID},
		{"空列表", `{"code":0,"data":{"sellerOrderPage":{"total":0,"list":[]}}}`, workshopUpOrderID},
		{"非JSON", `<html>login</html>`, workshopUpOrderID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseWorkshopUpOrder([]byte(tc.body), tc.wanted); err == nil {
				t.Fatal("应当被拒绝")
			}
		})
	}
}

// TestWorkshopUpOrderMultiDiscountSku 多个不同 skuId 时不能瞎猜，必须留空走 specDesc 反查。
func TestWorkshopUpOrderMultiDiscountSku(t *testing.T) {
	body := strings.Replace(workshopUpOrderBody,
		`"discountList":[{"skuId":11010761104,"discountName":"粉丝优惠","discountMoney":3000,"promotionType":21}]`,
		`"discountList":[{"skuId":11010761104},{"skuId":11010762104}]`, 1)
	o, err := parseWorkshopUpOrder([]byte(body), workshopUpOrderID)
	if err != nil {
		t.Fatal(err)
	}
	if got := o.normalize().SKUs[0].SkuID; got != "" {
		t.Fatalf("skuID = %q, 应当留空", got)
	}
}

func TestMatchWorkshopSpecDesc(t *testing.T) {
	detail, err := parseWorkshopItemDetail([]byte(workshopItemInfoBody), "1108314104")
	if err != nil {
		t.Fatal(err)
	}
	if id, err := matchWorkshopSpecDesc(detail.SKUs, "黑色"); err != nil || id != "11010761104" {
		t.Fatalf("黑色 → %q %v", id, err)
	}
	if id, err := matchWorkshopSpecDesc(detail.SKUs, " 白色 "); err != nil || id != "11010762104" {
		t.Fatalf("白色 → %q %v", id, err)
	}
	// 对不上就必须失败：猜错等于按错误规格发货。
	for _, desc := range []string{"", "红色", "黑色;白色"} {
		if id, err := matchWorkshopSpecDesc(detail.SKUs, desc); err == nil {
			t.Fatalf("specDesc %q 不该匹配到 %q", desc, id)
		}
	}
	// 单规格商品无需文案匹配。
	single := []WorkshopItemSKU{{SkuID: "9", Specs: []WorkshopItemSpec{}}}
	if id, err := matchWorkshopSpecDesc(single, ""); err != nil || id != "9" {
		t.Fatalf("单规格 → %q %v", id, err)
	}
}

func TestMatchWorkshopSpecDescMultiAxis(t *testing.T) {
	skus := []WorkshopItemSKU{
		{SkuID: "1", Specs: []WorkshopItemSpec{{ValueName: "黑色"}, {ValueName: "L"}}},
		{SkuID: "2", Specs: []WorkshopItemSpec{{ValueName: "黑色"}, {ValueName: "M"}}},
		{SkuID: "3", Specs: []WorkshopItemSpec{{ValueName: "白色"}, {ValueName: "L"}}},
	}
	for _, desc := range []string{"黑色;L", "黑色，L", "黑色 L", "黑色/L"} {
		if id, err := matchWorkshopSpecDesc(skus, desc); err != nil || id != "1" {
			t.Fatalf("%q → %q %v", desc, id, err)
		}
	}
	if _, err := matchWorkshopSpecDesc(skus, "黑色"); err == nil {
		t.Fatal("只给一个轴的取值不应唯一匹配")
	}
}

func TestSanitizeWorkshopCookie(t *testing.T) {
	if v, err := sanitizeWorkshopCookie("  Cookie: SESSDATA=abc; buvid3=x  "); err != nil || v != "SESSDATA=abc; buvid3=x" {
		t.Fatalf("%q %v", v, err)
	}
	for _, bad := range []string{"", "buvid3=x", "SESSDATA=a\r\nX-Evil: 1", "SESSDATA=a\nb", strings.Repeat("SESSDATA=a", 2000)} {
		if _, err := sanitizeWorkshopCookie(bad); err == nil {
			t.Fatalf("应当被拒绝: %q", bad)
		}
	}
}

const workshopShopOrderBody = `{"success":true,"code":0,"data":{"orderBasicVOList":[{"orderId":7001691443809466,"realPay":168,"statusCode":5,"status":"已完成","orderSkus":[{"itemsId":"1108314104","skuId":"11010761104","skuNum":1,"refundStatusCode":0,"refundStatus":"-","refundId":null}]}]}}`

// newWorkshopOrderServer 同时提供两套订单接口，用来验证来源优先级与回退。
func newWorkshopOrderServer(t *testing.T, upBody, shopBody string, hits map[string]int) *workshopClient {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits[r.URL.Path]++
		}
		switch r.URL.Path {
		case "/mall-up-c/order/list":
			w.Write([]byte(upBody))
		case "/mall-merchant-order/merchant/order/list":
			w.Write([]byte(shopBody))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	t.Cleanup(server.Close)
	c := newWorkshopClient()
	c.mallURL, c.shopURL = server.URL, server.URL
	return c
}

// TestWorkshopRedeemOrderPreferredSource 绑定来源决定先查哪套接口。
func TestWorkshopRedeemOrderPreferredSource(t *testing.T) {
	for _, tc := range []struct {
		preferred, wantSource, wantFirstPath string
	}{
		{WorkshopSourceWorkshop, WorkshopSourceWorkshop, "/mall-up-c/order/list"},
		{WorkshopSourceShop, WorkshopSourceShop, "/mall-merchant-order/merchant/order/list"},
		{"", WorkshopSourceWorkshop, "/mall-up-c/order/list"}, // 未知来源落回工坊
	} {
		t.Run(tc.preferred, func(t *testing.T) {
			hits := map[string]int{}
			c := newWorkshopOrderServer(t, workshopUpOrderBody, workshopShopOrderBody, hits)
			got, err := c.redeemOrder(context.Background(), "SESSDATA=s", workshopUpOrderID, tc.preferred)
			if err != nil || got.Source != tc.wantSource {
				t.Fatalf("source=%q err=%v", got.Source, err)
			}
			// 首选命中就不该再打另一套。
			if hits[tc.wantFirstPath] != 1 || len(hits) != 1 {
				t.Fatalf("hits %+v", hits)
			}
		})
	}
}

// TestWorkshopRedeemOrderFallback 首选接口不可用时回退；查到但不合格则不回退。
func TestWorkshopRedeemOrderFallback(t *testing.T) {
	// 工坊接口整体不可用 → 回退小店接口。
	c := newWorkshopOrderServer(t, `{"code":-101}`, workshopShopOrderBody, nil)
	got, err := c.redeemOrder(context.Background(), "SESSDATA=s", workshopUpOrderID, WorkshopSourceWorkshop)
	if err != nil || got.Source != WorkshopSourceShop {
		t.Fatalf("回退小店: %+v %v", got, err)
	}
	// 小店接口不可用 → 回退工坊接口。
	c = newWorkshopOrderServer(t, workshopUpOrderBody, `{"success":false,"code":-101}`, nil)
	got, err = c.redeemOrder(context.Background(), "SESSDATA=s", workshopUpOrderID, WorkshopSourceShop)
	if err != nil || got.Source != WorkshopSourceWorkshop {
		t.Fatalf("回退工坊: %+v %v", got, err)
	}
	// 查到了但未收货 → 报不可兑换，且不去打另一套接口。
	hits := map[string]int{}
	c = newWorkshopOrderServer(t, strings.Replace(workshopUpOrderBody, `"receiveTime":1784082083`, `"receiveTime":0`, 1), workshopShopOrderBody, hits)
	if _, err = c.redeemOrder(context.Background(), "SESSDATA=s", workshopUpOrderID, WorkshopSourceWorkshop); err == nil ||
		!strings.Contains(err.Error(), "尚未确认收货") {
		t.Fatalf("不应回退: %v", err)
	}
	if hits["/mall-merchant-order/merchant/order/list"] != 0 {
		t.Fatalf("不合格时不应打另一套接口: %+v", hits)
	}
}

func TestNormalizeWorkshopSource(t *testing.T) {
	for in, want := range map[string]string{
		"workshop": WorkshopSourceWorkshop,
		"shop":     WorkshopSourceShop,
		" shop":    WorkshopSourceShop,
		"":         WorkshopSourceWorkshop,
		"bogus":    WorkshopSourceWorkshop,
	} {
		if got := normalizeWorkshopSource(in); got != want {
			t.Fatalf("normalizeWorkshopSource(%q) = %q, want %q", in, got, want)
		}
	}
	// 小店复用同一店铺的商品目录，两个来源都应声明可浏览。
	for _, info := range WorkshopSources() {
		if !info.Catalog {
			t.Fatalf("来源 %s 应支持目录浏览", info.Source)
		}
	}
}

// TestWorkshopProbeFallback 探活也是新接口优先、失败回退。
func TestWorkshopProbeFallback(t *testing.T) {
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		switch r.URL.Path {
		case "/mall-up-c/order/list":
			w.Write([]byte(`{"code":-101}`))
		case "/mall-merchant-order/merchant/order/list":
			w.Write([]byte(`{"success":true,"code":0,"data":{"orderBasicVOList":[]}}`))
		}
	}))
	defer server.Close()
	c := newWorkshopClient()
	c.mallURL, c.shopURL = server.URL, server.URL
	if err := c.probe(context.Background(), "SESSDATA=s"); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if hits["/mall-up-c/order/list"] != 1 || hits["/mall-merchant-order/merchant/order/list"] != 1 {
		t.Fatalf("hits %+v", hits)
	}
}
