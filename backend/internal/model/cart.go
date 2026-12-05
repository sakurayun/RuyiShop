package model

// CartItem 购物车行：每个用户 + sku + 币种 + 增项组合 唯一一行。
// 增项 ID 数组、label 数组以 JSON 字符串存 jsonb；service 层负责编解码。
type CartItem struct {
	Base
	UserID            uint   `gorm:"not null;index" json:"user_id"`
	MerchantID        uint   `gorm:"not null;index" json:"merchant_id"`
	ProductID         uint   `gorm:"not null;index" json:"product_id"`
	ProductCode       string `gorm:"size:64;not null" json:"product_code"`
	SkuID             uint   `gorm:"not null;index" json:"sku_id"`
	SkuCode           string `gorm:"size:80;not null" json:"sku_code"`
	ProductName       string `gorm:"size:200;not null" json:"product_name"`
	ProductCover      string `gorm:"size:500" json:"product_cover"`
	SkuSpecText       string `gorm:"size:400" json:"sku_spec_text"`
	Qty               int    `gorm:"not null" json:"qty"`
	CurrencyID        uint   `gorm:"not null" json:"currency_id"`
	CurrencyCode      string `gorm:"size:60;not null" json:"currency_code"`
	PayChannel        string `gorm:"size:16;not null;default:wallet" json:"pay_channel"`
	UnitPriceSnapshot string `gorm:"type:numeric(18,2);not null" json:"unit_price_snapshot"`
	LineTotalSnapshot string `gorm:"type:numeric(18,2);not null" json:"line_total_snapshot"`
	// AddonOptionCodes/Labels 用 JSON 字符串存（与项目其他 jsonb 字段一致风格）
	AddonOptionCodes string `gorm:"type:jsonb;default:'[]'" json:"addon_option_codes"`
	AddonLabels      string `gorm:"type:jsonb;default:'[]'" json:"addon_labels"`
	AddonComboHash   string `gorm:"size:64;not null;index" json:"addon_combo_hash"`
}
