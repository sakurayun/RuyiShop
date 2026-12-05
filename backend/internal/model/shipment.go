package model

import "time"

// 订单发货 / 物流追踪。仅实体商品（Product.ProductType=physical）使用。

const (
	ShipmentStatusPending    = "pending"    // 等待发货（physical 订单创建后默认）
	ShipmentStatusDispatched = "dispatched" // 已发货：管理员录入单号但远端尚无轨迹
	ShipmentStatusInTransit  = "in_transit" // 运输中
	ShipmentStatusDelivering = "delivering" // 派送中
	ShipmentStatusDelivered  = "delivered"  // 已签收（写 CompletedAt + 同步 Order.Status=completed）
	ShipmentStatusException  = "exception"  // 拒签 / 疑难 / 无效 / 退回 / 签收失败
)

// OrderShipment 订单物流主表（每个 physical 订单一条）。
type OrderShipment struct {
	Base
	OrderID        uint   `gorm:"not null;uniqueIndex" json:"order_id"`
	OrderCode      string `gorm:"size:32;index" json:"order_code"`
	CarrierCode    string `gorm:"size:40;not null" json:"carrier_code"` // showapi expSpellName，如 "yuantong" / "auto"
	CarrierName    string `gorm:"size:80" json:"carrier_name"`          // expTextName 中文名
	TrackingNumber string `gorm:"size:80;not null;index" json:"tracking_number"`
	SenderPhone    string `gorm:"size:20" json:"sender_phone,omitempty"`
	ReceiverPhone  string `gorm:"size:20" json:"receiver_phone,omitempty"`
	// PhoneTail 收件人手机号后四位：顺丰等快递查询轨迹时必须随单号一起传给 showapi。
	// 首次成功查询后即锁定——自动取自订单收货地址手机号，或由用户在弹窗中补填；
	// 之后用户端 / 管理员端刷新都直接复用，不再变更。
	PhoneTail string `gorm:"size:8" json:"phone_tail,omitempty"`

	Status        string `gorm:"size:20;not null;default:pending;index" json:"status"`
	RemoteStatus  int    `gorm:"default:0" json:"remote_status"`       // showapi status 1-10
	RemoteRetCode int    `gorm:"default:0" json:"remote_ret_code"`     // showapi ret_code
	RemoteMsg     string `gorm:"size:200" json:"remote_msg,omitempty"` // showapi msg
	Logo          string `gorm:"size:500" json:"logo,omitempty"`
	Tel           string `gorm:"size:60" json:"tel,omitempty"`

	LastEventTime *time.Time `json:"last_event_time,omitempty"`
	LastEventText string     `gorm:"type:text" json:"last_event_text,omitempty"`
	Events        string     `gorm:"type:jsonb;default:'[]'" json:"events"` // [{time,context}, ...]
	RawResponse   string     `gorm:"type:jsonb;default:'{}'" json:"-"`      // showapi_res_body 原文（仅服务端）

	DispatchedAt *time.Time `json:"dispatched_at,omitempty"`
	RefreshedAt  *time.Time `json:"refreshed_at,omitempty"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
	Note         string     `gorm:"type:text" json:"note,omitempty"`
}
