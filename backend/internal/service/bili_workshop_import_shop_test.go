package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// importShopWorkshopBody 同一商品在工坊的详情：带简介、主图、详情图；价格故意与小店不同，用来确认规格价格取的是小店。
const importShopWorkshopBody = `{"success":true,"code":0,"data":{"itemsId":42273325,"name":"Owl 直播滤镜软件（工坊名）","status":1,"subStatus":11,
"description":"工坊简介第一行","mainImgList":["//i0.hdslb.com/bfs/mall/a.png","//i0.hdslb.com/bfs/mall/b.png"],
"detailImgList":["//i0.hdslb.com/bfs/mall/d.png"],
"skus":[{"itemsId":42273325,"skuId":4013160953,"price":9900,"stock":1,"specs":[{"specId":84907,"specName":"开售首发","specValueId":7333439,"specValueName":"包月"}],"skuSaleStatus":11}]}}`

// importShopFixture 只登录了小店的商家账号；workshopOK 控制工坊详情接口是否可用。
func importShopFixture(t *testing.T, workshopOK bool) (*BiliWorkshopService, *model.Merchant, *model.BiliWorkshopAccount, *model.Currency) {
	t.Helper()
	db := workshopTestDB(t)
	if err := db.AutoMigrate(&model.Currency{}, &model.SkuPrice{}, &model.ProductMedia{}); err != nil {
		t.Fatal(err)
	}
	m := model.Merchant{Code: "owl", Name: "Owl", IsEnabled: true}
	mustWorkshopCreate(t, db, &m)
	acc := model.BiliWorkshopAccount{MerchantID: m.ID, ShopID: "10927647", ShopMerchantID: "10927647", Cookie: "SESSDATA=s", IsEnabled: true}
	mustWorkshopCreate(t, db, &acc)
	cur := model.Currency{Code: "CNY", Name: "人民币", DecimalPlaces: 2, IsEnabled: true}
	mustWorkshopCreate(t, db, &cur)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		selected := strings.Contains(r.Header.Get("Cookie"), "mms=1")
		switch r.URL.Path {
		case "/mall-merchant-portal/user/info":
			fmt.Fprint(w, `{"code":0,"data":{"uid":"9","merchants":[{"merchantId":10927647,"shopName":"Owl 小店"}]}}`)
		case "/mall-merchant-items/user/shop/login":
			http.SetCookie(w, &http.Cookie{Name: "mms", Value: "1", Path: "/"})
			fmt.Fprint(w, `{"code":0}`)
		case "/mall-merchant-items/items/list":
			if !selected {
				fmt.Fprint(w, `{"code":83000005,"message":"登录状态异常, 请刷新页面"}`)
				return
			}
			fmt.Fprint(w, shopItemsBody)
		case "/mall-up-search/items/info":
			if workshopOK && r.URL.Query().Get("itemsId") == "42273325" {
				fmt.Fprint(w, importShopWorkshopBody)
				return
			}
			fmt.Fprint(w, `{"code":6002000,"message":"无权限"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	svc := NewBiliWorkshop(db, NewMallOrder(db, nil, nil), nil)
	svc.client.shopURL, svc.client.mallURL = server.URL, server.URL
	return svc, &m, &acc, &cur
}

// 从小店导入：规格、价格、粉丝价、库存按小店；工坊可读时补简介与详情图；
// 自动绑定挂上店铺账号与展示信息（兑换按 account_id 查单，不挂账号的绑定兑换不了）。
func TestImportFromShop(t *testing.T) {
	for _, workshopOK := range []bool{true, false} {
		t.Run(fmt.Sprintf("workshop=%v", workshopOK), func(t *testing.T) {
			s, m, acc, cur := importShopFixture(t, workshopOK)
			ctx := context.Background()
			preview, err := s.ImportPreview(ctx, m.ID, WorkshopSourceShop, "42273325")
			if err != nil {
				t.Fatalf("preview: %v", err)
			}
			if len(preview.Detail.SKUs) != 3 || preview.Detail.SKUs[0].DiscountPrice != 2000 {
				t.Fatalf("预览应按小店规格与粉丝价: %+v", preview.Detail.SKUs)
			}
			if got := preview.Detail.Description != ""; got != workshopOK {
				t.Fatalf("工坊简介补充=%v, want %v", got, workshopOK)
			}
			res, err := s.Import(ctx, 1, m.ID, WorkshopImportInput{ItemID: "42273325", Source: WorkshopSourceShop, CurrencyCode: cur.Code,
				PriceSource: WorkshopPriceDiscount, SyncStock: true, SyncImages: true, SyncDetail: true, AutoBind: true})
			if err != nil {
				t.Fatalf("import: %v", err)
			}
			if res.SkuCount != 3 || res.BoundCount != 3 || res.AxisCount != 1 {
				t.Fatalf("导入结果不对: %+v", res)
			}
			var p model.Product
			s.db.First(&p, res.ProductID)
			if p.Name != "「首发三百单优惠」Owl 直播滤镜软件" || strings.Contains(p.DetailMD, "工坊简介") != workshopOK {
				t.Fatalf("商品名取小店、简介按工坊补: name=%q detail=%q", p.Name, p.DetailMD)
			}
			var sku model.Sku
			if err := s.db.Where("product_id = ? AND code = ?", p.ID, "bw-42273325-4013160953").First(&sku).Error; err != nil {
				t.Fatal(err)
			}
			if sku.StockTotal != 150 || !strings.Contains(sku.Memo, "B站小店") {
				t.Fatalf("库存 / 备注不对: %+v", sku)
			}
			var price struct{ Price, CompareAtPrice string }
			s.db.Raw("SELECT price::text AS price, COALESCE(compare_at_price::text, '') AS compare_at_price FROM sku_prices WHERE sku_id = ?", sku.ID).Scan(&price)
			if price.Price != "20.00" || price.CompareAtPrice != "25.00" {
				t.Fatalf("粉丝价应作为售价、原价作划线价: %+v", price)
			}
			var b model.BiliWorkshopBinding
			if err := s.db.Where("product_id = ? AND external_sku_id = ?", p.ID, "4013160953").First(&b).Error; err != nil {
				t.Fatal(err)
			}
			if b.AccountID != acc.ID || b.Source != WorkshopSourceShop || b.ShopID != "10927647" || b.SkuID != sku.ID ||
				b.ItemName != p.Name || b.SpecLabel != "开售首发：包月" || b.Price != 2500 || b.Image == "" {
				t.Fatalf("自动绑定字段不对: %+v", b)
			}
			// 绑定能被兑换查单找到。
			accounts, err := s.accountsForProduct(p.ID)
			if err != nil || len(accounts) != 1 || accounts[0].ID != acc.ID {
				t.Fatalf("兑换查不到导入的绑定: %+v %v", accounts, err)
			}
		})
	}
}

// 删掉导入的商品后再导入同一个B站商品：删商品要连带删兑换绑定，否则旧绑定占着唯一索引，自动绑定会失败。
func TestReimportAfterProductDelete(t *testing.T) {
	s, m, _, cur := importShopFixture(t, true)
	if err := s.db.AutoMigrate(&model.ProductDeckPluginRelease{}, &model.ProductAppAsset{}, &model.ProductAppManifest{}, &model.ProductAppManifestBlob{}, &model.ProductAppRelease{},
		&model.ProductAppLicense{}, &model.OAuthClient{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	in := WorkshopImportInput{ItemID: "42273325", Source: WorkshopSourceShop, CurrencyCode: cur.Code, AutoBind: true}
	first, err := s.Import(ctx, 1, m.ID, in)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if err := NewMallProduct(s.db).Delete(first.ProductID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	var left int64
	s.db.Model(&model.BiliWorkshopBinding{}).Where("product_id = ?", first.ProductID).Count(&left)
	if left != 0 {
		t.Fatalf("删商品后还剩 %d 条兑换绑定", left)
	}
	preview, err := s.ImportPreview(ctx, m.ID, WorkshopSourceShop, "42273325")
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(preview.BoundSkuIDs) != 0 {
		t.Fatalf("已删商品的规格不应再显示为已绑定: %v", preview.BoundSkuIDs)
	}
	second, err := s.Import(ctx, 1, m.ID, in)
	if err != nil {
		t.Fatalf("re-import: %v", err)
	}
	if second.BoundCount != first.BoundCount || second.ProductCode != first.ProductCode {
		t.Fatalf("重新导入结果不对: first=%+v second=%+v", first, second)
	}
}
