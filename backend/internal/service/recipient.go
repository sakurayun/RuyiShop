package service

import (
	"gorm.io/gorm"
)

// RecipientTarget 描述一次"发送/可见"操作的受众并集。
//
//	All=true       → 全员（其他字段忽略）
//	UserIDs        → 指定用户
//	RoleIDs        → 持有这些角色的用户
//	GroupIDs       → 这些用户组的成员
//
// 任意维度有值即视为受众一部分；最终结果为去重并集。
type RecipientTarget struct {
	All      bool   `json:"all"`
	UserIDs  []uint `json:"user_ids"`
	RoleIDs  []uint `json:"role_ids"`
	GroupIDs []uint `json:"group_ids"`
}

// HasAny 至少配置了一种受众；用于 service 层兜底校验。
func (t RecipientTarget) HasAny() bool {
	return t.All || len(t.UserIDs) > 0 || len(t.RoleIDs) > 0 || len(t.GroupIDs) > 0
}

// ResolveUserIDs 把 RecipientTarget 展开为去重后的用户 ID 列表。
// 仅返回 status=active 的用户，避免给已禁用账号写通知/推消息。
func ResolveUserIDs(db *gorm.DB, t RecipientTarget) ([]uint, error) {
	set := make(map[uint]struct{}, 64)

	if t.All {
		var ids []uint
		if err := db.Table("users").Where("status = ?", 1).Pluck("id", &ids).Error; err != nil {
			return nil, err
		}
		for _, id := range ids {
			set[id] = struct{}{}
		}
	} else {
		if len(t.UserIDs) > 0 {
			var ids []uint
			if err := db.Table("users").
				Where("status = ? AND id IN ?", 1, t.UserIDs).
				Pluck("id", &ids).Error; err != nil {
				return nil, err
			}
			for _, id := range ids {
				set[id] = struct{}{}
			}
		}
		if len(t.RoleIDs) > 0 {
			var ids []uint
			if err := db.Table("user_roles ur").
				Joins("JOIN users u ON u.id = ur.user_id").
				Where("ur.role_id IN ? AND u.status = ?", t.RoleIDs, 1).
				Distinct("ur.user_id").
				Pluck("ur.user_id", &ids).Error; err != nil {
				return nil, err
			}
			for _, id := range ids {
				set[id] = struct{}{}
			}
		}
		if len(t.GroupIDs) > 0 {
			var ids []uint
			if err := db.Table("user_group_users ug").
				Joins("JOIN users u ON u.id = ug.user_id").
				Where("ug.user_group_id IN ? AND u.status = ?", t.GroupIDs, 1).
				Distinct("ug.user_id").
				Pluck("ug.user_id", &ids).Error; err != nil {
				return nil, err
			}
			for _, id := range ids {
				set[id] = struct{}{}
			}
		}
	}

	out := make([]uint, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out, nil
}
