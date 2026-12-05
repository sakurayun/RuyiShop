package middleware

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/gorm"
)

// OptionalAuth 与 AuthRequired 类似，但 token 缺失/无效不会拦截：
//   - 通过 c.MustGet(CtxUserID) / IsAuthenticated 判断当前是否登录
//   - 用于公开接口需要"已登录用户额外能力"的场景
//
// 传入 db 时会额外校验用户 status 与 token_version：被禁用或会话已失效
// （改密/重置后旧 token）的用户被视作未登录，而非授予"已登录额外能力"。
func OptionalAuth(jm *jwt.Manager, dbs ...*gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			c.Next()
			return
		}
		token := strings.TrimPrefix(h, "Bearer ")
		if jwt.TooLong(token) || rds.IsBlacklisted(c.Request.Context(), token) {
			c.Next()
			return
		}
		claims, err := jm.Parse(token)
		if err != nil || claims.Type != jwt.TypeAccess {
			c.Next()
			return
		}
		if len(dbs) > 0 && dbs[0] != nil {
			var user model.User
			if err := dbs[0].Select("id", "status", "token_version").First(&user, claims.UserID).Error; err != nil ||
				user.Status != model.UserStatusActive || claims.Ver != user.TokenVersion {
				// 视作未登录，不注入用户上下文（不拦截请求）
				c.Next()
				return
			}
		}
		c.Set(CtxUserID, claims.UserID)
		c.Set(CtxUsername, claims.Username)
		c.Set(CtxRawToken, token)
		c.Next()
	}
}

// IsAuthenticated 判断 OptionalAuth 是否成功注入了用户上下文。
func IsAuthenticated(c *gin.Context) bool {
	v, ok := c.Get(CtxUserID)
	if !ok {
		return false
	}
	id, _ := v.(uint)
	return id > 0
}
