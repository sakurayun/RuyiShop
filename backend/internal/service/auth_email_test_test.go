package service

import (
	"context"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/mailcode"
)

func TestSMTPDraftValidation(t *testing.T) {
	s := &AuthService{emailSettings: NewEmailSettings(nil)}
	in := EmailTestInput{AuthEmailSettingsInput: AuthEmailSettingsInput{AuthEmailSettings: AuthEmailSettings{
		Host: "smtp.example.com", Port: 465, Username: "sender", Password: "draft-secret", From: "sender@example.com",
	}}, Recipient: "recipient@example.com"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.TestEmailSettings(ctx, in); err == nil || !strings.Contains(err.Error(), "连接 SMTP") {
		t.Fatalf("关闭注册仍应测试草稿，取消连接应返回阶段原因：%v", err)
	}
	in.Recipient = "invalid"
	if err := s.TestEmailSettings(ctx, in); err != mailcode.ErrAddress {
		t.Fatalf("无效收件邮箱：%v", err)
	}
	in.Recipient = "recipient@example.com"
	in.ClearPassword = true
	if err := s.TestEmailSettings(ctx, in); err == nil || !strings.Contains(err.Error(), "完整配置") {
		t.Fatalf("清除密码不应回填：%v", err)
	}
}

func TestSMTPDraftPreservesStoredSettings(t *testing.T) {
	db := newSchemaDB(t, "email_test_draft", &model.SystemSetting{})
	svc := NewEmailSettings(NewSettingService(db))
	svc.SetSecretKey([]byte(strings.Repeat("k", 32)))
	fallback := mailcode.Config{Host: "smtp.example.com", Port: 465, Username: "sender", Password: "saved-secret", From: "sender@example.com"}
	in := AuthEmailSettingsInput{AuthEmailSettings: AuthEmailSettings{Host: fallback.Host, Port: 465, Username: fallback.Username, From: fallback.From}}
	ctx := context.Background()
	if _, err := svc.Save(ctx, in, fallback, 1); err != nil {
		t.Fatal(err)
	}
	var before model.SystemSetting
	db.Where("key = ?", SettingKeyAuthEmail).First(&before)
	in.Host = "draft.example.com"
	prepared, err := svc.prepare(ctx, in, fallback)
	if err != nil || prepared.Password != "saved-secret" || prepared.Host != in.Host {
		t.Fatalf("草稿密码回填失败：%+v %v", prepared, err)
	}
	auth := &AuthService{emailSettings: svc, emailSMTP: fallback}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if auth.TestEmailSettings(cancelled, EmailTestInput{AuthEmailSettingsInput: in, Recipient: "recipient@example.com"}) == nil {
		t.Fatal("取消请求不应成功")
	}
	var after model.SystemSetting
	db.Where("key = ?", SettingKeyAuthEmail).First(&after)
	if before.Value != after.Value || !before.UpdatedAt.Equal(after.UpdatedAt) {
		t.Fatal("测试修改了配置")
	}
}
