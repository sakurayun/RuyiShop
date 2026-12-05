package handler

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/response"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/service"
)

type AuthHandler struct {
	svc *service.AuthService
	jm  *jwt.Manager
}

func NewAuth(svc *service.AuthService, jm *jwt.Manager) *AuthHandler {
	return &AuthHandler{svc: svc, jm: jm}
}

// Register godoc
// @Summary  注册（仅首位用户初始化；已有用户后返回 403）
// @Tags     auth
// @Accept   json
// @Produce  json
// @Param    body body service.RegisterInput true "注册"
// @Success  200 {object} response.Body
// @Failure  403 {object} response.Body
// @Router   /api/v1/auth/register [post]
func (h *AuthHandler) Register(c *gin.Context) {
	var in service.RegisterInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	r, err := h.svc.Register(in)
	if err != nil {
		if errors.Is(err, service.ErrRegistrationClosed) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{
		"user":                r.User,
		"granted_super_admin": r.GrantedSuperAdmin,
	})
}

// BootstrapStatus 公开接口（无需鉴权）：返回 users 表是否非空。
// signup 页面据此显示"你将成为超级管理员"提示。
func (h *AuthHandler) BootstrapStatus(c *gin.Context) {
	hasAny, err := h.svc.HasAnyUser(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"users_exist": hasAny})
}

// Login godoc
// @Summary  登录
// @Tags     auth
// @Accept   json
// @Produce  json
// @Param    body body service.LoginInput true "登录"
// @Success  200 {object} response.Body
// @Router   /api/v1/auth/login [post]
func (h *AuthHandler) Login(c *gin.Context) {
	var in service.LoginInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	u, pair, err := h.svc.Login(in)
	if err != nil {
		writeLoginErr(c, err)
		return
	}
	response.OK(c, gin.H{"user": u, "token": pair})
}

// writeLoginErr 密码登录失败：锁定 → 429 + retry_after，其余（含停用）→ 401。
func writeLoginErr(c *gin.Context, err error) {
	var locked *service.LoginLockedError
	switch {
	case errors.As(err, &locked):
		c.Header("Retry-After", strconv.Itoa(locked.RetryAfter))
		response.FailData(c, http.StatusTooManyRequests, response.CodeLoginLocked, err.Error(),
			gin.H{"retry_after": locked.RetryAfter})
	case errors.Is(err, service.ErrLoginInvalid):
		response.Fail(c, http.StatusUnauthorized, response.CodeLoginInvalid, err.Error())
	default:
		response.Unauthorized(c, err.Error())
	}
}

// writeAccountErr 改密 / 资料接口的业务错误。
func writeAccountErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrReauthRequired):
		response.Fail(c, http.StatusForbidden, response.CodeReauthRequired, err.Error())
	case errors.Is(err, service.ErrPasswordAlreadySet):
		response.Fail(c, http.StatusBadRequest, response.CodePasswordAlreadySet, err.Error())
	case errors.Is(err, service.ErrChangePwdUserNotFound):
		response.NotFound(c, err.Error())
	default:
		response.BadRequest(c, err.Error())
	}
}

// passwordAuth / profileAuth 把请求来源（网页 JWT 还是应用 OAuth 令牌、哪个应用）交给 service 判断。
func passwordAuth(c *gin.Context) service.PasswordAuth {
	return service.PasswordAuth{ViaOAuth: middleware.IsOAuthRequest(c), SessionID: middleware.OAuthSessionID(c),
		ClientID: middleware.OAuthClientID(c)}
}

func profileAuth(c *gin.Context) service.ProfileAuth {
	return service.ProfileAuth{ViaOAuth: middleware.IsOAuthRequest(c), SessionID: middleware.OAuthSessionID(c),
		ClientID: middleware.OAuthClientID(c)}
}

type refreshReq struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

type logoutReq struct {
	RefreshToken string `json:"refresh_token"`
}

// Refresh godoc
// @Summary  刷新令牌
// @Tags     auth
// @Accept   json
// @Produce  json
// @Param    body body refreshReq true "refresh"
// @Success  200 {object} response.Body
// @Router   /api/v1/auth/refresh [post]
func (h *AuthHandler) Refresh(c *gin.Context) {
	var in refreshReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	pair, err := h.svc.Refresh(c.Request.Context(), in.RefreshToken)
	if err != nil {
		// 只有令牌本身失效才是 401（前端据此登出）；服务端临时出错给 503，前端保留登录状态稍后再试。
		if errors.Is(err, service.ErrRefreshUnavailable) {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, response.Body{Code: 503, Msg: err.Error()})
			return
		}
		response.Unauthorized(c, err.Error())
		return
	}
	response.OK(c, pair)
}

// Logout godoc
// @Summary  登出（将当前 access token 加入 Redis 黑名单）
// @Tags     auth
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/auth/logout [post]
func (h *AuthHandler) Logout(c *gin.Context) {
	token := middleware.CurrentRawToken(c)
	if token != "" {
		if claims, err := h.jm.Parse(token); err == nil && claims.ExpiresAt != nil {
			ttl := time.Until(claims.ExpiresAt.Time)
			_ = rds.Blacklist(c.Request.Context(), token, ttl)
		}
	}
	var in logoutReq
	if c.Request.ContentLength != 0 {
		_ = c.ShouldBindJSON(&in)
	}
	if in.RefreshToken != "" {
		if claims, err := h.jm.Parse(in.RefreshToken); err == nil && claims.Type == jwt.TypeRefresh && claims.ExpiresAt != nil {
			ttl := time.Until(claims.ExpiresAt.Time)
			_ = rds.Blacklist(c.Request.Context(), in.RefreshToken, ttl)
		}
	}
	response.OK(c, gin.H{"ok": true})
}

// ResetPassword godoc
// @Summary  重置密码（手机号 + 短信验证码）
// @Tags     auth
// @Accept   json
// @Produce  json
// @Param    body body service.SMSResetInput true "重置"
// @Success  200 {object} response.Body
// @Router   /api/v1/auth/password/reset [post]
func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var in service.SMSResetInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.ResetPasswordBySMS(c.Request.Context(), in); err != nil {
		writeSMSErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// ChangePassword godoc
// @Summary  当前登录用户修改密码（旧密码校验）
// @Tags     auth
// @Security BearerAuth
// @Accept   json
// @Produce  json
// @Param    body body service.ChangePasswordInput true "修改密码"
// @Success  200 {object} response.Body
// @Router   /api/v1/me/password [put]
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "not authenticated")
		return
	}
	var in service.ChangePasswordInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.ChangePassword(uid, in, passwordAuth(c)); err != nil {
		writeAccountErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// UpdateProfile godoc
// @Summary  当前登录用户修改头像与用户名
// @Tags     auth
// @Security BearerAuth
// @Accept   json
// @Produce  json
// @Param    body body service.UpdateProfileInput true "资料"
// @Success  200 {object} response.Body
// @Router   /api/v1/me/profile [put]
func (h *AuthHandler) UpdateProfile(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "not authenticated")
		return
	}
	var in service.UpdateProfileInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	u, err := h.svc.UpdateProfile(uid, in, profileAuth(c))
	if err != nil {
		writeAccountErr(c, err)
		return
	}
	response.OK(c, u)
}

// Me godoc
// @Summary  当前用户信息
// @Tags     auth
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/auth/me [get]
// ProfileSetupStatus 引导页进来先问一次还差什么。
func (h *AuthHandler) ProfileSetupStatus(c *gin.Context) {
	state, err := h.svc.ProfileSetupStatus(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, state)
}

// CompleteProfileSetup 一次性提交用户名、昵称、密码（头像可选），完成后才放行进商城。
func (h *AuthHandler) CompleteProfileSetup(c *gin.Context) {
	var in service.ProfileSetupInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	ctx, uid := c.Request.Context(), middleware.CurrentUserID(c)
	u, err := h.svc.CompleteProfile(ctx, uid, in, profileAuth(c))
	if err != nil {
		writeAccountErr(c, err)
		return
	}
	response.OK(c, u)
}

func (h *AuthHandler) Me(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	u, err := h.svc.Me(uid)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	members, err := h.svc.Memberships(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	type wrap struct {
		model.User
		MerchantMemberships []service.MerchantMembershipView `json:"merchant_memberships"`
		// NeedsProfileSetup 由后端算好给前端，避免两边各写一套「资料算不算齐」的判断。
		NeedsProfileSetup bool `json:"needs_profile_setup"`
	}
	response.OK(c, wrap{User: *u, MerchantMemberships: members, NeedsProfileSetup: u.ProfileIncomplete()})
}
