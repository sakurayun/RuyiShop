package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/model"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/gorm"
)

// 应用内登录（第一方客户端）。
//
// 自家桌面端（OAuthClient.NativeLogin=true）不必跳浏览器授权页：用户在应用里
// 输入手机号验证码或账号密码，校验通过后直接签发该应用的 OAuth 令牌。复用授权码流程的
// grant / 会话 / 设备名额体系，网页 JWT 不出服务端。
//
// 相比网页登录多出的约束：
//   - 只对 NativeLogin 客户端开放（第三方应用永远拿不到用户的密码 / 验证码）；
//   - 必须上报 device_id（设备名额按它计），必须勾选同意协议；
//   - 设备已满时不直接失败：返回一次性续登凭据 + 设备列表，用户选好要退出的设备后续登。

const (
	oauthLoginTicketPrefix = "pso_lt_"
	oauthLoginTicketRedis  = "pointshop:oauth:native:lt:"
	oauthLoginTicketTTL    = 5 * time.Minute

	NativeLoginMethodSMS      = "sms"
	NativeLoginMethodPassword = "password"
)

var (
	ErrOAuthNativeDisabled = errors.New("该应用不支持应用内登录，请使用浏览器登录")
	ErrOAuthNativeTerms    = errors.New("请先阅读并同意《用户协议》和《隐私政策》")
	ErrOAuthNativeDevice   = errors.New("缺少设备标识，请升级客户端后重试")
	ErrOAuthLoginTicket    = errors.New("登录已过期，请重新登录")
)

// NativeLoginBase 三个登录端点共有的字段。
type NativeLoginBase struct {
	ClientID   string `json:"client_id"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	AgreeTerms bool   `json:"agree_terms"`
}

type NativeSMSLoginInput struct {
	NativeLoginBase
	Phone string `json:"phone"`
	Code  string `json:"code"`
}

type NativePasswordLoginInput struct {
	NativeLoginBase
	// Account 用户名，或已绑定的手机号。
	Account  string `json:"account"`
	Password string `json:"password"`
}

type NativeResumeInput struct {
	ClientID   string `json:"client_id"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
	Ticket     string `json:"login_ticket"`
	// EndSessionIDs 要退出的设备（会话 ID）。只会结束本人在该应用上的会话。
	EndSessionIDs []uint `json:"end_session_ids"`
}

// NativeLoginUser 登录结果里的账号概要（客户端据 profile_required 决定是否进入完善资料）。
type NativeLoginUser struct {
	ID              uint   `json:"id"`
	Username        string `json:"username"`
	Nickname        string `json:"nickname"`
	Avatar          string `json:"avatar"`
	ProfileRequired bool   `json:"profile_required"`
	PasswordSet     bool   `json:"password_set"`
}

func nativeLoginUser(u *model.User) NativeLoginUser {
	v := NativeLoginUser{
		ID: u.ID, Username: u.Username, Nickname: u.Nickname, Avatar: u.Avatar,
		ProfileRequired: u.ProfileIncomplete(), PasswordSet: u.PasswordSet,
	}
	// 占位用户名可能就是手机号（历史数据），不回给客户端展示。
	if u.UsernameIsPhonePlaceholder() {
		v.Username = ""
	}
	return v
}

type NativeLoginResult struct {
	Token *OAuthTokenResult `json:"token"`
	User  NativeLoginUser   `json:"user"`
}

// NativeDeviceView 设备已满时给用户挑选的设备（不含 IP / UA）。
type NativeDeviceView struct {
	ID         uint       `json:"id"`
	DeviceName string     `json:"device_name"`
	AppVersion string     `json:"app_version"`
	Online     bool       `json:"online"`
	LastUsedAt *time.Time `json:"last_used_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

// NativeDeviceLimitError 设备已满：带一次性续登凭据与当前登录中的设备。
// errors.Is(err, ErrOAuthDeviceLimit) 成立。
type NativeDeviceLimitError struct {
	Ticket     string             `json:"login_ticket"`
	MaxDevices int                `json:"max_devices"`
	Devices    []NativeDeviceView `json:"devices"`
}

func (e *NativeDeviceLimitError) Error() string {
	return fmt.Sprintf("最多同时登录 %d 台设备，请选择要退出的设备", e.MaxDevices)
}
func (e *NativeDeviceLimitError) Is(target error) bool { return target == ErrOAuthDeviceLimit }

// NativeLoginConfig 客户端登录页需要的公开配置。
type NativeLoginConfig struct {
	EmailRegisterEnabled bool   `json:"email_register_enabled"`
	NativeLogin          bool   `json:"native_login"`
	PhoneLoginEnabled    bool   `json:"phone_login_enabled"`
	PhoneRegisterEnabled bool   `json:"phone_register_enabled"`
	SMSReady             bool   `json:"sms_ready"`
	CaptchaEnabled       bool   `json:"captcha_enabled"`
	CaptchaPage          string `json:"captcha_page"`
	TermsURL             string `json:"terms_url"`
	PrivacyURL           string `json:"privacy_url"`
	AgreementVersion     string `json:"agreement_version"`
}

type nativeTicket struct {
	ClientID string `json:"client_id"`
	UserID   uint   `json:"user_id"`
	DeviceID string `json:"device_id"`
	Method   string `json:"method"`
	IssuedAt int64  `json:"iat"`
}

// loginTicketStore 续登凭据存储：一次性取走。生产走 Redis；Redis 未初始化时（单测）用进程内。
type loginTicketStore interface {
	Put(ctx context.Context, key, val string, ttl time.Duration) error
	Take(ctx context.Context, key string) (string, bool)
}

type redisTickets struct{}

func (redisTickets) Put(ctx context.Context, key, val string, ttl time.Duration) error {
	return rds.PutEphemeral(ctx, key, val, ttl)
}
func (redisTickets) Take(ctx context.Context, key string) (string, bool) {
	return rds.TakeEphemeral(ctx, key)
}

type memoryTicket struct {
	val   string
	until time.Time
}

type memoryTickets struct {
	mu   sync.Mutex
	rows map[string]memoryTicket
}

func newMemoryTickets() *memoryTickets { return &memoryTickets{rows: map[string]memoryTicket{}} }

func (m *memoryTickets) Put(_ context.Context, key, val string, ttl time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for k, v := range m.rows {
		if now.After(v.until) {
			delete(m.rows, k)
		}
	}
	m.rows[key] = memoryTicket{val: val, until: now.Add(ttl)}
	return nil
}

func (m *memoryTickets) Take(_ context.Context, key string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	delete(m.rows, key)
	if !ok || time.Now().After(row.until) {
		return "", false
	}
	return row.val, true
}

// OAuthNativeService 应用内登录。
type OAuthNativeService struct {
	oauth   *OAuthService
	auth    *AuthService
	tickets loginTicketStore
}

func NewOAuthNative(oauth *OAuthService, auth *AuthService) *OAuthNativeService {
	var tickets loginTicketStore = redisTickets{}
	if rds.Client == nil {
		tickets = newMemoryTickets()
	}
	return &OAuthNativeService{oauth: oauth, auth: auth, tickets: tickets}
}

// nativeClient 取启用、已绑定应用程序商品、且开了应用内登录的客户端。
func (s *OAuthNativeService) nativeClient(clientID string) (*model.OAuthClient, error) {
	c, err := s.oauth.loadEnabledClient(clientID)
	if err != nil {
		return nil, err
	}
	if !c.NativeLogin {
		return nil, ErrOAuthNativeDisabled
	}
	return c, nil
}

// Config 登录页公开配置。client 未开应用内登录时 native_login=false，客户端据此只给浏览器登录。
func (s *OAuthNativeService) Config(ctx context.Context, clientID string) (*NativeLoginConfig, error) {
	out := &NativeLoginConfig{
		EmailRegisterEnabled: s.auth.EmailEnabledContext(ctx),
		CaptchaPage:          "/app/captcha",
		TermsURL:             "/legal/terms",
		PrivacyURL:           "/legal/privacy",
		AgreementVersion:     s.auth.TermsVersion(ctx),
	}
	// 应用不存在 / 停用 / 未绑定商品 / 没开应用内登录：都只是「这里不能应用内登录」，客户端改走浏览器。
	_, err := s.nativeClient(clientID)
	out.NativeLogin = err == nil
	if settings := s.auth.SMSSettings(); settings != nil {
		pub, err := settings.PublicConfig(ctx)
		if err != nil {
			return nil, err
		}
		out.PhoneLoginEnabled = pub.PhoneLoginEnabled
		out.PhoneRegisterEnabled = pub.PhoneRegisterEnabled
		out.SMSReady = pub.SMSReady
		out.CaptchaEnabled = pub.Captcha.Enabled
	} else if rt, err := s.auth.smsRuntime(ctx); err == nil {
		// 单测：没有后台配置服务，按注入的客户端判断。
		ready := rt.client != nil && rt.client.Configured()
		out.SMSReady = ready
		out.PhoneLoginEnabled = rt.cfg.PhoneLoginEnabled && ready
		out.PhoneRegisterEnabled = rt.cfg.PhoneRegisterEnabled
		out.CaptchaEnabled = rt.captcha != nil
	}
	return out, nil
}

func (s *OAuthNativeService) prepare(in NativeLoginBase) (*model.OAuthClient, OAuthDeviceInfo, error) {
	c, err := s.nativeClient(in.ClientID)
	if err != nil {
		return nil, OAuthDeviceInfo{}, err
	}
	dev := OAuthDeviceInfo{ID: in.DeviceID, Name: in.DeviceName}.clean()
	if dev.ID == "" {
		return nil, OAuthDeviceInfo{}, ErrOAuthNativeDevice
	}
	if !in.AgreeTerms {
		return nil, OAuthDeviceInfo{}, ErrOAuthNativeTerms
	}
	return c, dev, nil
}

// LoginSMS 手机号 + 验证码登录（未注册号码按后台开关自动开户）。
func (s *OAuthNativeService) LoginSMS(ctx context.Context, in NativeSMSLoginInput, ua, ip string) (*NativeLoginResult, error) {
	c, dev, err := s.prepare(in.NativeLoginBase)
	if err != nil {
		return nil, err
	}
	u, err := s.auth.AuthenticateSMS(ctx, in.Phone, in.Code)
	if err != nil {
		return nil, err
	}
	return s.finish(ctx, c, u, dev, NativeLoginMethodSMS, true, ua, ip)
}

// LoginPassword 账号（用户名或已绑定手机号）+ 密码登录。
func (s *OAuthNativeService) LoginPassword(ctx context.Context, in NativePasswordLoginInput, ua, ip string) (*NativeLoginResult, error) {
	c, dev, err := s.prepare(in.NativeLoginBase)
	if err != nil {
		return nil, err
	}
	u, err := s.auth.AuthenticatePassword(ctx, in.Account, in.Password, true)
	if err != nil {
		return nil, err
	}
	s.auth.markLoggedIn(ctx, u)
	return s.finish(ctx, c, u, dev, NativeLoginMethodPassword, true, ua, ip)
}

// Resume 设备已满后的续登：结束用户选中的设备，再开本机会话。凭据一次性，且只认签发它的应用 + 设备。
func (s *OAuthNativeService) Resume(ctx context.Context, in NativeResumeInput, ua, ip string) (*NativeLoginResult, error) {
	c, err := s.nativeClient(in.ClientID)
	if err != nil {
		return nil, err
	}
	dev := OAuthDeviceInfo{ID: in.DeviceID, Name: in.DeviceName}.clean()
	raw, ok := s.tickets.Take(ctx, oauthLoginTicketRedis+sha256Hex(in.Ticket))
	if !ok {
		return nil, ErrOAuthLoginTicket
	}
	var t nativeTicket
	if err := json.Unmarshal([]byte(raw), &t); err != nil || t.ClientID != c.ClientID || t.DeviceID == "" || t.DeviceID != dev.ID {
		return nil, ErrOAuthLoginTicket
	}
	var u model.User
	if err := s.oauth.db.WithContext(ctx).First(&u, t.UserID).Error; err != nil || u.Status != model.UserStatusActive {
		return nil, ErrOAuthLoginTicket
	}
	if len(in.EndSessionIDs) > 0 {
		if err := s.oauth.db.Transaction(func(tx *gorm.DB) error {
			_, err := endSessions(tx, func(q *gorm.DB) *gorm.DB {
				return q.Where("id IN ? AND user_id = ? AND client_id = ?", in.EndSessionIDs, u.ID, c.ClientID)
			}, model.OAuthSessionEndUser, u.ID)
			return err
		}); err != nil {
			return nil, err
		}
	}
	return s.finish(ctx, c, &u, dev, t.Method, false, ua, ip)
}

// finish 授权 + 开会话；设备已满时签发续登凭据。agreed=true 时记下用户同意的协议版本。
func (s *OAuthNativeService) finish(ctx context.Context, c *model.OAuthClient, u *model.User, dev OAuthDeviceInfo, method string, agreed bool, ua, ip string) (*NativeLoginResult, error) {
	grant, err := s.oauth.upsertNativeGrant(c, u.ID)
	if err != nil {
		return nil, err
	}
	if agreed {
		s.auth.RecordTermsAccepted(ctx, u)
	}
	tok, _, err := s.oauth.openSessionAs(c, grant, dev, method, ua, ip)
	if errors.Is(err, ErrOAuthDeviceLimit) {
		return nil, s.deviceLimit(ctx, c, u.ID, dev.ID, method)
	}
	if err != nil {
		return nil, err
	}
	return &NativeLoginResult{Token: tok, User: nativeLoginUser(u)}, nil
}

func (s *OAuthNativeService) deviceLimit(ctx context.Context, c *model.OAuthClient, userID uint, deviceID, method string) error {
	db := s.oauth.db
	var rows []model.OAuthSession
	if err := activeSessions(db).Where("client_id = ? AND user_id = ? AND device_id <> ?", c.ClientID, userID, deviceID).
		Order("last_used_at DESC NULLS LAST, id DESC").Limit(50).Find(&rows).Error; err != nil {
		return err
	}
	now := time.Now()
	devices := make([]NativeDeviceView, 0, len(rows))
	for _, r := range rows {
		devices = append(devices, NativeDeviceView{
			ID: r.ID, DeviceName: r.DeviceName, AppVersion: r.AppVersion,
			Online: sessionOnline(r, now), LastUsedAt: r.LastUsedAt, CreatedAt: r.CreatedAt,
		})
	}
	ticket := oauthLoginTicketPrefix + randToken(32)
	payload, _ := json.Marshal(nativeTicket{ClientID: c.ClientID, UserID: userID, DeviceID: deviceID, Method: method, IssuedAt: now.Unix()})
	if err := s.tickets.Put(ctx, oauthLoginTicketRedis+sha256Hex(ticket), string(payload), oauthLoginTicketTTL); err != nil {
		return err
	}
	return &NativeDeviceLimitError{Ticket: ticket, MaxDevices: s.oauth.deviceLimitFor(db, c, userID), Devices: devices}
}
