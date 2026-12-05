package service

import (
	"context"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

const (
	// MerchantActionRead 表示商家资源读取动作。
	MerchantActionRead = "read"
	// MerchantActionWrite 表示商家资源写入动作。
	MerchantActionWrite = "write"
)

// MerchantScope 表示当前用户在商家维度的可访问范围。
type MerchantScope struct {
	Super       bool
	MerchantIDs []uint
}

// IsSuperAdmin 判断用户是否拥有 super-admin 角色
func IsSuperAdmin(db *gorm.DB, userID uint) (bool, error) {
	var n int64
	err := db.Table("user_roles ur").
		Joins("JOIN roles r ON r.id = ur.role_id").
		Where("ur.user_id = ? AND r.code = ?", userID, model.RoleSuperAdmin).
		Count(&n).Error
	return n > 0, err
}

// delegatedCtxKey 请求上下文里的「委托请求」标记（NV-09）。
type delegatedCtxKey struct{}

// WithDelegated 把 ctx 标记为委托请求：本次请求由 OAuth 访问令牌或个人访问令牌（psk_）驱动，
// 而不是用户本人的网页登录。鉴权中间件解析出这两类令牌时调用。
func WithDelegated(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, delegatedCtxKey{}, true)
}

// IsDelegated ctx 是否来自委托请求（OAuth / 个人访问令牌）。
func IsDelegated(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(delegatedCtxKey{}).(bool)
	return v
}

// IsSuperAdminDirect 超管本人亲自操作才算超管：委托请求（OAuth / 个人访问令牌）一律返回 false。
//
// 用于「只有超管能做」的敏感决定（分配 / 撤销敏感角色、改敏感账号的密码 / 状态 / 邮箱、改敏感角色的权限、
// 跳过上架审核、选「仅超管可选」分类、启停店铺、管理店主行）：超管授权给第三方应用或生成的令牌
// 即使勾了对应权限，也不能替超管做这些事（与 RequireSuperAdmin 路由不接受委托令牌一致）。
func IsSuperAdminDirect(ctx context.Context, db *gorm.DB, userID uint) (bool, error) {
	if IsDelegated(ctx) {
		return false, nil
	}
	return IsSuperAdmin(db, userID)
}

// containsSensitiveRole 判断给定的 role id 列表里是否包含敏感角色
func containsSensitiveRole(db *gorm.DB, roleIDs []uint) (bool, error) {
	if len(roleIDs) == 0 {
		return false, nil
	}
	var n int64
	err := db.Model(&model.Role{}).Where("id IN ? AND sensitive = ?", roleIDs, true).Count(&n).Error
	return n > 0, err
}

// MerchantScopeForUser 计算用户在商家维度的访问范围；super-admin 不受商家列表限制。
func MerchantScopeForUser(db *gorm.DB, userID uint, action string) (MerchantScope, error) {
	super, err := IsSuperAdmin(db, userID)
	if err != nil {
		return MerchantScope{}, err
	}
	if super {
		return MerchantScope{Super: true}, nil
	}
	var members []model.MerchantMember
	if err := db.Where("user_id = ?", userID).Find(&members).Error; err != nil {
		return MerchantScope{}, err
	}
	ids := make([]uint, 0, len(members))
	seen := map[uint]struct{}{}
	for _, m := range members {
		if !merchantRoleAllows(m.Role, action) {
			continue
		}
		if _, ok := seen[m.MerchantID]; ok {
			continue
		}
		seen[m.MerchantID] = struct{}{}
		ids = append(ids, m.MerchantID)
	}
	return MerchantScope{MerchantIDs: ids}, nil
}

// CanAccessMerchant 判断用户是否可以访问指定商家资源。
func CanAccessMerchant(db *gorm.DB, userID uint, merchantID uint, action string) (bool, error) {
	if userID == 0 || merchantID == 0 {
		return false, nil
	}
	super, err := IsSuperAdmin(db, userID)
	if err != nil {
		return false, err
	}
	if super {
		return true, nil
	}
	var members []model.MerchantMember
	if err := db.Where("user_id = ? AND merchant_id = ?", userID, merchantID).Find(&members).Error; err != nil {
		return false, err
	}
	for _, m := range members {
		if merchantRoleAllows(m.Role, action) {
			return true, nil
		}
	}
	return false, nil
}

func merchantRoleAllows(role string, action string) bool {
	switch action {
	case MerchantActionWrite:
		return role == "owner" || role == "admin"
	default:
		return role == "owner" || role == "admin" || role == "staff"
	}
}
