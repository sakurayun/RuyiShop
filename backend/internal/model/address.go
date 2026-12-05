package model

import "time"

// UserAddress 用户地址簿。一人多条；当 IsDefault=true 时数据库可有多条，
// 由 service 保证同 user 只有一条 IsDefault=true（写入前先批量置 false）。
type UserAddress struct {
	Base
	UserID        uint       `gorm:"not null;index" json:"user_id"`
	RecipientName string     `gorm:"size:60;not null" json:"recipient_name"`
	Phone         string     `gorm:"size:32;not null" json:"phone"`
	Province      string     `gorm:"size:40;not null" json:"province"`
	City          string     `gorm:"size:60;not null" json:"city"`
	District      string     `gorm:"size:60" json:"district,omitempty"`
	Street        string     `gorm:"size:120" json:"street,omitempty"`
	Detail        string     `gorm:"size:255;not null" json:"detail"`
	RawAddress    string     `gorm:"type:text" json:"raw_address,omitempty"`
	IsDefault     bool       `gorm:"not null;default:false;index" json:"is_default"`
	LabelID       *uint      `gorm:"index" json:"label_id,omitempty"`
	UsedAt        *time.Time `json:"used_at,omitempty"`
}

// UserAddressLabel 用户私有的地址标签，含颜色（hex）。
type UserAddressLabel struct {
	Base
	UserID uint   `gorm:"not null;index" json:"user_id"`
	Name   string `gorm:"size:20;not null" json:"name"`
	Color  string `gorm:"size:16;not null" json:"color"`
}
