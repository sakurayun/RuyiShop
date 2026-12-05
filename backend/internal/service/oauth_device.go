package service

import (
	"errors"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 设备（登录会话）管理。
//
// 一次授权码换票 = 一个会话 = 一台设备；刷新令牌轮换出的新令牌沿用原会话。
// 设备数上限：用户单独上限（oauth_user_device_limits）优先，否则取商品全局上限
// （products.oauth_max_devices），0 表示不限。超限时不会自动踢掉旧设备。

const (
	oauthDeviceLimitMax   = 1000 // 上限取值的合理范围，防误填
	oauthSessionHistoryN  = 200  // 单个用户设备历史最多返回条数
	oauthDeviceUserPageSz = 20
)

var (
	ErrOAuthSessionNotFound  = errors.New("设备会话不存在")
	ErrOAuthDeviceLimitRange = errors.New("设备上限需在 0~1000 之间（0 表示不限）")
	ErrOAuthAppNotBound      = errors.New("该商品尚未启用登录授权")
)

// OAuthDeviceInfo 客户端在令牌端点可选上报的设备信息（device_id / device_name）。
type OAuthDeviceInfo struct {
	ID   string
	Name string
}

// cleanDeviceText 去掉控制字符并截断，设备信息来自客户端，只做展示与匹配。
func cleanDeviceText(v string, max int) string {
	v = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(v))
	return truncate(v, max)
}

func (d OAuthDeviceInfo) clean() OAuthDeviceInfo {
	return OAuthDeviceInfo{ID: cleanDeviceText(d.ID, 128), Name: cleanDeviceText(d.Name, 200)}
}

// activeSessions 活跃会话：未结束且最新令牌的 refresh 未过期。
func activeSessions(tx *gorm.DB) *gorm.DB {
	return tx.Model(&model.OAuthSession{}).Where("ended_at IS NULL AND expires_at > ?", time.Now())
}

// deviceLimitFor 某用户在某应用上的有效设备上限（0 = 不限）。
func (s *OAuthService) deviceLimitFor(tx *gorm.DB, c *model.OAuthClient, userID uint) int {
	if c == nil || c.ProductID == nil || *c.ProductID == 0 {
		return 0
	}
	var o model.OAuthUserDeviceLimit
	if err := tx.Where("product_id = ? AND user_id = ?", *c.ProductID, userID).First(&o).Error; err == nil {
		return o.MaxDevices
	}
	var p model.Product
	if tx.Select("oauth_max_devices").First(&p, *c.ProductID).Error != nil {
		return 0
	}
	return p.OAuthMaxDevices
}

// activeSessionCount 统计活跃设备数。excludeDeviceID 非空时不计同一设备的旧会话——它会被新登录接替。
func activeSessionCount(tx *gorm.DB, clientID string, userID uint, excludeDeviceID string) int64 {
	q := activeSessions(tx).Where("client_id = ? AND user_id = ?", clientID, userID)
	if excludeDeviceID != "" {
		q = q.Where("device_id <> ?", excludeDeviceID)
	}
	var n int64
	q.Count(&n)
	return n
}

func (s *OAuthService) assertDeviceSlot(tx *gorm.DB, c *model.OAuthClient, userID uint, deviceID string) error {
	max := s.deviceLimitFor(tx, c, userID)
	if max <= 0 {
		return nil
	}
	if activeSessionCount(tx, c.ClientID, userID, deviceID) >= int64(max) {
		return ErrOAuthDeviceLimit
	}
	return nil
}

// endSessions 结束满足条件的活跃会话，并吊销其全部令牌。返回结束的会话数。
func endSessions(tx *gorm.DB, scope func(*gorm.DB) *gorm.DB, reason string, by uint) (int64, error) {
	var ids []uint
	if err := scope(tx.Model(&model.OAuthSession{}).Where("ended_at IS NULL")).Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	now := time.Now()
	if err := tx.Model(&model.OAuthSession{}).Where("id IN ? AND ended_at IS NULL", ids).
		Updates(map[string]any{"ended_at": now, "end_reason": reason, "ended_by": by}).Error; err != nil {
		return 0, err
	}
	if err := tx.Model(&model.OAuthToken{}).Where("session_id IN ? AND revoked = false", ids).
		Update("revoked", true).Error; err != nil {
		return 0, err
	}
	return int64(len(ids)), nil
}

// ============================ 视图 ============================

// OAuthSessionView 设备（登录会话）视图。
type OAuthSessionView struct {
	ID         uint       `json:"id"`
	GrantID    uint       `json:"grant_id"`
	DeviceID   string     `json:"device_id"`
	DeviceName string     `json:"device_name"`
	UserAgent  string     `json:"user_agent"`
	IP         string     `json:"ip"`
	FirstIP    string     `json:"first_ip"`
	Active     bool       `json:"active"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	EndedAt    *time.Time `json:"ended_at"`
	EndReason  string     `json:"end_reason"`
	// Online 由客户端心跳决定（见 oauth_heartbeat.go）。
	Online      bool       `json:"online"`
	LastSeenAt  *time.Time `json:"last_seen_at"`
	OnlineSince *time.Time `json:"online_since"`
	AppVersion  string     `json:"app_version"`
}

func sessionView(x model.OAuthSession, now time.Time) OAuthSessionView {
	return OAuthSessionView{
		ID: x.ID, GrantID: x.GrantID, DeviceID: x.DeviceID, DeviceName: x.DeviceName,
		UserAgent: x.UserAgent, IP: x.IP, FirstIP: x.FirstIP,
		Active:    x.EndedAt == nil && x.ExpiresAt.After(now),
		CreatedAt: x.CreatedAt, LastUsedAt: x.LastUsedAt, ExpiresAt: x.ExpiresAt,
		EndedAt: x.EndedAt, EndReason: x.EndReason,
		Online: sessionOnline(x, now), LastSeenAt: x.LastSeenAt, OnlineSince: x.OnlineSince, AppVersion: x.AppVersion,
	}
}

func sessionViews(rows []model.OAuthSession) []OAuthSessionView {
	now := time.Now()
	out := make([]OAuthSessionView, 0, len(rows))
	for _, x := range rows {
		out = append(out, sessionView(x, now))
	}
	return out
}

// ============================ 用户自助 ============================

// ListGrantSessions 用户查看某授权下的设备。includeEnded=true 时带上已退出的登录历史。
func (s *OAuthService) ListGrantSessions(userID, grantID uint, includeEnded bool) ([]OAuthSessionView, error) {
	if _, err := s.loadUserGrant(userID, grantID); err != nil {
		return nil, err
	}
	q := s.db.Model(&model.OAuthSession{}).Where("grant_id = ? AND user_id = ?", grantID, userID)
	if includeEnded {
		q = q.Limit(oauthSessionHistoryN)
	} else {
		q = activeSessions(s.db).Where("grant_id = ? AND user_id = ?", grantID, userID)
	}
	var rows []model.OAuthSession
	if err := q.Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return sessionViews(rows), nil
}

// RevokeUserSession 用户退出自己的某台设备。
func (s *OAuthService) RevokeUserSession(userID, sessionID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		n, err := endSessions(tx, func(q *gorm.DB) *gorm.DB {
			return q.Where("id = ? AND user_id = ?", sessionID, userID)
		}, model.OAuthSessionEndUser, userID)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrOAuthSessionNotFound
		}
		return nil
	})
}

// EndUserSessions 结束该用户在所有应用上的登录会话（密码修改 / 重置后调用），
// exceptSessionID 非 0 时保留这一台（发起改密的设备）。实现 AuthService 的 OAuthSessionEnder。
func (s *OAuthService) EndUserSessions(userID, exceptSessionID uint, reason string) (int64, error) {
	var n int64
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var err error
		n, err = endSessions(tx, func(q *gorm.DB) *gorm.DB {
			q = q.Where("user_id = ?", userID)
			if exceptSessionID != 0 {
				q = q.Where("id <> ?", exceptSessionID)
			}
			return q
		}, reason, userID)
		return err
	})
	return n, err
}

// ============================ 管理：应用设备 ============================

// SetAppDeviceLimit 修改应用的全局设备上限（不影响已登录的设备，只拦截新登录）。
func (s *OAuthService) SetAppDeviceLimit(productID uint, max int) error {
	if max < 0 || max > oauthDeviceLimitMax {
		return ErrOAuthDeviceLimitRange
	}
	if _, err := s.loadApplicationProduct(productID); err != nil {
		return err
	}
	return s.db.Model(&model.Product{}).Where("id = ?", productID).Update("oauth_max_devices", max).Error
}

// deviceAppClient 取应用程序商品绑定的 OAuth 客户端；未绑定时报错。
func (s *OAuthService) deviceAppClient(productID uint) (*model.Product, *model.OAuthClient, error) {
	p, err := s.loadApplicationProduct(productID)
	if err != nil {
		return nil, nil, err
	}
	c, err := s.clientByProductID(productID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return p, nil, ErrOAuthAppNotBound
	}
	if err != nil {
		return nil, nil, err
	}
	return p, c, nil
}

// OAuthDeviceUserView 应用下的一个用户：设备数、有效上限、是否单独配置。
type OAuthDeviceUserView struct {
	UserID        uint       `json:"user_id"`
	Username      string     `json:"username"`
	Nickname      string     `json:"nickname"`
	Avatar        string     `json:"avatar"`
	GrantStatus   *int       `json:"grant_status"` // nil = 从未授权
	ActiveDevices int64      `json:"active_devices"`
	OnlineDevices int64      `json:"online_devices"`
	TotalSessions int64      `json:"total_sessions"`
	LastUsedAt    *time.Time `json:"last_used_at"`
	// OverrideMax 单独上限；nil 表示沿用应用全局上限。
	OverrideMax    *int   `json:"override_max"`
	OverrideNote   string `json:"override_note"`
	EffectiveLimit int    `json:"effective_limit"`
}

type OAuthDeviceUserPage struct {
	Items      []OAuthDeviceUserView `json:"items"`
	Total      int64                 `json:"total"`
	Page       int                   `json:"page"`
	Size       int                   `json:"size"`
	MaxDevices int                   `json:"max_devices"`
}

// ListAppDeviceUsers 列出应用下的用户：只列授权过、登录过或单独配置过上限的用户。
// 关键词只在这批用户里找（用户名 / 昵称子串、用户 ID 与手机号整段相等），不再扫全平台账号——
// 店员没有 user:read，不能借此枚举平台用户或逐位试出别人的手机号（NV-27）。
func (s *OAuthService) ListAppDeviceUsers(productID uint, keyword string, page, size int) (*OAuthDeviceUserPage, error) {
	p, c, err := s.deviceAppClient(productID)
	if err != nil {
		return nil, err
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = oauthDeviceUserPageSz
	}
	q := s.db.Model(&model.User{}).Where("(id IN (?) OR id IN (?) OR id IN (?))",
		s.db.Model(&model.OAuthGrant{}).Select("user_id").Where("client_id = ?", c.ClientID),
		s.db.Model(&model.OAuthSession{}).Select("user_id").Where("client_id = ?", c.ClientID),
		s.db.Model(&model.OAuthUserDeviceLimit{}).Select("user_id").Where("product_id = ?", productID))
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		// 与授权发放的用户搜索（grantUserMatch）同一规则：转义 LIKE 通配符，手机号只做整段匹配。
		q = grantUserMatch(q, "", keyword, true)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var users []model.User
	// 最近活跃的排前面；从未登录过的按用户 id 倒序。
	lastUse := s.db.Model(&model.OAuthSession{}).Select("MAX(COALESCE(last_used_at, created_at))").
		Where("oauth_sessions.user_id = users.id AND client_id = ?", c.ClientID)
	if err := q.Select("id", "username", "nickname", "avatar").
		Order(clause.OrderBy{Expression: clause.Expr{SQL: "(?) DESC NULLS LAST, id DESC", Vars: []any{lastUse}}}).
		Offset((page - 1) * size).Limit(size).Find(&users).Error; err != nil {
		return nil, err
	}
	res := &OAuthDeviceUserPage{Items: s.deviceUserViews(p, c, users), Total: total, Page: page, Size: size, MaxDevices: p.OAuthMaxDevices}
	return res, nil
}

// AppDeviceUser 应用下的一个用户（超管的用户详情页）：和用户列表里的一行相同。
// 不是这个应用的用户（没授权、没登录过、也没单独配置）= ErrUserNotFound。
func (s *OAuthService) AppDeviceUser(productID, userID uint) (*OAuthDeviceUserView, error) {
	p, c, err := s.deviceAppClient(productID)
	if err != nil {
		return nil, err
	}
	var users []model.User
	if err := s.db.Select("id", "username", "nickname", "avatar").
		Where("id = ? AND (id IN (?) OR id IN (?) OR id IN (?))", userID,
			s.db.Model(&model.OAuthGrant{}).Select("user_id").Where("client_id = ?", c.ClientID),
			s.db.Model(&model.OAuthSession{}).Select("user_id").Where("client_id = ?", c.ClientID),
			s.db.Model(&model.OAuthUserDeviceLimit{}).Select("user_id").Where("product_id = ?", productID)).
		Limit(1).Find(&users).Error; err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, ErrUserNotFound
	}
	v := s.deviceUserViews(p, c, users)[0]
	return &v, nil
}

// deviceUserViews 给一批用户补上授权状态、设备数与上限（按 users 的顺序）。
func (s *OAuthService) deviceUserViews(p *model.Product, c *model.OAuthClient, users []model.User) []OAuthDeviceUserView {
	out := []OAuthDeviceUserView{}
	if len(users) == 0 {
		return out
	}
	productID := p.ID
	uids := make([]uint, 0, len(users))
	for _, u := range users {
		uids = append(uids, u.ID)
	}
	grants := map[uint]int{}
	{
		var gs []model.OAuthGrant
		s.db.Select("user_id", "status").Where("client_id = ? AND user_id IN ?", c.ClientID, uids).Find(&gs)
		for _, g := range gs {
			grants[g.UserID] = g.Status
		}
	}
	overrides := map[uint]model.OAuthUserDeviceLimit{}
	{
		var os []model.OAuthUserDeviceLimit
		s.db.Where("product_id = ? AND user_id IN ?", productID, uids).Find(&os)
		for _, o := range os {
			overrides[o.UserID] = o
		}
	}
	type stat struct {
		UserID  uint
		Active  int64
		Online  int64
		Total   int64
		LastUse *time.Time
	}
	stats := map[uint]stat{}
	{
		var rows []stat
		now := time.Now()
		s.db.Model(&model.OAuthSession{}).
			Select("user_id, "+
				"count(*) FILTER (WHERE ended_at IS NULL AND expires_at > ?) AS active, "+
				"count(*) FILTER (WHERE ended_at IS NULL AND expires_at > ? AND last_seen_at > ?) AS online, "+
				"count(*) AS total, MAX(COALESCE(last_used_at, created_at)) AS last_use", now, now, now.Add(-oauthOnlineWindow)).
			Where("client_id = ? AND user_id IN ?", c.ClientID, uids).Group("user_id").Scan(&rows)
		for _, r := range rows {
			stats[r.UserID] = r
		}
	}
	for _, u := range users {
		st := stats[u.ID]
		v := OAuthDeviceUserView{
			UserID: u.ID, Username: u.Username, Nickname: u.Nickname, Avatar: u.Avatar,
			ActiveDevices: st.Active, OnlineDevices: st.Online, TotalSessions: st.Total, LastUsedAt: st.LastUse,
			EffectiveLimit: p.OAuthMaxDevices,
		}
		if gs, ok := grants[u.ID]; ok {
			v.GrantStatus = &gs
		}
		if o, ok := overrides[u.ID]; ok {
			max := o.MaxDevices
			v.OverrideMax, v.OverrideNote, v.EffectiveLimit = &max, o.Note, max
		}
		out = append(out, v)
	}
	return out
}

// SetUserDeviceLimit 设置或清除用户在该应用上的单独上限。max=nil 表示恢复为全局上限。
func (s *OAuthService) SetUserDeviceLimit(productID, userID, operatorID uint, max *int, note string) error {
	if _, err := s.loadApplicationProduct(productID); err != nil {
		return err
	}
	var u model.User
	if err := s.db.Select("id").First(&u, userID).Error; err != nil {
		return ErrUserNotFound
	}
	if max == nil {
		return s.db.Where("product_id = ? AND user_id = ?", productID, userID).Delete(&model.OAuthUserDeviceLimit{}).Error
	}
	if *max < 0 || *max > oauthDeviceLimitMax {
		return ErrOAuthDeviceLimitRange
	}
	row := model.OAuthUserDeviceLimit{
		ProductID: productID, UserID: userID, MaxDevices: *max,
		Note: truncate(strings.TrimSpace(note), 200), UpdatedBy: operatorID,
	}
	return s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "product_id"}, {Name: "user_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"max_devices", "note", "updated_by", "updated_at"}),
	}).Create(&row).Error
}

// ListUserDeviceSessions 某用户在该应用上的设备：当前在线的与历史登录（最近 200 条）。
func (s *OAuthService) ListUserDeviceSessions(productID, userID uint) ([]OAuthSessionView, error) {
	_, c, err := s.deviceAppClient(productID)
	if err != nil {
		return nil, err
	}
	var rows []model.OAuthSession
	if err := s.db.Where("client_id = ? AND user_id = ?", c.ClientID, userID).
		Order("id DESC").Limit(oauthSessionHistoryN).Find(&rows).Error; err != nil {
		return nil, err
	}
	return sessionViews(rows), nil
}

// AdminEndSession 管理员撤销某台设备的登录。会话必须属于该应用。
func (s *OAuthService) AdminEndSession(productID, sessionID, operatorID uint) error {
	_, c, err := s.deviceAppClient(productID)
	if err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		n, err := endSessions(tx, func(q *gorm.DB) *gorm.DB {
			return q.Where("id = ? AND client_id = ?", sessionID, c.ClientID)
		}, model.OAuthSessionEndAdmin, operatorID)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrOAuthSessionNotFound
		}
		return nil
	})
}
