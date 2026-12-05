package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// OAuthNativeHandler 应用内登录（第一方桌面端，见 service/oauth_native.go）。
// 成功返回 {token: OAuth 令牌对, user: 账号概要}；设备已满返回 409 + 续登凭据。
type OAuthNativeHandler struct {
	svc *service.OAuthNativeService
}

func NewOAuthNative(svc *service.OAuthNativeService) *OAuthNativeHandler {
	return &OAuthNativeHandler{svc: svc}
}

func writeNativeErr(c *gin.Context, err error) {
	var limit *service.NativeDeviceLimitError
	switch {
	case errors.As(err, &limit):
		response.FailData(c, http.StatusConflict, response.CodeDeviceLimit, limit.Error(), limit)
	case errors.Is(err, service.ErrOAuthNativeDisabled),
		errors.Is(err, service.ErrOAuthClientNotFound),
		errors.Is(err, service.ErrOAuthClientDisabled),
		errors.Is(err, service.ErrOAuthClientUnbound):
		response.Fail(c, http.StatusForbidden, response.CodeNativeLoginDisabled, service.ErrOAuthNativeDisabled.Error())
	case errors.Is(err, service.ErrOAuthLoginTicket):
		response.Fail(c, http.StatusUnauthorized, response.CodeLoginTicketInvalid, err.Error())
	case errors.Is(err, service.ErrOAuthNativeTerms), errors.Is(err, service.ErrOAuthNativeDevice):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrLoginInvalid),
		errors.Is(err, service.ErrLoginLocked),
		errors.Is(err, service.ErrLoginDisabled):
		writeLoginErr(c, err)
	default:
		writeSMSErr(c, err)
	}
}

// Config 公开：登录页据此决定展示哪些登录方式、是否先拉起人机验证。不含任何凭据。
func (h *OAuthNativeHandler) Config(c *gin.Context) {
	cfg, err := h.svc.Config(c.Request.Context(), c.Query("client_id"))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, cfg)
}

func (h *OAuthNativeHandler) LoginSMS(c *gin.Context) {
	var in service.NativeSMSLoginInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	res, err := h.svc.LoginSMS(c.Request.Context(), in, c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		writeNativeErr(c, err)
		return
	}
	response.OK(c, res)
}

func (h *OAuthNativeHandler) LoginPassword(c *gin.Context) {
	var in service.NativePasswordLoginInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	res, err := h.svc.LoginPassword(c.Request.Context(), in, c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		writeNativeErr(c, err)
		return
	}
	response.OK(c, res)
}

func (h *OAuthNativeHandler) Resume(c *gin.Context) {
	var in service.NativeResumeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	res, err := h.svc.Resume(c.Request.Context(), in, c.Request.UserAgent(), c.ClientIP())
	if err != nil {
		writeNativeErr(c, err)
		return
	}
	response.OK(c, res)
}
