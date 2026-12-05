package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// migrateReadinessTables 上架清单要查的表：规格、SKU 价格、币种、B站绑定、交付物。
func migrateReadinessTables(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.AutoMigrate(&model.Currency{}, &model.Sku{}, &model.SkuOption{}, &model.SkuPrice{}, &model.SpecAxis{},
		&model.SpecOption{}, &model.BiliWorkshopBinding{}, &model.ProductDeckPluginRelease{}, &model.ProductAppRelease{}, &model.ProductAppAsset{}, &model.ProductAppManifest{},
		&model.ProductCategory{}); err != nil {
		t.Fatal(err)
	}
	// 生产库由 database.go 建的唯一索引（改价的 ON CONFLICT 依赖它）。
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_skuprice_sku_currency ON sku_prices (sku_id, currency_id)`).Error; err != nil {
		t.Fatal(err)
	}
}

// testCurrency 测试用的启用币种（同一个库里复用）。
func testCurrency(t *testing.T, db *gorm.DB) model.Currency {
	t.Helper()
	var c model.Currency
	if err := db.Where("code = ?", "TESTCNY").First(&c).Error; err == nil {
		return c
	}
	c = model.Currency{Code: "TESTCNY", Name: "测试人民币", Symbol: "¥", DecimalPlaces: 2, IsEnabled: true}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	return c
}

// addSellableSku 给商品加一个可售 SKU：在售 + 启用价格 + 库存 10。
func addSellableSku(t *testing.T, db *gorm.DB, productID uint) model.Sku {
	t.Helper()
	sk := model.Sku{ProductID: productID, Code: "t-" + uuid.NewString()[:10], ComboHash: uuid.NewString(),
		Status: model.SkuStatusActive, StockTotal: 10, ExtraMeta: "{}"}
	if err := db.Create(&sk).Error; err != nil {
		t.Fatal(err)
	}
	makeSkuSellable(t, db, sk.ID)
	return sk
}

// makeSkuSellable 让已有 SKU 可售：在售、库存 10、一条启用价格。
func makeSkuSellable(t *testing.T, db *gorm.DB, skuID uint) {
	t.Helper()
	cur := testCurrency(t, db)
	if err := db.Model(&model.Sku{}).Where("id = ?", skuID).
		Updates(map[string]any{"status": model.SkuStatusActive, "stock_total": 10}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.SkuPrice{SkuID: skuID, CurrencyID: cur.ID, Price: "9.90", IsEnabled: true}).Error; err != nil {
		t.Fatal(err)
	}
}

func setTestCover(t *testing.T, db *gorm.DB, productID uint) {
	t.Helper()
	if err := db.Model(&model.Product{}).Where("id = ?", productID).Update("cover_url", "https://example.com/cover.png").Error; err != nil {
		t.Fatal(err)
	}
}

// makeListable 满足新增的上架检查：一个可售 SKU + 封面（交付物检查各测试自己准备）。
func makeListable(t *testing.T, db *gorm.DB, productID uint) model.Sku {
	t.Helper()
	sk := addSellableSku(t, db, productID)
	setTestCover(t, db, productID)
	return sk
}

func readinessItem(r *ProductReadiness, key string) *ReadinessItem {
	for i := range r.Items {
		if r.Items[i].Key == key {
			return &r.Items[i]
		}
	}
	return nil
}

func newReadinessTest(t *testing.T) (*ProductService, *gorm.DB, uint, uint, uint) {
	t.Helper()
	s, db, super, merchant, pid := newListingReviewTest(t)
	// 新建的空商品：去掉夹具补上的 SKU 与封面。
	db.Where("product_id = ?", pid).Delete(&model.Sku{})
	db.Model(&model.Product{}).Where("id = ?", pid).Update("cover_url", "")
	return s, db, super, merchant, pid
}

// 空商品：没有 SKU、没有封面 → 两个可跳过的 blocker；没有介绍、没有分类 → warning。
func TestReadinessEmptyProduct(t *testing.T) {
	s, _, _, _, pid := newReadinessTest(t)
	r, err := s.Readiness(pid)
	if err != nil {
		t.Fatal(err)
	}
	if r.CanSubmit || !r.CanForce || r.Blockers != 2 || r.Kind != "virtual" || r.TotalSkus != 0 {
		t.Fatalf("readiness = %+v", r)
	}
	if it := readinessItem(r, "skus"); it == nil || it.Level != ReadinessBlocker || !it.Forcible || it.Section != ReadinessSectionSpecs {
		t.Fatalf("skus item = %+v", it)
	}
	if it := readinessItem(r, "cover"); it == nil || it.Level != ReadinessBlocker || it.Anchor != "cover" {
		t.Fatalf("cover item = %+v", it)
	}
	if it := readinessItem(r, "detail"); it == nil || it.Level != ReadinessWarning {
		t.Fatalf("detail item = %+v", it)
	}
	if it := readinessItem(r, "category"); it == nil || it.Level != ReadinessWarning {
		t.Fatalf("category item = %+v", it)
	}
	if r.Items[0].Level != ReadinessBlocker || r.Items[len(r.Items)-1].Level == ReadinessBlocker {
		t.Fatal("blockers come first")
	}
}

// 每个 SKU 的可售判定与买家实际能买一致：在售、可用库存、启用价格且币种启用、启用轴上的规格完整。
func TestReadinessSkuVerdicts(t *testing.T) {
	s, db, _, _, pid := newReadinessTest(t)
	setTestCover(t, db, pid)
	cur := testCurrency(t, db)
	off := model.Currency{Code: "OFF" + uuid.NewString()[:4], Name: "停用币", IsEnabled: true}
	db.Create(&off)
	db.Model(&off).Update("is_enabled", false)

	color := model.SpecAxis{ProductID: pid, Code: "spec1", Name: "颜色", IsRequired: true, IsEnabled: true}
	extra := model.SpecAxis{ProductID: pid, Code: "spec2", Name: "加购", IsRequired: false, IsEnabled: true}
	gone := model.SpecAxis{ProductID: pid, Code: "spec3", Name: "旧轴", IsRequired: true, IsEnabled: true}
	for _, a := range []*model.SpecAxis{&color, &extra, &gone} {
		if err := db.Create(a).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&gone).Update("is_enabled", false)   // 停用的必选轴不要求
	db.Model(&extra).Update("is_required", false) // default:true 会吞掉建表时的 false
	red := model.SpecOption{AxisID: color.ID, Code: "opt1", Label: "红", IsEnabled: true}
	blue := model.SpecOption{AxisID: color.ID, Code: "opt2", Label: "蓝", IsEnabled: true}
	for _, o := range []*model.SpecOption{&red, &blue} {
		if err := db.Create(o).Error; err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&blue).Update("is_enabled", false)

	mk := func(code, status string, stock, reserved int, opt *uint, priceCur *model.Currency, priceOn bool) uint {
		sk := model.Sku{ProductID: pid, Code: code + uuid.NewString()[:6], ComboHash: uuid.NewString(), Status: status,
			StockTotal: stock, StockReserved: reserved, ExtraMeta: "{}"}
		if err := db.Create(&sk).Error; err != nil {
			t.Fatal(err)
		}
		if opt != nil {
			db.Create(&model.SkuOption{SkuID: sk.ID, AxisID: color.ID, OptionID: opt})
		}
		if priceCur != nil {
			db.Create(&model.SkuPrice{SkuID: sk.ID, CurrencyID: priceCur.ID, Price: "1.00", IsEnabled: true})
			if !priceOn {
				db.Model(&model.SkuPrice{}).Where("sku_id = ?", sk.ID).Update("is_enabled", false)
			}
		}
		return sk.ID
	}
	good := mk("good", model.SkuStatusActive, 5, 0, &red.ID, &cur, true)
	hidden := mk("hidden", model.SkuStatusHidden, 5, 0, &red.ID, &cur, true)
	reserved := mk("reserved", model.SkuStatusActive, 5, 5, &red.ID, &cur, true)
	disabledPrice := mk("dprice", model.SkuStatusActive, 5, 0, &red.ID, &cur, false)
	offCurrency := mk("offcur", model.SkuStatusActive, 5, 0, &red.ID, &off, true)
	noOption := mk("noopt", model.SkuStatusActive, 5, 0, nil, &cur, true)
	disabledOption := mk("dopt", model.SkuStatusActive, 5, 0, &blue.ID, &cur, true)
	bound := mk("bound", model.SkuStatusActive, 5, 0, &red.ID, nil, false)
	db.Create(&model.BiliWorkshopBinding{AccountID: 1, MerchantID: 1, ShopID: "s", ProductID: pid, SkuID: bound,
		ItemID: "i" + uuid.NewString()[:6], ExternalSkuID: "e" + uuid.NewString()[:6]})

	r, err := s.Readiness(pid)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uint]string{good: "", hidden: SkuReasonStatus, reserved: SkuReasonStock, disabledPrice: SkuReasonPrice,
		offCurrency: SkuReasonPrice, noOption: SkuReasonSpec, disabledOption: SkuReasonSpec, bound: ""}
	for _, v := range r.Skus {
		w, ok := want[v.SkuID]
		if !ok {
			t.Fatalf("unexpected sku %d", v.SkuID)
		}
		if w == "" && (!v.Sellable || len(v.Reasons) != 0) {
			t.Fatalf("sku %s should be sellable: %+v", v.Code, v)
		}
		if w != "" && (v.Sellable || len(v.Reasons) != 1 || v.Reasons[0] != w) {
			t.Fatalf("sku %s = %+v, want reason %s", v.Code, v, w)
		}
	}
	if r.SellableSkus != 2 || r.TotalSkus != 8 || !r.CanSubmit {
		t.Fatalf("readiness = %+v", r)
	}
	if v := r.Skus[0]; v.Spec != "红" {
		t.Fatalf("spec label = %q", v.Spec)
	}
	// 在售却买不了的 5 个 → warning，列出这些 SKU。
	partial := readinessItem(r, "skus_partial")
	if partial == nil || partial.Level != ReadinessWarning || len(partial.Targets) != 5 {
		t.Fatalf("partial = %+v", partial)
	}
}

// 没有可售 SKU 时商家提交被拦：422 的清单、errors.Is 兼容原来的交付物错误；超管可以强制，交付物不能强制。
func TestReadinessBlocksListingAndForce(t *testing.T) {
	s, db, super, merchant, pid := newReadinessTest(t)

	_, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, "")
	r, ok := IsListingBlocked(err)
	if !ok || r.Blockers != 2 || !strings.Contains(err.Error(), "还有 2 项需要补全才能上架") {
		t.Fatalf("merchant submit err = %v", err)
	}
	// 商家传 force 也没用（只有超管生效）。
	if _, err := s.SetStatusAsForce(context.Background(), merchant, pid, model.ProductStatusListed, "", true); err == nil {
		t.Fatal("merchant force must not bypass")
	}
	if productStatus(t, db, pid) != model.ProductStatusDraft {
		t.Fatal("still draft")
	}
	// 超管不 force 也被拦；force 后上架，跳过的检查记在日志里。
	if _, err := s.SetStatusAs(context.Background(), super, pid, model.ProductStatusListed, ""); err == nil {
		t.Fatal("super without force is blocked too")
	}
	if res, err := s.SetStatusAsForce(context.Background(), super, pid, model.ProductStatusListed, "", true); err != nil || res.Status != model.ProductStatusListed {
		t.Fatalf("super force = %+v %v", res, err)
	}
	// 已上架再上架：空操作，不报清单。
	if _, err := s.SetStatusAs(context.Background(), super, pid, model.ProductStatusListed, ""); err != nil {
		t.Fatalf("listed → listed: %v", err)
	}

	// 交付物（Deck 插件没有上传版本）不能强制。
	deckCat := model.ProductCategory{Code: ReservedDeckPluginCategoryCode, Name: "Deck 插件", IsEnabled: true}
	if err := db.Where("code = ?", ReservedDeckPluginCategoryCode).FirstOrCreate(&deckCat).Error; err != nil {
		t.Fatal(err)
	}
	var p model.Product
	db.First(&p, pid)
	p2 := model.Product{MerchantID: p.MerchantID, Code: "p2-" + uuid.NewString()[:6], Name: "插件", CategoryID: &deckCat.ID,
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusDraft, SpecSnapshot: "{}"}
	db.Create(&p2)
	makeListable(t, db, p2.ID)
	_, err = s.SetStatusAsForce(context.Background(), super, p2.ID, model.ProductStatusListed, "", true)
	if !errors.Is(err, ErrDeckPluginNoRelease) {
		t.Fatalf("delivery check must not be forcible: %v", err)
	}
	r, _ = IsListingBlocked(err)
	if r == nil || r.CanForce || r.Kind != "deck_plugin" || r.Blockers != 1 {
		t.Fatalf("deck readiness = %+v", r)
	}
	if it := readinessItem(r, "delivery_deck"); it == nil || it.Forcible || it.Section != ReadinessSectionDelivery {
		t.Fatalf("deck item = %+v", it)
	}
}

// 审核通过前再查一次：期间 SKU 被停售 → 通过失败；超管「仍然通过」记下跳过的检查。
func TestReadinessApproveForce(t *testing.T) {
	s, db, super, merchant, pid := newListingReviewTest(t)
	res, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, "")
	if err != nil {
		t.Fatal(err)
	}
	db.Model(&model.Sku{}).Where("product_id = ?", pid).Update("status", model.SkuStatusHidden)
	if _, err := s.ApproveListing(super, res.Review.ID, ""); err == nil {
		t.Fatal("approve re-checks")
	} else if _, ok := IsListingBlocked(err); !ok {
		t.Fatalf("approve err = %v", err)
	}
	rv, err := s.ApproveListingForce(super, res.Review.ID, "先上")
	if err != nil {
		t.Fatal(err)
	}
	if rv.Status != model.ListingReviewApproved || !strings.Contains(rv.ReviewNote, "超管强制上架") ||
		!strings.Contains(rv.ReviewNote, "先上") || productStatus(t, db, pid) != model.ProductStatusListed {
		t.Fatalf("forced approval = %+v", rv)
	}
}

// 列表批量计算与单个一致；开了「默认发放给所有已注册用户」的应用没有 SKU 只是提醒。
func TestReadinessForBatchAndGrantToAll(t *testing.T) {
	s, db, _, _, pid := newReadinessTest(t)
	var p model.Product
	db.First(&p, pid)
	other := model.Product{MerchantID: p.MerchantID, Code: "o-" + uuid.NewString()[:6], Name: "全员发放", ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusDraft, SpecSnapshot: "{}", GrantToAllRegistered: true, CoverURL: "https://example.com/c.png",
		DetailMD: "<p>介绍</p>"}
	db.Create(&other)
	db.First(&p, pid)
	out, err := s.ReadinessFor([]model.Product{p, other})
	if err != nil {
		t.Fatal(err)
	}
	single, _ := s.Readiness(pid)
	if out[pid].Blockers != single.Blockers || out[pid].Summary().First == "" {
		t.Fatalf("batch %+v vs single %+v", out[pid], single)
	}
	g := out[other.ID]
	if !g.CanSubmit || readinessItem(g, "skus").Level != ReadinessWarning {
		t.Fatalf("grant-to-all = %+v", g)
	}
}
