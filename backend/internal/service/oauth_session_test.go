package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 设备（登录会话）与单用户上限。复用 oauth_device_test.go 的夹具，需要 POSTGRES_TEST_DSN。

func newOAuthDeviceFixture(t *testing.T, maxDevices int) (oauthLimitFixture, model.OAuthGrant) {
	t.Helper()
	db := newOAuthLimitDB(t)
	if err := db.Migrator().DropTable(&model.MerchantMember{}); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Role{}, &model.MerchantMember{}); err != nil {
		t.Fatal(err)
	}
	// profile 是个人数据 scope，授权页据此判定用户可授予。
	if err := db.Create(&model.OAuthScope{Code: "profile", Name: "基本资料", GroupName: "账号"}).Error; err != nil {
		t.Fatal(err)
	}
	f := seedOAuthLimit(t, db, maxDevices)
	return f, f.grant(t)
}

func intPtr(v int) *int { return &v }

func TestOAuthUserDeviceLimitOverridesGlobal(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 1)
	if _, err := f.login(t, &g, "ua-1", "1.1.1.1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "ua-2", "1.1.1.2", ""); !errors.Is(err, ErrOAuthDeviceLimit) {
		t.Fatalf("global limit 1: %v", err)
	}

	// 单独放宽到 3。
	if err := f.svc.SetUserDeviceLimit(f.prod.ID, f.user.ID, 99, intPtr(3), "主播多机位"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := f.login(t, &g, "ua", "1.1.1.3", ""); err != nil {
			t.Fatalf("override 3, login %d: %v", i+2, err)
		}
	}
	if _, err := f.login(t, &g, "ua", "1.1.1.4", ""); !errors.Is(err, ErrOAuthDeviceLimit) {
		t.Fatalf("override 3 exceeded: %v", err)
	}

	// 0 = 该用户不限。
	if err := f.svc.SetUserDeviceLimit(f.prod.ID, f.user.ID, 99, intPtr(0), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "ua", "1.1.1.5", ""); err != nil {
		t.Fatalf("override 0 should be unlimited: %v", err)
	}

	// 清除单独上限 → 回到全局 1。
	if err := f.svc.SetUserDeviceLimit(f.prod.ID, f.user.ID, 99, nil, ""); err != nil {
		t.Fatal(err)
	}
	if got := f.svc.deviceLimitFor(f.db, &f.client, f.user.ID); got != 1 {
		t.Fatalf("after clearing override limit=%d want 1", got)
	}
	if err := f.svc.SetUserDeviceLimit(f.prod.ID, f.user.ID, 99, intPtr(-1), ""); !errors.Is(err, ErrOAuthDeviceLimitRange) {
		t.Fatalf("negative limit: %v", err)
	}
	if err := f.svc.SetUserDeviceLimit(f.prod.ID, 424242, 99, intPtr(2), ""); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
}

// 同一 device_id 重新登录接替旧会话，不额外占名额；其它设备照常受限。
func TestOAuthSameDeviceReloginReplacesSession(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 1)
	first, err := f.login(t, &g, "ua", "1.1.1.1", "pc-A")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "ua", "1.1.1.2", "pc-A"); err != nil {
		t.Fatalf("same device relogin: %v", err)
	}
	if n := f.activeDevices(); n != 1 {
		t.Fatalf("active=%d want 1", n)
	}
	var old model.OAuthSession
	if err := f.db.Order("id ASC").First(&old).Error; err != nil {
		t.Fatal(err)
	}
	if old.EndedAt == nil || old.EndReason != model.OAuthSessionEndReplaced {
		t.Fatalf("old session not replaced: %+v", old)
	}
	if _, _, _, err := f.svc.ResolveAccessToken(first.AccessToken); err == nil {
		t.Fatal("replaced session's token still valid")
	}
	if _, err := f.login(t, &g, "ua", "1.1.1.3", "pc-B"); !errors.Is(err, ErrOAuthDeviceLimit) {
		t.Fatalf("other device must be limited: %v", err)
	}

	// 授权页：带上本设备 device_id 时不计本设备，也不把它列为待退出设备。
	info, err := f.svc.AuthorizeInfo(f.client.ClientID, "http://127.0.0.1:17890/callback", "profile", "st", "pc-A", f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.ActiveTokenCount != 0 || len(info.Devices) != 0 || info.MaxDevices != 1 {
		t.Fatalf("authorize info for same device: count=%d devices=%d max=%d", info.ActiveTokenCount, len(info.Devices), info.MaxDevices)
	}
	info, _ = f.svc.AuthorizeInfo(f.client.ClientID, "http://127.0.0.1:17890/callback", "profile", "st", "", f.user.ID)
	if info.ActiveTokenCount != 1 || len(info.Devices) != 1 || info.Devices[0].DeviceID != "pc-A" {
		t.Fatalf("authorize info: %+v", info)
	}
}

// 刷新令牌沿用会话；会话被撤销后旧 refresh token 失效；新令牌用过之后，同一 refresh token 不能再用。
func TestOAuthRefreshKeepsSessionAndHonoursRevoke(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 2)
	issued, err := f.login(t, &g, "ua-old", "1.1.1.1", "")
	if err != nil {
		t.Fatal(err)
	}
	next, err := f.svc.RefreshToken(f.client.ClientID, "", issued.RefreshToken, "ua-new", "2.2.2.2", OAuthDeviceInfo{Name: "工作室电脑"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.svc.ResolveAccessToken(next.AccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", issued.RefreshToken, "ua", "2.2.2.2", OAuthDeviceInfo{}); err == nil {
		t.Fatal("refresh token reused after the new pair was used")
	}
	var sessions []model.OAuthSession
	f.db.Find(&sessions)
	if len(sessions) != 1 {
		t.Fatalf("refresh must reuse session, sessions=%d", len(sessions))
	}
	s := sessions[0]
	if s.DeviceName != "工作室电脑" || s.IP != "2.2.2.2" || s.FirstIP != "1.1.1.1" || s.UserAgent != "ua-new" {
		t.Fatalf("session not updated on refresh: %+v", s)
	}

	if err := f.svc.RevokeUserSession(f.user.ID, s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", next.RefreshToken, "ua", "2.2.2.2", OAuthDeviceInfo{}); err == nil {
		t.Fatal("refresh after session revoked")
	}
	if _, _, _, err := f.svc.ResolveAccessToken(next.AccessToken); err == nil {
		t.Fatal("access token valid after session revoked")
	}
	if err := f.svc.RevokeUserSession(f.user.ID+1, s.ID); !errors.Is(err, ErrOAuthSessionNotFound) {
		t.Fatalf("revoking another user's session: %v", err)
	}
}

// 轮换的响应丢了（网络中断）：客户端只能拿旧 refresh token 重试 —— 新令牌从没被用过就再换一次，
// 没送到的那一对随之作废；但只限直接前一个，新令牌用过、会话结束后都不行。
func TestOAuthRefreshRetriesUndeliveredRotation(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 2)
	issued, err := f.login(t, &g, "App/test", "1.1.1.1", "")
	if err != nil {
		t.Fatal(err)
	}
	lost, err := f.svc.RefreshToken(f.client.ClientID, "", issued.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{})
	if err != nil {
		t.Fatal(err)
	}
	// 客户端没收到 lost，拿 issued 重试；这次的响应又丢了（lost2），再重试一次。
	lost2, err := f.svc.RefreshToken(f.client.ClientID, "", issued.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{})
	if err != nil {
		t.Fatalf("retry after a lost rotation: %v", err)
	}
	retry, err := f.svc.RefreshToken(f.client.ClientID, "", issued.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{})
	if err != nil {
		t.Fatalf("second retry after two lost rotations: %v", err)
	}
	for _, p := range []*OAuthTokenResult{lost, lost2} {
		if retry.RefreshToken == p.RefreshToken || retry.AccessToken == p.AccessToken {
			t.Fatal("retry must issue a fresh pair")
		}
		if _, _, _, err := f.svc.ResolveAccessToken(p.AccessToken); err == nil {
			t.Fatal("an undelivered access token must be revoked")
		}
		if _, err := f.svc.RefreshToken(f.client.ClientID, "", p.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{}); err == nil {
			t.Fatal("an undelivered refresh token must be revoked")
		}
	}
	if uid, _, _, err := f.svc.ResolveAccessToken(retry.AccessToken); err != nil || uid != f.user.ID {
		t.Fatalf("retried pair unusable: uid=%d err=%v", uid, err)
	}
	// retry 已经用过：issued 不能再换。
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", issued.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{}); err == nil {
		t.Fatal("old refresh token accepted after the new pair was used")
	}

	// 隔了两代：retry → r2 → r3 都没用过，retry 也不能再换（只认直接前一个）。
	r2, err := f.svc.RefreshToken(f.client.ClientID, "", retry.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", r2.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", retry.RefreshToken, "App/test", "1.1.1.1", OAuthDeviceInfo{}); err == nil {
		t.Fatal("a refresh token two rotations back was accepted")
	}

	var sessions []model.OAuthSession
	f.db.Find(&sessions)
	if len(sessions) != 1 || sessions[0].EndedAt != nil {
		t.Fatalf("retries must stay in the one live session: %+v", sessions)
	}
	var live int64
	f.db.Model(&model.OAuthToken{}).Where("session_id = ? AND revoked = false", sessions[0].ID).Count(&live)
	if live != 1 {
		t.Fatalf("live tokens in the session = %d, want 1", live)
	}

	// 会话结束（退出登录）后，没送到的轮换也不能再换。
	other, err := f.login(t, &g, "App/test", "1.1.1.2", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", other.RefreshToken, "App/test", "1.1.1.2", OAuthDeviceInfo{}); err != nil {
		t.Fatal(err)
	}
	var s2 model.OAuthSession
	if err := f.db.Order("id DESC").First(&s2).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RevokeUserSession(f.user.ID, s2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", other.RefreshToken, "App/test", "1.1.1.2", OAuthDeviceInfo{}); err == nil {
		t.Fatal("old refresh token accepted after the session was ended")
	}
}

// 客户端调用吊销端点（退出登录）= 设备下线，释放名额。
func TestOAuthClientLogoutFreesDeviceSlot(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 1)
	issued, err := f.login(t, &g, "ua", "1.1.1.1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RevokeByToken(f.client.ClientID, "", issued.RefreshToken); err != nil {
		t.Fatal(err)
	}
	if n := f.activeDevices(); n != 0 {
		t.Fatalf("logout should end session, active=%d", n)
	}
	var s model.OAuthSession
	f.db.First(&s)
	if s.EndReason != model.OAuthSessionEndLogout {
		t.Fatalf("end reason=%q", s.EndReason)
	}
	if _, err := f.login(t, &g, "ua", "1.1.1.2", ""); err != nil {
		t.Fatalf("slot not freed after logout: %v", err)
	}
	if err := f.svc.RevokeByToken(f.client.ClientID, "", "unknown-token"); err != nil {
		t.Fatalf("unknown token must be ok (RFC 7009): %v", err)
	}
}

// 管理侧：用户列表统计、设备历史、撤销设备、全局上限与撤销整个授权。
func TestOAuthAdminDeviceManagement(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 3)
	if _, err := f.login(t, &g, "ua-1", "1.1.1.1", "pc-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "ua-2", "1.1.1.2", "pc-2"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetUserDeviceLimit(f.prod.ID, f.user.ID, 99, intPtr(5), "测试"); err != nil {
		t.Fatal(err)
	}
	// 从未登录、只有单独上限的用户也要出现在列表里。
	other := model.User{Username: "preset-u", Email: "preset@example.com", PasswordHash: "x", Status: model.UserStatusActive}
	if err := f.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetUserDeviceLimit(f.prod.ID, other.ID, 99, intPtr(1), ""); err != nil {
		t.Fatal(err)
	}

	page, err := f.svc.ListAppDeviceUsers(f.prod.ID, "", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Items) != 2 || page.MaxDevices != 3 {
		t.Fatalf("users page: total=%d items=%d max=%d", page.Total, len(page.Items), page.MaxDevices)
	}
	row := page.Items[0] // 最近活跃的排最前
	if row.UserID != f.user.ID || row.ActiveDevices != 2 || row.TotalSessions != 2 ||
		row.EffectiveLimit != 5 || row.OverrideMax == nil || *row.OverrideMax != 5 || row.GrantStatus == nil {
		t.Fatalf("user row: %+v", row)
	}
	if p2 := page.Items[1]; p2.UserID != other.ID || p2.GrantStatus != nil || p2.EffectiveLimit != 1 {
		t.Fatalf("preset row: %+v", p2)
	}
	// 关键词只在本应用的用户（授权过 / 登录过 / 单独配置过上限）里搜索。
	found, err := f.svc.ListAppDeviceUsers(f.prod.ID, "preset", 1, 20)
	if err != nil || found.Total != 1 || found.Items[0].UserID != other.ID {
		t.Fatalf("search: %+v %v", found, err)
	}
	// 超管的用户详情页：和列表里的一行相同；不是这个应用的用户 = ErrUserNotFound。
	one, err := f.svc.AppDeviceUser(f.prod.ID, f.user.ID)
	if err != nil || one.UserID != f.user.ID || one.ActiveDevices != 2 || one.EffectiveLimit != 5 || one.GrantStatus == nil {
		t.Fatalf("one user: %+v %v", one, err)
	}
	if preset, err := f.svc.AppDeviceUser(f.prod.ID, other.ID); err != nil || preset.EffectiveLimit != 1 {
		t.Fatalf("preset user: %+v %v", preset, err)
	}
	stranger := model.User{Username: "stranger-u", Email: "stranger@example.com", PasswordHash: "x", Status: model.UserStatusActive}
	if err := f.db.Create(&stranger).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AppDeviceUser(f.prod.ID, stranger.ID); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("stranger: %v", err)
	}

	sessions, err := f.svc.ListUserDeviceSessions(f.prod.ID, f.user.ID)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions: %d %v", len(sessions), err)
	}
	target := sessions[0]
	if err := f.svc.AdminEndSession(f.prod.ID+1000, target.ID, 99); err == nil {
		t.Fatal("ending a session through another product must fail")
	}
	if err := f.svc.AdminEndSession(f.prod.ID, target.ID, 99); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.AdminEndSession(f.prod.ID, target.ID, 99); !errors.Is(err, ErrOAuthSessionNotFound) {
		t.Fatalf("ending twice: %v", err)
	}
	sessions, _ = f.svc.ListUserDeviceSessions(f.prod.ID, f.user.ID)
	ended := 0
	for _, s := range sessions {
		if !s.Active {
			ended++
			if s.EndReason != model.OAuthSessionEndAdmin {
				t.Fatalf("end reason=%q", s.EndReason)
			}
		}
	}
	if len(sessions) != 2 || ended != 1 {
		t.Fatalf("history should keep ended session: total=%d ended=%d", len(sessions), ended)
	}

	if err := f.svc.SetAppDeviceLimit(f.prod.ID, 7); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetAppDeviceLimit(f.prod.ID, 5000); !errors.Is(err, ErrOAuthDeviceLimitRange) {
		t.Fatalf("out of range: %v", err)
	}

	// 撤销整个授权会结束全部设备。
	if err := f.svc.RevokeGrantByID(g.ID); err != nil {
		t.Fatal(err)
	}
	if n := f.activeDevices(); n != 0 {
		t.Fatalf("grant revoke left %d active devices", n)
	}
}

// 未上报 device_id 的旧会话：之后有新登录、且它在新登录后再没用过、已闲置超过 access 有效期 → 视为被取代并结束。
func TestOAuthSupersededLegacySessionsAreEnded(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 100)
	login := func(deviceID string) uint {
		t.Helper()
		if _, err := f.login(t, &g, "App/0.2", "1.1.1.1", deviceID); err != nil {
			t.Fatal(err)
		}
		var s model.OAuthSession
		f.db.Order("id DESC").First(&s)
		return s.ID
	}
	age := func(id uint, created, lastUsed time.Duration) {
		t.Helper()
		now := time.Now()
		if err := f.db.Model(&model.OAuthSession{}).Where("id = ?", id).
			Updates(map[string]any{"created_at": now.Add(-created), "last_used_at": now.Add(-lastUsed)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	oldest, older, stillUsed, newest, withDevice := login(""), login(""), login(""), login(""), login("pc-1")
	// 时间线（小时前）：oldest 72 → older 48 → stillUsed 50 登录、12 前还在用 → withDevice 26 → newest 24。
	age(oldest, 72*time.Hour, 72*time.Hour)    // 之后有新登录、再没用过 → 取代
	age(older, 48*time.Hour, 48*time.Hour)     // 同上
	age(stillUsed, 50*time.Hour, 12*time.Hour) // 在所有新登录之后还在用：另一台电脑，虽已闲置 12 小时也不能动
	age(newest, 24*time.Hour, 24*time.Hour)    // 最新的登录，没有更晚的登录取代它
	age(withDevice, 26*time.Hour, 25*time.Hour)

	n, err := f.svc.SweepSupersededSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ended := map[uint]string{}
	var rows []model.OAuthSession
	f.db.Find(&rows)
	for _, r := range rows {
		if r.EndedAt != nil {
			ended[r.ID] = r.EndReason
		}
	}
	if n != 2 || ended[oldest] != model.OAuthSessionEndReplaced || ended[older] != model.OAuthSessionEndReplaced {
		t.Fatalf("swept=%d ended=%v", n, ended)
	}
	if _, ok := ended[stillUsed]; ok {
		t.Fatal("a session used after the newer login must stay")
	}
	if _, ok := ended[newest]; ok {
		t.Fatal("the latest login must stay")
	}
	if _, ok := ended[withDevice]; ok {
		t.Fatal("sessions with device_id are never swept")
	}
	var revoked int64
	f.db.Model(&model.OAuthToken{}).Where("session_id = ? AND revoked = false", oldest).Count(&revoked)
	if revoked != 0 {
		t.Fatal("tokens of a swept session must be revoked")
	}
}

// 过时的旧会话不能把新登录挡在上限外：登录前先清理，登录后再把被本次登录取代的也清掉。
func TestOAuthLoginNotBlockedByAbandonedSessions(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 2)
	var ids []uint
	for i := 0; i < 2; i++ {
		if _, err := f.login(t, &g, "App/0.2", "1.1.1.1", ""); err != nil {
			t.Fatal(err)
		}
		var s model.OAuthSession
		f.db.Order("id DESC").First(&s)
		ids = append(ids, s.ID)
	}
	now := time.Now()
	f.db.Model(&model.OAuthSession{}).Where("id = ?", ids[0]).Updates(map[string]any{"created_at": now.Add(-72 * time.Hour), "last_used_at": now.Add(-72 * time.Hour)})
	f.db.Model(&model.OAuthSession{}).Where("id = ?", ids[1]).Updates(map[string]any{"created_at": now.Add(-48 * time.Hour), "last_used_at": now.Add(-48 * time.Hour)})
	if f.activeDevices() != 2 {
		t.Fatalf("setup: active=%d", f.activeDevices())
	}
	if _, err := f.login(t, &g, "App/0.3", "1.1.1.1", "pc-1"); err != nil {
		t.Fatalf("login blocked by abandoned sessions: %v", err)
	}
	if n := f.activeDevices(); n != 1 {
		t.Fatalf("after re-login only the new session should remain, active=%d", n)
	}
}
