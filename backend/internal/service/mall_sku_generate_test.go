package service

import (
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 没有规格的商品：生成一个默认 SKU，带默认值时直接可售，上架清单随之满足。
func TestRebuildWithDefaultSku(t *testing.T) {
	ps, db, _, _, pid := newReadinessTest(t)
	setTestCover(t, db, pid)
	cur := testCurrency(t, db)
	svc := NewMallSku(db)

	dry, err := svc.RebuildWith(pid, RebuildOptions{DryRun: true})
	if err != nil || dry.WouldCreate != 1 || dry.Created != 0 {
		t.Fatalf("dry run = %+v %v", dry, err)
	}
	if n := countRows(t, db, &model.Sku{}, "product_id = ?", pid); n != 0 {
		t.Fatal("dry run must not write")
	}
	res, err := svc.RebuildWith(pid, RebuildOptions{Defaults: &SkuDefaults{StockTotal: 99,
		Prices: []SkuPriceItem{{CurrencyCode: cur.Code, Price: "12.5"}}}})
	if err != nil || res.Created != 1 || len(res.CreatedIDs) != 1 || res.Priced != 1 {
		t.Fatalf("default sku = %+v %v", res, err)
	}
	var sk model.Sku
	db.First(&sk, res.CreatedIDs[0])
	if sk.Status != model.SkuStatusActive || sk.StockTotal != 99 {
		t.Fatalf("sku = %+v", sk)
	}
	var price model.SkuPrice
	db.Where("sku_id = ?", sk.ID).First(&price)
	if !price.IsEnabled || price.Price != "12.5" && price.Price != "12.50" {
		t.Fatalf("price = %+v", price)
	}
	r, err := ps.Readiness(pid)
	if err != nil || !r.CanSubmit || r.SellableSkus != 1 {
		t.Fatalf("readiness after default sku = %+v %v", r, err)
	}
	// 已经有 SKU 了：没有规格时不会再建第二个。
	again, err := svc.RebuildWith(pid, RebuildOptions{})
	if err != nil || again.Created != 0 || again.Skipped != 1 {
		t.Fatalf("second run = %+v %v", again, err)
	}
}

// 有规格：按组合补齐；不带默认值保持旧行为（停售、库存 0、复制的价格停用）。
func TestRebuildWithAxesAndLegacy(t *testing.T) {
	_, db, _, _, pid := newReadinessTest(t)
	cur := testCurrency(t, db)
	svc := NewMallSku(db)
	axis := model.SpecAxis{ProductID: pid, Code: "spec1", Name: "颜色", IsRequired: true, IsEnabled: true}
	db.Create(&axis)
	for i, label := range []string{"红", "蓝", "绿"} {
		db.Create(&model.SpecOption{AxisID: axis.ID, Code: "opt" + string(rune('1'+i)), Label: label, IsEnabled: true})
	}
	res, err := svc.RebuildWith(pid, RebuildOptions{Defaults: &SkuDefaults{Status: model.SkuStatusHidden, StockTotal: 5,
		Prices: []SkuPriceItem{{CurrencyCode: cur.Code, Price: "1"}}}})
	if err != nil || res.Created != 3 {
		t.Fatalf("generate = %+v %v", res, err)
	}
	if n := countRows(t, db, &model.Sku{}, "product_id = ? AND status = ? AND stock_total = 5", pid, model.SkuStatusHidden); n != 3 {
		t.Fatalf("hidden skus = %d", n)
	}
	db.Create(&model.SpecOption{AxisID: axis.ID, Code: "opt9", Label: "黑", IsEnabled: true})
	legacy, err := svc.RebuildWith(pid, RebuildOptions{})
	if err != nil || legacy.Created != 1 || legacy.Skipped != 3 || legacy.Priced != 1 {
		t.Fatalf("legacy = %+v %v", legacy, err)
	}
	var sk model.Sku
	db.First(&sk, legacy.CreatedIDs[0])
	if sk.Status != model.SkuStatusHidden || sk.StockTotal != 0 {
		t.Fatalf("legacy sku = %+v", sk)
	}
	if n := countRows(t, db, &model.SkuPrice{}, "sku_id = ? AND is_enabled = ?", sk.ID, false); n != 1 {
		t.Fatalf("copied template price must be disabled (n=%d)", n)
	}
	// 不合法的默认值。
	if _, err := svc.RebuildWith(pid, RebuildOptions{Defaults: &SkuDefaults{StockTotal: -1}}); !errors.Is(err, ErrSkuInput) {
		t.Fatalf("negative stock err = %v", err)
	}
	if _, err := svc.RebuildWith(pid, RebuildOptions{Defaults: &SkuDefaults{Status: model.SkuStatusSoldOut}}); !errors.Is(err, ErrInvalidSkuStatus) {
		t.Fatalf("sold_out default err = %v", err)
	}
	if _, err := svc.RebuildWith(pid, RebuildOptions{Defaults: &SkuDefaults{Prices: []SkuPriceItem{{CurrencyCode: "NOPE", Price: "1"}}}}); !errors.Is(err, ErrCurrencyMissing) {
		t.Fatalf("unknown currency err = %v", err)
	}
}

// 逐行改：价格按币种合并、库存设置 / 增减、状态；别的商品的 SKU 那一行失败，其他行照常成功。
func TestBulkUpdateRows(t *testing.T) {
	_, db, _, _, pid := newReadinessTest(t)
	cur := testCurrency(t, db)
	svc := NewMallSku(db)
	a := addSellableSku(t, db, pid)
	b := addSellableSku(t, db, pid)
	db.Model(&model.Sku{}).Where("id = ?", b.ID).Update("stock_reserved", 3)
	var p model.Product
	db.First(&p, pid)
	other := model.Product{MerchantID: p.MerchantID, Code: "x-" + a.Code, Name: "别的", ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusDraft, SpecSnapshot: "{}"}
	db.Create(&other)
	foreign := addSellableSku(t, db, other.ID)

	hidden, memo, stock, delta, low := model.SkuStatusHidden, " 备注 ", 50, -2, 1
	off := false
	res, err := svc.BulkUpdateRows(pid, []SkuRowUpdate{
		{SkuID: a.ID, Status: &hidden, StockTotal: &stock, Memo: &memo, Prices: []SkuPriceItem{{CurrencyCode: cur.Code, Price: "20"}}},
		{SkuID: b.ID, StockDelta: &delta},
		{SkuID: foreign.ID, StockTotal: &stock},
	})
	if err != nil || len(res.Success) != 2 || len(res.Failed) != 1 || res.Failed[0].SkuID != foreign.ID {
		t.Fatalf("bulk = %+v %v", res, err)
	}
	var got model.Sku
	db.First(&got, a.ID)
	if got.Status != model.SkuStatusHidden || got.StockTotal != 50 || got.Memo != "备注" {
		t.Fatalf("row a = %+v", got)
	}
	var price model.SkuPrice
	db.Where("sku_id = ? AND currency_id = ?", a.ID, cur.ID).First(&price)
	if price.Price != "20" && price.Price != "20.00" {
		t.Fatalf("price a = %+v", price)
	}
	var gotB, gotForeign model.Sku // 不能复用 got：带着 ID 的结构体会被 GORM 当成额外条件
	db.First(&gotB, b.ID)
	if gotB.StockTotal != 8 {
		t.Fatalf("delta stock = %d", gotB.StockTotal)
	}
	db.First(&gotForeign, foreign.ID)
	if gotForeign.StockTotal != 10 {
		t.Fatal("foreign sku must not change")
	}
	// 低于冻结库存、停用价格。
	res, _ = svc.BulkUpdateRows(pid, []SkuRowUpdate{{SkuID: b.ID, StockTotal: &low},
		{SkuID: a.ID, Prices: []SkuPriceItem{{CurrencyCode: cur.Code, Price: "20", IsEnabled: &off}}}})
	if len(res.Failed) != 1 || res.Failed[0].SkuID != b.ID {
		t.Fatalf("below reserved = %+v", res)
	}
	if n := countRows(t, db, &model.SkuPrice{}, "sku_id = ? AND is_enabled = ?", a.ID, false); n != 1 {
		t.Fatal("price disabled")
	}
}
