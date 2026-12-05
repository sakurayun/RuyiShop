package service

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 绑定了B站商品的商品：详情返回B站购买页并生成 PNG，同一B站商品的多个规格去重；
// 只有开了「仅在B站购买」的商品才拦商城付费下单（0 元规格照常领取），没绑定时开关不生效。
func TestBiliBuyQRAndBiliOnly(t *testing.T) {
	db := newSchemaTestDB(t)
	if err := db.AutoMigrate(&model.Merchant{}, &model.Currency{}, &model.ProductCategory{}, &model.Product{}, &model.Sku{},
		&model.SkuPrice{}, &model.SpecAxis{}, &model.SpecOption{}, &model.SkuOption{}, &model.ProductMedia{}, &model.ProductAttribute{},
		&model.ProductDeliveryStep{}, &model.ProductAddon{}, &model.ProductAddonOption{}, &model.BiliWorkshopBinding{}); err != nil {
		t.Fatal(err)
	}
	merchant := model.Merchant{Code: "bb-m", Name: "店", IsEnabled: true}
	cur := model.Currency{Code: "CNY", Name: "人民币", Symbol: "¥", DecimalPlaces: 2, IsEnabled: true}
	for _, row := range []any{&merchant, &cur} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	product := func(code string, biliOnly bool) model.Product {
		t.Helper()
		p := model.Product{MerchantID: merchant.ID, Code: code, Name: code, ProductType: model.ProductTypeVirtual,
			Status: model.ProductStatusListed, BiliOnly: biliOnly, SpecSnapshot: "{}"}
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		return p
	}
	sku := func(p model.Product, code, price string) model.Sku {
		t.Helper()
		s := model.Sku{ProductID: p.ID, Code: code, ComboHash: code, Status: model.SkuStatusActive, StockTotal: 100}
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.SkuPrice{SkuID: s.ID, CurrencyID: cur.ID, Price: price, IsEnabled: true}).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	bind := func(p model.Product, s model.Sku, source, item, ext, name string) {
		t.Helper()
		if err := db.Create(&model.BiliWorkshopBinding{AccountID: 1, MerchantID: merchant.ID, ShopID: "699112", ProductID: p.ID,
			SkuID: s.ID, ItemID: item, ExternalSkuID: ext, Source: source, ItemName: name}).Error; err != nil {
			t.Fatal(err)
		}
	}

	only := product("bb-only", true)    // 仅在B站购买 + 有绑定
	both := product("bb-both", false)   // 有绑定，商城也能买
	unbound := product("bb-none", true) // 开了开关但没有绑定：不生效
	personal, guild, pack := sku(only, "bb-personal", "10.00"), sku(only, "bb-guild", "10.00"), sku(only, "bb-pack", "10.00")
	free := sku(only, "bb-free", "0.00")
	bothSku := sku(both, "bb-both-a", "10.00")
	unboundSku := sku(unbound, "bb-none-a", "10.00")
	// 两个规格绑同一个工坊商品，一个规格绑小店商品；另一个商品绑了小店商品。
	bind(only, personal, model.BiliWorkshopSourceWorkshop, "1109021031", "11012084031", "月华秘境")
	bind(only, guild, model.BiliWorkshopSourceWorkshop, "1109021031", "11012085031", "月华秘境")
	bind(only, pack, model.BiliWorkshopSourceShop, "41276519", "4008426543", "夏日幻梦")
	bind(both, bothSku, model.BiliWorkshopSourceShop, "42273325", "4013160953", "示例商品")

	ps := &ProductService{db: db}
	full, err := ps.GetFull("", only.Code)
	if err != nil {
		t.Fatal(err)
	}
	if len(full.BiliBuy) != 2 || !full.BiliOnly {
		t.Fatalf("bili_buy = %+v only=%v", full.BiliBuy, full.BiliOnly)
	}
	if w := full.BiliBuy[0]; w.Source != "workshop" || w.ItemID != "1109021031" || w.Name != "月华秘境" ||
		w.URL != "https://mall.bilibili.com/neul-next/index.html?page=mall-up_itemDetail&noTitleBar=1&itemsId=1109021031" {
		t.Fatalf("workshop item = %+v", w)
	}
	if s := full.BiliBuy[1]; s.Source != "shop" || s.ItemID != "41276519" ||
		s.URL != "https://mall.bilibili.com/neul-next/detailuniversal/detail.html?page=detailuniversal_detail&noTitleBar=1&isMerchant=1&itemsId=41276519" {
		t.Fatalf("shop item = %+v", s)
	}
	if v, err := ps.GetFull("", both.Code); err != nil || len(v.BiliBuy) != 1 || v.BiliBuy[0].ItemID != "42273325" || v.BiliOnly {
		t.Fatalf("both full = %+v %v", v, err)
	}
	if v, err := ps.GetFull("", unbound.Code); err != nil || len(v.BiliBuy) != 0 || v.BiliOnly {
		t.Fatalf("unbound full = %+v %v", v, err)
	}

	// 二维码：指定B站商品 / 默认第一个；没有绑定的商品没有二维码。
	for _, item := range []string{"41276519", ""} {
		png, err := ps.BiliBuyQR("", only.Code, item)
		if err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
			t.Fatalf("qr(%q) = %d bytes, %v", item, len(png), err)
		}
	}
	if png, err := ps.BiliBuyQR(merchant.Code, both.Code, ""); err != nil || !bytes.HasPrefix(png, []byte("\x89PNG")) {
		t.Fatalf("shop-scoped qr = %d bytes, %v", len(png), err)
	}
	if _, err := ps.BiliBuyQR("", only.Code, "999"); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("unknown item err = %v", err)
	}
	if _, err := ps.BiliBuyQR("", unbound.Code, ""); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("unbound qr err = %v", err)
	}

	// 计价预览：仅在B站购买的付费规格都拦（包括没绑定的规格），其它商品照常。
	pricing := NewMallPricing(db)
	for _, s := range []model.Sku{personal, pack} {
		pv, err := pricing.Preview(PreviewInput{SkuCode: s.Code, Qty: 1, CurrencyCode: "CNY"})
		if err != nil || pv.Valid || len(pv.Violations) != 1 || pv.Violations[0].Code != "bili_only" ||
			!strings.Contains(pv.Violations[0].Message, "B站") {
			t.Fatalf("preview %s = %+v %v", s.Code, pv, err)
		}
	}
	for _, s := range []model.Sku{bothSku, unboundSku} {
		if pv, err := pricing.Preview(PreviewInput{SkuCode: s.Code, Qty: 1, CurrencyCode: "CNY"}); err != nil || !pv.Valid {
			t.Fatalf("preview %s = %+v %v", s.Code, pv, err)
		}
	}
	if pv, err := pricing.Preview(PreviewInput{SkuCode: free.Code, Qty: 1, CurrencyCode: "CNY"}); err != nil || !pv.Valid || pv.LineTotal != "0" {
		t.Fatalf("preview free = %+v %v", pv, err)
	}

	// 商城未发布的商品：公共入口不给二维码。
	if err := db.Model(&model.Product{}).Where("id = ?", both.ID).Update("status", model.ProductStatusDraft).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := ps.BiliBuyQR("", both.Code, ""); !errors.Is(err, ErrProductNotFound) {
		t.Fatalf("draft qr err = %v", err)
	}
}
