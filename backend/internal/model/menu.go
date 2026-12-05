package model

// Menu 表示一项可在前端侧栏渲染的导航。可挂载多角色。
// 通过 ParentID 形成树形（顶层 ParentID 为 nil）。
type Menu struct {
	Base
	ParentID *uint  `gorm:"index" json:"parent_id"`
	Code     string `gorm:"size:64;uniqueIndex;not null" json:"code"`
	Title    string `gorm:"size:64;not null" json:"title"`
	Path     string `gorm:"size:128" json:"path"`
	Icon     string `gorm:"size:32" json:"icon"` // lucide-react icon 名（前端动态映射）
	Sort     int    `gorm:"default:0" json:"sort"`
	// Section 侧栏顶层分区标签（仅根节点有意义）。空串=默认业务区；如「管理」。
	Section string `gorm:"size:32;default:''" json:"section"`
	// NavKind 侧栏渲染形态：
	//   "label"  — 纯文本分组注释（不可折叠），子节点列在下方
	//   "folder" — 可折叠文件夹（默认：path 空且有子时）
	//   ""       — 自动推断（有 path → 链接；无 path 有子 → folder）
	NavKind string `gorm:"size:16;default:''" json:"nav_kind"`
	// 可选：关联到一个权限码，未拥有该权限码的用户即使持有角色也将被前端隐藏
	PermCode string `gorm:"size:64" json:"perm_code"`
	Hidden   bool   `gorm:"default:false" json:"hidden"`

	Roles []Role `gorm:"many2many:role_menus" json:"roles,omitempty"`
}
