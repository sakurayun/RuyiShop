package service

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 内置官方（第一方）OAuth 客户端：随每套部署种入（database/seed_oauth.go 引用这里的常量，
// database 依赖 service，不能反过来）。它们的 client_id 被当作应用身份信任
// （RequireVtubeDeckDesktopClient、应用内登录）。
const (
	VUPNewsOAuthClientID   = "psc_vupnews_live_assistant"
	VtubeDeckOAuthClientID = "psc_vtubedeck"
)

// OAuthScopeProfileWrite 修改资料（头像、昵称、设置 / 修改登录密码）。只有官方应用能申请和获得：
// 第三方应用拿到它就能给无密码账号设上自己选的密码，再用密码登录网页。
const OAuthScopeProfileWrite = "profile:write"

// OAuthRedirectURIMaxLen 单个回调地址的长度上限。
const OAuthRedirectURIMaxLen = 2048

var builtinFirstPartyClientIDs = map[string]bool{
	VUPNewsOAuthClientID:   true,
	VtubeDeckOAuthClientID: true,
}

var (
	// ErrOAuthRedirectURIInvalid 回调地址协议 / 形式不合规。
	ErrOAuthRedirectURIInvalid = errors.New("回调地址必须是 https:// 地址，或本机回环地址（127.0.0.1 / localhost / [::1]）的 http:// 地址，且不能带用户名密码或 # 片段")
	// ErrOAuthRedirectURILoopback 官方应用的回调地址不是本机回环地址。
	ErrOAuthRedirectURILoopback = errors.New("官方应用的回调地址只能是本机回环地址（127.0.0.1 / localhost / [::1]）")
	// ErrOAuthFirstPartySuperOnly 官方应用的配置与所挂商品只有超级管理员本人能改。HTTP 403。
	ErrOAuthFirstPartySuperOnly = errors.New("官方应用的回调、权限与所挂商品只有超级管理员能修改")
	// ErrOAuthShopScopeNotPersonal 店铺商品的客户端只能预设个人数据权限，不能预设后台权限节点。
	ErrOAuthShopScopeNotPersonal = errors.New("店铺应用只能申请个人数据权限，不能申请后台权限节点")
)

// IsFirstPartyClient 内置官方客户端，或被标记为第一方（NativeLogin）的客户端。
func IsFirstPartyClient(c *model.OAuthClient) bool {
	return c != nil && (builtinFirstPartyClientIDs[c.ClientID] || c.NativeLogin)
}

// IsFirstPartyClientID 按 client_id 判断是否官方客户端（非内置的查库看 NativeLogin）。查不到按否处理。
func IsFirstPartyClientID(db *gorm.DB, clientID string) bool {
	if clientID == "" {
		return false
	}
	if builtinFirstPartyClientIDs[clientID] {
		return true
	}
	var c model.OAuthClient
	if err := db.Select("id", "client_id", "native_login").Where("client_id = ?", clientID).First(&c).Error; err != nil {
		return false
	}
	return IsFirstPartyClient(&c)
}

// ValidateRedirectURI 回调地址白名单规则：绝对地址，协议只能是 https，或主机为本机回环地址的 http；
// 不能带 userinfo 和 fragment。loopbackOnly（官方应用）时主机必须是本机回环地址。
// javascript: / data: / 自定义协议一律拒绝：同意页会把浏览器导航到这个地址。
func ValidateRedirectURI(raw string, loopbackOnly bool) error {
	if raw == "" || len(raw) > OAuthRedirectURIMaxLen || raw != strings.TrimSpace(raw) || strings.Contains(raw, "#") {
		return ErrOAuthRedirectURIInvalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.Host == "" || u.Hostname() == "" {
		return ErrOAuthRedirectURIInvalid
	}
	loopback := isLoopbackHost(u.Hostname())
	switch u.Scheme {
	case "https":
	case "http":
		if !loopback {
			return ErrOAuthRedirectURIInvalid
		}
	default:
		return ErrOAuthRedirectURIInvalid
	}
	if loopbackOnly && !loopback {
		return ErrOAuthRedirectURILoopback
	}
	return nil
}

// validateRedirectURIs 逐个校验，错误带上出问题的那个地址。
func validateRedirectURIs(uris []string, loopbackOnly bool) error {
	for _, u := range uris {
		if err := ValidateRedirectURI(u, loopbackOnly); err != nil {
			return fmt.Errorf("%w：%s", err, u)
		}
	}
	return nil
}

// withoutScope 去掉 codes 里的 drop，保持顺序。
func withoutScope(codes []string, drop string) []string {
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		if c != drop {
			out = append(out, c)
		}
	}
	return out
}

// OAuthActor 修改 OAuth 客户端配置的操作者。
type OAuthActor struct {
	UserID uint
	// Delegated 请求来自应用令牌（OAuth / 个人访问令牌）而不是网页登录：官方应用的配置只认超管本人。
	Delegated bool
}

// assertFirstPartyEditor 官方应用的配置只有超级管理员本人（网页登录）能改。
func (s *OAuthService) assertFirstPartyEditor(actor OAuthActor) error {
	if actor.Delegated || actor.UserID == 0 {
		return ErrOAuthFirstPartySuperOnly
	}
	ok, err := IsSuperAdmin(s.db, actor.UserID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOAuthFirstPartySuperOnly
	}
	return nil
}

// productBoundToFirstParty 商品是否挂着官方客户端。
func productBoundToFirstParty(db *gorm.DB, productID uint) (bool, error) {
	var clients []model.OAuthClient
	if err := db.Select("id", "client_id", "native_login").Where("product_id = ?", productID).Find(&clients).Error; err != nil {
		return false, err
	}
	for i := range clients {
		if IsFirstPartyClient(&clients[i]) {
			return true, nil
		}
	}
	return false, nil
}

// AssertFirstPartyProductChange 删除商品或改它的分类：挂着官方客户端的商品只有超管能动
// （删除会停用客户端并撤销全部授权，移出应用程序分类会让客户端无法授权）。
func AssertFirstPartyProductChange(ctx context.Context, db *gorm.DB, actorID, productID uint) error {
	bound, err := productBoundToFirstParty(db, productID)
	if err != nil || !bound {
		return err
	}
	// 委托令牌（OAuth / PAT）不算超管本人：官方客户端的商品只能由超管在网页上改。
	ok, err := IsSuperAdminDirect(ctx, db, actorID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOAuthFirstPartySuperOnly
	}
	return nil
}

// OAuthClientConfigIssue 现有客户端配置里不合规的一项（启动自检记日志用）。
type OAuthClientConfigIssue struct {
	ClientID string
	Field    string // redirect_uri | scope
	Value    string
	Reason   string
}

// AuditOAuthClientConfig 找出库里已有的、不符合现行规则的回调与权限：不合规回调（授权时会被拒绝）、
// 第三方客户端预设的 profile:write（授权时会被剔除）。只报告，不改数据。
func AuditOAuthClientConfig(db *gorm.DB) ([]OAuthClientConfigIssue, error) {
	var clients []model.OAuthClient
	if err := db.Select("id", "client_id", "native_login", "redirect_uris", "scope_codes").Order("id").Find(&clients).Error; err != nil {
		return nil, err
	}
	var out []OAuthClientConfigIssue
	for i := range clients {
		c := &clients[i]
		first := IsFirstPartyClient(c)
		for _, u := range unmarshalCodes(c.RedirectURIs) {
			if err := ValidateRedirectURI(u, first); err != nil {
				out = append(out, OAuthClientConfigIssue{ClientID: c.ClientID, Field: "redirect_uri", Value: u, Reason: err.Error()})
			}
		}
		if !first {
			for _, code := range unmarshalCodes(c.ScopeCodes) {
				if code == OAuthScopeProfileWrite {
					out = append(out, OAuthClientConfigIssue{ClientID: c.ClientID, Field: "scope", Value: code,
						Reason: "第三方应用不能获得 profile:write，授权时会被剔除"})
				}
			}
		}
	}
	return out, nil
}
