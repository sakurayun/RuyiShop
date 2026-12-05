package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/aliyuncaptcha"
)

func testSMSSettings() *SMSSettingsService {
	s := NewSMSSettings(nil, config.Dypns{})
	s.SetSecretKey([]byte(strings.Repeat("k", 32)))
	return s
}

func TestSMSSettingsSecretRoundTrip(t *testing.T) {
	s := testSMSSettings()
	enc, err := s.encrypt("my-secret")
	if err != nil || !strings.HasPrefix(enc, secretPrefix) || strings.Contains(enc, "my-secret") {
		t.Fatalf("enc=%q err=%v", enc, err)
	}
	if plain, err := s.decrypt(enc); err != nil || plain != "my-secret" {
		t.Fatalf("plain=%q err=%v", plain, err)
	}
	// 换了密钥（如更换 jwt.secret）必须解不开，而不是返回乱码。
	other := testSMSSettings()
	other.SetSecretKey([]byte(strings.Repeat("x", 32)))
	if _, err := other.decrypt(enc); err == nil {
		t.Fatal("decrypt with wrong key succeeded")
	}
	// 没有密钥时拒绝保存明文。
	if _, err := NewSMSSettings(nil, config.Dypns{}).encrypt("x"); err == nil {
		t.Fatal("encrypt without key succeeded")
	}
}

func TestSMSCredentialFallback(t *testing.T) {
	yaml := config.Dypns{SignName: "YAML签名", AccessKeyID: "yaml-id", AccessKeySecret: "yaml-secret"}
	cfg := defaultAuthSMSSettings()
	// 后台没填 AccessKey：回落 config.yaml；后台填的签名仍覆盖。
	cfg.SignName = "后台签名"
	got := cfg.smsCredentials(yaml)
	if got.AccessKeyID != "yaml-id" || got.SignName != "后台签名" {
		t.Fatalf("fallback got %+v", got)
	}
	// 后台填了 AccessKey：用后台的；签名没填回落 yaml。
	cfg = defaultAuthSMSSettings()
	cfg.AccessKeyID, cfg.AccessKeySecret = "db-id", "db-secret"
	got = cfg.smsCredentials(yaml)
	if got.AccessKeyID != "db-id" || got.AccessKeySecret != "db-secret" || got.SignName != "YAML签名" {
		t.Fatalf("settings got %+v", got)
	}
	// 人机验证没单独填 AccessKey 时复用短信的。
	cfg.Captcha = AuthCaptchaSettings{Enabled: true, SceneID: "scene", Prefix: "p"}
	cc := cfg.captchaCredentials(got)
	if cc.AccessKeyID != "db-id" || cc.SceneID != "scene" {
		t.Fatalf("captcha creds %+v", cc)
	}
	if p := captchaProblem(cfg.Captcha, cc); p != "" {
		t.Fatalf("complete captcha reported problem: %s", p)
	}
	if p := captchaProblem(AuthCaptchaSettings{Prefix: "p"}, cc); p == "" {
		t.Fatal("missing scene id not reported")
	}
}

func TestSMSQuotaDayBoundary(t *testing.T) {
	// 北京时间 23:59:30 = UTC 15:59:30；距次日 0 点 30 秒。
	now := time.Date(2026, 9, 26, 15, 59, 30, 0, time.UTC)
	if d := smsQuotaDay(now); d != "2026-09-26" {
		t.Fatalf("day=%s", d)
	}
	if s := secondsUntilNextDay(now); s < 30 || s > 31 {
		t.Fatalf("secs=%d", s)
	}
	// UTC 16:00 已是北京时间次日。
	if d := smsQuotaDay(now.Add(30 * time.Second)); d != "2026-09-27" {
		t.Fatalf("next day=%s", d)
	}
}

func TestSMSCaptchaGate(t *testing.T) {
	if logger.L == nil {
		logger.Init("dev")
	}
	svc := &AuthService{}
	ctx := context.Background()
	rt := &smsRuntime{captcha: aliyuncaptcha.Fake{}}
	if err := svc.verifyCaptcha(ctx, rt, ""); !errors.Is(err, ErrSMSCaptcha) {
		t.Fatalf("missing param err=%v", err)
	}
	if err := svc.verifyCaptcha(ctx, rt, "bot"); !errors.Is(err, ErrSMSCaptcha) {
		t.Fatalf("rejected err=%v", err)
	}
	if err := svc.verifyCaptcha(ctx, rt, "pass"); err != nil {
		t.Fatalf("pass err=%v", err)
	}
	// 阿里云服务不可用：按文档容灾放行。
	if err := svc.verifyCaptcha(ctx, rt, "down"); err != nil {
		t.Fatalf("degraded err=%v", err)
	}
	// 开启了但配置有误：一律拒绝，不能裸奔。
	if err := svc.verifyCaptcha(ctx, &smsRuntime{captchaErr: errors.New("bad")}, "pass"); !errors.Is(err, ErrSMSCaptcha) {
		t.Fatalf("misconfigured err=%v", err)
	}
	// 未开启：放行。
	if err := svc.verifyCaptcha(ctx, &smsRuntime{}, ""); err != nil {
		t.Fatalf("disabled err=%v", err)
	}
}

// 以下需要 Postgres（POSTGRES_TEST_DSN）。

func TestSMSDailyLimit(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138820"
	for i := 0; i < SMSDailyLimit; i++ {
		if err := svc.takeSMSDailyQuota(ctx, phone); err != nil {
			t.Fatalf("send %d: %v", i+1, err)
		}
	}
	err := svc.takeSMSDailyQuota(ctx, phone)
	var rl *SMSRateLimitError
	if !errors.As(err, &rl) || rl.RetryAfter <= 0 {
		t.Fatalf("6th send should be limited, err=%v", err)
	}
	// 归还一条后可以再发一条。
	svc.releaseSMSDailyQuota(ctx, phone)
	if err := svc.takeSMSDailyQuota(ctx, phone); err != nil {
		t.Fatalf("after release: %v", err)
	}
}

func TestSendPublicSMSCaptchaBeforeQuota(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	svc.SetCaptcha(aliyuncaptcha.Fake{})
	ctx := context.Background()
	phone := "13800138821"
	for i := 0; i < SMSDailyLimit+2; i++ {
		if err := svc.SendPublicSMS(ctx, SMSSendPublicInput{Phone: phone, Scene: SMSSceneLogin, CaptchaVerifyParam: "bot"}); !errors.Is(err, ErrSMSCaptcha) {
			t.Fatalf("err=%v", err)
		}
	}
	if fake.SendCount() != 0 {
		t.Fatal("captcha failure must not send")
	}
	var n int64
	digest, err := model.PhoneDigest(svc.db, phone)
	if err != nil {
		t.Fatal(err)
	}
	svc.db.Table("sms_daily_counts").Where("phone = ?", digest).Count(&n)
	if n != 0 {
		t.Fatal("captcha failure must not consume daily quota")
	}
}

func TestSMSRegisterDisabled(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	settings := NewSMSSettings(NewSettingService(svc.db), config.Dypns{})
	settings.SetSecretKey([]byte(strings.Repeat("k", 32)))
	ctx := context.Background()
	in := SMSSettingsInput{PhoneLoginEnabled: true, PhoneRegisterEnabled: false}
	super := mkSMSSuperAdmin(t, svc)
	if _, err := settings.Update(ctx, in, super.ID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.db.Exec("DELETE FROM system_settings WHERE key = ?", SettingKeyAuthSMS) })
	cfg, err := settings.Load(ctx)
	if err != nil || cfg.PhoneRegisterEnabled {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
	phone := "13800138822"
	if _, err := svc.findOrCreateByPhone(phone, false); !errors.Is(err, ErrSMSLoginGeneric) {
		t.Fatalf("unregistered phone must not be created, err=%v", err)
	}
}

// mkSMSSuperAdmin 建一个持有 super-admin 角色的测试账号。
func mkSMSSuperAdmin(t *testing.T, svc *AuthService) model.User {
	t.Helper()
	role := model.Role{Code: model.RoleSuperAdmin, Name: "超级管理员", Sensitive: true}
	if err := svc.db.Where("code = ?", model.RoleSuperAdmin).FirstOrCreate(&role).Error; err != nil {
		t.Fatal(err)
	}
	u := mkPhoneUser(t, svc, "sms-super", "", "")
	if err := svc.db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", u.ID, role.ID).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.db.Exec("DELETE FROM user_roles WHERE user_id = ?", u.ID) })
	return u
}

// NV-08：短信服务商与登录开关只有超管本人能改；非超管、超管授权出去的令牌（委托请求）都被拒，库里不写任何东西。
func TestSMSSettingsUpdateSuperAdminOnly(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	settings := NewSMSSettings(NewSettingService(svc.db), config.Dypns{})
	settings.SetSecretKey([]byte(strings.Repeat("k", 32)))
	ctx := context.Background()
	svc.db.Exec("DELETE FROM system_settings WHERE key = ?", SettingKeyAuthSMS)
	t.Cleanup(func() { svc.db.Exec("DELETE FROM system_settings WHERE key = ?", SettingKeyAuthSMS) })
	super := mkSMSSuperAdmin(t, svc)
	admin := mkPhoneUser(t, svc, "sms-admin", "", "")
	in := SMSSettingsInput{PhoneLoginEnabled: false, AccessKeyID: "dummy-id", AccessKeySecret: "dummy-secret"}

	for _, c := range []struct {
		name string
		ctx  context.Context
		uid  uint
	}{
		{"non-super admin", ctx, admin.ID},
		{"anonymous", ctx, 0},
		{"delegated super-admin token", WithDelegated(ctx), super.ID},
	} {
		if _, err := settings.Update(c.ctx, in, c.uid); !errors.Is(err, ErrSMSSettingsSuperOnly) {
			t.Fatalf("%s: err=%v", c.name, err)
		}
		var n int64
		svc.db.Model(&model.SystemSetting{}).Where("key = ?", SettingKeyAuthSMS).Count(&n)
		if n != 0 {
			t.Fatalf("%s: auth.sms must not be written", c.name)
		}
	}
	v, err := settings.Update(ctx, in, super.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.PhoneLoginEnabled {
		t.Fatalf("super-admin update not applied: %+v", v)
	}
}
