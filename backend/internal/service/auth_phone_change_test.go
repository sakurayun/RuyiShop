package service

import (
	"context"
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/hash"
)

// recordingSessionEnder 记下「结束该用户全部应用会话」的调用。
type recordingSessionEnder struct {
	calls []struct {
		uid, except uint
		reason      string
	}
}

func (r *recordingSessionEnder) EndUserSessions(uid, except uint, reason string) (int64, error) {
	r.calls = append(r.calls, struct {
		uid, except uint
		reason      string
	}{uid, except, reason})
	return 1, nil
}

// mkPhoneUser 建一个测试账号：password 为空表示没设过密码（短信 / B 站登录的账号）。
func mkPhoneUser(t *testing.T, svc *AuthService, name, phone, password string) model.User {
	t.Helper()
	u := model.User{Username: "13800pc-" + name, Status: model.UserStatusActive}
	var err error
	if password != "" {
		u.PasswordHash, err = hash.Password(password)
	} else {
		u.PasswordHash, err = randomUnusablePasswordHash()
	}
	if err != nil {
		t.Fatal(err)
	}
	if phone != "" {
		u.Phone = &phone
	}
	if err := svc.db.Omit("Email").Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.db.Model(&u).Update("password_set", password != "").Error; err != nil {
		t.Fatal(err)
	}
	u.PasswordSet = password != ""
	t.Cleanup(func() { svc.db.Exec("DELETE FROM notifications WHERE user_id = ?", u.ID) })
	return u
}

func storedUser(t *testing.T, svc *AuthService, id uint) model.User {
	t.Helper()
	var u model.User
	if err := svc.db.First(&u, id).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func phoneOf(u model.User) string {
	if u.Phone == nil {
		return ""
	}
	return *u.Phone
}

// NV-12：换绑只凭网页会话 + 新号验证码不行，必须再给出旧号验证码或（已设密码时）登录密码；
// 成功后会话版本 +1、结束全部应用会话、发站内通知，并给当前登录重新签发令牌。
func TestRebindPhoneRequiresCurrentFactor(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ender := &recordingSessionEnder{}
	svc.SetOAuthSessionEnder(ender)
	ctx := context.Background()
	p1, p2, p3 := "13800138841", "13800138842", "13800138843"
	u := mkPhoneUser(t, svc, "rebind", p1, "rebind-pass-1")
	fake.Plant(p2, SMSSceneRebind, "222222")

	for _, c := range []struct {
		name string
		in   PhoneChangeInput
		want error
	}{
		{"new-number code only", PhoneChangeInput{Phone: p2, Code: "222222"}, ErrPhoneProofRequired},
		{"wrong old code", PhoneChangeInput{Phone: p2, Code: "222222", OldCode: "999999"}, ErrPhoneOldCodeInvalid},
		{"wrong password", PhoneChangeInput{Phone: p2, Code: "222222", Password: "not-the-password"}, ErrPhonePasswordWrong},
	} {
		if _, err := svc.RebindPhone(ctx, u.ID, c.in); !errors.Is(err, c.want) {
			t.Fatalf("%s: err=%v, want %v", c.name, err, c.want)
		}
		if got := storedUser(t, svc, u.ID); phoneOf(got) != p1 || got.TokenVersion != u.TokenVersion {
			t.Fatalf("%s: phone=%s ver=%d must stay unchanged", c.name, phoneOf(got), got.TokenVersion)
		}
	}
	if len(ender.calls) != 0 {
		t.Fatal("rejected rebinds must not end sessions")
	}

	// 旧号验证码：成功。
	fake.Plant(p1, SMSSceneRebindOld, "111111")
	res, err := svc.RebindPhone(ctx, u.ID, PhoneChangeInput{Phone: p2, Code: "222222", OldCode: "111111"})
	if err != nil {
		t.Fatal(err)
	}
	after := storedUser(t, svc, u.ID)
	if phoneOf(after) != p2 || after.TokenVersion != u.TokenVersion+1 {
		t.Fatalf("after rebind phone=%s ver=%d, want %s / %d", phoneOf(after), after.TokenVersion, p2, u.TokenVersion+1)
	}
	claims, err := svc.jm.Parse(res.Token.AccessToken)
	if err != nil || claims.UserID != u.ID || claims.Ver != after.TokenVersion {
		t.Fatalf("reissued token claims=%+v err=%v", claims, err)
	}
	if len(ender.calls) != 1 || ender.calls[0].uid != u.ID || ender.calls[0].except != 0 || ender.calls[0].reason != model.OAuthSessionEndPhone {
		t.Fatalf("oauth sessions must all end: %+v", ender.calls)
	}
	var notes []model.Notification
	svc.db.Where("user_id = ? AND category = ?", u.ID, PhoneChangeNotificationCategory).Find(&notes)
	if len(notes) != 1 || notes[0].Title != "手机号已更换" {
		t.Fatalf("notification = %+v", notes)
	}

	// 收不到旧号验证码：已设密码的账号可改用登录密码。
	fake.Plant(p3, SMSSceneRebind, "333333")
	if _, err := svc.RebindPhone(ctx, u.ID, PhoneChangeInput{Phone: p3, Code: "333333", Password: "rebind-pass-1"}); err != nil {
		t.Fatal(err)
	}
	if got := storedUser(t, svc, u.ID); phoneOf(got) != p3 || got.TokenVersion != u.TokenVersion+2 {
		t.Fatalf("password fallback phone=%s ver=%d", phoneOf(got), got.TokenVersion)
	}
}

// 没设过密码的账号（短信注册）换绑：密码兜底不可用，只能用旧号验证码。
func TestRebindPhoneWithoutPasswordNeedsOldCode(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	p1, p2 := "13800138844", "13800138845"
	u := mkPhoneUser(t, svc, "nopass", p1, "")
	fake.Plant(p2, SMSSceneRebind, "222222")
	if _, err := svc.RebindPhone(ctx, u.ID, PhoneChangeInput{Phone: p2, Code: "222222", Password: "anything-1"}); !errors.Is(err, ErrPhoneProofRequired) {
		t.Fatalf("err=%v", err)
	}
	fake.Plant(p1, SMSSceneRebindOld, "111111")
	if _, err := svc.RebindPhone(ctx, u.ID, PhoneChangeInput{Phone: p2, Code: "222222", OldCode: "111111"}); err != nil {
		t.Fatal(err)
	}
	if got := storedUser(t, svc, u.ID); phoneOf(got) != p2 {
		t.Fatalf("phone=%s", phoneOf(got))
	}
}

// 绑定：已设密码的账号要登录密码；没设过密码的账号（B 站登录）没有别的因子，只验新号验证码。
func TestBindPhoneRequiresPasswordWhenSet(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	p1, p2 := "13800138846", "13800138847"
	withPwd := mkPhoneUser(t, svc, "bind-pwd", "", "bind-pass-1")
	fake.Plant(p1, SMSSceneBind, "111111")
	for _, c := range []struct {
		password string
		want     error
	}{{"", ErrPhonePasswordRequired}, {"wrong-pass-1", ErrPhonePasswordWrong}} {
		if _, err := svc.BindPhone(ctx, withPwd.ID, PhoneChangeInput{Phone: p1, Code: "111111", Password: c.password}); !errors.Is(err, c.want) {
			t.Fatalf("password %q: err=%v, want %v", c.password, err, c.want)
		}
	}
	if got := storedUser(t, svc, withPwd.ID); phoneOf(got) != "" {
		t.Fatalf("phone bound without password: %s", phoneOf(got))
	}
	res, err := svc.BindPhone(ctx, withPwd.ID, PhoneChangeInput{Phone: p1, Code: "111111", Password: "bind-pass-1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := storedUser(t, svc, withPwd.ID); phoneOf(got) != p1 || got.TokenVersion != withPwd.TokenVersion+1 || res.Token.AccessToken == "" {
		t.Fatalf("bind result phone=%s ver=%d", phoneOf(got), got.TokenVersion)
	}

	noPwd := mkPhoneUser(t, svc, "bind-nopwd", "", "")
	fake.Plant(p2, SMSSceneBind, "222222")
	if _, err := svc.BindPhone(ctx, noPwd.ID, PhoneChangeInput{Phone: p2, Code: "222222"}); err != nil {
		t.Fatal(err)
	}
	if got := storedUser(t, svc, noPwd.ID); phoneOf(got) != p2 {
		t.Fatalf("passwordless bind phone=%s", phoneOf(got))
	}
}

// 用登录密码兜底时按账号计错误次数，错满就锁，正确的密码也要等窗口过去。
func TestPhoneChangePasswordLocks(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	p1, p2 := "13800138848", "13800138849"
	u := mkPhoneUser(t, svc, "lock", p1, "lock-pass-1")
	fake.Plant(p2, SMSSceneRebind, "222222")
	var err error
	for i := 0; i < passwordMaxFailures; i++ {
		_, err = svc.RebindPhone(ctx, u.ID, PhoneChangeInput{Phone: p2, Code: "222222", Password: "wrong-pass-1"})
	}
	if !errors.Is(err, ErrPhonePasswordLocked) {
		t.Fatalf("after %d failures err=%v", passwordMaxFailures, err)
	}
	if _, err := svc.RebindPhone(ctx, u.ID, PhoneChangeInput{Phone: p2, Code: "222222", Password: "lock-pass-1"}); !errors.Is(err, ErrPhonePasswordLocked) {
		t.Fatalf("locked: err=%v", err)
	}
	if got := storedUser(t, svc, u.ID); phoneOf(got) != p1 {
		t.Fatalf("phone=%s", phoneOf(got))
	}
}

// rebind_old 的验证码只发到账号当前绑定的号码，不管请求里填了什么号码。
func TestSendMeSMSRebindOldTargetsCurrentPhone(t *testing.T) {
	svc, fake := newSMSTestAuth(t)
	ctx := context.Background()
	p1, other := "13800138850", "13800138851"
	u := mkPhoneUser(t, svc, "send-old", p1, "")
	if err := svc.SendMeSMS(ctx, u.ID, SMSSendMeInput{Phone: other, Scene: SMSSceneRebindOld}); err != nil {
		t.Fatal(err)
	}
	if fake.SendCount() != 1 {
		t.Fatalf("send count=%d", fake.SendCount())
	}
	if ok, _ := fake.Check(ctx, p1, SMSSceneRebindOld, "000000"); !ok {
		t.Fatal("code must go to the currently bound phone")
	}
	if ok, _ := fake.Check(ctx, other, SMSSceneRebindOld, "000000"); ok {
		t.Fatal("code must not go to the submitted phone")
	}
	unbound := mkPhoneUser(t, svc, "send-old-unbound", "", "")
	if err := svc.SendMeSMS(ctx, unbound.ID, SMSSendMeInput{Scene: SMSSceneRebindOld}); !errors.Is(err, ErrSMSNotBound) {
		t.Fatalf("unbound err=%v", err)
	}
}
