package model

// 增项（Add-on）：组 + 选项。设计参见 §2.2.16 + §11.3 + §11.8。
//
//   - 组 select_mode = single | multi
//   - 选项 price_delta_mode = fixed | multiplier
//     fixed     : 加固定金额（按币种 code 存 JSONB），可正可负
//     multiplier: 倍率作用于 SKU base price
//   - applicable_sku_ids JSON []uint：选项可作用的 SKU 集合；空数组 = 全部 SKU 适用

const (
	AddonSelectModeSingle = "single"
	AddonSelectModeMulti  = "multi"

	AddonDeltaFixed      = "fixed"
	AddonDeltaMultiplier = "multiplier"
)

// ProductAddon 增项组。
type ProductAddon struct {
	Base
	ProductID   uint   `gorm:"not null;uniqueIndex:uk_addon_product_code,priority:1;index" json:"product_id"`
	Code        string `gorm:"size:60;not null;uniqueIndex:uk_addon_product_code,priority:2" json:"code"`
	Name        string `gorm:"size:120;not null" json:"name"`
	Description string `gorm:"size:400" json:"description"`
	SelectMode  string `gorm:"size:16;not null;default:multi" json:"select_mode"`
	IsRequired  bool   `gorm:"not null;default:false" json:"is_required"`
	MinPick     *int   `json:"min_pick,omitempty"`
	MaxPick     *int   `json:"max_pick,omitempty"`
	SortOrder   int    `gorm:"default:0" json:"sort_order"`
	IsEnabled   bool   `gorm:"not null;default:true" json:"is_enabled"`
	// DisplayMode 此增项组在前端的呈现：text(默认卡片) / color(无边框圆形色块)
	DisplayMode string `gorm:"size:16;not null;default:text" json:"display_mode"`
}

// ProductAddonOption 增项组下的选项。
type ProductAddonOption struct {
	Base
	AddonID          uint   `gorm:"not null;uniqueIndex:uk_addonopt_addon_code,priority:1;index" json:"addon_id"`
	Code             string `gorm:"size:60;not null;uniqueIndex:uk_addonopt_addon_code,priority:2" json:"code"`
	Label            string `gorm:"size:120;not null" json:"label"`
	PriceDeltaMode   string `gorm:"size:16;not null" json:"price_delta_mode"`
	PriceDeltaAmount string `gorm:"type:jsonb;default:'{}'" json:"price_delta_amount"` // {"CNY":50,"points":30} 当 fixed
	PriceDeltaRate   string `gorm:"type:numeric(8,4)" json:"price_delta_rate"`         // 当 multiplier；string 兼容 GORM 与 decimal
	Stock            *int   `json:"stock,omitempty"`
	ApplicableSkuIDs string `gorm:"type:jsonb;default:'[]'" json:"applicable_sku_ids"` // []uint；空 = 全部
	IsEnabled        bool   `gorm:"not null;default:true" json:"is_enabled"`
	SortOrder        int    `gorm:"default:0" json:"sort_order"`
	// ColorHex 所在 Addon DisplayMode='color' 时呈现的色值
	ColorHex string `gorm:"size:9" json:"color_hex"`
	// ReplacesMedia 选中此选项时是否用其媒体替换商品轮播/详情图
	ReplacesMedia bool `gorm:"not null;default:false" json:"replaces_media"`
	// CoverURL 选项独立封面（列表/小卡片用；空则回落到 media_urls[0]）
	CoverURL string `gorm:"size:500" json:"cover_url"`
}
