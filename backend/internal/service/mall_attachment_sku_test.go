package service

import (
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 复用独立 schema 夹具，验证不同规格的素材不会随同商品的其他规格交付。
func TestAttachmentSKUIsolation(t *testing.T) {
	db := workshopTestDB(t)
	if err := db.AutoMigrate(&model.ProductCategory{}); err != nil {
		t.Fatal(err)
	}
	content := NewMallContent(db)
	p := model.Product{Code: "asset-pack", Name: "素材包", ProductType: model.ProductTypeVirtual}
	mustWorkshopCreate(t, db, &p)
	a := model.Sku{ProductID: p.ID, Code: "A"}
	b := model.Sku{ProductID: p.ID, Code: "B"}
	foreign := model.Sku{ProductID: p.ID + 1, Code: "foreign"}
	for _, sku := range []*model.Sku{&a, &b, &foreign} {
		mustWorkshopCreate(t, db, sku)
	}
	makeFile := func(name string, skuID *uint) *model.ProductAttachment {
		t.Helper()
		att, err := content.AddAttachment(p.ID, AttachmentInput{SkuID: skuID, Name: name, URL: "/file/test", Scope: model.AttachmentScopeVirtualGift, RelativePath: "assets", SizeBytes: 123}, 0)
		if err != nil {
			t.Fatal(err)
		}
		return att
	}
	fileA := makeFile("A.zip", &a.ID)
	fileB := makeFile("B.zip", &b.ID)
	extraA := makeFile("A-texture.png", &a.ID)
	shared := makeFile("readme.pdf", nil)
	for _, badID := range []uint{0, foreign.ID, 999999} {
		if _, err := content.AddAttachment(p.ID, AttachmentInput{SkuID: &badID, Name: "bad", URL: "/file/test"}, 0); err == nil {
			t.Fatalf("accepted invalid SKU %d", badID)
		}
		if _, err := content.UpdateAttachment(p.ID, fileA.ID, AttachmentInput{SkuID: &badID}, 0); err == nil {
			t.Fatalf("accepted invalid update SKU %d", badID)
		}
	}
	orders := &OrderService{db: db}
	download := NewMallAttachmentDownload(db)
	for i, sku := range []*model.Sku{&a, &b} {
		buyer := uint(100 + i)
		order := model.Order{Code: sku.Code, ProductID: p.ID, BuyerUserID: buyer, Status: model.OrderStatusCompleted, Subtotal: "0", TotalAmount: "0", PlacedAt: time.Now()}
		mustWorkshopCreate(t, db, &order)
		mustWorkshopCreate(t, db, &model.OrderItem{OrderID: order.ID, SkuID: sku.ID, Qty: 1, UnitBasePrice: "0", UnitPriceFinal: "0", LineTotal: "0"})
		assets, err := orders.ListOrderAssets(order.Code, buyer)
		if err != nil {
			t.Fatal(err)
		}
		want := map[uint]bool{shared.ID: true}
		if i == 0 {
			want[fileA.ID] = true
			want[extraA.ID] = true
		} else {
			want[fileB.ID] = true
		}
		if !assets.Paid || len(assets.Items) != len(want) {
			t.Fatalf("wrong assets: %+v", assets)
		}
		for _, item := range assets.Items {
			if !want[item.ID] {
				t.Fatalf("other SKU leaked: %+v", item)
			}
		}
		for _, file := range []*model.ProductAttachment{fileA, fileB, extraA, shared} {
			allowed := download.Authorize(file, buyer) == DownloadAllow
			if allowed != want[file.ID] {
				t.Fatalf("download %s buyer %d allowed=%v", file.Name, buyer, allowed)
			}
		}
	}
	// 调整已有共享文件归属，不需重传文件，目录和元数据保留。
	updated, err := content.UpdateAttachment(p.ID, shared.ID, AttachmentInput{SkuID: &b.ID, Name: shared.Name, URL: shared.URL, SizeBytes: shared.SizeBytes, RelativePath: shared.RelativePath, Scope: shared.Scope}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if updated.SkuID == nil || *updated.SkuID != b.ID || updated.SizeBytes != 123 || updated.RelativePath != "assets" {
		t.Fatalf("invalid reassignment: %+v", updated)
	}
	if download.Authorize(updated, 100) != DownloadDenyNotPurchased || download.Authorize(updated, 101) != DownloadAllow {
		t.Fatal("reassignment did not affect delivery")
	}
}
