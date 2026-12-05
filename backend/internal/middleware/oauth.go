package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/database"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/response"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

// OAuth 相关的 gin.Context 键。
const (
	CtxOAuthScopes   = "ctx_oauth_scopes"    // []string：本次授权的权限节点
	CtxOAuthClientID = "ctx_oauth_client_id" // string：发起请求的 OAuth 应用
	CtxIsOAuth       = "ctx_is_oauth"        // bool：本次请求是否由 OAuth 令牌驱动（个人访问令牌也算，规则相同）
	// CtxIsPAT bool：本次请求由个人访问令牌（psk_，service.ApiTokenService）驱动。
	CtxIsPAT = "ctx_is_pat"
	// CtxPATID uint：个人访问令牌的 id。
	CtxPATID = "ctx_pat_id"
	// CtxOAuthSessionID uint：令牌所属的登录会话（一台设备）。
	CtxOAuthSessionID = "ctx_oauth_session_id"
)

// OAuthOrJWT 同时接受网页 JWT 与 OAuth access token，用于 secured 路由组。
//
// 安全默认值：OAuth 令牌只能访问「带权限节点校验」的接口 —— 即处理链上含 RequirePerm
// 或 RequireScope 的路由。其余个人接口（无权限码）对 OAuth 令牌默认拒绝，第三方应改用
// /api/v1/oauth/* 资源 API 读取个人数据。这样无需逐路由标注即可默认安全。
func OAuthOrJWT(jm *jwt.Manager, db *gorm.DB, oauthSvc *service.OAuthService) gin.HandlerFunc {
	return OAuthOrJWTWithPAT(jm, db, oauthSvc, nil)
}

// OAuthOrJWTWithPAT 同 OAuthOrJWT，另外接受个人访问令牌（psk_）。个人访问令牌和 OAuth 令牌同一套规则：
// 只能访问带权限节点校验的接口；有效权限 = 用户角色权限 ∩ 令牌勾选的权限；没有 OAuth 客户端
// （RequireVtubeDeckDesktopClient 之类的客户端限定接口自然拒绝）。
func OAuthOrJWTWithPAT(jm *jwt.Manager, db *gorm.DB, oauthSvc *service.OAuthService, pat *service.ApiTokenService) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			response.Unauthorized(c, "missing bearer token")
			return
		}
		token := strings.TrimPrefix(h, "Bearer ")
		// 超长令牌在任何查表、查黑名单、解析之前拒绝。
		if jwt.TooLong(token) {
			response.Unauthorized(c, "invalid or expired token")
			return
		}

		// OAuth access token：按前缀识别。
		if strings.HasPrefix(token, service.OAuthAccessPrefix) {
			if !chainHasScopeGate(c) {
				response.Forbidden(c, "this endpoint is not accessible via OAuth token")
				return
			}
			a, err := oauthSvc.ResolveAccess(token)
			if err != nil {
				response.Unauthorized(c, "invalid or expired oauth token")
				return
			}
			if !ensureActiveUser(c, db, a.UserID) {
				return
			}
			setOAuthContext(c, token, a)
			c.Next()
			return
		}

		// 个人访问令牌（商家后台「AI 助手（MCP）」里生成）。
		if strings.HasPrefix(token, service.ApiTokenPrefix) {
			if pat == nil {
				response.Unauthorized(c, "api token not supported here")
				return
			}
			if !chainHasScopeGate(c) {
				response.Forbidden(c, "this endpoint is not accessible via API token")
				return
			}
			a, err := pat.Resolve(token, c.ClientIP())
			if err != nil {
				response.Unauthorized(c, "invalid or expired api token")
				return
			}
			if !ensureActiveUser(c, db, a.UserID) {
				return
			}
			SetPATContext(c, token, a)
			c.Next()
			return
		}

		// 否则按网页 JWT 处理（逻辑与 AuthRequired 一致）。
		if rds.IsBlacklisted(c.Request.Context(), token) {
			response.Unauthorized(c, "token revoked")
			return
		}
		claims, err := jm.Parse(token)
		if err != nil || claims.Type != jwt.TypeAccess {
			response.Unauthorized(c, "invalid or expired token")
			return
		}
		if db != nil {
			var user model.User
			if err := db.Select("id", "status", "token_version").First(&user, claims.UserID).Error; err != nil || user.Status != model.UserStatusActive {
				response.Unauthorized(c, "user disabled")
				return
			}
			// 会话版本比对（同 AuthRequired）：改密 / 重置 / 管理员禁用后旧 token 的 Ver 落后 → 判定失效。
			if claims.Ver != user.TokenVersion {
				response.Unauthorized(c, "token revoked")
				return
			}
		}
		c.Set(CtxUserID, claims.UserID)
		setStorageReader(c, claims.UserID)
		c.Set(CtxUsername, claims.Username)
		c.Set(CtxRawToken, token)
		c.Next()
	}
}

// OAuthRequired 仅接受 OAuth access token，用于 /api/v1/oauth/* 个人数据资源 API。
func OAuthRequired(db *gorm.DB, oauthSvc *service.OAuthService) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		token := strings.TrimPrefix(h, "Bearer ")
		if !strings.HasPrefix(h, "Bearer ") || !strings.HasPrefix(token, service.OAuthAccessPrefix) {
			response.Unauthorized(c, "missing oauth access token")
			return
		}
		a, err := oauthSvc.ResolveAccess(token)
		if err != nil {
			response.Unauthorized(c, "invalid or expired oauth token")
			return
		}
		if !ensureActiveUser(c, db, a.UserID) {
			return
		}
		setOAuthContext(c, token, a)
		c.Next()
	}
}

// SetPATContext 个人访问令牌的请求上下文：按 OAuth 请求对待（RequirePerm 取交集、默认拒绝），另外打上 PAT 标记。
func SetPATContext(c *gin.Context, token string, a *service.ApiTokenAccess) {
	c.Set(CtxUserID, a.UserID)
	setStorageReader(c, a.UserID)
	c.Set(CtxRawToken, token)
	c.Set(CtxOAuthScopes, a.Scopes)
	c.Set(CtxOAuthClientID, "")
	c.Set(CtxOAuthSessionID, uint(0))
	c.Set(CtxIsOAuth, true)
	c.Set(CtxIsPAT, true)
	c.Set(CtxPATID, a.TokenID)
	MarkDelegated(c)
}

// MarkDelegated 把本次请求的 context 标记为委托请求（OAuth 访问令牌 / 个人访问令牌，NV-09）。
// service.IsSuperAdminDirect 据此不把令牌持有者当成超管本人：敏感的超管决定必须网页登录亲自操作。
func MarkDelegated(c *gin.Context) {
	if c.Request != nil {
		c.Request = c.Request.WithContext(service.WithDelegated(c.Request.Context()))
	}
}

// IsPATRequest 本次请求是否由个人访问令牌驱动。
func IsPATRequest(c *gin.Context) bool {
	v, _ := c.Get(CtxIsPAT)
	b, _ := v.(bool)
	return b
}

// HasScope 本次 OAuth / 个人访问令牌请求是否带某个权限（非令牌请求返回 false）。
func HasScope(c *gin.Context, code string) bool { return hasOAuthScope(c, code) }

func setOAuthContext(c *gin.Context, token string, a *service.OAuthAccess) {
	c.Set(CtxUserID, a.UserID)
	setStorageReader(c, a.UserID)
	c.Set(CtxRawToken, token)
	c.Set(CtxOAuthScopes, a.Scopes)
	c.Set(CtxOAuthClientID, a.ClientID)
	c.Set(CtxOAuthSessionID, a.SessionID)
	c.Set(CtxIsOAuth, true)
	MarkDelegated(c)
}

// RequireScope 校验本次 OAuth 授权是否包含指定个人数据 scope。
// 用于个人数据资源 API（仅 OAuth 令牌可达）。
func RequireScope(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if hasOAuthScope(c, code) {
			c.Next()
			return
		}
		response.Forbidden(c, "oauth scope not granted: "+code)
	}
}

// RequireScopeIfOAuthAny 同 RequireScopeIfOAuth，任一权限即可（如上传：头像要 profile:write，商品图要 mall:product:write）。
func RequireScopeIfOAuthAny(codes ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !IsOAuthRequest(c) {
			c.Next()
			return
		}
		for _, code := range codes {
			if hasOAuthScope(c, code) {
				c.Next()
				return
			}
		}
		response.Forbidden(c, "oauth scope not granted: "+strings.Join(codes, " | "))
	}
}

// RequireScopeIfPAT 只对个人访问令牌要求某个权限：网页登录态不受影响，OAuth 应用令牌一律拒绝。
// 用于专门给 MCP / 脚本打开的接口（如B站导入、分类管理），不顺带打开给第三方 OAuth 应用。
// 函数名含 RequireScope，chainHasScopeGate 把它视为已设权限门。
func RequireScopeIfPAT(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !IsOAuthRequest(c) {
			c.Next()
			return
		}
		if IsPATRequest(c) && hasOAuthScope(c, code) {
			c.Next()
			return
		}
		response.Forbidden(c, "api token scope not granted: "+code)
	}
}

// RequireScopeIfOAuth 打开「登录即可」的用户作用域路由给 OAuth 令牌。
//
// 网页 JWT 行为不变。OAuth 请求必须已授予 code，否则 403。
// 函数名含 RequireScope，以便 chainHasScopeGate 把该路由视为已设权限门
// （否则 OAuthOrJWT 会在本中间件运行前直接拒绝不透明令牌）。
func RequireScopeIfOAuth(code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !IsOAuthRequest(c) {
			c.Next()
			return
		}
		if hasOAuthScope(c, code) {
			c.Next()
			return
		}
		response.Forbidden(c, "oauth scope not granted: "+code)
	}
}

// ensureActiveUser 校验用户存在且启用，并把用户名写入 ctx。
func ensureActiveUser(c *gin.Context, db *gorm.DB, userID uint) bool {
	if db == nil {
		return true
	}
	var user model.User
	if err := db.Select("id", "status", "username").First(&user, userID).Error; err != nil || user.Status != model.UserStatusActive {
		response.Unauthorized(c, "user disabled")
		return false
	}
	c.Set(CtxUsername, user.Username)
	return true
}

// chainHasScopeGate 判断当前路由的处理链上是否含 RequirePerm / RequireScope。
// 这是 OAuth 令牌「默认拒绝」机制的核心：没有任何权限节点校验的接口，OAuth 令牌不可达。
func chainHasScopeGate(c *gin.Context) bool {
	for _, name := range c.HandlerNames() {
		if strings.Contains(name, "RequirePerm") || strings.Contains(name, "RequireScope") {
			return true
		}
	}
	return false
}

// OAuthScopes 取本次请求的已授权 scope（非 OAuth 请求返回 nil）。
func OAuthScopes(c *gin.Context) []string {
	v, _ := c.Get(CtxOAuthScopes)
	s, _ := v.([]string)
	return s
}

// IsOAuthRequest 判断本次请求是否由 OAuth 令牌驱动。
func IsOAuthRequest(c *gin.Context) bool {
	v, _ := c.Get(CtxIsOAuth)
	b, _ := v.(bool)
	return b
}

// OAuthSessionID 取本次 OAuth 请求令牌所属的登录会话（非 OAuth 请求返回 0）。
func OAuthSessionID(c *gin.Context) uint {
	v, _ := c.Get(CtxOAuthSessionID)
	id, _ := v.(uint)
	return id
}

// OAuthClientID 取发起本次 OAuth 请求的应用 client_id。
func OAuthClientID(c *gin.Context) string {
	v, _ := c.Get(CtxOAuthClientID)
	s, _ := v.(string)
	return s
}

func hasOAuthScope(c *gin.Context, code string) bool {
	for _, s := range OAuthScopes(c) {
		if s == code {
			return true
		}
	}
	return false
}

// IsVtubeDeckDesktopClient 本次请求是否来自 seed 的 VtubeDeck 桌面公共客户端。
func IsVtubeDeckDesktopClient(c *gin.Context) bool {
	return IsOAuthRequest(c) && OAuthClientID(c) == database.VtubeDeckOAuthClientID
}

// RequireVtubeDeckDesktopClient 只允许 psc_vtubedeck。网页 JWT 与其它 OAuth 应用一律 403。
func RequireVtubeDeckDesktopClient() gin.HandlerFunc {
	return func(c *gin.Context) {
		if IsVtubeDeckDesktopClient(c) {
			c.Next()
			return
		}
		response.Forbidden(c, "请在 VtubeDeck 客户端中打开")
	}
}
