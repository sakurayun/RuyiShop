package service

import (
	"context"

	"gorm.io/gorm"
)

// 合作创作者：在商城开店的创作者（任一启用商家的 owner / admin / staff 成员）。
// 对 partnerCreatorApps 里的应用程序，合作创作者在合作期内（仍是启用商家的成员）免购买、无期限使用；
// 不再是成员后自动失效，不落库、不影响已购订单与累计授权。
const (
	IdentityPartnerCreator     = "partner_creator"
	IdentityPartnerCreatorName = "合作创作者"
)

// partnerCreatorApps 向合作创作者开放的应用程序商品 code（默认没有）。
var partnerCreatorApps = map[string]bool{}

// MerchantRoleView 用户在某个商家里的身份。
type MerchantRoleView struct {
	MerchantID   uint   `json:"merchant_id"`
	MerchantCode string `json:"merchant_code"`
	MerchantName string `json:"merchant_name"`
	Role         string `json:"role"` // owner / admin / staff
}

// UserIdentityView 桌面端通过 OAuth 读取的用户身份（GET /oauth/identity，scope: profile）。
type UserIdentityView struct {
	// Identities 身份标识，目前只有 partner_creator。
	Identities []string `json:"identities"`
	// PartnerCreator 是否合作创作者（任一启用商家的成员）。
	PartnerCreator bool `json:"partner_creator"`
	// Merchants 用户所在的启用商家及其角色。
	Merchants []MerchantRoleView `json:"merchants"`
}

// merchantRolesOf 用户所在的启用商家（按商家排序）。
func merchantRolesOf(ctx context.Context, db *gorm.DB, userID uint) ([]MerchantRoleView, error) {
	rows := []MerchantRoleView{}
	if userID == 0 {
		return rows, nil
	}
	err := db.WithContext(ctx).Raw(`
SELECT m.id AS merchant_id, m.code AS merchant_code, m.name AS merchant_name, mm.role AS role
FROM merchant_members mm
JOIN merchants m ON m.id = mm.merchant_id
WHERE mm.user_id = ? AND m.is_enabled = TRUE
ORDER BY m.sort_order, m.id`, userID).Scan(&rows).Error
	return rows, err
}

// UserIdentity 当前用户的身份：所在商家与角色、是否合作创作者。
func (s *AppService) UserIdentity(ctx context.Context, userID uint) (*UserIdentityView, error) {
	if userID == 0 {
		return nil, ErrAppLicenseRequired
	}
	merchants, err := merchantRolesOf(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	view := &UserIdentityView{Identities: []string{}, Merchants: merchants}
	if len(merchants) > 0 {
		view.PartnerCreator = true
		view.Identities = append(view.Identities, IdentityPartnerCreator)
	}
	return view, nil
}

// applyPartnerCreator 合作创作者对开放的应用程序：授权视图标记为合作创作者，有效且无到期时间。
// 购买记录（StartsAt、累计时长等）原样保留，退出合作后按原授权计算。
func (s *AppService) applyPartnerCreator(ctx context.Context, userID uint, productCode string, view *AppLicenseView) error {
	if view == nil || !partnerCreatorApps[productCode] {
		return nil
	}
	merchants, err := merchantRolesOf(ctx, s.db, userID)
	if err != nil || len(merchants) == 0 {
		return err
	}
	view.Identity = IdentityPartnerCreator
	view.IdentityName = IdentityPartnerCreatorName
	view.Purchased = true
	view.Active = true
	view.Permanent = true
	view.ExpiresAt = nil
	view.Status = AppLicenseStatusActive
	return nil
}
