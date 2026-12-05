package service

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// newApiTokenTest 独立 schema：一个店铺管理员（角色里有商品权限）、一个超管。
func newApiTokenTest(t *testing.T) (*ApiTokenService, *gorm.DB, uint, uint) {
	t.Helper()
	db := newSchemaTestDB(t)
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.Permission{}, &model.ApiToken{}, &model.Merchant{},
		&model.MerchantMember{}); err != nil {
		t.Fatal(err)
	}
	mkUser := func(name string) uint {
		u := model.User{Username: name + uuid.NewString()[:6], Email: name + uuid.NewString()[:6] + "@t.local", Nickname: name,
			Status: model.UserStatusActive}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	merchantUser, super := mkUser("店长"), mkUser("超管")
	perms := map[string]uint{}
	for _, code := range []string{"mall:enter", "mall:product:read", "mall:product:write", "mall:order:read"} {
		p := model.Permission{Code: code, Name: code, Group: "mall"}
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		perms[code] = p.ID
	}
	role := model.Role{Code: "mall_merchant_admin", Name: "商家管理员"}
	db.Create(&role)
	for _, id := range perms {
		db.Exec("INSERT INTO role_permissions (role_id, permission_id) VALUES (?, ?)", role.ID, id)
	}
	db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", merchantUser, role.ID)
	superRole := model.Role{Code: model.RoleSuperAdmin, Name: "超级管理员"}
	db.Create(&superRole)
	db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", super, superRole.ID)
	m := model.Merchant{Code: "s-" + uuid.NewString()[:6], Name: "店", IsEnabled: true}
	db.Create(&m)
	db.Create(&model.MerchantMember{MerchantID: m.ID, UserID: merchantUser, Role: model.MerchantRoleAdmin})
	return NewApiToken(db), db, merchantUser, super
}

func TestApiTokenScopes(t *testing.T) {
	s, db, merchant, super := newApiTokenTest(t)

	opts, err := s.ScopeOptions(merchant)
	if err != nil {
		t.Fatal(err)
	}
	avail := map[string]bool{}
	for _, o := range opts {
		avail[o.Code] = o.Available
	}
	if !avail["mall:product:write"] || avail["mall:order:write"] || avail[ScopeCategoryManage] || avail[ScopeWorkshopImport] {
		t.Fatalf("merchant admin options = %+v", avail)
	}
	// 管理员不是店主：不能勾导入；店主可以。
	if _, _, err := s.Create(merchant, ApiTokenCreateInput{Name: "x", Scopes: []string{ScopeWorkshopImport}}); !errors.Is(err, ErrApiTokenScope) {
		t.Fatalf("import as admin err = %v", err)
	}
	db.Model(&model.MerchantMember{}).Where("user_id = ?", merchant).Update("role", model.MerchantRoleOwner)
	if _, _, err := s.Create(merchant, ApiTokenCreateInput{Name: "导入", Scopes: []string{ScopeWorkshopImport}}); err != nil {
		t.Fatalf("import as owner: %v", err)
	}
	// 角色里没有的、目录外的（个人资料、下单）都不能授予。
	for _, bad := range [][]string{{"mall:order:write"}, {"profile:write"}, {"mall:shop"}, {ScopeCategoryManage}} {
		if _, _, err := s.Create(merchant, ApiTokenCreateInput{Name: "x", Scopes: bad}); !errors.Is(err, ErrApiTokenScope) {
			t.Fatalf("scope %v err = %v", bad, err)
		}
	}
	if _, _, err := s.Create(merchant, ApiTokenCreateInput{Name: " ", Scopes: []string{"mall:product:read"}}); !errors.Is(err, ErrApiTokenName) {
		t.Fatalf("empty name err = %v", err)
	}
	if _, _, err := s.Create(merchant, ApiTokenCreateInput{Name: "x", Scopes: []string{"mall:product:read"}, ExpiresInDays: 7}); !errors.Is(err, ErrApiTokenExpiry) {
		t.Fatalf("odd expiry err = %v", err)
	}
	// 超管：分类管理可以，目录外的仍然不行。
	if _, _, err := s.Create(super, ApiTokenCreateInput{Name: "平台", Scopes: []string{ScopeCategoryManage, "mall:order:write"}}); err != nil {
		t.Fatalf("super: %v", err)
	}
	if _, _, err := s.Create(super, ApiTokenCreateInput{Name: "x", Scopes: []string{"oauth:manage"}}); !errors.Is(err, ErrApiTokenScope) {
		t.Fatalf("super oauth:manage err = %v", err)
	}
}

func TestApiTokenResolveLifecycle(t *testing.T) {
	s, db, merchant, _ := newApiTokenTest(t)
	v, plain, err := s.Create(merchant, ApiTokenCreateInput{Name: "Claude Code", Scopes: []string{"mall:product:read", "mall:product:write"},
		ExpiresInDays: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) < 40 || plain[:4] != ApiTokenPrefix || v.Hint != plain[len(plain)-4:] || v.Status != "active" || v.ExpiresAt == nil {
		t.Fatalf("created = %+v %q", v, plain)
	}
	var stored model.ApiToken
	db.First(&stored, v.ID)
	if stored.TokenHash == plain || stored.TokenHash != sha256Hex(plain) {
		t.Fatal("only the hash is stored")
	}
	a, err := s.Resolve(plain, "1.2.3.4")
	if err != nil || a.UserID != merchant || len(a.Scopes) != 2 {
		t.Fatalf("resolve = %+v %v", a, err)
	}
	db.First(&stored, v.ID)
	if stored.LastUsedAt == nil || stored.LastUsedIP != "1.2.3.4" {
		t.Fatalf("last used = %+v", stored)
	}
	if _, err := s.Resolve(plain+"x", ""); !errors.Is(err, ErrApiTokenInvalid) {
		t.Fatal("wrong token")
	}

	// 改密（token_version +1）后失效，列表里显示 stale。
	db.Model(&model.User{}).Where("id = ?", merchant).Update("token_version", gorm.Expr("token_version + 1"))
	if _, err := s.Resolve(plain, ""); !errors.Is(err, ErrApiTokenInvalid) {
		t.Fatal("stale after password change")
	}
	list, _ := s.List(merchant)
	if len(list) != 1 || list[0].Status != "stale" {
		t.Fatalf("list = %+v", list)
	}

	// 新令牌：过期、吊销、禁用用户都失效。
	_, p2, _ := s.Create(merchant, ApiTokenCreateInput{Name: "b", Scopes: []string{"mall:product:read"}})
	if _, err := s.Resolve(p2, ""); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	db.Model(&model.ApiToken{}).Where("token_hash = ?", sha256Hex(p2)).Update("expires_at", past)
	if _, err := s.Resolve(p2, ""); !errors.Is(err, ErrApiTokenInvalid) {
		t.Fatal("expired")
	}
	v3, p3, _ := s.Create(merchant, ApiTokenCreateInput{Name: "c", Scopes: []string{"mall:product:read"}})
	if err := s.Revoke(merchant+999, v3.ID); !errors.Is(err, ErrApiTokenGone) {
		t.Fatal("someone else can't revoke")
	}
	if err := s.Revoke(merchant, v3.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(p3, ""); !errors.Is(err, ErrApiTokenInvalid) {
		t.Fatal("revoked")
	}
	_, p4, _ := s.Create(merchant, ApiTokenCreateInput{Name: "d", Scopes: []string{"mall:product:read"}})
	db.Model(&model.User{}).Where("id = ?", merchant).Update("status", model.UserStatusDisabled)
	if _, err := s.Resolve(p4, ""); !errors.Is(err, ErrApiTokenInvalid) {
		t.Fatal("disabled user")
	}
}

func TestApiTokenLimit(t *testing.T) {
	s, _, merchant, _ := newApiTokenTest(t)
	for i := 0; i < MaxApiTokensPerUser; i++ {
		if _, _, err := s.Create(merchant, ApiTokenCreateInput{Name: "t", Scopes: []string{"mall:product:read"}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Create(merchant, ApiTokenCreateInput{Name: "t", Scopes: []string{"mall:product:read"}}); !errors.Is(err, ErrApiTokenLimit) {
		t.Fatalf("limit err = %v", err)
	}
}
