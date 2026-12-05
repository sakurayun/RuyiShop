package service

import (
	"strconv"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 商品列表卡片的附加信息（按需：GET /mall/products?with=specs）：
//   specs 每个规格轴的名字和公开可买的选项，附带该选项下的最低价——卡片上直接看到「授权时长：包月 ¥25 · 包年 ¥198」。
// 整页批量查询，不按商品逐个查。

// ProductCardSpec 卡片上的一个规格轴。
type ProductCardSpec struct {
	Name    string                  `json:"name"`
	Options []ProductCardSpecOption `json:"options"`
}

// ProductCardSpecOption 规格轴的一个选项。
type ProductCardSpecOption struct {
	Label string `json:"label"`
	// Price 带这个选项的公开 SKU 的最低价（与商品 min_price 同币种）；没有价格时为空。
	Price string `json:"price,omitempty"`
}

const (
	cardSpecMaxAxes    = 3
	cardSpecMaxOptions = 8
)

// FillCardExtras 给列表里的商品补上卡片附加信息。
func (s *ProductService) FillCardExtras(views []ProductPublicView, specs bool) error {
	if len(views) == 0 || !specs {
		return nil
	}
	ids := make([]uint, 0, len(views))
	for _, v := range views {
		ids = append(ids, v.ID)
	}
	return fillCardSpecs(s.db, views, ids)
}

func fillCardSpecs(db *gorm.DB, views []ProductPublicView, ids []uint) error {
	var axes []model.SpecAxis
	if err := db.Where("product_id IN ? AND is_enabled = ?", ids, true).Order("product_id, sort_order, id").Find(&axes).Error; err != nil {
		return err
	}
	if len(axes) == 0 {
		return nil
	}
	axisIDs := make([]uint, 0, len(axes))
	for _, a := range axes {
		axisIDs = append(axisIDs, a.ID)
	}
	var options []model.SpecOption
	if err := db.Where("axis_id IN ? AND is_enabled = ?", axisIDs, true).Order("sort_order, id").Find(&options).Error; err != nil {
		return err
	}
	// 选项被哪些公开 SKU 用到，以及这些 SKU 的启用价格（隐藏 SKU 的选项不显示，与商品详情一致）。
	type usage struct {
		OptionID     uint
		Price        *string
		CurrencyCode *string
	}
	var uses []usage
	if err := db.Table("sku_options AS so").
		Select("so.option_id AS option_id, sp.price::text AS price, c.code AS currency_code").
		Joins("JOIN skus s ON s.id = so.sku_id").
		Joins("LEFT JOIN sku_prices sp ON sp.sku_id = s.id AND sp.is_enabled = ?", true).
		Joins("LEFT JOIN currencies c ON c.id = sp.currency_id").
		Where("s.product_id IN ? AND so.option_id IS NOT NULL", ids).
		Where("s.status IN ?", model.PublicSKUStatuses()).
		Scan(&uses).Error; err != nil {
		return err
	}
	currency := make(map[uint]string, len(views)) // 商品 → min_price 的币种
	for _, v := range views {
		currency[v.ID] = v.MinPriceCurrency
	}
	axisProduct := make(map[uint]uint, len(axes))
	for _, a := range axes {
		axisProduct[a.ID] = a.ProductID
	}
	optionAxis := make(map[uint]uint, len(options))
	for _, o := range options {
		optionAxis[o.ID] = o.AxisID
	}
	used := map[uint]bool{}
	best := map[uint]float64{}
	bestText := map[uint]string{}
	for _, u := range uses {
		used[u.OptionID] = true
		if u.Price == nil {
			continue
		}
		if want := currency[axisProduct[optionAxis[u.OptionID]]]; want != "" && (u.CurrencyCode == nil || *u.CurrencyCode != want) {
			continue
		}
		f, err := strconv.ParseFloat(*u.Price, 64)
		if err != nil {
			continue
		}
		if cur, ok := best[u.OptionID]; !ok || f < cur {
			best[u.OptionID], bestText[u.OptionID] = f, *u.Price
		}
	}
	byAxis := map[uint][]ProductCardSpecOption{}
	for _, o := range options {
		if !used[o.ID] || len(byAxis[o.AxisID]) >= cardSpecMaxOptions {
			continue
		}
		byAxis[o.AxisID] = append(byAxis[o.AxisID], ProductCardSpecOption{Label: o.Label, Price: bestText[o.ID]})
	}
	byProduct := map[uint][]ProductCardSpec{}
	for _, a := range axes {
		opts := byAxis[a.ID]
		if len(opts) == 0 || len(byProduct[a.ProductID]) >= cardSpecMaxAxes {
			continue
		}
		byProduct[a.ProductID] = append(byProduct[a.ProductID], ProductCardSpec{Name: a.Name, Options: opts})
	}
	for i := range views {
		views[i].Specs = byProduct[views[i].ID]
	}
	return nil
}

