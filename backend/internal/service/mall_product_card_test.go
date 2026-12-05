package service

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// 列表卡片附加信息：规格（只含公开 SKU 用到的选项，带该选项的最低价）；
// 店铺列表按分类筛选（只要在某分类（含子分类）下有上架商品的店铺）。
func TestProductCardExtras(t *testing.T) {
	db := workshopTestDB(t)
	if err := db.AutoMigrate(&model.ProductCategory{}, &model.SkuPrice{}, &model.Currency{}); err != nil {
		t.Fatal(err)
	}
	soft := model.ProductCategory{Code: "software", Name: "软件", IsEnabled: true}
	other := model.ProductCategory{Code: "other", Name: "其它", IsEnabled: true}
	for _, c := range []*model.ProductCategory{&soft, &other} {
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	sub := model.ProductCategory{Code: "software-sub", Name: "工具", ParentID: &soft.ID, IsEnabled: true}
	if err := db.Create(&sub).Error; err != nil {
		t.Fatal(err)
	}
	cny := model.Currency{Code: "CNY", Name: "人民币", Symbol: "¥", IsEnabled: true}
	usd := model.Currency{Code: "USD", Name: "美元", Symbol: "$", IsEnabled: true}
	for _, c := range []*model.Currency{&cny, &usd} {
		if err := db.Create(c).Error; err != nil {
			t.Fatal(err)
		}
	}
	m1 := model.Merchant{Code: "soft-store", Name: "软件店", IsEnabled: true}
	m2 := model.Merchant{Code: "other-store", Name: "杂货店", IsEnabled: true}
	for _, m := range []*model.Merchant{&m1, &m2} {
		if err := db.Create(m).Error; err != nil {
			t.Fatal(err)
		}
	}
	mkProduct := func(code string, merchant uint, cat *uint) model.Product {
		p := model.Product{MerchantID: merchant, Code: code, Name: code, CategoryID: cat, ProductType: model.ProductTypeVirtual,
			Status: model.ProductStatusListed, SpecSnapshot: "{}"}
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		return p
	}
	filter := mkProduct("filter", m1.ID, &sub.ID)
	goods := mkProduct("goods", m2.ID, &other.ID)

	axis := model.SpecAxis{ProductID: filter.ID, Code: "time", Name: "授权时长", IsEnabled: true}
	if err := db.Create(&axis).Error; err != nil {
		t.Fatal(err)
	}
	opts := map[string]*model.SpecOption{}
	for i, label := range []string{"包月", "包年", "内部"} {
		o := model.SpecOption{AxisID: axis.ID, Code: label, Label: label, SortOrder: i, IsEnabled: true}
		if err := db.Create(&o).Error; err != nil {
			t.Fatal(err)
		}
		opts[label] = &o
	}
	mkSku := func(code, status, option string, prices map[uint]string) {
		s := model.Sku{ProductID: filter.ID, Code: code, ComboHash: code, Status: status}
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.SkuOption{SkuID: s.ID, AxisID: axis.ID, OptionID: &opts[option].ID}).Error; err != nil {
			t.Fatal(err)
		}
		for cur, price := range prices {
			if err := db.Create(&model.SkuPrice{SkuID: s.ID, CurrencyID: cur, Price: price, IsEnabled: true}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	mkSku("month-a", model.SkuStatusActive, "包月", map[uint]string{cny.ID: "25.00", usd.ID: "3.00"})
	mkSku("month-b", model.SkuStatusActive, "包月", map[uint]string{cny.ID: "20.00"})
	mkSku("year", model.SkuStatusSoldOut, "包年", map[uint]string{cny.ID: "198.00"})
	mkSku("internal", "hidden", "内部", map[uint]string{cny.ID: "1.00"})

	s := &ProductService{db: db}
	views := []ProductPublicView{{Product: filter, MinPriceCurrency: "CNY"}, {Product: goods}}
	if err := s.FillCardExtras(views, false); err != nil || views[0].Specs != nil {
		t.Fatalf("nothing asked: %+v %v", views[0], err)
	}
	if err := s.FillCardExtras(views, true); err != nil {
		t.Fatal(err)
	}
	specs := views[0].Specs
	if len(specs) != 1 || specs[0].Name != "授权时长" || len(specs[0].Options) != 2 {
		t.Fatalf("specs = %+v", specs)
	}
	if o := specs[0].Options[0]; o.Label != "包月" || o.Price != "20.00" {
		t.Fatalf("包月 = %+v (cheapest CNY price of its public SKUs)", o)
	}
	if o := specs[0].Options[1]; o.Label != "包年" || o.Price != "198.00" {
		t.Fatalf("包年 = %+v (sold out still shows)", o)
	}
	if views[1].Specs != nil {
		t.Fatalf("no axes: %+v", views[1])
	}

	merchants := &MerchantService{db: db}
	rows, _, err := merchants.List(MerchantListInput{OnlyEnabled: true, CategoryCode: "software", Page: 1, Size: 50})
	if err != nil || len(rows) != 1 || rows[0].Code != "soft-store" {
		t.Fatalf("software stores = %+v %v", rows, err)
	}
	all, _, err := merchants.List(MerchantListInput{OnlyEnabled: true, Page: 1, Size: 50})
	if err != nil || len(all) != 2 {
		t.Fatalf("all stores = %d %v", len(all), err)
	}
}
