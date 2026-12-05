package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shopspring/decimal"
)

// 以下两段是B站线上接口的真实响应（已裁剪无关字段），用于锁死价格单位与规格解析。
const workshopItemsListBody = `{"code":0,"message":"success","data":{"itemsPageInfo":{"total":5,"list":[
{"itemsId":1108314104,"version":3,"name":"一周年痛衣","type":0,"status":1,"subStatus":11,"cateName":"实体周边","cateId":1123,
 "imgList":["//i0.hdslb.com/bfs/mallup/718519c586bf9a1dd7f8b637a5f35a645f605ca1.png"],
 "skus":[{"itemsId":1108314104,"skuId":11010761104,"stock":998,"frozenStock":0,"outStock":1,"price":198.0},
         {"itemsId":1108314104,"skuId":11010762104,"stock":99999,"frozenStock":0,"outStock":0,"price":198.0}],
 "itemsPriceVO":{"itemsPrice":198.0,"itemsDiscountPrice":16800,"isShowSuffix":false},
 "itemsStock":100997,"isMultiSku":true},
{"itemsId":1108393104,"version":3,"name":"往期航海礼物","status":1,"subStatus":13,"cateName":"实体周边","cateId":1123,
 "imgList":["//i0.hdslb.com/bfs/mallup/eff8e5c8138793f57fcfc16c7fb2b3f7a813a44c.png"],
 "skus":[{"itemsId":1108393104,"skuId":11010850104,"stock":0,"price":198.0}],
 "itemsPriceVO":{"itemsPrice":198.0,"itemsDiscountPrice":16800},"itemsStock":0,"isMultiSku":false}],
 "pageNum":1,"pageSize":10},"onSaleTotal":5,"draftTotal":0,"offSaleTotal":1,"allTotal":6},"errtag":0}`

const workshopItemInfoBody = `{"success":true,"code":0,"message":"success","data":{
 "shopInfo":{"shopId":699112,"shopUserNickName":"霂淞Musoon的小店"},
 "itemsId":1108314104,"version":3,"name":"一周年痛衣","status":1,"subStatus":11,"cateId":1123,
 "mainImgList":["//i0.hdslb.com/bfs/mallup/mall/00/2w/002wx2zzx2033wx1w13wyz3z022w122y.png",
                "//i0.hdslb.com/bfs/mallup/mall/00/zy/00zyx3yy3ww0x3zxw0x1x3w3x011yzzx.jpg"],
 "price":19800,"itemsDiscountPriceVO":{"discountType":1,"discountPrice":16800},
 "saleNum":"已售1","description":"270g 100%纯棉超级痛衣desu\n到货后7天内如有质量问题可以联系俺来退换货",
 "detailImgList":["//i0.hdslb.com/bfs/mallup/mall/00/zy/00zyx3yy3ww0x3zxw0x1x3w3x011yzzx.jpg"],
 "itemsTag":{"cateTagList":["实体周边"],"itemsSaleTagList":["快递交付"],"deliveryTagList":["包邮","支付后14天内发货"],"customTagList":["痛衣"]},
 "skus":[
  {"itemsId":1108314104,"skuId":11010761104,"price":19800,"stock":998,"discountInfo":{"discountType":1,"discountPrice":16800},
   "skuImg":"","specs":[{"specId":67027,"specName":"颜色（尺寸请备注）","specValueId":367181,"specValueName":"黑色"}],"skuSaleStatus":11},
  {"itemsId":1108314104,"skuId":11010762104,"price":19800,"stock":99999,"discountInfo":{"discountType":1,"discountPrice":16800},
   "skuImg":"","specs":[{"specId":67027,"specName":"颜色（尺寸请备注）","specValueId":367182,"specValueName":"白色"}],"skuSaleStatus":11}],
 "shopItemsDetail":{"editStatus":22,"isCheck":3,"skus":[
   {"itemsId":1108314104,"skuId":11010761104,"price":198.0,"stock":998,"frozenStock":0,"outStock":1},
   {"itemsId":1108314104,"skuId":11010762104,"price":198.0,"stock":99999,"frozenStock":0,"outStock":0}],
  "itemsStock":100997,"itemsFrozenStock":0},
 "fav":{"itemsId":1108314104,"favCount":2},
 "itemsUgcVO":{"commentCount":0,"list":[]},
 "deliveryTimeVO":{"deliveryTimeList":["支付后14天内发货"]}}}`

func TestParseWorkshopItemsUnits(t *testing.T) {
	page, err := parseWorkshopItems([]byte(workshopItemsListBody), 1, 10)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if page.Total != 5 || page.AllTotal != 6 || page.OffSaleTotal != 1 || len(page.Items) != 2 {
		t.Fatalf("counts %+v", page)
	}
	first := page.Items[0]
	// itemsPrice 是「元」浮点，必须变成 19800 分；itemsDiscountPrice 本来就是分。
	if first.Price != 19800 || first.DiscountPrice != 16800 {
		t.Fatalf("price %d / %d", first.Price, first.DiscountPrice)
	}
	if first.ItemID != "1108314104" || first.Name != "一周年痛衣" || first.Stock != 100997 || first.SkuCount != 2 || !first.MultiSku {
		t.Fatalf("summary %+v", first)
	}
	if first.Cover != "https://i0.hdslb.com/bfs/mallup/718519c586bf9a1dd7f8b637a5f35a645f605ca1.png" {
		t.Fatalf("cover %q", first.Cover)
	}
	if !first.OnSale {
		t.Fatal("status=1 subStatus=11 应为在售")
	}
	if page.Items[1].OnSale {
		t.Fatal("subStatus=13 不应为在售")
	}
}

func TestParseWorkshopItemDetail(t *testing.T) {
	detail, err := parseWorkshopItemDetail([]byte(workshopItemInfoBody), "1108314104")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if detail.Price != 19800 || detail.DiscountPrice != 16800 {
		t.Fatalf("price %d / %d", detail.Price, detail.DiscountPrice)
	}
	if detail.Stock != 100997 || detail.FavCount != 2 || detail.SaleNum != "已售1" || !detail.OnSale {
		t.Fatalf("detail %+v", detail)
	}
	if detail.CateName != "实体周边" || detail.ShopName != "霂淞Musoon的小店" {
		t.Fatalf("cate/shop %q %q", detail.CateName, detail.ShopName)
	}
	if detail.Cover != "https://i0.hdslb.com/bfs/mallup/mall/00/2w/002wx2zzx2033wx1w13wyz3z022w122y.png" {
		t.Fatalf("cover %q", detail.Cover)
	}
	if len(detail.MainImages) != 2 || len(detail.DetailImages) != 1 {
		t.Fatalf("images %d / %d", len(detail.MainImages), len(detail.DetailImages))
	}
	if len(detail.SKUs) != 2 {
		t.Fatalf("skus %d", len(detail.SKUs))
	}
	black := detail.SKUs[0]
	if black.SkuID != "11010761104" || black.Price != 19800 || black.DiscountPrice != 16800 {
		t.Fatalf("sku %+v", black)
	}
	// 库存取店主视角的 shopItemsDetail，outStock 即已售。
	if black.Stock != 998 || black.FrozenStock != 0 || black.SoldCount != 1 {
		t.Fatalf("stock %+v", black)
	}
	if black.Label != "颜色（尺寸请备注）：黑色" {
		t.Fatalf("label %q", black.Label)
	}
	if len(black.Specs) != 1 || black.Specs[0].SpecID != "67027" || black.Specs[0].ValueID != "367181" {
		t.Fatalf("specs %+v", black.Specs)
	}
	if detail.CommentCount != 0 || len(detail.Comments) != 0 {
		t.Fatalf("comments %+v", detail.Comments)
	}
	for _, want := range []string{"实体周边", "痛衣", "快递交付"} {
		found := false
		for _, tag := range detail.Tags {
			if tag == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("tag %q missing in %v", want, detail.Tags)
		}
	}
	if len(detail.DeliveryNotes) != 2 {
		t.Fatalf("delivery %v", detail.DeliveryNotes)
	}
}

func TestParseWorkshopItemDetailRejectsMismatch(t *testing.T) {
	if _, err := parseWorkshopItemDetail([]byte(workshopItemInfoBody), "1108393104"); err == nil {
		t.Fatal("返回的商品与请求不一致时必须报错")
	}
	for _, body := range []string{`{"success":false,"code":0,"data":{}}`, `{"code":-101}`, `<html>login</html>`} {
		if _, err := parseWorkshopItemDetail([]byte(body), "1108314104"); err == nil {
			t.Fatalf("invalid body accepted: %s", body)
		}
	}
}

func TestWorkshopImageRejectsForeignHosts(t *testing.T) {
	cases := map[string]string{
		"//i0.hdslb.com/a.png":       "https://i0.hdslb.com/a.png",
		"http://i0.hdslb.com/a.png":  "https://i0.hdslb.com/a.png",
		"https://i0.hdslb.com/a.png": "https://i0.hdslb.com/a.png",
		"//evil.com/a.png":           "",
		"//hdslb.com.evil.com/a.png": "",
		"http://127.0.0.1/a.png":     "",
		"file:///etc/passwd":         "",
		"":                           "",
	}
	for in, want := range cases {
		if got := workshopImage(in); got != want {
			t.Fatalf("workshopImage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlanWorkshopAxes(t *testing.T) {
	detail, err := parseWorkshopItemDetail([]byte(workshopItemInfoBody), "1108314104")
	if err != nil {
		t.Fatal(err)
	}
	axes := planWorkshopAxes(detail.SKUs)
	if len(axes) != 1 {
		t.Fatalf("axes %d", len(axes))
	}
	axis := axes[0]
	if axis.code != "bw-67027" || axis.name != "颜色（尺寸请备注）" || axis.usedBy != 2 {
		t.Fatalf("axis %+v", axis)
	}
	if len(axis.values) != 2 || axis.values[0].label != "黑色" || axis.values[1].code != "bw-367182" {
		t.Fatalf("values %+v", axis.values)
	}
}

func TestWorkshopPriceText(t *testing.T) {
	one := decimal.NewFromInt(1)
	ten := decimal.NewFromInt(10)
	cases := []struct {
		fen    int64
		rate   decimal.Decimal
		places int
		want   string
	}{
		{19800, one, 2, "198.00"},
		{19800, one, 0, "198"},
		{16800, ten, 0, "1680"},
		{2500, decimal.RequireFromString("0.5"), 2, "12.50"},
		{19800, one, 5, "198.00"}, // 列是 numeric(18,2)，小数位夹到 2
		{0, one, 2, "0.00"},
	}
	for _, c := range cases {
		if got := workshopPriceText(c.fen, c.rate, c.places); got != c.want {
			t.Fatalf("workshopPriceText(%d, %s, %d) = %q, want %q", c.fen, c.rate, c.places, got, c.want)
		}
	}
}

// TestWorkshopItemsEndpoints 确认列表/详情走 mall 域并带上登录 Cookie。
func TestWorkshopItemsEndpoints(t *testing.T) {
	seen := map[string]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("SESSDATA"); err != nil || c.Value != "s1" {
			t.Errorf("cookie missing on %s", r.URL.Path)
		}
		seen[r.URL.Path] = r.URL.RawQuery
		switch r.URL.Path {
		case "/mall-up-b/items/items_list":
			w.Write([]byte(workshopItemsListBody))
		case "/mall-up-search/items/info":
			w.Write([]byte(workshopItemInfoBody))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c := newWorkshopClient()
	c.mallURL = server.URL
	if _, err := c.items(context.Background(), "SESSDATA=s1", 1, 1, 2, 30); err != nil {
		t.Fatalf("items: %v", err)
	}
	if q := seen["/mall-up-b/items/items_list"]; q != "pageNum=2&pageSize=30&subTab=1&tab=1" {
		t.Fatalf("list query %q", q)
	}
	if _, err := c.itemDetail(context.Background(), "SESSDATA=s1", "1108314104"); err != nil {
		t.Fatalf("detail: %v", err)
	}
	if q := seen["/mall-up-search/items/info"]; q != "itemsId=1108314104&itemsPreviewId=0" {
		t.Fatalf("detail query %q", q)
	}
	if _, err := c.itemDetail(context.Background(), "SESSDATA=s1", "abc"); err == nil {
		t.Fatal("非法商品ID应被拒绝")
	}
}
