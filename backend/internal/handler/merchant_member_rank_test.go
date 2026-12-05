package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

// NV-16 成员等级：管理员只能增删改店员；店主能管理管理员和店员；店主行（改角色、移除、新增店主——包括店里没有店主时）
// 只有超管能动，店主变更走转让。两组路由（/admin/mall/shop/members 与 /admin/mall/merchants/:id/members）一样。
func TestMerchantMemberRank(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("rank-shop")
	owner := e.user("owner", "")
	admin := e.user("admin", "")
	admin2 := e.user("admin2", "")
	staff := e.user("staff", "")
	outsider := e.user("outsider", "")
	super := e.user("super", "")
	e.grant(super.ID, model.RoleSuperAdmin)
	e.member(owner.ID, shop.ID, model.MerchantRoleOwner)
	e.member(admin.ID, shop.ID, model.MerchantRoleAdmin)
	e.member(admin2.ID, shop.ID, model.MerchantRoleAdmin)
	e.member(staff.ID, shop.ID, model.MerchantRoleStaff)

	svc := service.NewMallMerchant(e.db)
	h := NewMallMerchant(svc, nil)
	secured := e.r.Group("/api/v1", middleware.AuthRequired(e.jm, e.db))
	write := middleware.RequirePerm(e.db, "mall:merchant:write")
	secured.POST("/admin/mall/shop/members", write, h.AdminAddShopMember)
	secured.DELETE("/admin/mall/shop/members/:userId", write, h.AdminRemoveShopMember)
	guard := middleware.MallMerchantGuard(e.db, "id", middleware.MallActionWrite)
	secured.POST("/admin/mall/merchants/:id/members", write, guard, h.AddMember)
	secured.DELETE("/admin/mall/merchants/:id/members/:userId", write, guard, h.RemoveMember)
	secured.POST("/admin/mall/merchants/:id/transfer", write, guard, h.Transfer)

	roleOf := func(uid uint) string {
		t.Helper()
		mb, err := svc.FindMembership(shop.ID, uid)
		if err != nil {
			t.Fatal(err)
		}
		if mb == nil {
			return ""
		}
		return mb.Role
	}
	add := func(actor, target uint, role string) error {
		_, err := svc.AddMember(context.Background(), shop.ID, service.MemberInput{UserID: target, Role: role}, actor)
		return err
	}
	forbidden := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, service.ErrMemberRankForbidden) {
			t.Fatalf("%s: err=%v, want ErrMemberRankForbidden", name, err)
		}
	}
	mid := strconv.Itoa(int(shop.ID))
	shopHeader := map[string]string{"X-Merchant-Id": mid}

	t.Run("admin cannot touch the owner or other admins", func(t *testing.T) {
		forbidden("admin demotes owner", add(admin.ID, owner.ID, model.MerchantRoleStaff))
		forbidden("admin removes owner", svc.RemoveMember(context.Background(), shop.ID, owner.ID, admin.ID))
		forbidden("admin inserts owner", add(admin.ID, outsider.ID, model.MerchantRoleOwner))
		forbidden("admin demotes admin", add(admin.ID, admin2.ID, model.MerchantRoleStaff))
		forbidden("admin removes admin", svc.RemoveMember(context.Background(), shop.ID, admin2.ID, admin.ID))
		forbidden("admin promotes staff", add(admin.ID, staff.ID, model.MerchantRoleAdmin))
		forbidden("admin adds admin", add(admin.ID, outsider.ID, model.MerchantRoleAdmin))
		forbidden("admin changes own row", add(admin.ID, admin.ID, model.MerchantRoleStaff))
		if roleOf(owner.ID) != model.MerchantRoleOwner || roleOf(admin2.ID) != model.MerchantRoleAdmin ||
			roleOf(staff.ID) != model.MerchantRoleStaff || roleOf(outsider.ID) != "" {
			t.Fatal("a refused change was applied")
		}
		// 两组路由都是 403，店主不动。
		for _, c := range []struct {
			method, path string
			body         any
			header       map[string]string
		}{
			{http.MethodPost, "/api/v1/admin/mall/shop/members", map[string]any{"user_id": owner.ID, "role": "staff"}, shopHeader},
			{http.MethodDelete, fmt.Sprintf("/api/v1/admin/mall/shop/members/%d", owner.ID), nil, shopHeader},
			{http.MethodPost, "/api/v1/admin/mall/merchants/" + mid + "/members", map[string]any{"user_id": owner.ID, "role": "staff"}, nil},
			{http.MethodDelete, fmt.Sprintf("/api/v1/admin/mall/merchants/%s/members/%d", mid, owner.ID), nil, nil},
			{http.MethodPost, "/api/v1/admin/mall/merchants/" + mid + "/members", map[string]any{"user_id": admin2.ID, "role": "staff"}, nil},
		} {
			if w := e.do(admin.ID, c.method, c.path, c.body, c.header); w.Code != http.StatusForbidden {
				t.Errorf("%s %s by admin: %d %s", c.method, c.path, w.Code, w.Body.String())
			}
		}
		if roleOf(owner.ID) != model.MerchantRoleOwner || roleOf(admin2.ID) != model.MerchantRoleAdmin {
			t.Fatal("HTTP refusal still changed a member")
		}
	})

	t.Run("admin manages staff", func(t *testing.T) {
		if err := add(admin.ID, outsider.ID, model.MerchantRoleStaff); err != nil {
			t.Fatalf("admin adds staff: %v", err)
		}
		if err := svc.RemoveMember(context.Background(), shop.ID, outsider.ID, admin.ID); err != nil {
			t.Fatalf("admin removes staff: %v", err)
		}
		if w := e.do(admin.ID, http.MethodPost, "/api/v1/admin/mall/shop/members",
			map[string]any{"user_id": outsider.ID, "role": "staff"}, shopHeader); w.Code != http.StatusOK {
			t.Fatalf("HTTP admin adds staff: %d %s", w.Code, w.Body.String())
		}
		if w := e.do(admin.ID, http.MethodDelete, fmt.Sprintf("/api/v1/admin/mall/merchants/%s/members/%d", mid, outsider.ID),
			nil, nil); w.Code != http.StatusOK {
			t.Fatalf("HTTP admin removes staff: %d %s", w.Code, w.Body.String())
		}
	})

	t.Run("owner manages admins and staff but not the owner row", func(t *testing.T) {
		if err := add(owner.ID, admin2.ID, model.MerchantRoleStaff); err != nil {
			t.Fatalf("owner demotes admin: %v", err)
		}
		if err := add(owner.ID, admin2.ID, model.MerchantRoleAdmin); err != nil {
			t.Fatalf("owner promotes staff: %v", err)
		}
		if w := e.do(owner.ID, http.MethodPost, "/api/v1/admin/mall/merchants/"+mid+"/members",
			map[string]any{"user_id": outsider.ID, "role": "admin"}, nil); w.Code != http.StatusOK {
			t.Fatalf("HTTP owner adds admin: %d %s", w.Code, w.Body.String())
		}
		if w := e.do(owner.ID, http.MethodDelete, fmt.Sprintf("/api/v1/admin/mall/shop/members/%d", outsider.ID),
			nil, shopHeader); w.Code != http.StatusOK {
			t.Fatalf("HTTP owner removes admin: %d %s", w.Code, w.Body.String())
		}
		forbidden("owner demotes self", add(owner.ID, owner.ID, model.MerchantRoleAdmin))
		forbidden("owner inserts second owner", add(owner.ID, outsider.ID, model.MerchantRoleOwner))
	})

	t.Run("ownership moves through transfer", func(t *testing.T) {
		if w := e.do(owner.ID, http.MethodPost, "/api/v1/admin/mall/merchants/"+mid+"/transfer",
			map[string]any{"new_owner_user_id": admin.ID}, nil); w.Code != http.StatusOK {
			t.Fatalf("owner transfer: %d %s", w.Code, w.Body.String())
		}
		if roleOf(admin.ID) != model.MerchantRoleOwner || roleOf(owner.ID) != model.MerchantRoleAdmin {
			t.Fatalf("after transfer: new %q old %q", roleOf(admin.ID), roleOf(owner.ID))
		}
		// 原店主降为管理员后，同样动不了新店主。
		forbidden("former owner demotes new owner", add(owner.ID, admin.ID, model.MerchantRoleStaff))
	})

	t.Run("super-admin can change the owner row", func(t *testing.T) {
		// 超管把店主降为管理员 → 店里没有店主；此时管理员也不能补店主，只有超管能。
		if err := add(super.ID, admin.ID, model.MerchantRoleAdmin); err != nil {
			t.Fatalf("super demotes owner: %v", err)
		}
		forbidden("admin inserts owner into an ownerless shop", add(owner.ID, outsider.ID, model.MerchantRoleOwner))
		if w := e.do(owner.ID, http.MethodPost, "/api/v1/admin/mall/shop/members",
			map[string]any{"user_id": outsider.ID, "role": "owner"}, shopHeader); w.Code != http.StatusForbidden {
			t.Fatalf("HTTP admin inserts owner: %d %s", w.Code, w.Body.String())
		}
		if roleOf(outsider.ID) != "" {
			t.Fatal("refused owner insert was applied")
		}
		if w := e.do(super.ID, http.MethodPost, "/api/v1/admin/mall/merchants/"+mid+"/members",
			map[string]any{"user_id": outsider.ID, "role": "owner"}, nil); w.Code != http.StatusOK {
			t.Fatalf("super inserts owner: %d %s", w.Code, w.Body.String())
		}
		if roleOf(outsider.ID) != model.MerchantRoleOwner {
			t.Fatal("super-admin owner insert not applied")
		}
		if err := svc.RemoveMember(context.Background(), shop.ID, staff.ID, super.ID); err != nil {
			t.Fatalf("super removes staff: %v", err)
		}
	})
}
