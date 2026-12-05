package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/mailcode"
)

func TestEmailSettingsLiveOverrideAndSecrets(t *testing.T) {
	db := newSchemaDB(t, "email_settings_live", &model.SystemSetting{})
	ctx := context.Background()
	fallback := mailcode.Config{Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender", From: "sender@example.com", Password: "fallback-secret"}
	svc := NewEmailSettings(NewSettingService(db))
	svc.SetSecretKey([]byte(strings.Repeat("k", 32)))
	view, e := svc.View(ctx, fallback)
	if e != nil || view.Source != "config" || !view.Ready || !view.PasswordConfigured || view.Password != "" {
		t.Fatalf("fallback回显错误 %+v %v", view, e)
	}
	input := AuthEmailSettingsInput{AuthEmailSettings: AuthEmailSettings{Enabled: true, Host: fallback.Host, Port: 465, Username: "new-sender", From: fallback.From}}
	if _, e = svc.Save(ctx, input, fallback, 1); e != nil {
		t.Fatal(e)
	}
	var row model.SystemSetting
	if e = db.Where("key = ?", SettingKeyAuthEmail).First(&row).Error; e != nil {
		t.Fatal(e)
	}
	if strings.Contains(row.Value, "fallback-secret") || !strings.Contains(row.Value, "enc:v1:") {
		t.Fatal("SMTP密码未加密")
	}
	current, e := svc.Current(ctx, fallback)
	if e != nil || current.Password != fallback.Password || current.Username != "new-sender" {
		t.Fatalf("留空未沿用密码 %+v %v", current, e)
	}
	other := NewEmailSettings(NewSettingService(db))
	other.SetSecretKey([]byte(strings.Repeat("k", 32)))
	auth := NewAuth(db, nil)
	auth.SetSMTP(fallback)
	auth.SetEmailSettings(other)
	if !auth.EmailEnabledContext(ctx) {
		t.Fatal("保存后未启用")
	}
	input.Enabled = false
	if _, e = svc.Save(ctx, input, fallback, 1); e != nil {
		t.Fatal(e)
	}
	if auth.EmailEnabledContext(ctx) {
		t.Fatal("另一实例未立即关闭，或错误回退到启动配置")
	}
	view, _ = svc.View(ctx, fallback)
	b, _ := json.Marshal(view)
	if strings.Contains(string(b), "fallback-secret") || strings.Contains(string(b), "enc:v1:") {
		t.Fatal("后台响应泄漏密码")
	}
	input.ClearPassword = true
	view, e = svc.Save(ctx, input, fallback, 1)
	if e != nil || view.PasswordConfigured {
		t.Fatalf("清除失败 %+v %v", view, e)
	}
	input.Enabled = true
	input.ClearPassword = false
	if _, e = svc.Save(ctx, input, fallback, 1); e == nil {
		t.Fatal("无密码允许开启注册")
	}
	input.Password = "replacement-secret"
	if _, e = svc.Save(ctx, input, fallback, 1); e != nil {
		t.Fatal(e)
	}
	if !auth.EmailEnabledContext(ctx) {
		t.Fatal("新密码保存后未立即启用")
	}
}

func TestEmailSettingsValidationAndRepair(t *testing.T) {
	db := newSchemaDB(t, "email_settings_validation", &model.SystemSetting{})
	ctx := context.Background()
	svc := NewEmailSettings(NewSettingService(db))
	svc.SetSecretKey([]byte(strings.Repeat("k", 32)))
	base := AuthEmailSettingsInput{AuthEmailSettings: AuthEmailSettings{Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender", From: "sender@example.com", Password: "password"}}
	for _, change := range []func(*AuthEmailSettingsInput){func(c *AuthEmailSettingsInput) { c.Host = "https://smtp.example.com" }, func(c *AuthEmailSettingsInput) { c.Port = 587 }, func(c *AuthEmailSettingsInput) { c.From = "bad" }, func(c *AuthEmailSettingsInput) { c.Username = "" }} {
		c := base
		change(&c)
		if _, e := svc.Save(ctx, c, mailcode.Config{}, 1); e == nil {
			t.Fatal("接受无效SMTP配置")
		}
	}
	if _, e := svc.Save(ctx, base, mailcode.Config{}, 1); e != nil {
		t.Fatal(e)
	}
	other := NewEmailSettings(NewSettingService(db))
	other.SetSecretKey([]byte(strings.Repeat("z", 32)))
	view, e := other.View(ctx, mailcode.Config{})
	if e != nil || view.Ready || view.Problem == "" {
		t.Fatalf("损坏密码不能回显修复 %+v %v", view, e)
	}
	if _, e := other.Current(ctx, mailcode.Config{}); e == nil {
		t.Fatal("错误密钥仍启用")
	}
	base.Password = "new-password"
	if _, e := other.Save(ctx, base, mailcode.Config{}, 1); e != nil {
		t.Fatalf("不能重新填写修复: %v", e)
	}
}
