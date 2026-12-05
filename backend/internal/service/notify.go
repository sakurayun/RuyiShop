package service

import (
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

// notifyUser 通知单个用户：菜单 + 权限相关信息变化，应重新拉取 me / menu
func notifyUser(userID uint, evt byte) {
	ws.H.NotifyUser(userID, evt, map[string]any{"reason": "auth_state_changed"})
}

// notifyUsersOfRole 给"持有指定角色"的所有用户推一条事件
func notifyUsersOfRole(db *gorm.DB, roleID uint, evt byte) {
	var ids []uint
	_ = db.Table("user_roles").Where("role_id = ?", roleID).Pluck("user_id", &ids).Error
	for _, uid := range ids {
		notifyUser(uid, evt)
	}
}

// notifyUsersOfMenu 给"通过任一角色拥有指定菜单"的用户推事件
func notifyUsersOfMenu(db *gorm.DB, menuID uint, evt byte) {
	var ids []uint
	_ = db.Table("user_roles ur").Distinct("ur.user_id").
		Joins("JOIN role_menus rm ON rm.role_id = ur.role_id").
		Where("rm.menu_id = ?", menuID).
		Pluck("ur.user_id", &ids).Error
	for _, uid := range ids {
		notifyUser(uid, evt)
	}
}
