package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// bindItemInfoBody 商品 300 有两个规格：400（黑色）/ 401（白色）。
const bindItemInfoBody = `{"success":true,"code":0,"data":{"itemsId":300,"name":"测试T恤","status":1,"subStatus":11,
"skus":[{"itemsId":300,"skuId":400,"price":1000,"stock":5,"specs":[{"specId":1,"specName":"颜色","specValueId":11,"specValueName":"黑色"}],"skuSaleStatus":11},
{"itemsId":300,"skuId":401,"price":1000,"stock":5,"specs":[{"specId":1,"specName":"颜色","specValueId":12,"specValueName":"白色"}],"skuSaleStatus":11}]}}`

// bindItemShopListBody 小店商品列表里的同一个商品 300（规格 400 黑色 / 401 白色）。
const bindItemShopListBody = `{"code":0,"message":"success","data":{"total":1,"list":[{"merchantId":200,"itemsId":300,"name":"测试T恤",
"img":"","status":1,"banStatus":0,"skuList":[
{"itemsId":300,"skuId":400,"price":10.0,"specList":[{"specKeyId":1,"specKeyName":"颜色","specValueId":11,"specValueName":"黑色"}],"stock":5,"sales":0,"fansPrice":0},
{"itemsId":300,"skuId":401,"price":10.0,"specList":[{"specKeyId":1,"specKeyName":"颜色","specValueId":12,"specValueName":"白色"}],"stock":5,"sales":0,"fansPrice":0}]}]}}`

// bindItemFixture 在 workshopFixture 基础上再加一个商城SKU，并把工坊商品详情与小店商品列表接口打桩。
func bindItemFixture(t *testing.T) (*BiliWorkshopService, *model.Product, *model.Sku, *model.Sku, uint) {
	t.Helper()
	s, p, sku, _ := workshopFixture(t)
	second := model.Sku{ProductID: p.ID, Code: "workshop-sku-2", Status: model.SkuStatusActive}
	mustWorkshopCreate(t, s.db, &second)
	var a model.BiliWorkshopAccount
	if err := s.db.First(&a).Error; err != nil {
		t.Fatal(err)
	}
	s.db.Model(&a).Update("is_enabled", true)
	// fixture 里的旧绑定没有 account_id；清掉，从干净状态开始。
	s.db.Where("1 = 1").Delete(&model.BiliWorkshopBinding{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mall-up-search/items/info" && r.URL.Query().Get("itemsId") == "300" {
			w.Write([]byte(bindItemInfoBody))
			return
		}
		w.Write([]byte(`{"success":false,"code":404}`))
	}))
	t.Cleanup(server.Close)
	s.client.mallURL = server.URL
	shop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mall-merchant-items/items/list" {
			w.Write([]byte(bindItemShopListBody))
			return
		}
		w.Write([]byte(`{"code":404,"message":"not found"}`))
	}))
	t.Cleanup(shop.Close)
	s.client.shopURL = shop.URL
	return s, p, sku, &second, a.ID
}

func boundMap(t *testing.T, s *BiliWorkshopService, productID uint) map[string]uint {
	t.Helper()
	var rows []model.BiliWorkshopBinding
	if err := s.db.Where("product_id = ?", productID).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := map[string]uint{}
	for _, r := range rows {
		out[r.ExternalSkuID] = r.SkuID
	}
	return out
}

func TestBindItemSwapAndUnbind(t *testing.T) {
	s, p, a, b, accountID := bindItemFixture(t)
	ctx := context.Background()
	in := WorkshopItemBindInput{AccountID: accountID, Source: "shop", ItemID: "300", Rows: []WorkshopItemBindRow{
		{ExternalSkuID: "400", SkuID: a.ID}, {ExternalSkuID: "401", SkuID: b.ID},
	}}
	res, err := s.BindItem(ctx, p.ID, in)
	if err != nil || res.Bound != 2 {
		t.Fatalf("初次绑定: %+v %v", res, err)
	}
	var row model.BiliWorkshopBinding
	s.db.Where("external_sku_id = ?", "400").First(&row)
	if row.AccountID != accountID || row.Source != WorkshopSourceShop || !strings.Contains(row.Label, "黑色") {
		t.Fatalf("绑定字段不对: %+v", row)
	}
	// 互换：逐条 upsert 会撞唯一索引，BindItem 必须先删后建。
	in.Rows = []WorkshopItemBindRow{{ExternalSkuID: "400", SkuID: b.ID}, {ExternalSkuID: "401", SkuID: a.ID}}
	if _, err := s.BindItem(ctx, p.ID, in); err != nil {
		t.Fatalf("互换: %v", err)
	}
	if m := boundMap(t, s, p.ID); m["400"] != b.ID || m["401"] != a.ID {
		t.Fatalf("互换结果不对: %+v", m)
	}
	// sku_id=0 解除。
	in.Rows = []WorkshopItemBindRow{{ExternalSkuID: "400", SkuID: 0}, {ExternalSkuID: "401", SkuID: a.ID}}
	if _, err := s.BindItem(ctx, p.ID, in); err != nil {
		t.Fatal(err)
	}
	if m := boundMap(t, s, p.ID); len(m) != 1 || m["401"] != a.ID {
		t.Fatalf("解除结果不对: %+v", m)
	}
}

func TestBindItemRejectsBadInput(t *testing.T) {
	s, p, a, b, accountID := bindItemFixture(t)
	ctx := context.Background()
	// 规格不属于该商品（详情可读时必须核对）。
	if _, err := s.BindItem(ctx, p.ID, WorkshopItemBindInput{AccountID: accountID, ItemID: "300", Rows: []WorkshopItemBindRow{{ExternalSkuID: "999", SkuID: a.ID}}}); err == nil {
		t.Fatal("不属于商品的规格被接受")
	}
	// 同一个外部规格在一次提交里出现两次。
	if _, err := s.BindItem(ctx, p.ID, WorkshopItemBindInput{AccountID: accountID, ItemID: "300", Rows: []WorkshopItemBindRow{{ExternalSkuID: "400", SkuID: a.ID}, {ExternalSkuID: "400", SkuID: b.ID}}}); err == nil {
		t.Fatal("重复的B站规格被接受")
	}
	// 多个外部规格对应同一个商城SKU是允许的（首发款与常规款兑换同一个规格）。
	if _, err := s.BindItem(ctx, p.ID, WorkshopItemBindInput{AccountID: accountID, ItemID: "300", Rows: []WorkshopItemBindRow{{ExternalSkuID: "400", SkuID: a.ID}, {ExternalSkuID: "401", SkuID: a.ID}}}); err != nil {
		t.Fatalf("多个B站规格对应同一商城SKU应被接受: %v", err)
	}
	if m := boundMap(t, s, p.ID); m["400"] != a.ID || m["401"] != a.ID {
		t.Fatalf("多对一绑定结果不对: %+v", m)
	}
	// 详情读不到（小店独有商品）时放行，备注用提交的文案。
	if _, err := s.BindItem(ctx, p.ID, WorkshopItemBindInput{AccountID: accountID, ItemID: "777", Rows: []WorkshopItemBindRow{{ExternalSkuID: "888", SkuID: b.ID, Label: "小店款"}}}); err != nil {
		t.Fatalf("小店独有商品应允许绑定: %v", err)
	}
	// 外部规格已被别的商品占用：报错，不静默抢走。
	other := model.Product{MerchantID: p.MerchantID, Code: "other", Name: "other"}
	mustWorkshopCreate(t, s.db, &other)
	otherSku := model.Sku{ProductID: other.ID, Code: "other-sku", Status: model.SkuStatusActive}
	mustWorkshopCreate(t, s.db, &otherSku)
	if _, err := s.BindItem(ctx, other.ID, WorkshopItemBindInput{AccountID: accountID, ItemID: "777", Rows: []WorkshopItemBindRow{{ExternalSkuID: "888", SkuID: otherSku.ID}}}); err == nil || !strings.Contains(err.Error(), "其它商品") {
		t.Fatalf("应提示已被其它商品占用: %v", err)
	}
	if m := boundMap(t, s, p.ID); m["888"] != b.ID {
		t.Fatalf("原绑定被改动: %+v", m)
	}
}

func TestMallSkuOptionsLabels(t *testing.T) {
	s, p, sku, _ := workshopFixture(t)
	axis := model.SpecAxis{ProductID: p.ID, Code: "color", Name: "颜色"}
	mustWorkshopCreate(t, s.db, &axis)
	opt := model.SpecOption{AxisID: axis.ID, Code: "black", Label: "黑色"}
	mustWorkshopCreate(t, s.db, &opt)
	mustWorkshopCreate(t, s.db, &model.SkuOption{SkuID: sku.ID, AxisID: axis.ID, OptionID: &opt.ID})
	got, err := s.MallSkuOptions(p.ID)
	if err != nil || len(got) != 1 || got[0].Label != "颜色：黑色" || got[0].Code != sku.Code {
		t.Fatalf("got %+v %v", got, err)
	}
}
