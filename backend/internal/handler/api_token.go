package handler

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// ApiTokenHandler 个人访问令牌（商家后台「AI 助手（MCP）」）。这些接口不挂权限门：
// 令牌（OAuth / 个人访问令牌）一律被 OAuthOrJWT 拒绝，只能在网页登录态下管理，令牌不能给自己续命或再发令牌。
type ApiTokenHandler struct{ svc *service.ApiTokenService }

func NewApiToken(svc *service.ApiTokenService) *ApiTokenHandler { return &ApiTokenHandler{svc: svc} }

// List GET /me/api-tokens：我的令牌 + 可选权限 + 可选有效期。
func (h *ApiTokenHandler) List(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	rows, err := h.svc.List(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	scopes, err := h.svc.ScopeOptions(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "scopes": scopes, "expiry_days": service.ApiTokenExpiryDays,
		"max": service.MaxApiTokensPerUser})
}

// Create POST /me/api-tokens {name, scopes, expires_in_days}：返回令牌和明文 token（只这一次）。
func (h *ApiTokenHandler) Create(c *gin.Context) {
	var in service.ApiTokenCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	v, plain, err := h.svc.Create(middleware.CurrentUserID(c), in)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrApiTokenName), errors.Is(err, service.ErrApiTokenScopes),
			errors.Is(err, service.ErrApiTokenExpiry), errors.Is(err, service.ErrApiTokenLimit):
			response.BadRequest(c, err.Error())
		case errors.Is(err, service.ErrApiTokenScope):
			response.Forbidden(c, err.Error())
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	response.OK(c, gin.H{"token": v, "plain": plain})
}

// Revoke DELETE /me/api-tokens/:id：吊销（立即生效）。
func (h *ApiTokenHandler) Revoke(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Revoke(middleware.CurrentUserID(c), id); err != nil {
		if errors.Is(err, service.ErrApiTokenGone) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
