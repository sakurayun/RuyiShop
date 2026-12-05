package middleware

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"gorm.io/gorm"
)

// RequirePerm 校验当前登录用户是否拥有指定权限码
// 通过用户 → 角色 → 权限节点 联合查询
func RequirePerm(db *gorm.DB, code string) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid := CurrentUserID(c)
		if uid == 0 {
			response.Unauthorized(c, "not authenticated")
			return
		}
		var count int64
		err := db.Table("users u").
			Joins("JOIN user_roles ur ON ur.user_id = u.id").
			Joins("JOIN role_permissions rp ON rp.role_id = ur.role_id").
			Joins("JOIN permissions p ON p.id = rp.permission_id").
			Where("u.id = ? AND p.code = ?", uid, code).
			Count(&count).Error
		if err != nil {
			response.ServerError(c, err.Error())
			return
		}
		if count == 0 {
			response.Forbidden(c, "没有权限进行这个操作")
			return
		}
		// OAuth 请求：该权限码还需落在本次授权的 scope 内。
		// 有效权限 = 用户角色实际权限 ∩ 本次已授权 scope —— 第三方拿不到超过用户本身的权限。
		if IsOAuthRequest(c) && !hasOAuthScope(c, code) {
			response.Forbidden(c, "oauth scope not granted: "+code)
			return
		}
		response.MarkStaff(c)
		c.Next()
	}
}

// RequireSuperAdmin 校验当前用户拥有 super-admin 角色。
//
// 用于「即使第三方已被授权对应 scope，也必须是超管本人才能调用」的敏感写接口。
func RequireSuperAdmin(db *gorm.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid := CurrentUserID(c)
		if uid == 0 {
			response.Unauthorized(c, "not authenticated")
			return
		}
		var count int64
		err := db.Table("user_roles ur").
			Joins("JOIN roles r ON r.id = ur.role_id").
			Where("ur.user_id = ? AND r.code = ?", uid, model.RoleSuperAdmin).
			Count(&count).Error
		if err != nil {
			response.ServerError(c, err.Error())
			return
		}
		if count == 0 {
			response.Forbidden(c, "没有权限进行这个操作")
			return
		}
		response.MarkStaff(c)
		c.Next()
	}
}
