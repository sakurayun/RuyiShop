package model

import "time"

// ApiToken 个人访问令牌（PAT）：用户在商家后台「AI 助手（MCP）」里生成，给 MCP 客户端、脚本调接口用。
//
//   - 明文只在创建时返回一次，库里只存 SHA-256；前缀 psk_，Hint 是末 4 位（列表里认令牌用）。
//   - 有效权限 = 用户角色实际拥有的权限 ∩ Scopes（与 OAuth 令牌同一套「默认拒绝 + 取交集」规则）。
//   - UserTokenVersion：创建时用户的 token_version；改密 / 重置密码 / 管理员改密或禁用都会让它失效。
type ApiToken struct {
	Base
	UserID    uint   `gorm:"not null;index" json:"user_id"`
	Name      string `gorm:"size:60;not null" json:"name"`
	TokenHash string `gorm:"size:64;not null;uniqueIndex" json:"-"`
	Hint      string `gorm:"size:8;not null" json:"hint"`
	// Scopes 授予的权限码（JSON 数组）。
	Scopes           string     `gorm:"type:text;not null" json:"-"`
	UserTokenVersion int        `gorm:"not null;default:0" json:"-"`
	ExpiresAt        *time.Time `json:"expires_at"`
	LastUsedAt       *time.Time `json:"last_used_at"`
	LastUsedIP       string     `gorm:"size:64" json:"last_used_ip"`
	RevokedAt        *time.Time `gorm:"index" json:"revoked_at"`
}

func (ApiToken) TableName() string { return "api_tokens" }
