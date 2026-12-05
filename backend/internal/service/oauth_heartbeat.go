package service

import (
	"context"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 在线状态：客户端运行期间每 OAuthHeartbeatInterval 调一次心跳；最近一次心跳在 oauthOnlineWindow 内即在线。
// 窗口取两个半心跳间隔，偶尔丢一次心跳（网络抖动）不会被判离线。客户端退出时上报下线，立即离线。
const (
	OAuthHeartbeatInterval = 60 * time.Second
	oauthOnlineWindow      = 150 * time.Second
)

// OAuthHeartbeatInput 心跳上报。Online=false 表示客户端正在退出。
type OAuthHeartbeatInput struct {
	Online     *bool  `json:"online"`
	AppVersion string `json:"app_version"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
}

// OAuthHeartbeatResult 返回下一次心跳的间隔，服务端可以据此调节频率。
type OAuthHeartbeatResult struct {
	IntervalSec int  `json:"interval_sec"`
	Online      bool `json:"online"`
}

// onlineSessions 在线会话：登录有效且最近一次心跳在窗口内。
func onlineSessions(db *gorm.DB) *gorm.DB {
	now := time.Now()
	return db.Model(&model.OAuthSession{}).
		Where("ended_at IS NULL AND expires_at > ? AND last_seen_at > ?", now, now.Add(-oauthOnlineWindow))
}

func sessionOnline(s model.OAuthSession, now time.Time) bool {
	return s.EndedAt == nil && s.ExpiresAt.After(now) && s.LastSeenAt != nil && now.Sub(*s.LastSeenAt) < oauthOnlineWindow
}

// Heartbeat 记录一次心跳。rawToken 为已通过 OAuthRequired 校验的 access token。
func (s *OAuthService) Heartbeat(ctx context.Context, rawToken string, in OAuthHeartbeatInput) (*OAuthHeartbeatResult, error) {
	res := &OAuthHeartbeatResult{IntervalSec: int(OAuthHeartbeatInterval / time.Second)}
	db := s.db.WithContext(ctx)
	var tok model.OAuthToken
	if err := db.Select("id", "session_id").Where("access_token_hash = ?", sha256Hex(rawToken)).First(&tok).Error; err != nil {
		return nil, ErrOAuthTokenInvalid
	}
	if tok.SessionID == 0 {
		return res, nil
	}
	var sess model.OAuthSession
	if err := db.First(&sess, tok.SessionID).Error; err != nil || sess.EndedAt != nil {
		return nil, ErrOAuthTokenInvalid
	}
	now := time.Now()
	if in.Online != nil && !*in.Online {
		return res, db.Model(&sess).Updates(map[string]any{"last_seen_at": nil, "online_since": nil}).Error
	}
	updates := map[string]any{"last_seen_at": now}
	if !sessionOnline(sess, now) {
		updates["online_since"] = now
	}
	if v := cleanDeviceText(in.AppVersion, 40); v != "" {
		updates["app_version"] = v
	}
	// 旧会话没有设备信息时顺带补上（与刷新令牌的规则一致：device_id 一经设置不再改）。
	if id := cleanDeviceText(in.DeviceID, 128); id != "" && sess.DeviceID == "" {
		updates["device_id"] = id
	}
	if name := cleanDeviceText(in.DeviceName, 200); name != "" && name != sess.DeviceName {
		updates["device_name"] = name
	}
	if err := db.Model(&sess).Updates(updates).Error; err != nil {
		return nil, err
	}
	res.Online = true
	return res, nil
}

// OAuthOnlineDeviceView 应用当前在线的一台设备（含用户信息）。
type OAuthOnlineDeviceView struct {
	OAuthSessionView
	UserID   uint   `json:"user_id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

// ListOnlineDevices 应用当前在线的设备，按上线时间倒序（最新上线的在前）。
func (s *OAuthService) ListOnlineDevices(productID uint) ([]OAuthOnlineDeviceView, error) {
	_, c, err := s.deviceAppClient(productID)
	if err != nil {
		return nil, err
	}
	var rows []model.OAuthSession
	if err := onlineSessions(s.db).Where("client_id = ?", c.ClientID).
		Order("online_since DESC NULLS LAST, id DESC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]OAuthOnlineDeviceView, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	uids := make([]uint, 0, len(rows))
	for _, r := range rows {
		uids = append(uids, r.UserID)
	}
	var users []model.User
	if err := s.db.Select("id", "username", "nickname", "avatar").Where("id IN ?", uids).Find(&users).Error; err != nil {
		return nil, err
	}
	byID := map[uint]model.User{}
	for _, u := range users {
		byID[u.ID] = u
	}
	now := time.Now()
	for _, r := range rows {
		u := byID[r.UserID]
		out = append(out, OAuthOnlineDeviceView{OAuthSessionView: sessionView(r, now),
			UserID: r.UserID, Username: u.Username, Nickname: u.Nickname, Avatar: u.Avatar})
	}
	return out, nil
}
