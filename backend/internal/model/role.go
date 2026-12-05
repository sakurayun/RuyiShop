package model

type Role struct {
	Base
	Code        string `gorm:"size:64;uniqueIndex;not null" json:"code"`
	Name        string `gorm:"size:64;not null" json:"name"`
	Description string `gorm:"size:255" json:"description"`
	// Sensitive 表示该角色为"管理类敏感角色"。
	// 例如 super-admin / admin —— 只有 super-admin 才能将这类角色分配给他人或修改 / 删除该角色本身。
	Sensitive   bool         `gorm:"default:false;index" json:"sensitive"`
	Permissions []Permission `gorm:"many2many:role_permissions" json:"permissions,omitempty"`
	Menus       []Menu       `gorm:"many2many:role_menus" json:"menus,omitempty"`
}

// 预定义的角色 code 常量。两者均会在 seed 阶段标记 Sensitive=true。
const (
	RoleSuperAdmin = "super-admin"
	RoleAdmin      = "admin"
)
