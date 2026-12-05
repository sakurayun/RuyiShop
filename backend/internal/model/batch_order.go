package model

import "time"

// 批量派发礼物订单。管理员主动为一批用户（按 B 站 UID）赠送虚拟/实体商品；
// 礼物订单无支付、金额记 0。设计见 plans/批量派发礼物订单。

const (
	BatchTaskStatusDraft     = "draft"     // 草稿：仅编辑 batch_order_* 草稿表，不生成正式订单
	BatchTaskStatusPublished = "published" // 已发布：已展开为正式 Order，用户可见

	// OrderSourceNormal 普通订单（保持空串，兼容历史数据）。
	OrderSourceNormal = ""
	// OrderSourceGiftBatch 批量派发礼物订单，写入 Order.Source。
	OrderSourceGiftBatch = "gift_batch"
)

// BatchOrderTask 批量派单任务。草稿期作为名单 + 商品的编辑容器，发布后展开为正式订单。
type BatchOrderTask struct {
	Base
	Name       string `gorm:"size:120;not null" json:"name"`
	Note       string `gorm:"type:text" json:"note,omitempty"`
	MerchantID uint   `gorm:"not null;index" json:"merchant_id"` // 礼物订单归属商家
	Status     string `gorm:"size:16;not null;default:draft;index" json:"status"`

	// 任务级改址默认策略（可被 BatchOrderRecipient 覆盖）
	AllowAddressChange    bool       `gorm:"default:true" json:"allow_address_change"`
	AddressChangeDeadline *time.Time `json:"address_change_deadline,omitempty"`

	CreatedByUserID uint       `gorm:"not null;index" json:"created_by_user_id"`
	PublishedAt     *time.Time `json:"published_at,omitempty"`

	// 发布统计快照
	RecipientCount int `gorm:"default:0" json:"recipient_count"`
	OrderCount     int `gorm:"default:0" json:"order_count"`
}

// BatchOrderRecipient 名单成员，一个成员 = 一个收件目标（含收货信息快照）。
type BatchOrderRecipient struct {
	Base
	TaskID uint `gorm:"not null;index" json:"task_id"`

	BiliUID  string `gorm:"size:32;not null;index" json:"bili_uid"`
	Nickname string `gorm:"size:64" json:"nickname"`
	Avatar   string `gorm:"size:512" json:"avatar"` // B 站头像（从回馈中奖名单导入时带入）
	UserID   uint   `gorm:"index" json:"user_id"`   // 导入时解析 / 创建占位用户后回填

	// 收货信息（导入时填，发布时复制进 OrderAddress；实体商品必填）
	RecipientName string `gorm:"size:60" json:"recipient_name"`
	Phone         string `gorm:"size:32" json:"phone"`
	Address       string `gorm:"size:500" json:"address"` // 整段收货地址（Excel 单列），写 OrderAddress.Detail

	// 改址覆盖：nil = 跟随任务级默认
	AllowAddressChangeOverride *bool      `json:"allow_address_change_override,omitempty"`
	AddressDeadlineOverride    *time.Time `json:"address_deadline_override,omitempty"`

	// 发布产物（每个 recipient 发布后生成一条 Order）
	OrderID   uint   `gorm:"index" json:"order_id,omitempty"`
	OrderCode string `gorm:"size:32;index" json:"order_code,omitempty"`
}

// BatchOrderItem 待派发商品行（recipient × SKU）。
// 草稿与已发布期均为「期望状态」的真实来源；发布 / 同步后回填 OrderItemID。
type BatchOrderItem struct {
	Base
	TaskID      uint `gorm:"not null;index" json:"task_id"`
	RecipientID uint `gorm:"not null;index" json:"recipient_id"`

	ProductID uint `gorm:"not null" json:"product_id"`
	SkuID     uint `gorm:"not null" json:"sku_id"`
	Qty       int  `gorm:"not null;default:1" json:"qty"`

	// 快照：避免发布前商品被改名 / 下架时丢信息
	ProductName string `gorm:"size:200" json:"product_name"`
	SkuCode     string `gorm:"size:80" json:"sku_code"`
	SkuSpecText string `gorm:"size:400" json:"sku_spec_text"`

	// 发布 / 同步后回填，用于增删时定位对应 OrderItem
	OrderItemID uint `gorm:"index" json:"order_item_id,omitempty"`
}
