package model

// Permission 表示一个权限节点（如 user:create / role:delete）
type Permission struct {
	Base
	Code        string `gorm:"size:64;uniqueIndex;not null" json:"code"`
	Name        string `gorm:"size:64;not null" json:"name"`
	Group       string `gorm:"size:32;index" json:"group"`
	Description string `gorm:"size:255" json:"description"`
}
