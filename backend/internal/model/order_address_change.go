package model

import "time"

const (
	AddrChangeStatusPending  = "pending"
	AddrChangeStatusApproved = "approved"
	AddrChangeStatusRejected = "rejected"
	AddrChangeStatusCanceled = "canceled" // 用户主动撤回
)

// OrderAddressChangeRequest 订单收货地址修改申请 + 审批记录。
// 一个订单同时只允许存在一条 status=pending 的记录（service 保证）。
type OrderAddressChangeRequest struct {
	Base
	OrderID     uint   `gorm:"not null;index" json:"order_id"`
	OrderCode   string `gorm:"size:32;index" json:"order_code"`
	MerchantID  uint   `gorm:"not null;index" json:"merchant_id"`
	RequestedBy uint   `gorm:"not null;index" json:"requested_by"`
	Status      string `gorm:"size:16;not null;default:pending;index" json:"status"`

	// 旧地址快照（提交时从 OrderAddress 复制）
	OldRecipientName string `gorm:"size:60" json:"old_recipient_name"`
	OldPhone         string `gorm:"size:32" json:"old_phone"`
	OldProvince      string `gorm:"size:40" json:"old_province"`
	OldCity          string `gorm:"size:60" json:"old_city"`
	OldDistrict      string `gorm:"size:60" json:"old_district"`
	OldStreet        string `gorm:"size:120" json:"old_street"`
	OldDetail        string `gorm:"size:255" json:"old_detail"`

	// 新地址快照（用户提交内容）
	NewRecipientName string `gorm:"size:60;not null" json:"new_recipient_name"`
	NewPhone         string `gorm:"size:32;not null" json:"new_phone"`
	NewProvince      string `gorm:"size:40;not null" json:"new_province"`
	NewCity          string `gorm:"size:60;not null" json:"new_city"`
	NewDistrict      string `gorm:"size:60" json:"new_district"`
	NewStreet        string `gorm:"size:120" json:"new_street"`
	NewDetail        string `gorm:"size:255;not null" json:"new_detail"`

	Reason     string     `gorm:"size:500" json:"reason"`
	ReviewedBy *uint      `json:"reviewed_by,omitempty"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
	ReviewNote string     `gorm:"size:500" json:"review_note,omitempty"`
}
