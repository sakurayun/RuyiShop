package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

// workshopDraftListBody 草稿标签页里的一个商品。
const workshopDraftListBody = `{"code":0,"message":"success","data":{"itemsPageInfo":{"total":1,"list":[
{"itemsId":1108400104,"version":1,"name":"航海纪念 Owl 滤镜（草稿）","status":0,"subStatus":0,"cateName":"虚拟","cateId":1,
 "imgList":[],"skus":[{"itemsId":1108400104,"skuId":11010900104,"stock":5,"price":9.9}],
 "itemsPriceVO":{"itemsPrice":9.9},"itemsStock":5,"isMultiSku":false}],
 "pageNum":1,"pageSize":50},"onSaleTotal":5,"draftTotal":1,"offSaleTotal":0,"allTotal":6},"errtag":0}`

// 工坊商品列表没有关键字参数：搜索把在售 / 草稿 / 已下架逐页取回再按名称或商品ID匹配，结果分页。
func TestSearchWorkshopItemsAcrossTabs(t *testing.T) {
	tabs := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mall-up-b/items/items_list" {
			t.Errorf("unexpected path %s", r.URL.Path)
			return
		}
		tab := r.URL.Query().Get("tab")
		tabs[tab]++
		switch tab {
		case "1":
			w.Write([]byte(workshopItemsListBody))
		case "2":
			w.Write([]byte(workshopDraftListBody))
		default:
			w.Write([]byte(`{"code":0,"data":{"itemsPageInfo":{"total":0,"list":[]}}}`))
		}
	}))
	defer server.Close()
	c := newWorkshopClient()
	c.mallURL = server.URL
	s := &BiliWorkshopService{client: c}
	ctx := context.Background()

	page, err := s.searchWorkshopItems(ctx, "SESSDATA=s1", "航海", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 2 || page.Items[0].ItemID != "1108393104" || page.Items[1].ItemID != "1108400104" {
		t.Fatalf("跨在售与草稿的搜索结果 = %+v", page.Items)
	}
	if tabs["1"] != 1 || tabs["2"] != 1 || tabs["3"] != 1 {
		t.Fatalf("每个标签页只翻到最后一页: %v", tabs)
	}
	if page.OnSaleTotal != 5 || page.AllTotal != 6 {
		t.Fatalf("标签页计数沿用第一页: %+v", page)
	}
	if p, _ := s.searchWorkshopItems(ctx, "SESSDATA=s1", "1108314104", 1, 20); p.Total != 1 || p.Items[0].Name != "一周年痛衣" {
		t.Fatalf("按商品ID搜索 = %+v", p)
	}
	if p, _ := s.searchWorkshopItems(ctx, "SESSDATA=s1", "OWL", 1, 20); p.Total != 1 {
		t.Fatalf("不区分大小写 = %+v", p)
	}
	if p, _ := s.searchWorkshopItems(ctx, "SESSDATA=s1", "航海", 2, 1); p.Total != 2 || len(p.Items) != 1 || p.Items[0].ItemID != "1108400104" {
		t.Fatalf("分页 = %+v", p)
	}
}
