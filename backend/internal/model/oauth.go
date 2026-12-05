package model

import "time"

// OAuth2 授权服务模型。
//
// 设计要点：
//   - OAuth token 与网页 JWT 完全隔离 —— OAuth token 是不透明随机串（前缀 pso_*），
//     DB 只存 SHA-256 哈希，明文仅在签发时返回一次。
//   - OAuthGrant 保存「用户对某应用实际授权的权限节点集合」，每次第三方请求实时读取，
//     因此撤销 / 部分撤销下一次请求即生效。
//   - RBAC 权限节点直接复用 permissions 表，OAuthScope 仅保存新增的「个人数据范围」。
//
// 命名统一前缀 OAuth / 表名 oauth_*。

// === OAuth 应用状态 ===
const (
	OAuthClientDisabled = 0 // 已禁用
	OAuthClientEnabled  = 1 // 启用
)

// === OAuth 授权状态 ===
const (
	OAuthGrantRevoked = 0 // 已撤销
	OAuthGrantActive  = 1 // 生效中
)

// OAuthClient 第三方 OAuth 应用（客户端）。由管理员在 owner 后台注册。
type OAuthClient struct {
	Base
	// ClientID 公开标识（psc_ 前缀）；SecretHash 为 client_secret 的 bcrypt 哈希。
	ClientID   string `gorm:"size:48;uniqueIndex;not null" json:"client_id"`
	SecretHash string `gorm:"size:100;not null" json:"-"`

	Name        string `gorm:"size:80;not null" json:"name"`
	Description string `gorm:"size:500" json:"description"`
	LogoURL     string `gorm:"size:500" json:"logo_url"`

	// RedirectURIs 允许的回调地址；ScopeCodes 为预设申请的权限节点。均为 JSON 字符串数组。
	RedirectURIs string `gorm:"type:text;not null" json:"redirect_uris"`
	ScopeCodes   string `gorm:"type:text;not null" json:"scope_codes"`

	// IsPublic 标识「公共客户端」（原生 / 纯前端）。这类客户端无法安全保管 client_secret，
	// 令牌端点改由 PKCE 证明其身份、不再校验 secret。详见 RFC 8252。
	IsPublic bool `gorm:"not null;default:false" json:"is_public"`

	// NativeLogin 第一方客户端：允许在应用内直接用短信 / 密码登录（/oauth/native/*），
	// 不经浏览器授权页。只给自家桌面端打开 —— 第三方应用拿到用户密码是不可接受的。
	NativeLogin bool `gorm:"not null;default:false" json:"native_login"`

	// ProductID 绑定的应用程序商品。运行时授权 / 换票要求非空且商品仍是应用程序分类。
	// 唯一约束由部分唯一索引 uk_oauth_client_product 保证（允许多个 NULL 未绑定行）。
	ProductID *uint `json:"product_id,omitempty"`

	Status    int  `gorm:"not null;default:1;index" json:"status"`
	CreatedBy uint `gorm:"index" json:"created_by"`
}

func (OAuthClient) TableName() string { return "oauth_clients" }

// OAuthGrant 用户对某应用的授权记录。(client_id, user_id) 唯一 —— 重新授权即更新本行。
type OAuthGrant struct {
	Base
	ClientID string `gorm:"size:48;not null;index:idx_oauth_grant_uniq,unique" json:"client_id"`
	UserID   uint   `gorm:"not null;index:idx_oauth_grant_uniq,unique" json:"user_id"`

	// ScopeCodes 实际授权的权限节点子集（JSON 数组）；ExpiresAt 为授权有效期（nil = 长期）。
	ScopeCodes string     `gorm:"type:text;not null" json:"scope_codes"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`

	Status     int        `gorm:"not null;default:1;index" json:"status"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func (OAuthGrant) TableName() string { return "oauth_grants" }

// OAuthToken 已签发的令牌对。access / refresh 各存 SHA-256 哈希。
type OAuthToken struct {
	Base
	GrantID  uint   `gorm:"not null;index" json:"grant_id"`
	ClientID string `gorm:"size:48;not null;index" json:"client_id"`
	UserID   uint   `gorm:"not null;index" json:"user_id"`
	// SessionID 所属登录会话（一台设备）。刷新令牌轮换出的新令牌沿用同一会话。
	SessionID uint `gorm:"not null;default:0;index" json:"session_id"`

	AccessTokenHash  string `gorm:"size:64;uniqueIndex" json:"-"`
	RefreshTokenHash string `gorm:"size:64;uniqueIndex" json:"-"`

	AccessExpiresAt  time.Time `json:"access_expires_at"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
	Revoked          bool      `gorm:"not null;default:false;index" json:"revoked"`

	UserAgent  string     `gorm:"size:300" json:"user_agent"`
	IP         string     `gorm:"size:64" json:"ip"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

func (OAuthToken) TableName() string { return "oauth_tokens" }

// 登录会话结束原因。
const (
	OAuthSessionEndUser     = "user"     // 用户在「我授权的应用」/ 授权页退出该设备
	OAuthSessionEndAdmin    = "admin"    // 管理员撤销
	OAuthSessionEndLogout   = "logout"   // 客户端调用吊销端点（退出登录）
	OAuthSessionEndGrant    = "grant"    // 整个授权被撤销
	OAuthSessionEndReplaced = "replaced" // 同一 device_id 重新登录，旧会话被接替
	OAuthSessionEndPassword = "password" // 账号密码被修改 / 重置，其它设备需重新登录
	OAuthSessionEndPhone    = "phone"    // 绑定 / 换绑了手机号（短信登录与找回因子变了），其它设备需重新登录
)

// OAuthSession 一次登录 = 一台设备。授权码换票时创建，刷新令牌轮换时沿用；
// 设备数上限按「活跃会话」计数，而不是令牌行数（令牌每次刷新都会新增一行）。
//
// 活跃 = EndedAt 为空且 ExpiresAt（最新令牌的 refresh 到期时间）未到。
// 结束后的会话保留为登录历史。
type OAuthSession struct {
	Base
	GrantID  uint   `gorm:"not null;index" json:"grant_id"`
	ClientID string `gorm:"size:48;not null;index:idx_oauth_session_client_user,priority:1" json:"client_id"`
	UserID   uint   `gorm:"not null;index:idx_oauth_session_client_user,priority:2" json:"user_id"`

	// DeviceID / DeviceName 客户端可选上报（令牌端点参数 device_id / device_name）。
	// 同一 device_id 重新登录会接替原会话，不额外占用设备名额。
	DeviceID   string `gorm:"size:128;not null;default:'';index" json:"device_id"`
	DeviceName string `gorm:"size:200;not null;default:''" json:"device_name"`
	// AuthMethod 这次登录怎么来的：sms / password = 应用内登录；空 = 浏览器授权页（含历史会话）。
	AuthMethod string `gorm:"size:16;not null;default:''" json:"auth_method"`

	// 首次登录时的环境，以及最近一次签发/刷新时的环境。
	FirstIP    string     `gorm:"size:64" json:"first_ip"`
	UserAgent  string     `gorm:"size:300" json:"user_agent"`
	IP         string     `gorm:"size:64" json:"ip"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	ExpiresAt  time.Time  `gorm:"index" json:"expires_at"`

	// 心跳：客户端运行期间定时上报。LastSeenAt 在在线窗口内即视为在线；客户端退出时上报下线会清空它。
	// OnlineSince 为这一轮连续在线的开始时间；AppVersion 为最近一次心跳上报的客户端版本。
	LastSeenAt  *time.Time `gorm:"index" json:"last_seen_at,omitempty"`
	OnlineSince *time.Time `json:"online_since,omitempty"`
	AppVersion  string     `gorm:"size:40;not null;default:''" json:"app_version"`

	EndedAt   *time.Time `gorm:"index" json:"ended_at,omitempty"`
	EndReason string     `gorm:"size:16;not null;default:''" json:"end_reason"`
	EndedBy   uint       `gorm:"not null;default:0" json:"ended_by"`
}

func (OAuthSession) TableName() string { return "oauth_sessions" }

// OAuthUserDeviceLimit 单个用户在某个应用程序商品上的设备上限，覆盖商品的全局上限
// （Product.OAuthMaxDevices）。MaxDevices=0 表示该用户不限设备数。
type OAuthUserDeviceLimit struct {
	Base
	ProductID  uint   `gorm:"not null;uniqueIndex:uk_oauth_user_device_limit,priority:1" json:"product_id"`
	UserID     uint   `gorm:"not null;uniqueIndex:uk_oauth_user_device_limit,priority:2;index" json:"user_id"`
	MaxDevices int    `gorm:"not null" json:"max_devices"`
	Note       string `gorm:"size:200;not null;default:''" json:"note"`
	UpdatedBy  uint   `gorm:"not null;default:0" json:"updated_by"`
}

func (OAuthUserDeviceLimit) TableName() string { return "oauth_user_device_limits" }

// OAuthScope 个人数据范围目录。仅保存新增的非 RBAC scope（如 profile / wallet:read），
// RBAC 权限节点直接复用 permissions 表，不在此重复。
type OAuthScope struct {
	Base
	Code string `gorm:"size:60;uniqueIndex;not null" json:"code"`
	Name string `gorm:"size:80;not null" json:"name"`
	// GroupName 用 column:group_name 避开 SQL 保留字 group。
	GroupName   string `gorm:"size:40;not null;column:group_name" json:"group"`
	Description string `gorm:"size:300" json:"description"`
	SortOrder   int    `gorm:"not null;default:0" json:"sort_order"`
}

func (OAuthScope) TableName() string { return "oauth_scopes" }
