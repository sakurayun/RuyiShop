package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"gorm.io/gorm"
)

// profileSetupAllowed 资料未完善时仍可访问的路由（按 gin 的路由模板精确匹配，
// 不用前缀匹配，避免以后新增 /me/xxx 时意外开口子）。
// 这里放的都是「走完引导本身所必需」的接口。
var profileSetupAllowed = map[string]bool{
	"POST /api/v1/me/profile/setup": true, // 提交引导
	"GET /api/v1/me/profile/status": true, // 查询还差什么
	"PUT /api/v1/me/profile":        true, // 兼容旧的昵称/头像修改
	"PUT /api/v1/me/password":       true,
	"POST /api/v1/files":            true, // 上传头像；GET /api/v1/files 是文件列表，不放开
}

// RequireProfileComplete 资料未完善时，除引导自身所需的接口外一律拒绝。
//
// 前端已经会把用户重定向到引导页，但那只是 UI；不在服务端拦一道的话，
// 直接调 API 就能绕过整个流程，「完成后才允许进入商城」就成了摆设。
//
// 两类请求不拦：
//   - OAuth access token（桌面端应用）—— 它没有网页引导页可走，拦了只会把已购用户挡在客户端外；
//   - 未识别出用户的请求 —— 交给前面的鉴权中间件处理。
func RequireProfileComplete(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		if db == nil {
			c.Next()
			return
		}
		if v, ok := c.Get(CtxIsOAuth); ok {
			if isOAuth, _ := v.(bool); isOAuth {
				c.Next()
				return
			}
		}
		uid := CurrentUserID(c)
		if uid == 0 {
			c.Next()
			return
		}
		if profileSetupAllowed[c.Request.Method+" "+c.FullPath()] {
			c.Next()
			return
		}
		var u model.User
		if err := db.Select("id", "username", "nickname", "phone", "password_set", "profile_completed_at").
			First(&u, uid).Error; err != nil {
			// 查不到用户不在本中间件的职责范围，交给后续逻辑报错。
			c.Next()
			return
		}
		if u.ProfileIncomplete() {
			response.ProfileSetupRequired(c, "请先完成用户名、昵称与密码的设置")
			return
		}
		c.Next()
	}
}
