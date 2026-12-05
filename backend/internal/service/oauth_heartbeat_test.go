package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

func boolPtr(v bool) *bool { return &v }

// 心跳：上报后在线、连续心跳不重置上线时间、退出通知立即离线、心跳超时自动离线；
// 应用概况 / 用户列表 / 在线列表的统计与之一致。
func TestOAuthHeartbeatOnlineTracking(t *testing.T) {
	f, g := newOAuthDeviceFixture(t, 5)
	ctx := context.Background()
	a, err := f.login(t, &g, "Owl/0.3", "1.1.1.1", "pc-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "Owl/0.3", "2.2.2.2", "pc-b"); err != nil {
		t.Fatal(err)
	}

	online := func() []OAuthOnlineDeviceView {
		t.Helper()
		items, err := f.svc.ListOnlineDevices(f.prod.ID)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	if n := len(online()); n != 0 {
		t.Fatalf("no heartbeat yet, online=%d", n)
	}

	res, err := f.svc.Heartbeat(ctx, a.AccessToken, OAuthHeartbeatInput{AppVersion: "0.3.1", DeviceName: "工作室电脑"})
	if err != nil || !res.Online || res.IntervalSec != 60 {
		t.Fatalf("heartbeat = %+v %v", res, err)
	}
	items := online()
	if len(items) != 1 || items[0].DeviceID != "pc-a" || items[0].AppVersion != "0.3.1" ||
		items[0].DeviceName != "工作室电脑" || items[0].UserID != f.user.ID || items[0].Username != f.user.Username ||
		!items[0].Online || items[0].OnlineSince == nil {
		t.Fatalf("online list = %+v", items)
	}
	since := *items[0].OnlineSince

	// 连续心跳：上线时间不变，最后心跳前移
	time.Sleep(20 * time.Millisecond)
	if _, err := f.svc.Heartbeat(ctx, a.AccessToken, OAuthHeartbeatInput{}); err != nil {
		t.Fatal(err)
	}
	items = online()
	if !items[0].OnlineSince.Equal(since) || !items[0].LastSeenAt.After(since) {
		t.Fatalf("continuous heartbeat must keep online_since: %+v", items[0])
	}

	// 用户列表的在线统计
	page, _ := f.svc.ListAppDeviceUsers(f.prod.ID, "", 1, 20)
	if len(page.Items) != 1 || page.Items[0].OnlineDevices != 1 || page.Items[0].ActiveDevices != 2 {
		t.Fatalf("user stats = %+v", page.Items)
	}

	// 心跳超时：最后心跳早于在线窗口 → 离线；再次心跳重新开始计上线时间
	f.db.Model(&model.OAuthSession{}).Where("device_id = ?", "pc-a").
		Update("last_seen_at", time.Now().Add(-oauthOnlineWindow-time.Second))
	if n := len(online()); n != 0 {
		t.Fatalf("stale heartbeat should be offline, online=%d", n)
	}
	if _, err := f.svc.Heartbeat(ctx, a.AccessToken, OAuthHeartbeatInput{}); err != nil {
		t.Fatal(err)
	}
	items = online()
	if len(items) != 1 || !items[0].OnlineSince.After(since) {
		t.Fatalf("reconnect should restart online_since: %+v", items)
	}

	// 退出通知：立即离线
	if _, err := f.svc.Heartbeat(ctx, a.AccessToken, OAuthHeartbeatInput{Online: boolPtr(false)}); err != nil {
		t.Fatal(err)
	}
	if n := len(online()); n != 0 {
		t.Fatalf("offline notice ignored, online=%d", n)
	}

	// 设备被撤销后，心跳不能让它重新上线
	var s model.OAuthSession
	f.db.Where("device_id = ?", "pc-a").First(&s)
	if err := f.svc.AdminEndSession(f.prod.ID, s.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Heartbeat(ctx, a.AccessToken, OAuthHeartbeatInput{}); !errors.Is(err, ErrOAuthTokenInvalid) {
		t.Fatalf("heartbeat on ended session err = %v", err)
	}
	if _, err := f.svc.Heartbeat(ctx, "pso_unknown", OAuthHeartbeatInput{}); !errors.Is(err, ErrOAuthTokenInvalid) {
		t.Fatalf("unknown token err = %v", err)
	}
}
