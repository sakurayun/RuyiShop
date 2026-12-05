package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/dypns"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/pkg/jwt"
)

// 防爆破、完善资料改密漏洞、改密后应用下线。需要 POSTGRES_TEST_DSN。

func TestValidateNewPassword(t *testing.T) {
	for _, tc := range []struct {
		pw   string
		want error
	}{
		{"12345", ErrPasswordLength},
		{"123456", nil},
		{strings.Repeat("a", 64), nil},
		{strings.Repeat("a", 65), ErrPasswordLength},
		// 24 个汉字 = 72 字节，正好到 bcrypt 上限；25 个就超了。
		{strings.Repeat("密", 24), nil},
		{strings.Repeat("密", 25), ErrPasswordBytes},
	} {
		if err := ValidateNewPassword(tc.pw); !errors.Is(err, tc.want) {
			t.Fatalf("len=%d: err=%v want %v", len(tc.pw), err, tc.want)
		}
	}
}

func TestMemoryAttemptsWindow(t *testing.T) {
	m := newMemoryAttempts()
	ctx := context.Background()
	if n := m.Fail(ctx, "k", 50*time.Millisecond); n != 1 {
		t.Fatalf("n=%d", n)
	}
	m.Fail(ctx, "k", 50*time.Millisecond)
	if n, left := m.Failures(ctx, "k"); n != 2 || left <= 0 {
		t.Fatalf("n=%d left=%v", n, left)
	}
	time.Sleep(70 * time.Millisecond)
	if n, _ := m.Failures(ctx, "k"); n != 0 {
		t.Fatalf("window should have expired, n=%d", n)
	}
}

func seedPasswordUser(t *testing.T, svc *AuthService, username, phone, password string) model.User {
	t.Helper()
	hp, err := hash.Password(password)
	if err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: username, PasswordHash: hp, PasswordSet: true, Nickname: "测试", Status: model.UserStatusActive}
	if phone != "" {
		u.Phone = &phone
	}
	if err := svc.db.Omit("Email").Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPasswordLoginLocksAfterFailures(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	ctx := context.Background()
	seedPasswordUser(t, svc, "13800guard1", "13800138901", "rightpass")

	for i := 1; i < passwordMaxFailures; i++ {
		if _, err := svc.AuthenticatePassword(ctx, "13800guard1", "wrong", false); !errors.Is(err, ErrLoginInvalid) {
			t.Fatalf("failure %d: %v", i, err)
		}
	}
	var locked *LoginLockedError
	if _, err := svc.AuthenticatePassword(ctx, "13800guard1", "wrong", false); !errors.As(err, &locked) || locked.RetryAfter <= 0 {
		t.Fatalf("5th failure must lock: %v", err)
	}
	// 锁定期内正确密码也进不来。
	if _, err := svc.AuthenticatePassword(ctx, "13800guard1", "rightpass", false); !errors.Is(err, ErrLoginLocked) {
		t.Fatalf("locked account accepted a password: %v", err)
	}
	// 网页登录走同一套。
	if _, _, err := svc.Login(LoginInput{Username: "13800guard1", Password: "rightpass"}); !errors.Is(err, ErrLoginLocked) {
		t.Fatalf("web login bypassed the lock: %v", err)
	}
	svc.attempts().Clear(ctx, "pwd:name:13800guard1")
	if _, err := svc.AuthenticatePassword(ctx, "13800guard1", "rightpass", false); err != nil {
		t.Fatalf("after unlock: %v", err)
	}
}

func TestPasswordLoginUnknownAccountLooksTheSame(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	ctx := context.Background()
	for i := 1; i < passwordMaxFailures; i++ {
		if _, err := svc.AuthenticatePassword(ctx, "13800nobody", "x", false); !errors.Is(err, ErrLoginInvalid) {
			t.Fatalf("unknown account failure %d: %v", i, err)
		}
	}
	if _, err := svc.AuthenticatePassword(ctx, "13800nobody", "x", false); !errors.Is(err, ErrLoginLocked) {
		t.Fatalf("unknown account must lock like a real one: %v", err)
	}
}

func TestPasswordLoginByPhoneOnlyWhenAllowed(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	ctx := context.Background()
	u := seedPasswordUser(t, svc, "13800guard2", "13800138902", "rightpass")
	got, err := svc.AuthenticatePassword(ctx, "+86 138-0013-8902", "rightpass", true)
	if err != nil || got.ID != u.ID {
		t.Fatalf("phone login: user=%v err=%v", got, err)
	}
	if _, err := svc.AuthenticatePassword(ctx, "13800138902", "rightpass", false); !errors.Is(err, ErrLoginInvalid) {
		t.Fatalf("web login must not accept a phone number: %v", err)
	}
}

func TestPasswordLoginDisabledOnlyWithRightPassword(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	ctx := context.Background()
	u := seedPasswordUser(t, svc, "13800guard3", "", "rightpass")
	if err := svc.db.Model(&u).Update("status", model.UserStatusDisabled).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AuthenticatePassword(ctx, "13800guard3", "wrong", false); !errors.Is(err, ErrLoginInvalid) {
		t.Fatalf("wrong password on disabled account leaked status: %v", err)
	}
	if _, err := svc.AuthenticatePassword(ctx, "13800guard3", "rightpass", false); !errors.Is(err, ErrLoginDisabled) {
		t.Fatalf("disabled: %v", err)
	}
}

func TestSMSCodeLocksUntilResent(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	phone := "13800138903"
	fake.Plant(phone, SMSSceneLogin, "123456")
	for i := 0; i < smsCheckMaxFailures; i++ {
		if _, err := svc.AuthenticateSMS(ctx, phone, "999999"); !errors.Is(err, ErrSMSLoginGeneric) {
			t.Fatalf("wrong code %d: %v", i, err)
		}
	}
	if _, err := svc.AuthenticateSMS(ctx, phone, "123456"); !errors.Is(err, ErrSMSCodeLocked) {
		t.Fatalf("right code after 5 failures must be locked: %v", err)
	}
	// 别的场景互不影响。
	fake.Plant(phone, SMSSceneReset, "654321")
	if err := svc.ResetPasswordBySMS(ctx, SMSResetInput{Phone: phone, Code: "000000", NewPassword: "newpass1"}); !errors.Is(err, ErrSMSResetGeneric) {
		t.Fatalf("reset scene: %v", err)
	}
	// 重新发码解锁。
	if err := svc.SendPublicSMS(ctx, SMSSendPublicInput{Phone: phone, Scene: SMSSceneLogin}); err != nil {
		t.Fatal(err)
	}
	fake.Plant(phone, SMSSceneLogin, "123456")
	if _, err := svc.AuthenticateSMS(ctx, phone, "123456"); err != nil {
		t.Fatalf("after resend: %v", err)
	}
}

func TestCompleteProfileRejectsPasswordOverwrite(t *testing.T) {
	svc, _ := newSMSTestAuth(t)
	ctx := context.Background()
	svc.db.Exec("DELETE FROM users WHERE username = 'guard_four'")
	u := seedPasswordUser(t, svc, "13800guard4", "", "oldpass1")
	if err := svc.db.Model(&u).Update("nickname", "").Error; err != nil {
		t.Fatal(err)
	}
	in := ProfileSetupInput{Username: "guard_four", Nickname: "四号", Password: "hijacked"}
	if _, err := svc.CompleteProfile(ctx, u.ID, in, ProfileAuth{}); !errors.Is(err, ErrPasswordAlreadySet) {
		t.Fatalf("setup overwrote an existing password: %v", err)
	}
	in.Password = ""
	if _, err := svc.CompleteProfile(ctx, u.ID, in, ProfileAuth{}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AuthenticatePassword(ctx, "guard_four", "oldpass1", false); err != nil {
		t.Fatalf("old password must still work: %v", err)
	}
	svc.db.Exec("DELETE FROM users WHERE username = 'guard_four'")
}

func TestCompleteProfileViaOAuth(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	if err := svc.db.AutoMigrate(&model.OAuthSession{}, &model.File{}); err != nil {
		t.Fatal(err)
	}
	phone := "13800138904"
	fake.Plant(phone, SMSSceneLogin, "111111")
	u, err := svc.AuthenticateSMS(ctx, phone, "111111")
	if err != nil {
		t.Fatal(err)
	}
	sess := model.OAuthSession{ClientID: VtubeDeckOAuthClientID, UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)}
	if err := svc.db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	other := model.File{PublicID: "guardfileother000000000000000001", SceneCode: "avatar", StorageKey: "k1", Filename: "a.png", Mime: "image/png", OwnerID: u.ID + 100000}
	mine := model.File{PublicID: "guardfilemine0000000000000000001", SceneCode: "avatar", StorageKey: "k2", Filename: "b.png", Mime: "image/png", OwnerID: u.ID}
	svc.db.Where("public_id IN ?", []string{other.PublicID, mine.PublicID}).Delete(&model.File{})
	if err := svc.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.db.Create(&mine).Error; err != nil {
		t.Fatal(err)
	}
	defer svc.db.Where("public_id IN ?", []string{other.PublicID, mine.PublicID}).Delete(&model.File{})
	defer svc.db.Delete(&sess)

	in := ProfileSetupInput{Username: "guard_five", Nickname: "五号", Password: "newpass1"}
	if _, err := svc.CompleteProfile(ctx, u.ID, in, ProfileAuth{ViaOAuth: true, ClientID: VtubeDeckOAuthClientID}); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("no session: %v", err)
	}
	auth := ProfileAuth{ViaOAuth: true, SessionID: sess.ID, ClientID: VtubeDeckOAuthClientID}
	in.Avatar = "https://evil.example/pixel.png"
	if _, err := svc.CompleteProfile(ctx, u.ID, in, auth); !errors.Is(err, ErrAvatarInvalid) {
		t.Fatalf("external avatar via oauth: %v", err)
	}
	in.Avatar = "/api/v1/files/" + other.PublicID
	if _, err := svc.CompleteProfile(ctx, u.ID, in, auth); !errors.Is(err, ErrAvatarInvalid) {
		t.Fatalf("someone else's avatar via oauth: %v", err)
	}
	in.Avatar = "/api/v1/files/" + mine.PublicID
	done, err := svc.CompleteProfile(ctx, u.ID, in, auth)
	if err != nil {
		t.Fatal(err)
	}
	if done.Username != "guard_five" || done.Avatar != in.Avatar || !done.PasswordSet {
		t.Fatalf("setup result %+v", done)
	}
	// 应用只能完善一次：之后用户名只读。
	in.Username, in.Password = "guard_renamed", ""
	if _, err := svc.CompleteProfile(ctx, u.ID, in, auth); !errors.Is(err, ErrProfileAlreadyDone) {
		t.Fatalf("second setup via oauth: %v", err)
	}
	// 资料接口同样只认本人头像。
	ext := "https://evil.example/pixel.png"
	if _, err := svc.UpdateProfile(u.ID, UpdateProfileInput{Avatar: &ext}, auth); !errors.Is(err, ErrAvatarInvalid) {
		t.Fatalf("update external avatar via oauth: %v", err)
	}
	if _, err := svc.UpdateProfile(u.ID, UpdateProfileInput{Avatar: &ext}, ProfileAuth{}); err != nil {
		t.Fatalf("web keeps accepting external avatars: %v", err)
	}
}

func TestOAuthFirstPasswordNeedsFreshSession(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	if err := svc.db.AutoMigrate(&model.OAuthSession{}); err != nil {
		t.Fatal(err)
	}
	phone := "13800138905"
	fake.Plant(phone, SMSSceneLogin, "111111")
	u, err := svc.AuthenticateSMS(ctx, phone, "111111")
	if err != nil {
		t.Fatal(err)
	}
	stale := model.OAuthSession{ClientID: VtubeDeckOAuthClientID, UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)}
	if err := svc.db.Create(&stale).Error; err != nil {
		t.Fatal(err)
	}
	defer svc.db.Delete(&stale)
	svc.db.Model(&stale).UpdateColumn("created_at", time.Now().Add(-2*OAuthPasswordFreshness))
	in := ChangePasswordInput{NewPassword: "newpass1"}
	if err := svc.ChangePassword(u.ID, in, PasswordAuth{ViaOAuth: true, SessionID: stale.ID, ClientID: VtubeDeckOAuthClientID}); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("stale session set a first password: %v", err)
	}
	svc.db.Model(&stale).UpdateColumn("created_at", time.Now())
	if err := svc.ChangePassword(u.ID, in, PasswordAuth{ViaOAuth: true, SessionID: stale.ID, ClientID: VtubeDeckOAuthClientID}); err != nil {
		t.Fatalf("fresh session: %v", err)
	}
}

// 改密保留发起方这台设备、结束其余；找回密码结束全部。
func TestPasswordChangeEndsOtherOAuthSessions(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 5)
	auth := NewAuth(f.db, jwt.New(config.JWT{Secret: "guard-test-secret-at-least-32-chars!", AccessTTLMin: 15, RefreshTTLHour: 24}))
	auth.SetOAuthSessionEnder(f.svc)
	auth.SetAttemptStore(newMemoryAttempts())
	hp, _ := hash.Password("oldpass1")
	phone := "13800138906"
	if err := f.db.Model(&f.user).Updates(map[string]any{"password_hash": hp, "password_set": true, "phone": phone}).Error; err != nil {
		t.Fatal(err)
	}
	// 只有官方应用能经应用改密：夹具客户端标成第一方。
	if err := f.db.Model(&f.client).Update("native_login", true).Error; err != nil {
		t.Fatal(err)
	}
	for _, dev := range []string{"dev-a", "dev-b", "dev-c"} {
		if _, err := f.login(t, &g, "ua", "1.1.1.1", dev); err != nil {
			t.Fatal(err)
		}
	}
	var keep model.OAuthSession
	if err := f.db.Where("device_id = ?", "dev-a").First(&keep).Error; err != nil {
		t.Fatal(err)
	}
	err := auth.ChangePassword(f.user.ID, ChangePasswordInput{OldPassword: "oldpass1", NewPassword: "newpass1"},
		PasswordAuth{ViaOAuth: true, SessionID: keep.ID, ClientID: f.client.ClientID})
	if err != nil {
		t.Fatal(err)
	}
	if n := f.activeDevices(); n != 1 {
		t.Fatalf("active devices after change = %d, want 1", n)
	}
	var ended model.OAuthSession
	if err := f.db.Where("device_id = ?", "dev-b").First(&ended).Error; err != nil {
		t.Fatal(err)
	}
	if ended.EndReason != model.OAuthSessionEndPassword {
		t.Fatalf("end reason %q", ended.EndReason)
	}

	fake := dypns.NewFake()
	auth.SetSMS(fake)
	if err := f.db.AutoMigrate(&model.SystemSetting{}); err != nil {
		t.Fatal(err)
	}
	fake.Plant(phone, SMSSceneReset, "222222")
	if err := auth.ResetPasswordBySMS(context.Background(), SMSResetInput{Phone: phone, Code: "222222", NewPassword: "newpass2"}); err != nil {
		t.Fatal(err)
	}
	if n := f.activeDevices(); n != 0 {
		t.Fatalf("active devices after reset = %d, want 0", n)
	}
}

// NV-14：用户名 / 邮箱注册只用于首位用户初始化；已有用户后一律 ErrRegistrationClosed，不建账号。
func TestRegisterClosedAfterFirstUser(t *testing.T) {
	db := newOAuthLimitDB(t) // 重建 users 等表：从空库开始
	auth := NewAuth(db, jwt.New(config.JWT{Secret: "guard-test-secret-at-least-32-chars!", AccessTTLMin: 15, RefreshTTLHour: 24}))
	first, err := auth.Register(RegisterInput{Username: "nv14_first", Email: "nv14-first@example.com", Password: "firstpass"})
	if err != nil || first.User == nil {
		t.Fatalf("first user: %v", err)
	}
	if _, err := auth.Register(RegisterInput{Username: "nv14_second", Email: "nv14-second@example.com", Password: "secondpass"}); !errors.Is(err, ErrRegistrationClosed) {
		t.Fatalf("second registration: %v", err)
	}
	var n int64
	if err := db.Model(&model.User{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("users = %d (%v), want 1", n, err)
	}
}

// NV-06：店铺商品客户端（非官方）即便会话刚建立、授权里有 profile:write，也不能给无密码账号设密码或完善资料
// （否则它知道密码，拿去网页登录就接管了账号）；同一客户端标成第一方（NativeLogin）后照常可以。
func TestOAuthPasswordWritesNeedFirstPartyClient(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 5)
	if err := f.db.AutoMigrate(&model.File{}); err != nil {
		t.Fatal(err)
	}
	auth := NewAuth(f.db, jwt.New(config.JWT{Secret: "guard-test-secret-at-least-32-chars!", AccessTTLMin: 15, RefreshTTLHour: 24}))
	auth.SetAttemptStore(newMemoryAttempts())
	ctx := context.Background()
	if err := f.db.Model(&f.user).Updates(map[string]any{"password_set": false, "nickname": "", "profile_completed_at": nil}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "ua", "1.1.1.1", "dev-a"); err != nil {
		t.Fatal(err)
	}
	var sess model.OAuthSession
	if err := f.db.Where("device_id = ?", "dev-a").First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	pw := PasswordAuth{ViaOAuth: true, SessionID: sess.ID, ClientID: f.client.ClientID}
	pf := ProfileAuth{ViaOAuth: true, SessionID: sess.ID, ClientID: f.client.ClientID}
	setup := ProfileSetupInput{Username: "nv06_taken", Nickname: "六号", Password: "chosen-by-app"}

	if err := auth.ChangePassword(f.user.ID, ChangePasswordInput{NewPassword: "chosen-by-app"}, pw); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("shop client set first password: %v", err)
	}
	if _, err := auth.CompleteProfile(ctx, f.user.ID, setup, pf); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("shop client completed profile: %v", err)
	}
	// 个人访问令牌（没有 client_id）同样不行。
	if err := auth.ChangePassword(f.user.ID, ChangePasswordInput{NewPassword: "chosen-by-app"}, PasswordAuth{ViaOAuth: true}); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("pat set first password: %v", err)
	}
	var u model.User
	if err := f.db.First(&u, f.user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if u.PasswordSet || u.Username == "nv06_taken" {
		t.Fatalf("credentials written: password_set=%v username=%q", u.PasswordSet, u.Username)
	}
	// 别的应用的会话不能拿来充当「刚登录」。
	if err := f.db.Model(&f.client).Update("native_login", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := auth.ChangePassword(f.user.ID, ChangePasswordInput{NewPassword: "chosen-by-app"},
		PasswordAuth{ViaOAuth: true, SessionID: sess.ID, ClientID: VtubeDeckOAuthClientID}); !errors.Is(err, ErrReauthRequired) {
		t.Fatalf("session of another client accepted: %v", err)
	}
	// 第一方客户端照常可以完善资料。
	if _, err := auth.CompleteProfile(ctx, f.user.ID, setup, pf); err != nil {
		t.Fatalf("first-party client: %v", err)
	}
}
