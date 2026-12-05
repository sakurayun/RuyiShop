package model

// 线下交易付款通道。不是币种：订单仍用 SKU 已启用币种记账，但不扣钱包。

const (
	PayChannelWallet  = "wallet"
	PayChannelOffline = "offline"
)

const OfflinePhraseMaxRunes = 2000

// OfflineTradePhrase 店铺级「线下交易」下单后提示短语。
type OfflineTradePhrase struct {
	Base
	MerchantID uint   `gorm:"not null;index" json:"merchant_id"`
	Body       string `gorm:"type:text;not null" json:"body"`
	IsDefault  bool   `gorm:"not null;default:false;index" json:"is_default"`
	SortOrder  int    `gorm:"default:0" json:"sort_order"`
}
