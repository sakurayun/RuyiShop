package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/database"
	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/service"
)

// newSeededSettingsDB 在 POSTGRES_TEST_DSN 所在实例上建一个临时库，跑完整建表 + seed（含 admin 角色及其
// setting:read / setting:write），测试结束删库。
func newSeededSettingsDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	kv := map[string]string{}
	for _, part := range strings.Fields(dsn) {
		if k, v, ok := strings.Cut(part, "="); ok {
			kv[k] = v
		}
	}
	port, _ := strconv.Atoi(kv["port"])
	applog.Init("test")
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("settings_allowlist_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Database: config.Database{Host: kv["host"], Port: port, User: kv["user"], Password: kv["password"],
		DBName: name, SSLMode: kv["sslmode"], Timezone: "Asia/Shanghai"}}
	db, err := database.Init(cfg)
	if err != nil {
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		if sqlDB, err := admin.DB(); err == nil {
			sqlDB.Close()
		}
	})
	return db
}

// NV-04 + NV-02：只有 setting:read / setting:write 的 admin（非超管）通过通用 :key 接口读不到、也改不了
// 已移除模块留下的 qqbot.config（可能还存着凭据）、telemetry.config 与带第三方凭据的设置；白名单内的普通设置照常可用；物流与地址识别的专用接口
// 只回打码值，原样回传打码值不会冲掉已保存的凭据，改接口地址时必须重填 AppCode；更新策略的读接口不回显 GitHub token。
func TestGenericSettingsAllowlistForAdminRole(t *testing.T) {
	db := newSeededSettingsDB(t)
	ctx := context.Background()
	settings := service.NewSettingService(db)

	const (
		qqSecret     = "TESTONLY-qqbot-secret-marker"
		telToken     = "TESTONLY-telemetry-token-marker"
		logiCode     = "TESTONLY-logistics-appcode-9876"
		logiSecret   = "TESTONLY-logistics-appsecret-5432"
		addrCode     = "TESTONLY-address-appcode-1357"
		updaterToken = "TESTONLY-github-token-marker"
	)
	mustSet := func(key string, v any) {
		t.Helper()
		if err := settings.Set(ctx, key, v, 0, "test"); err != nil {
			t.Fatal(err)
		}
	}
	mustSet("qqbot.config", map[string]any{"enabled": false, "app_id": "TESTONLY-app", "secret": qqSecret})
	mustSet(model.SettingKeyTelemetry, map[string]any{"enabled": false, "token": telToken})
	mustSet("update.policy", map[string]any{"github_token": updaterToken})
	if _, err := settings.SaveLogisticsConfig(ctx, service.LogisticsConfig{AppCode: logiCode, AppSecret: logiSecret}, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.SaveAddressParserConfig(ctx, service.AddressParserConfig{AppCode: addrCode}, 0); err != nil {
		t.Fatal(err)
	}
	var qqBefore model.SystemSetting
	if err := db.Where("key = ?", "qqbot.config").First(&qqBefore).Error; err != nil {
		t.Fatal(err)
	}

	// 只持有 admin 角色（setting:read + setting:write，非超管）的账号。
	u := model.User{Username: "settings-admin", Nickname: "管理员", Email: "settings-admin@test.local", Status: model.UserStatusActive}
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
	jm := jwt.New(config.JWT{Secret: "local-settings-allowlist-test-only", AccessTTLMin: 5, RefreshTTLHour: 1})
	pair, err := jm.Issue(u.ID, u.Username, 0)
	if err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	secured := r.Group("/api/v1", middleware.AuthRequired(jm, db))
	h := NewSystemSetting(settings)
	read, write := middleware.RequirePerm(db, "setting:read"), middleware.RequirePerm(db, "setting:write")
	secured.GET("/admin/system/settings/logistics", read, h.GetLogistics)
	secured.PUT("/admin/system/settings/logistics", write, h.PutLogistics)
	secured.GET("/admin/system/settings/address-parser", read, h.GetAddressParser)
	secured.PUT("/admin/system/settings/address-parser", write, h.PutAddressParser)
	secured.GET("/admin/system/settings/:key", read, h.Get)
	secured.PUT("/admin/system/settings/:key", write, h.Put)
	updateSvc := service.NewUpdate(settings, nil)
	uh := NewUpdate(updateSvc)
	secured.GET("/admin/system/update/status", read, uh.Status)
	secured.GET("/admin/system/update/settings", read, uh.GetSettings)

	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		var rd *bytes.Reader
		if body != "" {
			rd = bytes.NewReader([]byte(body))
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		req.Header.Set("Authorization", "Bearer "+pair.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	markers := []string{qqSecret, telToken, logiCode, logiSecret, addrCode, updaterToken}
	assertNoMarker := func(label string, w *httptest.ResponseRecorder) {
		t.Helper()
		for _, m := range markers {
			if strings.Contains(w.Body.String(), m) {
				t.Fatalf("%s: response leaks a stored credential marker", label)
			}
		}
	}

	// 通用接口：带凭据 / 超管专属的键一律 404，响应里没有任何凭据。
	for _, key := range []string{"qqbot.config", model.SettingKeyTelemetry, model.SettingKeyLogisticsShowapi,
		model.SettingKeyAddressParser, "update.policy", model.SettingKeyStorage, service.SettingKeyAuthSMS} {
		w := do(http.MethodGet, "/api/v1/admin/system/settings/"+key, "")
		if w.Code != http.StatusNotFound {
			t.Fatalf("GET %s: status %d, want 404", key, w.Code)
		}
		assertNoMarker("GET "+key, w)
	}

	// 通用 PUT 改不了 qqbot.config，库里的行逐字节不变。
	w := do(http.MethodPut, "/api/v1/admin/system/settings/qqbot.config",
		`{"value":{"enabled":true,"app_id":"attacker","secret":"attacker","api_base":"http://attacker.invalid"}}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("PUT qqbot.config: status %d, want 404", w.Code)
	}
	var qqAfter model.SystemSetting
	if err := db.Where("key = ?", "qqbot.config").First(&qqAfter).Error; err != nil {
		t.Fatal(err)
	}
	if qqAfter.Value != qqBefore.Value || qqAfter.UpdatedBy != qqBefore.UpdatedBy {
		t.Fatal("generic PUT modified qqbot.config")
	}

	// 更新策略的专用读接口（setting:read 即可）同样不回显 GitHub token，但库里的 token 保留（下载仍要用）。
	for _, p := range []string{"/api/v1/admin/system/update/settings", "/api/v1/admin/system/update/status"} {
		w := do(http.MethodGet, p, "")
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: status %d", p, w.Code)
		}
		assertNoMarker("GET "+p, w)
	}
	if us, err := updateSvc.LoadSettings(ctx); err != nil || us.GithubToken != updaterToken {
		t.Fatalf("stored GitHub token must be kept (err=%v)", err)
	}

	// 白名单里的普通设置照常读写。
	if w := do(http.MethodGet, "/api/v1/admin/system/settings/"+model.SettingKeyAppearance, ""); w.Code != http.StatusOK {
		t.Fatalf("GET appearance.theme: status %d body %s", w.Code, w.Body.String())
	}
	if w := do(http.MethodPut, "/api/v1/admin/system/settings/"+model.SettingKeyAppearance,
		`{"value":{"primary":"#123456","primary_hover":"#654321"}}`); w.Code != http.StatusOK {
		t.Fatalf("PUT appearance.theme: status %d body %s", w.Code, w.Body.String())
	}

	// 专用接口：只回打码值。
	w = do(http.MethodGet, "/api/v1/admin/system/settings/logistics", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET logistics: status %d", w.Code)
	}
	assertNoMarker("GET logistics", w)
	var logiResp struct {
		Data service.LogisticsConfig `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &logiResp); err != nil {
		t.Fatal(err)
	}
	if logiResp.Data.AppCode != "****9876" || logiResp.Data.AppSecret != "****5432" {
		t.Fatalf("logistics credentials not masked as ****+last4: code=%q", logiResp.Data.AppCode)
	}
	// 前端把打码值原样回传、只改额度：凭据保持不变。
	logiResp.Data.DailyQuota = 123
	body, _ := json.Marshal(logiResp.Data)
	if w := do(http.MethodPut, "/api/v1/admin/system/settings/logistics", string(body)); w.Code != http.StatusOK {
		t.Fatalf("PUT logistics: status %d", w.Code)
	} else {
		assertNoMarker("PUT logistics", w)
	}
	stored, err := settings.GetLogisticsConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stored.AppCode != logiCode || stored.AppSecret != logiSecret || stored.DailyQuota != 123 {
		t.Fatal("masked echo must keep stored credentials and apply other fields")
	}
	// 改接口地址却原样回传打码的 AppCode：拒绝（400），库里的地址与凭据都不变——否则改个地址就能把 AppCode 发到别处。
	logiResp.Data.Endpoint = "https://attacker.invalid/collect"
	body, _ = json.Marshal(logiResp.Data)
	if w := do(http.MethodPut, "/api/v1/admin/system/settings/logistics", string(body)); w.Code != http.StatusBadRequest {
		t.Fatalf("PUT logistics with new endpoint + masked app_code: status %d, want 400", w.Code)
	}
	if stored, err = settings.GetLogisticsConfig(ctx); err != nil {
		t.Fatal(err)
	}
	if stored.Endpoint == "https://attacker.invalid/collect" || stored.AppCode != logiCode {
		t.Fatal("endpoint swap with a kept credential must not be saved")
	}

	w = do(http.MethodGet, "/api/v1/admin/system/settings/address-parser", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET address-parser: status %d", w.Code)
	}
	assertNoMarker("GET address-parser", w)
	if w := do(http.MethodPut, "/api/v1/admin/system/settings/address-parser", `{"app_code":"","timeout_ms":5000}`); w.Code != http.StatusOK {
		t.Fatalf("PUT address-parser: status %d", w.Code)
	}
	addr, err := settings.GetAddressParserConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if addr.AppCode != addrCode || addr.TimeoutMS != 5000 {
		t.Fatal("empty app_code must keep the stored value")
	}
}
