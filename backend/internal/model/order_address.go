package model

// OrderAddress 订单地址快照。下单时由 UserAddress 复制写入；
// 改址申请审批通过后，service 层就地覆盖此表（旧值已写入 OrderAddressChangeRequest 留痕）。
type OrderAddress struct {
	Base
	OrderID         uint   `gorm:"not null;uniqueIndex" json:"order_id"`
	OrderCode       string `gorm:"size:32;index" json:"order_code"`
	RecipientName   string `gorm:"size:60;not null" json:"recipient_name"`
	Phone           string `gorm:"size:32;not null" json:"phone"`
	Province        string `gorm:"size:40;not null" json:"province"`
	City            string `gorm:"size:60;not null" json:"city"`
	District        string `gorm:"size:60" json:"district,omitempty"`
	Street          string `gorm:"size:120" json:"street,omitempty"`
	Detail          string `gorm:"size:255;not null" json:"detail"`
	SourceAddressID uint   `gorm:"index" json:"source_address_id,omitempty"`
}
