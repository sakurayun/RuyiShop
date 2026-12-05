package model

import "time"

// 订单 + 订单项 + 订单项增项快照。设计参见 §4 + §11.9 价格漂移决议。

const (
	OrderStatusPendingOps    = "pending_ops"
	OrderStatusQuoted        = "quoted"
	OrderStatusPendingPay    = "pending_pay"
	OrderStatusPendingForm   = "pending_form" // 等待用户填写交付表单
	OrderStatusInProgress    = "in_progress"
	OrderStatusPendingAccept = "pending_accept"
	OrderStatusCompleted     = "completed"
	OrderStatusClosed        = "closed"
)

// Order 订单主表。
type Order struct {
	Base
	Code           string `gorm:"size:32;uniqueIndex;not null" json:"code"`
	MerchantID     uint   `gorm:"not null;index" json:"merchant_id"`
	ProductID      uint   `gorm:"not null;index" json:"product_id"`
	BuyerUserID    uint   `gorm:"not null;index" json:"buyer_user_id"`
	AssigneeUserID uint   `gorm:"index" json:"assignee_user_id,omitempty"`
	CurrencyID     uint   `gorm:"not null" json:"currency_id"`
	CurrencyCode   string `gorm:"size:60;not null" json:"currency_code"` // 下单时刻快照
	PayChannel     string `gorm:"size:16;not null;default:wallet;index" json:"pay_channel"`
	// OfflinePhraseSnapshot 线下单下单时刻的提示短语（多 SKU 去重后拼接）；钱包单为空。
	OfflinePhraseSnapshot string `gorm:"type:text" json:"offline_phrase_snapshot,omitempty"`
	Subtotal       string `gorm:"type:numeric(18,2);not null" json:"subtotal"`
	AddonAmount    string `gorm:"type:numeric(18,2);not null;default:0" json:"addon_amount"`
	TotalAmount    string `gorm:"type:numeric(18,2);not null" json:"total_amount"`
	Status         string `gorm:"size:24;not null;default:pending_ops;index" json:"status"`
	Note           string `gorm:"type:text" json:"note,omitempty"`
	// Source 订单来源：空 = 普通自助下单；gift_batch = 批量派发礼物订单。见 OrderSource* 常量。
	Source      string     `gorm:"size:24;index;default:''" json:"source,omitempty"`
	BatchTaskID uint       `gorm:"index" json:"batch_task_id,omitempty"` // 礼物订单所属批量派单任务
	PlacedAt    time.Time  `gorm:"not null" json:"placed_at"`
	PaidAt      *time.Time `json:"paid_at,omitempty"`
	ClosedAt    *time.Time `json:"closed_at,omitempty"`
	// PaidAtBeforeClose 关单时清掉的 paid_at 原值（审计用；订单被改回履约状态时据此恢复 paid_at）。
	PaidAtBeforeClose *time.Time `json:"-"`
}

// OrderItem 一条订单可有多件商品（本期实际只一条，但结构保留扩展性）。
type OrderItem struct {
	Base
	OrderID         uint   `gorm:"not null;index" json:"order_id"`
	SkuID           uint   `gorm:"not null;index" json:"sku_id"`
	SkuCode         string `gorm:"size:80;not null" json:"sku_code"`
	ProductName     string `gorm:"size:200;not null" json:"product_name"`
	SkuSpecText     string `gorm:"size:400" json:"sku_spec_text"` // 各轴选项的可读文本
	Qty             int    `gorm:"not null" json:"qty"`
	UnitBasePrice   string `gorm:"type:numeric(18,2);not null" json:"unit_base_price"`
	UnitAddonAmount string `gorm:"type:numeric(18,2);not null;default:0" json:"unit_addon_amount"`
	UnitPriceFinal  string `gorm:"type:numeric(18,2);not null" json:"unit_price_final"`
	LineTotal       string `gorm:"type:numeric(18,2);not null" json:"line_total"`
	OfflinePhraseSnapshot string `gorm:"type:text" json:"offline_phrase_snapshot,omitempty"`
	// 下单时刻快照的插件许可证时长。永久有效时 Permanent=true、Seconds=0。
	//
	// 默认值只能是 false：GORM 碰上「零值 + 带 default 标签」会把这一列从 INSERT 里省掉、
	// 交给数据库默认值填。这里原本写的是 default:true，于是 stampOrderItemPluginLicense
	// 明明算出「30 天」，落库仍是永久——按天数授权等于没有。
	// 加列那次的历史订单已经在迁移时补成了永久，不受这次改动影响。
	PluginLicensePermanent bool  `gorm:"not null;default:false" json:"plugin_license_permanent"`
	PluginValiditySeconds  int64 `gorm:"not null;default:0" json:"plugin_validity_seconds"`
}

// OrderItemAddon 订单项增项快照。
//
//	delta_amount 是"换算后"金额（multiplier 也写成具体数）；好做退款/对账
//	delta_rate_snapshot 仅 multiplier 时填，便于报表口径回溯
type OrderItemAddon struct {
	Base
	OrderItemID       uint   `gorm:"not null;index" json:"order_item_id"`
	AddonID           uint   `gorm:"not null" json:"addon_id"`
	AddonOptionID     uint   `gorm:"not null" json:"addon_option_id"`
	AddonName         string `gorm:"size:120;not null" json:"addon_name"`
	OptionLabel       string `gorm:"size:120;not null" json:"option_label"`
	DeltaMode         string `gorm:"size:16;not null" json:"delta_mode"`
	DeltaAmount       string `gorm:"type:numeric(18,2);not null" json:"delta_amount"`
	DeltaRateSnapshot string `gorm:"type:numeric(8,4)" json:"delta_rate_snapshot,omitempty"`
}
