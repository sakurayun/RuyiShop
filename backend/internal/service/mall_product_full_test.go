package service

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func TestIsPublicSKUStatus(t *testing.T) {
	if !model.IsPublicSKUStatus(model.SkuStatusActive) {
		t.Fatal("active")
	}
	if !model.IsPublicSKUStatus(model.SkuStatusSoldOut) {
		t.Fatal("sold_out")
	}
	if model.IsPublicSKUStatus(model.SkuStatusHidden) {
		t.Fatal("hidden must not be public")
	}
	if model.IsPublicSKUStatus("") {
		t.Fatal("empty")
	}
}

func TestPruneHiddenFromFullViewDropsHiddenSkuMediaAndOptions(t *testing.T) {
	keepSku, hiddenSku := uint(1), uint(2)
	keepOpt, hiddenOpt := uint(10), uint(11)
	out := &FullView{
		Axes: []SpecAxisWithOpts{{
			SpecAxis: model.SpecAxis{Name: "方案"},
			Options: []model.SpecOption{
				{Base: model.Base{ID: keepOpt}, Label: "可见"},
				{Base: model.Base{ID: hiddenOpt}, Label: "已隐藏"},
			},
		}},
		MediaBySku: map[uint][]model.ProductMedia{
			keepSku:   {{URL: "keep.png"}},
			hiddenSku: {{URL: "hide.png"}},
		},
	}
	pruneHiddenFromFullView(out,
		map[uint]struct{}{keepSku: {}},
		map[uint]struct{}{keepOpt: {}},
	)
	if len(out.Axes[0].Options) != 1 || out.Axes[0].Options[0].ID != keepOpt {
		t.Fatalf("options leaked: %+v", out.Axes[0].Options)
	}
	if _, ok := out.MediaBySku[hiddenSku]; ok {
		t.Fatal("hidden sku media leaked")
	}
	if len(out.MediaBySku[keepSku]) != 1 {
		t.Fatalf("kept media: %+v", out.MediaBySku[keepSku])
	}
}
