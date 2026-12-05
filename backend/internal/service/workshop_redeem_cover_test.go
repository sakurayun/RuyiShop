package service

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 兑换结果里的商品封面：商品封面，没有就用第一张封面图（画廊图不算）。
func TestWorkshopRedeemProductCover(t *testing.T) {
	db := workshopTestDB(t)
	if err := db.AutoMigrate(&model.ProductMedia{}, &model.ProductCategory{}); err != nil {
		t.Fatal(err)
	}
	s := NewBiliWorkshop(db, nil, nil)
	mk := func(code, cover string) model.Product {
		p := model.Product{MerchantID: 1, Code: code, Name: code, CoverURL: cover, ProductType: model.ProductTypeVirtual,
			Status: model.ProductStatusDraft, SpecSnapshot: "{}"}
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		return p
	}
	withCover := mk("with-cover", "/files/main.jpg")
	noCover := mk("no-cover", "")
	bare := mk("bare", "")
	for _, m := range []model.ProductMedia{
		{ProductID: noCover.ID, Kind: model.MediaKindCover, URL: "/files/second.jpg", SortOrder: 2},
		{ProductID: noCover.ID, Kind: model.MediaKindCover, URL: "/files/first.jpg", SortOrder: 1},
		{ProductID: noCover.ID, Kind: "gallery", URL: "/files/gallery.jpg", SortOrder: 0},
		{ProductID: withCover.ID, Kind: model.MediaKindCover, URL: "/files/other.jpg"},
	} {
		if err := db.Create(&m).Error; err != nil {
			t.Fatal(err)
		}
	}
	if got := s.redeemProduct(&withCover).CoverURL; got != "/files/main.jpg" {
		t.Fatalf("main cover = %q", got)
	}
	if got := s.redeemProduct(&noCover).CoverURL; got != "/files/first.jpg" {
		t.Fatalf("first cover picture = %q", got)
	}
	if got := s.redeemProduct(&bare).CoverURL; got != "" {
		t.Fatalf("no picture at all = %q", got)
	}
}
