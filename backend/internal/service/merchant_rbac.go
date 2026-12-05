package service

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

const (
	RoleMallMerchantAdmin = "mall_merchant_admin"
	RoleMallMerchantStaff = "mall_merchant_staff"
)

// SyncMerchantRBAC 按用户当前 MerchantMember 同步商城店员角色。
// owner/admin → mall_merchant_admin；仅 staff → mall_merchant_staff；无成员则摘掉两者。
func SyncMerchantRBAC(db *gorm.DB, userID uint) error {
	if userID == 0 {
		return nil
	}
	var members []model.MerchantMember
	if err := db.Where("user_id = ?", userID).Find(&members).Error; err != nil {
		return err
	}
	wantAdmin, wantStaff := false, false
	for _, m := range members {
		switch m.Role {
		case model.MerchantRoleOwner, model.MerchantRoleAdmin:
			wantAdmin = true
		case model.MerchantRoleStaff:
			wantStaff = true
		}
	}
	if wantAdmin {
		wantStaff = false
	}
	if err := setUserRole(db, userID, RoleMallMerchantAdmin, wantAdmin); err != nil {
		return err
	}
	return setUserRole(db, userID, RoleMallMerchantStaff, wantStaff)
}

func setUserRole(db *gorm.DB, userID uint, roleCode string, want bool) error {
	var role model.Role
	if err := db.Select("id").Where("code = ?", roleCode).First(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var n int64
	if err := db.Table("user_roles").Where("user_id = ? AND role_id = ?", userID, role.ID).Count(&n).Error; err != nil {
		return err
	}
	if want {
		if n > 0 {
			return nil
		}
		return db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", userID, role.ID).Error
	}
	if n == 0 {
		return nil
	}
	return db.Exec("DELETE FROM user_roles WHERE user_id = ? AND role_id = ?", userID, role.ID).Error
}

// MerchantMembershipView 当前用户在各店铺的成员身份。
type MerchantMembershipView struct {
	MerchantID uint   `json:"merchant_id"`
	Code       string `json:"code"`
	Name       string `json:"name"`
	Role       string `json:"role"`
	IsEnabled  bool   `json:"is_enabled"`
}

func (s *MerchantService) ListMembershipsForUser(userID uint) ([]MerchantMembershipView, error) {
	var rows []MerchantMembershipView
	err := s.db.Table("merchant_members AS mm").
		Select("mm.merchant_id, m.code, m.name, mm.role, m.is_enabled").
		Joins("JOIN merchants AS m ON m.id = mm.merchant_id").
		Where("mm.user_id = ?", userID).
		Order("m.sort_order asc, m.id asc").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if rows == nil {
		rows = []MerchantMembershipView{}
	}
	return rows, nil
}

func (s *MerchantService) ListScoped(userID uint, in MerchantListInput) ([]model.Merchant, int64, error) {
	scope, err := MerchantScopeForUser(s.db, userID, MerchantActionRead)
	if err != nil {
		return nil, 0, err
	}
	if !scope.Super {
		if len(scope.MerchantIDs) == 0 {
			return []model.Merchant{}, 0, nil
		}
		in.IDs = scope.MerchantIDs
	}
	return s.List(in)
}

func (s *MerchantService) CanAccess(userID, merchantID uint, action string) (bool, error) {
	return CanAccessMerchant(s.db, userID, merchantID, action)
}

func (s *MerchantService) syncRBAC(userID uint) {
	_ = SyncMerchantRBAC(s.db, userID)
}
