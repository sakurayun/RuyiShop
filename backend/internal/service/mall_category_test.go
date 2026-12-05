package service

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// ProductListInput.CategoryCode（mall_product.go List）在 CategoryID 为空时把
// product_categories.code 解析为根 ID，再调用本文件的 categoryTreeDescendants，
// 因此 GET /mall/products?category_code=plugins 含该分类及其子分类商品。
func TestCategoryTreeDescendantsIncludesRootAndChildren(t *testing.T) {
	p1, p2 := uint(1), uint(2)
	rows := []model.ProductCategory{
		{Base: model.Base{ID: 1}, Code: "plugins", Name: "Plugins"},
		{Base: model.Base{ID: 2}, ParentID: &p1, Code: "plugins-pack", Name: "Pack"},
		{Base: model.Base{ID: 3}, ParentID: &p2, Code: "plugins-leaf", Name: "Leaf"},
		{Base: model.Base{ID: 9}, Code: "other", Name: "Other"},
	}
	ids := categoryTreeDescendants(rows, 1)
	got := map[uint]bool{}
	for _, id := range ids {
		got[id] = true
	}
	for _, want := range []uint{1, 2, 3} {
		if !got[want] {
			t.Fatalf("missing descendant %d in %v", want, ids)
		}
	}
	if got[9] {
		t.Fatalf("unrelated category leaked: %v", ids)
	}
}

func TestCategoryTreeDescendantsIsolatedRoot(t *testing.T) {
	ids := categoryTreeDescendants([]model.ProductCategory{
		{Base: model.Base{ID: 4}, Code: "other"},
	}, 4)
	if len(ids) != 1 || ids[0] != 4 {
		t.Fatalf("got %v", ids)
	}
}

func TestReservedDeckPluginCategoryCode(t *testing.T) {
	if ReservedDeckPluginCategoryCode != "deck_plugin" {
		t.Fatalf("code=%q", ReservedDeckPluginCategoryCode)
	}
	if !IsReservedCategoryCode("deck_plugin") || !IsReservedCategoryCode("application") {
		t.Fatal("reserved codes")
	}
	if IsReservedCategoryCode("other") || IsReservedCategoryCode("plugins") || IsReservedCategoryCode("owl-filter") {
		t.Fatal("other should not be reserved")
	}
}

func TestReservedApplicationCategoryCode(t *testing.T) {
	if ReservedApplicationCategoryCode != "application" {
		t.Fatalf("code=%q", ReservedApplicationCategoryCode)
	}
}

func TestCategoryCodeAppliesOnlyWithoutCategoryID(t *testing.T) {
	id := uint(7)
	zero := uint(0)
	cases := []struct {
		id   *uint
		code string
		want bool
	}{
		{nil, "plugins", true},
		{&zero, "plugins", true},
		{&id, "plugins", false},
		{nil, "", false},
		{nil, "  ", false},
	}
	for i, c := range cases {
		in := ProductListInput{CategoryID: c.id, CategoryCode: c.code}
		if got := categoryCodeApplies(in); got != c.want {
			t.Fatalf("case %d: got %v want %v", i, got, c.want)
		}
	}
}
