package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/handler"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/service"
)

// NV-08 / NV-05 / NV-11：短信服务商、遥测导出、自更新策略（镜像地址）只有超管本人能读写。
// 持有 setting:read / setting:write 的 admin 角色一律 403，库里不留任何写入；超管的个人访问令牌也不行。
func TestSensitiveSettingsRequireSuperAdmin(t *testing.T) {
	db := newRouterTestDB(t, "router_super_settings")
	jm := jwt.New(config.JWT{Secret: "local-router-super-settings-test-secret", AccessTTLMin: 30, RefreshTTLHour: 1})
	users := map[string]model.User{}
	for who, roleCode := range map[string]string{"super": model.RoleSuperAdmin, "admin": model.RoleAdmin} {
		u := model.User{Username: "ss-" + who, Nickname: "昵称" + who, Email: who + "@example.test", Status: model.UserStatusActive}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		var role model.Role
		if err := db.Where("code = ?", roleCode).First(&role).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", u.ID, role.ID).Error; err != nil {
			t.Fatal(err)
		}
		users[who] = u
	}
	settings := service.NewSettingService(db)
	authSvc := service.NewAuth(db, jm)
	sms := service.NewSMSSettings(settings, config.Dypns{})
	sms.SetSecretKey([]byte(strings.Repeat("k", 32)))
	authSvc.SetSMSSettings(sms)
	email := service.NewEmailSettings(settings)
	email.SetSecretKey([]byte(strings.Repeat("k", 32)))
	authSvc.SetEmailSettings(email)
	pats := service.NewApiToken(db)
	d := Deps{
		DB: db, JWT: jm,
		OAuthSvc:      service.NewOAuth(db, config.OAuth{}),
		ApiTokenSvc:   pats,
		Auth:          handler.NewAuth(authSvc, jm),
		SystemSetting: handler.NewSystemSetting(settings),
		Update:        handler.NewUpdate(service.NewUpdate(settings, nil)),
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	Setup(r, d, config.CORS{}, nil, false)
	fx := &scopeRouterFixture{t: t, db: db, r: r, jm: jm}
	jwtOf := func(who string) string {
		pair, err := jm.Issue(users[who].ID, users[who].Username, 0)
		if err != nil {
			t.Fatal(err)
		}
		return pair.AccessToken
	}
	jsonHdr := map[string]string{"Content-Type": "application/json"}
	smsBody := []byte(`{"phone_login_enabled":false,"phone_register_enabled":false,"access_key_id":"dummy-id","access_key_secret":"dummy-secret"}`)
	emailBody := []byte(`{"enabled":true,"host":"smtp.example.com","port":465,"username":"sender","from":"sender@example.com","password":"smtp-secret-test"}`)
	updateBody := []byte(`{"github_mirror_enabled":true,"github_mirror":"https://mirror.example"}`)
	routes := []struct {
		method, path string
		body         []byte
	}{
		{http.MethodGet, "/api/v1/admin/system/settings/sms-auth", nil},
		{http.MethodPut, "/api/v1/admin/system/settings/sms-auth", smsBody},
		{http.MethodGet, "/api/v1/admin/system/settings/email-auth", nil},
		{http.MethodPut, "/api/v1/admin/system/settings/email-auth", emailBody},
		{http.MethodPost, "/api/v1/admin/system/settings/email-auth/test", []byte(`{"recipient":"invalid"}`)},
		{http.MethodGet, "/api/v1/admin/system/settings/telemetry", nil},
		{http.MethodPut, "/api/v1/admin/system/settings/telemetry", []byte(`{"enabled":true,"endpoint":"https://collector.example"}`)},
		{http.MethodPost, "/api/v1/admin/system/settings/telemetry/test", []byte(`{"enabled":true,"endpoint":"https://collector.example"}`)},
		{http.MethodPut, "/api/v1/admin/system/update/settings", updateBody},
		{http.MethodPost, "/api/v1/admin/system/update/mirror/test", []byte(`{"mirror":"https://mirror.example"}`)},
	}
	for _, rt := range routes {
		w := fx.do(jwtOf("admin"), rt.method, rt.path, rt.body, jsonHdr)
		var env struct {
			Code int `json:"code"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &env)
		if w.Code != http.StatusForbidden || env.Code != http.StatusForbidden {
			t.Fatalf("admin %s %s: %d %s", rt.method, rt.path, w.Code, w.Body.String())
		}
	}
	var written int64
	db.Model(&model.SystemSetting{}).Where("key IN ?", []string{service.SettingKeyAuthSMS, service.SettingKeyAuthEmail, model.SettingKeyTelemetry, "update.policy"}).
		Count(&written)
	if written != 0 {
		t.Fatalf("admin requests must not write settings, %d rows", written)
	}

	// 超管的个人访问令牌（委托请求）也进不来。
	_, pat, err := pats.Create(users["super"].ID, service.ApiTokenCreateInput{Name: "全部", Scopes: []string{"mall:enter", "mall:merchant:read"}})
	if err != nil {
		t.Fatal(err)
	}
	if w := fx.do(pat, http.MethodGet, "/api/v1/admin/system/settings/sms-auth", nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("super-admin PAT: %d %s", w.Code, w.Body.String())
	}

	// 超管本人网页登录照常可用。
	if w := fx.do(jwtOf("super"), http.MethodPost, "/api/v1/admin/system/settings/email-auth/test", []byte(`{"recipient":"invalid"}`), jsonHdr); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "邮箱地址") {
		t.Fatalf("测试邮件收件人校验：%d %s", w.Code, w.Body.String())
	}
	if w := fx.do(pat, http.MethodPost, "/api/v1/admin/system/settings/email-auth/test", []byte(`{"recipient":"invalid"}`), jsonHdr); w.Code != http.StatusForbidden {
		t.Fatalf("测试邮件 PAT：%d %s", w.Code, w.Body.String())
	}
	if w := fx.do(pat, http.MethodGet, "/api/v1/admin/system/settings/email-auth", nil, nil); w.Code != http.StatusForbidden {
		t.Fatalf("email super-admin PAT: %d %s", w.Code, w.Body.String())
	}
	for _, rt := range []struct {
		method, path string
		body         []byte
	}{
		{http.MethodGet, "/api/v1/admin/system/settings/sms-auth", nil},
		{http.MethodPut, "/api/v1/admin/system/settings/sms-auth", smsBody},
		{http.MethodGet, "/api/v1/admin/system/settings/telemetry", nil},
		{http.MethodPut, "/api/v1/admin/system/update/settings", updateBody},
		{http.MethodGet, "/api/v1/admin/system/settings/email-auth", nil},
		{http.MethodPut, "/api/v1/admin/system/settings/email-auth", emailBody},
	} {
		if w := fx.do(jwtOf("super"), rt.method, rt.path, rt.body, jsonHdr); w.Code != http.StatusOK {
			t.Fatalf("super %s %s: %d %s", rt.method, rt.path, w.Code, w.Body.String())
		}
	}
	public := fx.do("", http.MethodGet, "/api/v1/auth/email/config", nil, nil)
	if public.Code != http.StatusOK || !strings.Contains(public.Body.String(), `"email_register_enabled":true`) || strings.Contains(public.Body.String(), "smtp.example.com") || strings.Contains(public.Body.String(), "smtp-secret-test") {
		t.Fatalf("公开邮箱配置错误: %d %s", public.Code, public.Body.String())
	}
	masked := fx.do(jwtOf("super"), http.MethodGet, "/api/v1/admin/system/settings/email-auth", nil, nil)
	if strings.Contains(masked.Body.String(), "smtp-secret-test") || !strings.Contains(masked.Body.String(), `"password_configured":true`) {
		t.Fatal("后台密码回显错误")
	}
	native := service.NewOAuthNative(service.NewOAuth(db, config.OAuth{}), authSvc)
	nativeConfig, e := native.Config(context.Background(), "missing-client")
	if e != nil || !nativeConfig.EmailRegisterEnabled {
		t.Fatalf("桌面端未使用后台邮件配置: %v", e)
	}
	offBody := []byte(strings.Replace(string(emailBody), `"enabled":true`, `"enabled":false`, 1))
	if w := fx.do(jwtOf("super"), http.MethodPut, "/api/v1/admin/system/settings/email-auth", offBody, jsonHdr); w.Code != http.StatusOK {
		t.Fatal("关闭邮箱注册失败")
	}
	nativeConfig, e = native.Config(context.Background(), "missing-client")
	if e != nil || nativeConfig.EmailRegisterEnabled {
		t.Fatal("桌面端未关闭邮箱注册")
	}
	public = fx.do("", http.MethodGet, "/api/v1/auth/email/config", nil, nil)
	if !strings.Contains(public.Body.String(), `"email_register_enabled":false`) {
		t.Fatal("网页邮箱注册未关闭")
	}
	if w := fx.do(jwtOf("super"), http.MethodGet, "/api/v1/admin/system/settings/auth.email", nil, nil); w.Code != http.StatusNotFound {
		t.Fatal("通用设置接口暴露邮件密码")
	}
	var row model.SystemSetting
	if err := db.Where("key = ?", service.SettingKeyAuthSMS).First(&row).Error; err != nil || row.UpdatedBy != users["super"].ID {
		t.Fatalf("auth.sms row = %+v err=%v", row, err)
	}
}

// NV-09：超管生成的个人访问令牌（委托请求）不算超管本人——超管专属的决定（这里是启停店铺）被拒，
// 同一个超管用网页登录照常可以。
func TestDelegatedSuperAdminTokenIsNotSuperAdmin(t *testing.T) {
	fx := newScopeRouterFixture(t)
	super := fx.users["super"]
	_, pat, err := fx.pats.Create(super.ID, service.ApiTokenCreateInput{Name: "店铺",
		Scopes: []string{"mall:merchant:read", "mall:merchant:write"}})
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(fmt.Sprintf(`{"code":%q,"name":%q,"is_enabled":false}`, fx.shop2.Code, fx.shop2.Name))
	put := func(token string) int {
		w := fx.do(token, http.MethodPut, fmt.Sprintf("/api/v1/admin/mall/merchants/%d", fx.shop2.ID), body,
			map[string]string{"Content-Type": "application/json"})
		return w.Code
	}
	enabled := func() bool {
		var m model.Merchant
		if err := fx.db.First(&m, fx.shop2.ID).Error; err != nil {
			t.Fatal(err)
		}
		return m.IsEnabled
	}
	if code := put(pat); code != http.StatusForbidden || !enabled() {
		t.Fatalf("delegated super-admin token: %d, enabled=%v", code, enabled())
	}
	if code := put(fx.jwtFor("super")); code != http.StatusOK || enabled() {
		t.Fatalf("super-admin web session: %d, enabled=%v", code, enabled())
	}
}
