package service

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 使用真实 PostgreSQL 验证分页前排序及既有可见性过滤。
func TestMallRandomOrder(t *testing.T) {
	db := workshopTestDB(t)
	merchants := make([]model.Merchant, 12)
	for i := range merchants {
		merchants[i] = model.Merchant{Code: fmt.Sprintf("shop-%02d", i), Name: "随机测试店", IsEnabled: true, SortOrder: i}
	}
	mustWorkshopCreate(t, db, &merchants)
	products := make([]model.Product, 70)
	for i := range products {
		products[i] = model.Product{MerchantID: merchants[0].ID, Code: fmt.Sprintf("item-%02d", i), Name: "随机测试商品", Status: model.ProductStatusListed, SortOrder: i, SpecSnapshot: "{}"}
	}
	mustWorkshopCreate(t, db, &products)
	hidden := model.Product{MerchantID: merchants[0].ID, Code: "hidden", Name: "随机测试商品", Status: model.ProductStatusListed, IsHidden: true, SpecSnapshot: "{}"}
	draft := model.Product{MerchantID: merchants[0].ID, Code: "draft", Name: "随机测试商品", Status: model.ProductStatusDraft, SpecSnapshot: "{}"}
	mustWorkshopCreate(t, db, &hidden)
	mustWorkshopCreate(t, db, &draft)
	if err := db.Model(&merchants[11]).Update("is_hidden", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&merchants[10]).Update("is_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	for _, merchant := range merchants[10:] {
		p := model.Product{MerchantID: merchant.ID, Code: "excluded-shop", Name: "随机测试商品", Status: model.ProductStatusListed, SpecSnapshot: "{}"}
		mustWorkshopCreate(t, db, &p)
	}
	other := model.Product{MerchantID: merchants[0].ID, Code: "unrelated", Name: "其它商品", Status: model.ProductStatusListed, SpecSnapshot: "{}"}
	mustWorkshopCreate(t, db, &other)
	ps, ms := NewMallProduct(db), NewMallMerchant(db)

	t.Run("products", func(t *testing.T) {
		list := func(seed string, page, size int) []uint {
			t.Helper()
			rows, total, err := ps.List(ProductListInput{SortSeed: seed, Page: page, Size: size, OnlyEnabledMerchants: true, BrowsableOnly: true, Status: model.ProductStatusListed, Keyword: "随机测试"})
			if err != nil || total != 70 {
				t.Fatalf("total=%d err=%v", total, err)
			}
			ids := make([]uint, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
				if row.ID == hidden.ID || row.ID == draft.ID {
					t.Fatal("泄露不可见商品")
				}
			}
			return ids
		}
		a := list("refresh-a", 1, 200)
		list("seed' with ? punctuation", 1, 200)
		if !reflect.DeepEqual(a, list("refresh-a", 1, 200)) {
			t.Fatal("同种子顺序不稳定")
		}
		if reflect.DeepEqual(a, list("refresh-b", 1, 200)) {
			t.Error("刷新种子未改变商品顺序")
		}
		pages := append(list("refresh-a", 1, 60), list("refresh-a", 2, 60)...)
		if !reflect.DeepEqual(a, pages) {
			t.Error("分页与全量排列不同")
		}
		original := list("", 1, 200)
		for i, id := range original {
			if id != products[i].ID {
				t.Fatal("默认排序改变")
			}
		}
		seenOlder := false
		for _, id := range a[:60] {
			if id >= products[60].ID {
				seenOlder = true
			}
		}
		if !seenOlder {
			t.Error("随机首屏仍局限于原有前 60 个商品")
		}
	})
	t.Run("merchants", func(t *testing.T) {
		list := func(seed string, page, size int) []uint {
			t.Helper()
			rows, total, err := ms.List(MerchantListInput{SortSeed: seed, Page: page, Size: size, OnlyEnabled: true, OnlyListed: true})
			if err != nil || total != 10 {
				t.Fatalf("total=%d err=%v", total, err)
			}
			ids := make([]uint, len(rows))
			for i, row := range rows {
				ids[i] = row.ID
				if row.IsHidden || !row.IsEnabled {
					t.Fatal("泄露不可见商家")
				}
			}
			return ids
		}
		a := list("refresh-a", 1, 200)
		list("seed' with ? punctuation", 1, 200)
		if !reflect.DeepEqual(a, list("refresh-a", 1, 200)) {
			t.Fatal("同种子顺序不稳定")
		}
		if reflect.DeepEqual(a, list("refresh-b", 1, 200)) {
			t.Error("刷新种子未改变商家顺序")
		}
		if !reflect.DeepEqual(a, append(list("refresh-a", 1, 5), list("refresh-a", 2, 5)...)) {
			t.Error("商家分页不稳定")
		}
		for i, id := range list("", 1, 200) {
			if id != merchants[i].ID {
				t.Fatal("默认商家排序改变")
			}
		}
	})
}
