package middleware

import (
	"fmt"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

// patTestDB 独立 schema 的库（需要 POSTGRES_TEST_DSN）。
func patTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("pat_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if sqlDB, err := admin.DB(); err == nil {
			sqlDB.Close()
		}
	})
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["search_path"] = schema
	conns := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { conns.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conns}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.Permission{}, &model.ApiToken{}, &model.Merchant{},
		&model.MerchantMember{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// 个人访问令牌：只到带权限门的接口；权限 = 角色 ∩ 令牌；PAT 专属门只对 PAT 开放；吊销立即生效。
func TestPATMiddleware(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := patTestDB(t)
	u := model.User{Username: "pat" + uuid.NewString()[:6], Email: uuid.NewString()[:8] + "@t.local", Status: model.UserStatusActive}
	db.Create(&u)
	role := model.Role{Code: "mall_merchant_admin", Name: "商家管理员"}
	db.Create(&role)
	for _, code := range []string{"mall:product:read", "mall:product:write"} {
		p := model.Permission{Code: code, Name: code, Group: "mall"}
		db.Create(&p)
		db.Exec("INSERT INTO role_permissions (role_id, permission_id) VALUES (?, ?)", role.ID, p.ID)
	}
	db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", u.ID, role.ID)
	m := model.Merchant{Code: "m" + uuid.NewString()[:6], Name: "店", IsEnabled: true}
	db.Create(&m)
	db.Create(&model.MerchantMember{MerchantID: m.ID, UserID: u.ID, Role: model.MerchantRoleOwner})

	pats := service.NewApiToken(db)
	_, readOnly, err := pats.Create(u.ID, service.ApiTokenCreateInput{Name: "只读", Scopes: []string{"mall:product:read"}})
	if err != nil {
		t.Fatal(err)
	}
	full, fullPlain, err := pats.Create(u.ID, service.ApiTokenCreateInput{Name: "全部",
		Scopes: []string{"mall:product:read", "mall:product:write", service.ScopeWorkshopImport}})
	if err != nil {
		t.Fatal(err)
	}

	r := gin.New()
	g := r.Group("/api", OAuthOrJWTWithPAT(nil, db, nil, pats))
	ok := func(c *gin.Context) { c.JSON(200, gin.H{"uid": CurrentUserID(c), "pat": IsPATRequest(c)}) }
	g.GET("/read", RequirePerm(db, "mall:product:read"), ok)
	g.GET("/write", RequirePerm(db, "mall:product:write"), ok)
	g.GET("/orders", RequirePerm(db, "mall:order:read"), ok)
	g.GET("/me", ok) // 没有权限门：令牌一律拒绝
	g.GET("/import", RequireScopeIfPAT(service.ScopeWorkshopImport), ok)
	g.POST("/upload", RequireScopeIfOAuthAny("profile:write", "mall:product:write"), ok)

	call := func(method, path, token string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}
	cases := []struct {
		method, path, token string
		want                int
	}{
		{"GET", "/api/read", readOnly, 200},
		{"GET", "/api/write", readOnly, 403},       // 令牌没勾
		{"GET", "/api/orders", fullPlain, 403},     // 角色里没有
		{"GET", "/api/me", fullPlain, 403},         // 没有权限门
		{"GET", "/api/import", readOnly, 403},      // PAT 专属门，没勾
		{"GET", "/api/import", fullPlain, 200},     // 勾了
		{"POST", "/api/upload", fullPlain, 200},    // 商品图上传门
		{"POST", "/api/upload", readOnly, 403},     // 没有 mall:product:write
		{"GET", "/api/read", "psk_nope", 401},      // 不存在
		{"GET", "/api/read", fullPlain + "x", 401}, // 改过的
	}
	for _, c := range cases {
		if got := call(c.method, c.path, c.token); got != c.want {
			t.Errorf("%s %s with %s… = %d, want %d", c.method, c.path, c.token[:8], got, c.want)
		}
	}
	if err := pats.Revoke(u.ID, full.ID); err != nil {
		t.Fatal(err)
	}
	if got := call("GET", "/api/read", fullPlain); got != 401 {
		t.Fatalf("revoked token = %d", got)
	}
}
