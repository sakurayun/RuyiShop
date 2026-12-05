package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/dypns"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

func writeSMSErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrSMSNotConfigured),
		errors.Is(err, service.ErrSMSLoginDisabled),
		errors.Is(err, service.ErrSMSCaptcha):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrSMSPhoneInvalid),
		errors.Is(err, service.ErrSMSSceneInvalid),
		errors.Is(err, service.ErrSMSAlreadyBound),
		errors.Is(err, service.ErrSMSNotBound),
		errors.Is(err, service.ErrSMSPhoneTaken),
		errors.Is(err, service.ErrSMSPhoneMismatch),
		errors.Is(err, service.ErrPhoneProofRequired),
		errors.Is(err, service.ErrPhoneOldCodeInvalid),
		errors.Is(err, service.ErrPhonePasswordRequired),
		errors.Is(err, service.ErrPhonePasswordWrong):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrPhonePasswordLocked):
		response.TooManyRequests(c, err.Error())
	case errors.Is(err, service.ErrSMSRateLimited):
		var rl *service.SMSRateLimitError
		if errors.As(err, &rl) && rl.RetryAfter > 0 {
			// retry_after 供前端把倒计时对齐到服务端剩余冷却。
			c.Header("Retry-After", strconv.Itoa(rl.RetryAfter))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, response.Body{Code: 429, Msg: err.Error(), Data: gin.H{"retry_after": rl.RetryAfter}})
			return
		}
		response.TooManyRequests(c, err.Error())
	case errors.Is(err, service.ErrSMSUserDisabled):
		response.Unauthorized(c, err.Error())
	case errors.Is(err, service.ErrSMSCodeInvalid),
		errors.Is(err, service.ErrSMSLoginGeneric),
		errors.Is(err, service.ErrSMSResetGeneric):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrChangePwdUserNotFound):
		response.Unauthorized(c, "not authenticated")
	case errors.Is(err, dypns.ErrSendFailed), errors.Is(err, dypns.ErrCheckFailed):
		// 阿里云的原文（错误码、余额 / 流控、RequestId）只写日志。
		if logger.L != nil {
			logger.L.Warn("sms provider error", "path", c.Request.URL.Path, "err", err)
		}
		if errors.Is(err, dypns.ErrSendFailed) {
			response.BadRequest(c, "验证码发送失败，请稍后再试")
		} else {
			response.BadRequest(c, "验证码校验失败，请稍后再试")
		}
	default:
		response.BadRequest(c, err.Error())
	}
}

func (h *AuthHandler) SendPublicSMS(c *gin.Context) {
	var in service.SMSSendPublicInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SendPublicSMS(c.Request.Context(), in); err != nil {
		writeSMSErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// SMSConfig 公开：登录页据此决定是否展示短信登录、是否先拉起人机验证。不含任何凭据。
func (h *AuthHandler) SMSConfig(c *gin.Context) {
	settings := h.svc.SMSSettings()
	if settings == nil {
		response.OK(c, service.SMSPublicConfig{DailyLimit: service.SMSDailyLimit})
		return
	}
	cfg, err := settings.PublicConfig(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, cfg)
}

// GetSMSSettings 后台：手机号登录/注册、短信与人机验证配置（Secret 只回是否已填写）。
func (h *AuthHandler) GetSMSSettings(c *gin.Context) {
	settings := h.svc.SMSSettings()
	if settings == nil {
		response.ServerError(c, "短信配置服务未初始化")
		return
	}
	v, err := settings.AdminView(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}

// PutSMSSettings 后台保存。Secret 留空表示不修改。
func (h *AuthHandler) PutSMSSettings(c *gin.Context) {
	settings := h.svc.SMSSettings()
	if settings == nil {
		response.ServerError(c, "短信配置服务未初始化")
		return
	}
	var in service.SMSSettingsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	v, err := settings.Update(c.Request.Context(), in, middleware.CurrentUserID(c))
	if err != nil {
		if errors.Is(err, service.ErrSMSSettingsSuperOnly) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

func (h *AuthHandler) LoginBySMS(c *gin.Context) {
	var in service.SMSLoginInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	u, pair, err := h.svc.LoginBySMS(c.Request.Context(), in)
	if err != nil {
		if errors.Is(err, service.ErrSMSUserDisabled) {
			response.Unauthorized(c, err.Error())
			return
		}
		writeSMSErr(c, err)
		return
	}
	response.OK(c, gin.H{"user": u, "token": pair})
}

type smsCodeBody struct {
	Code string `json:"code"`
}

func (h *AuthHandler) SendMeSMS(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	var in service.SMSSendMeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SendMeSMS(c.Request.Context(), uid, in); err != nil {
		writeSMSErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// BindPhone 绑定手机号。已设密码的账号还要带 password（NV-12）。
// 成功后其它登录全部退出，返回 {user, token}：token 是给当前网页登录重新签发的令牌。
func (h *AuthHandler) BindPhone(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	var in service.PhoneChangeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.BindPhone(c.Request.Context(), uid, in)
	if err != nil {
		writeSMSErr(c, err)
		return
	}
	response.OK(c, res)
}

// RebindPhone 换绑手机号：新号码验证码 + 当前号码的 rebind_old 验证码（old_code）或登录密码（password）（NV-12）。
// 成功后其它登录全部退出，返回 {user, token}。
func (h *AuthHandler) RebindPhone(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	var in service.PhoneChangeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.RebindPhone(c.Request.Context(), uid, in)
	if err != nil {
		writeSMSErr(c, err)
		return
	}
	response.OK(c, res)
}

func (h *AuthHandler) UnbindPhone(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	var in smsCodeBody
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	u, err := h.svc.UnbindPhone(c.Request.Context(), uid, in.Code)
	if err != nil {
		writeSMSErr(c, err)
		return
	}
	response.OK(c, u)
}
