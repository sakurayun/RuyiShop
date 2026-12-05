package middleware

import (
	"github.com/pointshop/backend/internal/pkg/storage"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/response"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/gorm"
)

const (
	CtxUserID   = "ctx_user_id"
	CtxUsername = "ctx_username"
	CtxRawToken = "ctx_raw_token"
)

func AuthRequired(jm *jwt.Manager, dbs ...*gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		if !strings.HasPrefix(h, "Bearer ") {
			response.Unauthorized(c, "missing bearer token")
			return
		}
		token := strings.TrimPrefix(h, "Bearer ")
		if jwt.TooLong(token) {
			response.Unauthorized(c, "invalid or expired token")
			return
		}
		if rds.IsBlacklisted(c.Request.Context(), token) {
			response.Unauthorized(c, "token revoked")
			return
		}
		claims, err := jm.Parse(token)
		if err != nil || claims.Type != jwt.TypeAccess {
			response.Unauthorized(c, "invalid or expired token")
			return
		}
		if len(dbs) > 0 && dbs[0] != nil {
			var user model.User
			if err := dbs[0].Select("id", "status", "token_version").First(&user, claims.UserID).Error; err != nil || user.Status != model.UserStatusActive {
				response.Unauthorized(c, "user disabled")
				return
			}
			// 会话版本比对：改密 / 重置后旧 token 的 Ver 落后 → 判定失效。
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

// setStorageReader 在认证完成后传递访问者身份，灰度不改变授权规则。
func setStorageReader(c *gin.Context, id uint) {
	if c.Request != nil {
		c.Request = c.Request.WithContext(storage.WithReader(c.Request.Context(), id))
	}
}

func CurrentUserID(c *gin.Context) uint {
	v, _ := c.Get(CtxUserID)
	id, _ := v.(uint)
	return id
}

func CurrentRawToken(c *gin.Context) string {
	v, _ := c.Get(CtxRawToken)
	s, _ := v.(string)
	return s
}

// CurrentUsername 从 ctx 读取（由 AuthRequired 注入）。匿名访问返回空串。
func CurrentUsername(c *gin.Context) string {
	v, _ := c.Get(CtxUsername)
	s, _ := v.(string)
	return s
}

// CurrentBiliUID 在需要 bili_uid 但 JWT 未携带的场景，按 user_id 反查 users 表。
// db==nil 或 user_id==0 时返回空串。
func CurrentBiliUID(c *gin.Context, db *gorm.DB) string {
	uid := CurrentUserID(c)
	if uid == 0 || db == nil {
		return ""
	}
	var u model.User
	if err := db.Select("bili_uid").First(&u, uid).Error; err != nil {
		return ""
	}
	return u.BiliUID
}
