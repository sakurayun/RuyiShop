package service

import (
	"context"
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// NV-09：超管授权出去的 OAuth 应用 / 个人访问令牌（委托请求）不算超管本人。敏感的超管决定
// （敏感角色、敏感账号的密码、敏感角色的权限、跳过上架审核、「仅超管可选」分类、启停店铺）对委托请求一律按非超管处理；
// 同一个超管网页登录（无委托标记）照常放行。
func TestDelegatedSuperAdminIsNotSuperForSensitiveDecisions(t *testing.T) {
	ps, db, super, merchantUser, pid := newListingReviewTest(t)
	ctx := context.Background()
	delegated := WithDelegated(ctx)

	if ok, err := IsSuperAdminDirect(ctx, db, super); err != nil || !ok {
		t.Fatalf("direct super = %v %v", ok, err)
	}
	if ok, err := IsSuperAdminDirect(delegated, db, super); err != nil || ok {
		t.Fatalf("delegated super = %v %v", ok, err)
	}

	var superRole model.Role
	if err := db.Where("code = ?", model.RoleSuperAdmin).First(&superRole).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&superRole).Update("sensitive", true).Error; err != nil {
		t.Fatal(err)
	}
	users, roles := NewUser(db), NewRole(db)
	holdsSuper := func(uid uint) bool {
		ok, err := IsSuperAdmin(db, uid)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}

	// 敏感角色分配 / 敏感账号改密 / 敏感角色改权限。
	if err := users.AssignRoles(delegated, super, merchantUser, []uint{superRole.ID}); !errors.Is(err, ErrForbiddenSensitiveRole) {
		t.Fatalf("delegated AssignRoles err=%v", err)
	}
	if holdsSuper(merchantUser) {
		t.Fatal("delegated token granted super-admin")
	}
	pw := "takeover-1"
	if _, err := users.Update(delegated, super, super, UserUpdateInput{Password: &pw}); !errors.Is(err, ErrForbiddenSensitiveRole) {
		t.Fatalf("delegated sensitive password change err=%v", err)
	}
	if err := roles.AssignPermissions(delegated, super, superRole.ID, nil); !errors.Is(err, ErrForbiddenSensitiveRole) {
		t.Fatalf("delegated AssignPermissions err=%v", err)
	}

	// 「仅超管可选」分类。
	locked := mkTestCategory(t, db, nil, "nv09-locked", true)
	if err := AssertCategoryAssignable(delegated, db, super, locked); !errors.Is(err, ErrCategorySuperOnly) {
		t.Fatalf("delegated super-only category err=%v", err)
	}
	if err := AssertCategoryAssignable(ctx, db, super, locked); err != nil {
		t.Fatalf("direct super-only category err=%v", err)
	}

	// 启停店铺。
	var m model.Merchant
	if err := db.Joins("JOIN merchant_members mm ON mm.merchant_id = merchants.id").
		Where("mm.user_id = ?", merchantUser).First(&m).Error; err != nil {
		t.Fatal(err)
	}
	off := false
	if _, err := NewMallMerchant(db).UpdateAs(delegated, super, m.ID, MerchantInput{Name: m.Name, IsEnabled: &off}); !errors.Is(err, ErrMerchantEnabledSuperOnly) {
		t.Fatalf("delegated disable shop err=%v", err)
	}

	// 上架：委托请求不能跳过审核，只会提交申请。
	res, err := ps.SetStatusAs(delegated, super, pid, model.ProductStatusListed, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != model.ProductStatusPendingReview || res.Review == nil || productStatus(t, db, pid) != model.ProductStatusPendingReview {
		t.Fatalf("delegated listing must go through review: %+v status=%s", res, productStatus(t, db, pid))
	}

	// 同一个超管网页登录：照常放行。
	if err := users.AssignRoles(ctx, super, merchantUser, []uint{superRole.ID}); err != nil {
		t.Fatalf("direct AssignRoles err=%v", err)
	}
	if !holdsSuper(merchantUser) {
		t.Fatal("direct super-admin assignment not applied")
	}
}
