package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/dypns"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/pkg/jwt"
)

// 应用内登录。复用 oauth_device_test.go 的夹具，需要 POSTGRES_TEST_DSN。

type nativeFixture struct {
	oauthLimitFixture
	auth   *AuthService
	native *OAuthNativeService
	sms    *dypns.Fake
}

func newNativeFixture(t *testing.T, maxDevices int) (nativeFixture, model.OAuthGrant) {
	t.Helper()
	f, g := newOAuthDeviceFixture(t, maxDevices)
	for _, sc := range []model.OAuthScope{
		{Code: "mall:app-license", Name: "应用授权期限", GroupName: "个人数据"},
		{Code: "profile:write", Name: "修改资料", GroupName: "个人数据"},
	} {
		if err := f.db.Create(&sc).Error; err != nil {
			t.Fatal(err)
		}
	}
	// mall:app-publish 是 RBAC 节点（不在 oauth_scopes 里），应用内登录不会授予它。
	f.client.ScopeCodes = `["profile","mall:app-license","profile:write","mall:app-publish"]`
	f.client.NativeLogin = true
	if err := f.db.Model(&f.client).Updates(map[string]any{"scope_codes": f.client.ScopeCodes, "native_login": true}).Error; err != nil {
		t.Fatal(err)
	}
	auth := NewAuth(f.db, jwt.New(config.JWT{Secret: "native-test-secret-at-least-32-chars", AccessTTLMin: 15, RefreshTTLHour: 24}))
	fake := dypns.NewFake()
	auth.SetSMS(fake)
	auth.SetAttemptStore(newMemoryAttempts())
	auth.SetOAuthSessionEnder(f.svc)
	return nativeFixture{oauthLimitFixture: f, auth: auth, native: NewOAuthNative(f.svc, auth), sms: fake}, g
}

func (f nativeFixture) base(device string) NativeLoginBase {
	return NativeLoginBase{ClientID: f.client.ClientID, DeviceID: device, DeviceName: "测试电脑", AgreeTerms: true}
}

func (f nativeFixture) smsLogin(t *testing.T, phone, device string) (*NativeLoginResult, error) {
	t.Helper()
	f.sms.Plant(phone, SMSSceneLogin, "135790")
	return f.native.LoginSMS(context.Background(), NativeSMSLoginInput{NativeLoginBase: f.base(device), Phone: phone, Code: "135790"}, "Owl/test", "1.2.3.4")
}

func TestNativeSMSLoginCreatesAccountGrantAndSession(t *testing.T) {
	f, _ := newNativeFixture(t, 2)
	res, err := f.smsLogin(t, "13800138951", "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	if res.Token == nil || res.Token.AccessToken == "" || res.Token.RefreshToken == "" {
		t.Fatalf("token %+v", res.Token)
	}
	if !res.User.ProfileRequired || res.User.PasswordSet {
		t.Fatalf("new phone account should need profile setup: %+v", res.User)
	}
	a, err := f.svc.ResolveAccess(res.Token.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	if a.UserID != res.User.ID || a.ClientID != f.client.ClientID || a.SessionID == 0 {
		t.Fatalf("access %+v", a)
	}
	want := []string{"profile", "mall:app-license", "profile:write"}
	if !slices.Equal(a.Scopes, want) {
		t.Fatalf("scopes %v want %v (RBAC nodes must not be granted)", a.Scopes, want)
	}
	var grant model.OAuthGrant
	if err := f.db.Where("client_id = ? AND user_id = ?", f.client.ClientID, res.User.ID).First(&grant).Error; err != nil {
		t.Fatal(err)
	}
	if grant.ExpiresAt != nil {
		t.Fatalf("native grant must not expire, got %v", grant.ExpiresAt)
	}
	var sess model.OAuthSession
	if err := f.db.First(&sess, a.SessionID).Error; err != nil {
		t.Fatal(err)
	}
	if sess.AuthMethod != NativeLoginMethodSMS || sess.DeviceID != "dev-a" || sess.DeviceName != "测试电脑" {
		t.Fatalf("session %+v", sess)
	}
	var u model.User
	if err := f.db.First(&u, res.User.ID).Error; err != nil {
		t.Fatal(err)
	}
	// 没有编写协议（版本为空）时不记录同意；有版本时记下版本与时间。
	if v := f.auth.TermsVersion(context.Background()); u.TermsVersion != v || (v != "") != (u.TermsAcceptedAt != nil) {
		t.Fatalf("terms record: %q %v (current %q)", u.TermsVersion, u.TermsAcceptedAt, v)
	}
	// 刷新沿用会话。
	next, err := f.svc.RefreshToken(f.client.ClientID, "", res.Token.RefreshToken, "Owl/test", "1.2.3.4", OAuthDeviceInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := f.svc.ResolveAccess(next.AccessToken); err != nil || b.SessionID != a.SessionID {
		t.Fatalf("refresh: %+v %v", b, err)
	}
}

func TestNativeLoginMergesExistingGrant(t *testing.T) {
	f, g := newNativeFixture(t, 2)
	// 发布工具经授权页拿过 RBAC 节点、有效期 30 天。
	exp := time.Now().Add(30 * 24 * time.Hour)
	if err := f.db.Model(&g).Updates(map[string]any{"scope_codes": `["profile","mall:app-publish"]`, "expires_at": &exp}).Error; err != nil {
		t.Fatal(err)
	}
	hp, _ := hash.Password("rightpass")
	if err := f.db.Model(&f.user).Updates(map[string]any{"password_hash": hp, "password_set": true, "nickname": "老用户"}).Error; err != nil {
		t.Fatal(err)
	}
	res, err := f.native.LoginPassword(context.Background(), NativePasswordLoginInput{
		NativeLoginBase: f.base("dev-a"), Account: f.user.Username, Password: "rightpass",
	}, "ua", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	var after model.OAuthGrant
	if err := f.db.First(&after, g.ID).Error; err != nil {
		t.Fatal(err)
	}
	got := unmarshalCodes(after.ScopeCodes)
	for _, want := range []string{"profile", "mall:app-publish", "mall:app-license", "profile:write"} {
		if !slices.Contains(got, want) {
			t.Fatalf("merged scopes %v missing %s", got, want)
		}
	}
	if after.ExpiresAt != nil {
		t.Fatal("native login should make the grant long-lived")
	}
	if res.User.ProfileRequired {
		t.Fatalf("complete account flagged for setup: %+v", res.User)
	}

	// 撤销过的授权：重新登录即重新授权，scope 只剩应用预设的个人数据范围。
	if err := f.db.Model(&after).Update("status", model.OAuthGrantRevoked).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.native.LoginPassword(context.Background(), NativePasswordLoginInput{
		NativeLoginBase: f.base("dev-a"), Account: f.user.Username, Password: "rightpass",
	}, "ua", "1.1.1.1"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.First(&after, g.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != model.OAuthGrantActive || slices.Contains(unmarshalCodes(after.ScopeCodes), "mall:app-publish") {
		t.Fatalf("revoked grant not replaced: %+v", after)
	}
}

func TestNativeLoginGuards(t *testing.T) {
	f, _ := newNativeFixture(t, 2)
	ctx := context.Background()
	f.sms.Plant("13800138952", SMSSceneLogin, "135790")
	in := NativeSMSLoginInput{NativeLoginBase: f.base("dev-a"), Phone: "13800138952", Code: "135790"}

	in.AgreeTerms = false
	if _, err := f.native.LoginSMS(ctx, in, "", ""); !errors.Is(err, ErrOAuthNativeTerms) {
		t.Fatalf("terms: %v", err)
	}
	in.AgreeTerms, in.DeviceID = true, "  "
	if _, err := f.native.LoginSMS(ctx, in, "", ""); !errors.Is(err, ErrOAuthNativeDevice) {
		t.Fatalf("device: %v", err)
	}
	in.DeviceID = "dev-a"
	if err := f.db.Model(&f.client).Update("native_login", false).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.native.LoginSMS(ctx, in, "", ""); !errors.Is(err, ErrOAuthNativeDisabled) {
		t.Fatalf("non-native client: %v", err)
	}
	cfg, err := f.native.Config(ctx, f.client.ClientID)
	if err != nil || cfg.NativeLogin {
		t.Fatalf("config for non-native client: %+v %v", cfg, err)
	}
	if err := f.db.Model(&f.client).Update("native_login", true).Error; err != nil {
		t.Fatal(err)
	}
	if cfg, err := f.native.Config(ctx, f.client.ClientID); err != nil || !cfg.NativeLogin || !cfg.PhoneLoginEnabled {
		t.Fatalf("config: %+v %v", cfg, err)
	}
	// 验证码错误照常计数锁定。
	in.Code = "000001"
	if _, err := f.native.LoginSMS(ctx, in, "", ""); !errors.Is(err, ErrSMSLoginGeneric) {
		t.Fatalf("wrong code: %v", err)
	}
	// 密码登录：未知账号与密码错误同一个错误。
	pw := NativePasswordLoginInput{NativeLoginBase: f.base("dev-a"), Account: "nobody_here", Password: "x"}
	if _, err := f.native.LoginPassword(ctx, pw, "", ""); !errors.Is(err, ErrLoginInvalid) {
		t.Fatalf("unknown account: %v", err)
	}
}

func TestNativePasswordLoginByPhone(t *testing.T) {
	f, _ := newNativeFixture(t, 2)
	hp, _ := hash.Password("rightpass")
	phone := "13800138953"
	if err := f.db.Model(&f.user).Updates(map[string]any{"password_hash": hp, "password_set": true, "phone": phone}).Error; err != nil {
		t.Fatal(err)
	}
	res, err := f.native.LoginPassword(context.Background(), NativePasswordLoginInput{
		NativeLoginBase: f.base("dev-a"), Account: "138 0013 8953", Password: "rightpass",
	}, "", "")
	if err != nil || res.User.ID != f.user.ID {
		t.Fatalf("phone + password: %+v %v", res, err)
	}
}

func TestNativeDeviceLimitTicketAndResume(t *testing.T) {
	f, _ := newNativeFixture(t, 1)
	ctx := context.Background()
	phone := "13800138954"
	first, err := f.smsLogin(t, phone, "dev-a")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := f.svc.ResolveAccess(first.Token.AccessToken)

	// 同一台设备重新登录：接替旧会话，不算超限。
	if _, err := f.smsLogin(t, phone, "dev-a"); err != nil {
		t.Fatalf("same device relogin: %v", err)
	}
	var current model.OAuthSession
	if err := f.db.Where("device_id = ? AND ended_at IS NULL", "dev-a").First(&current).Error; err != nil {
		t.Fatal(err)
	}

	_, err = f.smsLogin(t, phone, "dev-b")
	var limit *NativeDeviceLimitError
	if !errors.As(err, &limit) || !errors.Is(err, ErrOAuthDeviceLimit) {
		t.Fatalf("second device: %v", err)
	}
	if limit.MaxDevices != 1 || len(limit.Devices) != 1 || limit.Devices[0].ID != current.ID || limit.Ticket == "" {
		t.Fatalf("limit %+v", limit)
	}

	// 凭据只认签发它的设备，而且一次性：错设备也会把它用掉。
	if _, err := f.native.Resume(ctx, NativeResumeInput{ClientID: f.client.ClientID, DeviceID: "dev-c", Ticket: limit.Ticket, EndSessionIDs: []uint{current.ID}}, "", ""); !errors.Is(err, ErrOAuthLoginTicket) {
		t.Fatalf("other device: %v", err)
	}
	if _, err := f.native.Resume(ctx, NativeResumeInput{ClientID: f.client.ClientID, DeviceID: "dev-b", Ticket: limit.Ticket, EndSessionIDs: []uint{current.ID}}, "", ""); !errors.Is(err, ErrOAuthLoginTicket) {
		t.Fatalf("ticket reuse: %v", err)
	}
	if n := f.activeDevicesOf(a.UserID); n != 1 {
		t.Fatalf("rejected resume ended sessions: active=%d", n)
	}

	// 别人的会话 ID 被忽略 → 仍然超限，换发新凭据。
	_, err = f.smsLogin(t, phone, "dev-b")
	if !errors.As(err, &limit) {
		t.Fatal(err)
	}
	_, err = f.native.Resume(ctx, NativeResumeInput{ClientID: f.client.ClientID, DeviceID: "dev-b", Ticket: limit.Ticket, EndSessionIDs: []uint{current.ID + 100000}}, "", "")
	if !errors.As(err, &limit) || limit.Ticket == "" {
		t.Fatalf("foreign session id: %v", err)
	}

	res, err := f.native.Resume(ctx, NativeResumeInput{ClientID: f.client.ClientID, DeviceID: "dev-b", DeviceName: "新电脑", Ticket: limit.Ticket, EndSessionIDs: []uint{current.ID}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.svc.ResolveAccess(res.Token.AccessToken)
	if err != nil || b.UserID != a.UserID {
		t.Fatalf("resumed token: %+v %v", b, err)
	}
	var ended model.OAuthSession
	if err := f.db.First(&ended, current.ID).Error; err != nil {
		t.Fatal(err)
	}
	if ended.EndedAt == nil || ended.EndReason != model.OAuthSessionEndUser {
		t.Fatalf("chosen device not signed out: %+v", ended)
	}
	if n := f.activeDevicesOf(a.UserID); n != 1 {
		t.Fatalf("active devices = %d", n)
	}
}

func (f nativeFixture) activeDevicesOf(uid uint) int64 {
	return activeSessionCount(f.db, f.client.ClientID, uid, "")
}
