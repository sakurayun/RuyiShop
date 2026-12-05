package router

import (
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/service"
)

// 应用设备：应用的用户、设备、在线与占用只有超管能看（2026-10-11）——持有商品权限的 admin 角色和商家成员一律 403，
// 处理函数根本不会被调用（这里的 OAuth 处理器都是空的，走到就会 panic）。
func TestAppDeviceUsersRequireSuperAdmin(t *testing.T) {
	db := newRouterTestDB(t, "router_app_device_users")
	jm := jwt.New(config.JWT{Secret: "local-router-app-device-users-secret", AccessTTLMin: 30, RefreshTTLHour: 1})
	u := model.User{Username: "ad-admin", Nickname: "管理员", Email: "ad-admin@example.test", Status: model.UserStatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	var role model.Role
	if err := db.Where("code = ?", model.RoleAdmin).First(&role).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", u.ID, role.ID).Error; err != nil {
		t.Fatal(err)
	}
	// 这个 admin 有商品读权限：以前（按商品内容权限放行）它能看这些用户与设备。
	var perms int64
	db.Table("role_permissions rp").Joins("JOIN permissions p ON p.id = rp.permission_id").
		Where("rp.role_id = ? AND p.code = ?", role.ID, "mall:product:read").Count(&perms)
	if perms != 1 {
		t.Fatal("admin role should hold mall:product:read")
	}
	d := Deps{DB: db, JWT: jm, OAuthSvc: service.NewOAuth(db, config.OAuth{}), ApiTokenSvc: service.NewApiToken(db)}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Setup(r, d, config.CORS{}, nil, false)
	fx := &scopeRouterFixture{t: t, db: db, r: r, jm: jm}
	pair, err := jm.Issue(u.ID, u.Username, 0)
	if err != nil {
		t.Fatal(err)
	}
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	for _, rt := range []struct {
		method, path string
		body         []byte
	}{
		{http.MethodGet, "/api/v1/admin/mall/products/1/devices/users", nil},
		{http.MethodGet, "/api/v1/admin/mall/products/1/devices/users/2", nil},
		{http.MethodGet, "/api/v1/admin/mall/products/1/devices/users/2/sessions", nil},
		{http.MethodPut, "/api/v1/admin/mall/products/1/devices/users/2/limit", []byte(`{"max_devices":3}`)},
		{http.MethodGet, "/api/v1/admin/mall/products/1/devices/online", nil},
		{http.MethodDelete, "/api/v1/admin/mall/products/1/devices/sessions/3", nil},
	} {
		if w := fx.do(pair.AccessToken, rt.method, rt.path, rt.body, jsonHdr); w.Code != http.StatusForbidden {
			t.Fatalf("admin %s %s: %d %s", rt.method, rt.path, w.Code, w.Body.String())
		}
	}
}
