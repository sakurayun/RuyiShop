package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/dypns"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestNormalizeMainlandPhone(t *testing.T) {
	ok, err := NormalizeMainlandPhone("  +86 138-0013-8000 ")
	if err != nil || ok != "13800138000" {
		t.Fatalf("got %q err=%v", ok, err)
	}
	ok, err = NormalizeMainlandPhone("8613800138000")
	if err != nil || ok != "13800138000" {
		t.Fatalf("86 prefix: got %q err=%v", ok, err)
	}
	if _, err := NormalizeMainlandPhone("123"); !errors.Is(err, ErrSMSPhoneInvalid) {
		t.Fatalf("err=%v", err)
	}
}

func TestSmsTemplateScenes(t *testing.T) {
	cfg := defaultAuthSMSSettings()
	if tpl, err := cfg.template(SMSSceneLogin); err != nil || tpl != "100001" {
		t.Fatalf("login tpl=%s err=%v", tpl, err)
	}
	if _, err := cfg.template("nope"); !errors.Is(err, ErrSMSSceneInvalid) {
		t.Fatalf("err=%v", err)
	}
	// 后台覆盖的模板优先，未知场景的覆盖项被丢弃。
	cfg.Templates = map[string]string{SMSSceneLogin: " SMS_1 ", "nope": "x"}
	cfg.applyDefaults()
	if tpl, _ := cfg.template(SMSSceneLogin); tpl != "SMS_1" {
		t.Fatalf("override tpl=%s", tpl)
	}
	if _, ok := cfg.Templates["nope"]; ok {
		t.Fatal("unknown scene override kept")
	}
}

func newSMSTestAuth(t *testing.T) (*AuthService, *dypns.Fake) {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	admin := db
	schema := fmt.Sprintf("sms_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err = gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if conn, err := db.DB(); err == nil {
			conn.Close()
		}
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if conn, err := admin.DB(); err == nil {
			conn.Close()
		}
	})
	protection, err := model.NewPhoneProtection(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Use(protection); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.ProductCategory{}, &model.Product{}, &model.ProductAppLicense{}, &model.SMSDailyCount{}, &model.SystemSetting{},
		&model.Role{}, &model.Notification{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	fake := dypns.NewFake()
	svc := NewAuth(db, jwt.New(config.JWT{Secret: "sms-test-secret-at-least-32-chars!!", AccessTTLMin: 15, RefreshTTLHour: 24}))
	svc.SetSMS(fake)
	// 每个测试独立计数，免得输错验证码 / 密码的次数在测试之间串起来。
	svc.SetAttemptStore(newMemoryAttempts())
	return svc, fake
}

func TestLoginBySMSCreatesThenReuses(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138801"
	fake.Plant(phone, SMSSceneLogin, "654321")

	u1, pair, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "654321"})
	if err != nil {
		t.Fatal(err)
	}
	if u1.Phone == nil || *u1.Phone != phone {
		t.Fatalf("phone=%v", u1.Phone)
	}
	var stored model.User
	if err := svc.db.Select("id", "password_set", "phone").First(&stored, u1.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.PasswordSet {
		t.Fatal("new sms user must not have password_set")
	}
	if pair.AccessToken == "" {
		t.Fatal("missing token")
	}

	fake.Plant(phone, SMSSceneLogin, "654321")
	u2, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "654321"})
	if err != nil {
		t.Fatal(err)
	}
	if u2.ID != u1.ID {
		t.Fatalf("expected same user %d vs %d", u1.ID, u2.ID)
	}
}

func TestLoginBySMSDoesNotGrantSuperAdmin(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	granted := false
	svc.SetBootstrapFirstUser(func(tx *gorm.DB, userID uint) error {
		granted = true
		return nil
	})
	phone := "13800138802"
	fake.Plant(phone, SMSSceneLogin, "111111")
	if _, _, err := svc.LoginBySMS(context.Background(), SMSLoginInput{Phone: phone, Code: "111111"}); err != nil {
		t.Fatal(err)
	}
	if granted {
		t.Fatal("sms login must not bootstrap super-admin")
	}
}

func TestBindPhoneConflict(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	a := "13800138803"
	b := "13800138804"
	fake.Plant(a, SMSSceneLogin, "111111")
	ua, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: a, Code: "111111"})
	if err != nil {
		t.Fatal(err)
	}
	hp, err := hash.Password("pwd-user-sms-1")
	if err != nil {
		t.Fatal(err)
	}
	svc.db.Exec("DELETE FROM users WHERE username = ?", "pwd-user-sms")
	other := &model.User{Username: "pwd-user-sms", PasswordHash: hp, PasswordSet: true, Status: model.UserStatusActive}
	if err := svc.db.Omit("Email").Create(other).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { svc.db.Exec("DELETE FROM users WHERE id = ?", other.ID) })
	fake.Plant(b, SMSSceneBind, "222222")
	if _, err := svc.BindPhone(ctx, other.ID, PhoneChangeInput{Phone: b, Code: "222222", Password: "pwd-user-sms-1"}); err != nil {
		t.Fatal(err)
	}
	fake.Plant(b, SMSSceneRebind, "333333")
	fake.Plant(a, SMSSceneRebindOld, "444444")
	if _, err := svc.RebindPhone(ctx, ua.ID, PhoneChangeInput{Phone: b, Code: "333333", OldCode: "444444"}); !errors.Is(err, ErrSMSPhoneTaken) {
		t.Fatalf("err=%v", err)
	}
}

func TestResetPasswordDoesNotEnumerate(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	err := svc.ResetPasswordBySMS(context.Background(), SMSResetInput{
		Phone: "13800138809", Code: "000000", NewPassword: "abcdef",
	})
	if !errors.Is(err, ErrSMSResetGeneric) {
		t.Fatalf("err=%v", err)
	}
	if fake.SendCount() != 0 {
		t.Fatal("reset check on unknown phone should not send")
	}
}

func TestSendPublicResetSkipsUnknown(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	if err := svc.SendPublicSMS(context.Background(), SMSSendPublicInput{Phone: "13800138808", Scene: SMSSceneReset}); err != nil {
		t.Fatal(err)
	}
	if fake.SendCount() != 0 {
		t.Fatalf("must not send reset to unbound phone, sends=%d", fake.SendCount())
	}
}

func TestSendPublicSMSUnconfiguredSameError(t *testing.T) {
	svc := NewAuth(nil, jwt.New(config.JWT{Secret: "sms-test-secret-at-least-32-chars!!", AccessTTLMin: 15, RefreshTTLHour: 24}))
	svc.SetSMS(dypns.New(config.Dypns{}))
	for _, scene := range []string{SMSSceneLogin, SMSSceneReset} {
		err := svc.SendPublicSMS(context.Background(), SMSSendPublicInput{Phone: "13800138800", Scene: scene})
		if !errors.Is(err, ErrSMSNotConfigured) {
			t.Fatalf("scene=%s err=%v", scene, err)
		}
	}
}

type stubSMSClient struct {
	sendErr error
	sends   int
}

func (s *stubSMSClient) Configured() bool { return true }
func (s *stubSMSClient) Send(context.Context, string, string, string) error {
	s.sends++
	return s.sendErr
}
func (s *stubSMSClient) Check(context.Context, string, string, string) (bool, error) {
	return false, nil
}

func TestSendPublicResetSendErrorDoesNotEnumerate(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138811"
	hp, err := randomUnusablePasswordHash()
	if err != nil {
		t.Fatal(err)
	}
	u := &model.User{Username: phone, Phone: &phone, PasswordHash: hp, PasswordSet: false, Status: model.UserStatusActive}
	if err := svc.db.Omit("Email").Create(u).Error; err != nil {
		t.Fatal(err)
	}
	stub := &stubSMSClient{sendErr: errors.New("aliyun down")}
	svc.SetSMS(stub)
	if err := svc.SendPublicSMS(ctx, SMSSendPublicInput{Phone: phone, Scene: SMSSceneReset}); err != nil {
		t.Fatalf("bound reset send must look like success, err=%v", err)
	}
	if stub.sends != 1 {
		t.Fatalf("sends=%d", stub.sends)
	}
	if err := svc.SendPublicSMS(ctx, SMSSendPublicInput{Phone: "13800138812", Scene: SMSSceneReset}); err != nil {
		t.Fatalf("unbound reset send must look like success, err=%v", err)
	}
	if stub.sends != 1 {
		t.Fatalf("must not send to unbound, sends=%d", stub.sends)
	}
}

func TestLoginRejectsOtherSceneCode(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138813"
	fake.Plant(phone, SMSSceneBind, "111111")
	if _, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "111111"}); !errors.Is(err, ErrSMSLoginGeneric) {
		t.Fatalf("err=%v", err)
	}
	fake.Plant(phone, SMSSceneLogin, "111111")
	err := svc.ResetPasswordBySMS(ctx, SMSResetInput{Phone: phone, Code: "111111", NewPassword: "abcdef"})
	if !errors.Is(err, ErrSMSResetGeneric) {
		t.Fatalf("err=%v", err)
	}
}

func TestDisabledUserSmsLoginAndReset(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138814"
	fake.Plant(phone, SMSSceneLogin, "111111")
	u, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "111111"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.db.Model(u).Update("status", model.UserStatusDisabled).Error; err != nil {
		t.Fatal(err)
	}
	fake.Plant(phone, SMSSceneLogin, "222222")
	if _, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "222222"}); !errors.Is(err, ErrSMSUserDisabled) {
		t.Fatalf("login err=%v", err)
	}
	sends := fake.SendCount()
	if err := svc.SendPublicSMS(ctx, SMSSendPublicInput{Phone: phone, Scene: SMSSceneReset}); err != nil {
		t.Fatal(err)
	}
	if fake.SendCount() != sends {
		t.Fatal("reset must not send to disabled account")
	}
	fake.Plant(phone, SMSSceneReset, "333333")
	if err := svc.ResetPasswordBySMS(ctx, SMSResetInput{Phone: phone, Code: "333333", NewPassword: "abcdef"}); !errors.Is(err, ErrSMSUserDisabled) {
		t.Fatalf("reset err=%v", err)
	}
}

func TestUnbindThenSmsCreatesNewUser(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138815"
	fake.Plant(phone, SMSSceneLogin, "111111")
	u1, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "111111"})
	if err != nil {
		t.Fatal(err)
	}
	fake.Plant(phone, SMSSceneUnbind, "222222")
	u2, err := svc.UnbindPhone(ctx, u1.ID, "222222")
	if err != nil {
		t.Fatal(err)
	}
	if u2.Phone != nil && *u2.Phone != "" {
		t.Fatalf("phone still bound: %v", u2.Phone)
	}
	fake.Plant(phone, SMSSceneLogin, "333333")
	u3, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "333333"})
	if err != nil {
		t.Fatal(err)
	}
	if u3.ID == u1.ID {
		t.Fatal("unbound number must open a new account")
	}
}

func TestTwoSmsUsersHaveDistinctIDs(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	a, b := "13800138816", "13800138817"
	fake.Plant(a, SMSSceneLogin, "111111")
	fake.Plant(b, SMSSceneLogin, "222222")
	ua, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: a, Code: "111111"})
	if err != nil {
		t.Fatal(err)
	}
	ub, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: b, Code: "222222"})
	if err != nil {
		t.Fatal(err)
	}
	if ua.ID == ub.ID {
		t.Fatal("two phones must not share a user")
	}
}

func TestResetPasswordIncrementsTokenVersion(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138818"
	fake.Plant(phone, SMSSceneLogin, "111111")
	u, _, err := svc.LoginBySMS(ctx, SMSLoginInput{Phone: phone, Code: "111111"})
	if err != nil {
		t.Fatal(err)
	}
	fake.Plant(phone, SMSSceneReset, "222222")
	if err := svc.ResetPasswordBySMS(ctx, SMSResetInput{Phone: phone, Code: "222222", NewPassword: "newpass1"}); err != nil {
		t.Fatal(err)
	}
	var again model.User
	if err := svc.db.First(&again, u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if again.TokenVersion != u.TokenVersion+1 {
		t.Fatalf("token_version=%d want %d", again.TokenVersion, u.TokenVersion+1)
	}
	if !again.PasswordSet {
		t.Fatal("password_set must be true after reset")
	}
}
