package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

func TestParsePublicMerchantIDs(t *testing.T) {
	if got := parsePublicMerchantIDs(""); len(got) != 0 {
		t.Fatalf("empty = %v", got)
	}
	if got := parsePublicMerchantIDs(" 3, x,0,-1, 7 ,"); !reflect.DeepEqual(got, []uint{3, 7}) {
		t.Fatalf("mixed = %v", got)
	}
	raw := ""
	for i := 1; i <= 250; i++ {
		raw += "1,"
	}
	if got := parsePublicMerchantIDs(raw); len(got) != 200 {
		t.Fatalf("capped at 200, got %d", len(got))
	}
}

// 前台隐藏的店铺：店铺列表、商城大厅、搜索、分类里都没有它和它的商品；
// 店铺页（按店铺查）、商品详情、下单照常，店主仍是合作创作者；改回显示后恢复。
func TestHiddenShopLeavesStorefrontOnly(t *testing.T) {
	e := newScopeEnv(t)
	cur := e.testCurrency()
	cat := model.ProductCategory{Code: "hide-cat", Name: "隐藏测试分类", IsEnabled: true}
	e.create(&cat)
	shown := e.shop("hide-shown")
	hidden := e.shop("hide-hidden")
	pShown, _ := e.pricedProduct(shown.ID, "hide-shown-p", cur, nil, "1")
	pHidden, skus := e.pricedProduct(hidden.ID, "hide-hidden-p", cur, &cat.ID, "1")
	owner := e.user("hide-owner", "")
	e.member(owner.ID, hidden.ID, model.MerchantRoleOwner)
	buyer := e.user("hide-buyer", "")
	e.create(&model.CurrencyBalance{UserID: buyer.ID, CurrencyID: cur.ID, Balance: "100", Frozen: "0"})

	merchants := service.NewMallMerchant(e.db)
	products := service.NewMallProduct(e.db)
	categories := service.NewMallCategory(e.db)
	pricing := service.NewMallPricing(e.db)
	orders := service.NewMallOrder(e.db, pricing, service.NewCurrency(e.db))
	apps := service.NewMallApp(e.db, nil, nil)
	ctx := context.Background()

	publicList := func(in service.ProductListInput) []string {
		t.Helper()
		in.OnlyEnabledMerchants, in.BrowsableOnly, in.Status, in.Page, in.Size = true, true, "listed", 1, 50
		rows, _, err := products.List(in)
		if err != nil {
			t.Fatal(err)
		}
		codes := []string{}
		for _, p := range rows {
			codes = append(codes, p.Code)
		}
		return codes
	}
	has := func(list []string, code string) bool {
		for _, c := range list {
			if c == code {
				return true
			}
		}
		return false
	}
	e.r.GET("/merchants", NewMallMerchant(merchants, nil).PublicList)
	storeCodes := func(query string) []string {
		t.Helper()
		w := httptest.NewRecorder()
		e.r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/merchants"+query, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("public list %q = %d %s", query, w.Code, w.Body.String())
		}
		var body struct {
			Data []model.Merchant `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		codes := []string{}
		for _, m := range body.Data {
			codes = append(codes, m.Code)
		}
		return codes
	}
	categoryVisible := func(merchantID uint) bool {
		t.Helper()
		rows, err := categories.ListVisibleForPublic(merchantID)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range rows {
			if c.ID == cat.ID {
				return true
			}
		}
		return false
	}

	// 显示时：都在。
	if l := publicList(service.ProductListInput{}); !has(l, pHidden.Code) || !has(l, pShown.Code) {
		t.Fatalf("before hiding = %v", l)
	}
	if !categoryVisible(0) {
		t.Fatal("category must be visible before hiding")
	}

	if err := merchants.SetHidden(hidden.ID, true); err != nil {
		t.Fatal(err)
	}

	// 大厅 / 搜索 / 分类：没有隐藏店铺的商品。
	if l := publicList(service.ProductListInput{}); has(l, pHidden.Code) || !has(l, pShown.Code) {
		t.Fatalf("hall after hiding = %v", l)
	}
	if l := publicList(service.ProductListInput{Keyword: "hide-hidden"}); len(l) != 0 {
		t.Fatalf("search after hiding = %v", l)
	}
	if l := publicList(service.ProductListInput{CategoryCode: cat.Code}); len(l) != 0 {
		t.Fatalf("category list after hiding = %v", l)
	}
	if categoryVisible(0) {
		t.Fatal("category with only hidden-shop products must leave the sidebar")
	}
	// 店铺页（按店铺查）照常。
	if l := publicList(service.ProductListInput{MerchantCode: hidden.Code}); !has(l, pHidden.Code) {
		t.Fatalf("hidden shop's own page = %v", l)
	}
	if !categoryVisible(hidden.ID) {
		t.Fatal("hidden shop's own page keeps its categories")
	}
	// 店铺列表：不出隐藏店铺；按 id 点名（购物车）照常。
	if l := storeCodes(""); has(l, hidden.Code) || !has(l, shown.Code) {
		t.Fatalf("store list after hiding = %v", l)
	}
	if l := storeCodes(fmt.Sprintf("?ids=%d,%d", hidden.ID, shown.ID)); !has(l, hidden.Code) || !has(l, shown.Code) {
		t.Fatalf("stores by id = %v", l)
	}
	// 商品详情、下单照常。
	if _, err := products.ResolvePublic(hidden.Code, pHidden.Code); err != nil {
		t.Fatalf("detail in hidden shop = %v", err)
	}
	if _, _, err := orders.Create(ctx, buyer.ID, service.CreateOrderInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: cur.Code}); err != nil {
		t.Fatalf("order in hidden shop = %v", err)
	}
	// 店主仍是合作创作者。
	if id, err := apps.UserIdentity(ctx, owner.ID); err != nil || !id.PartnerCreator {
		t.Fatalf("owner identity in hidden shop = %+v %v", id, err)
	}

	if err := merchants.SetHidden(hidden.ID, false); err != nil {
		t.Fatal(err)
	}
	if l := publicList(service.ProductListInput{}); !has(l, pHidden.Code) {
		t.Fatalf("after showing again = %v", l)
	}
	if l := storeCodes(""); !has(l, hidden.Code) {
		t.Fatalf("store list after showing again = %v", l)
	}
}
