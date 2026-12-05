package model

type UserGroup struct {
	Base
	Code        string `gorm:"size:64;uniqueIndex;not null" json:"code"`
	Name        string `gorm:"size:64;not null" json:"name"`
	Description string `gorm:"size:255" json:"description"`

	Users []User `gorm:"many2many:user_group_users" json:"users,omitempty"`
	Roles []Role `gorm:"many2many:user_group_roles" json:"roles,omitempty"`
}
