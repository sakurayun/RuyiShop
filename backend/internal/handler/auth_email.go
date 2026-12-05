package handler

import (
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/mailcode"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

func (h *AuthHandler) SetSMTP(cfg mailcode.Config) { h.svc.SetSMTP(cfg) }

func (h *AuthHandler) TestEmailSettings(c *gin.Context) {
	var in service.EmailTestInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "邮件配置格式不正确")
		return
	}
	if err := h.svc.TestEmailSettings(c.Request.Context(), in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"message": "SMTP 服务器已接收测试邮件，请检查收件箱或垃圾邮件；最终送达取决于收件服务器。"})
}

func (h *AuthHandler) EmailConfig(c *gin.Context) {
	response.OK(c, gin.H{"email_register_enabled": h.svc.EmailEnabledContext(c.Request.Context()), "resend_seconds": service.EmailResendSeconds})
}

func (h *AuthHandler) GetEmailSettings(c *gin.Context) {
	out, e := h.svc.EmailSettingsView(c.Request.Context())
	if e != nil {
		response.ServerError(c, "无法读取邮件配置")
		return
	}
	response.OK(c, out)
}
func (h *AuthHandler) PutEmailSettings(c *gin.Context) {
	var in service.AuthEmailSettingsInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "邮件配置格式不正确")
		return
	}
	out, e := h.svc.SaveEmailSettings(c.Request.Context(), in, middleware.CurrentUserID(c))
	if e != nil {
		response.BadRequest(c, e.Error())
		return
	}
	response.OK(c, out)
}

func (h *AuthHandler) SendEmailCode(c *gin.Context) {
	var in struct {
		Email string `json:"email"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	if err := h.svc.SendEmailCode(c.Request.Context(), in.Email); err != nil {
		writeSMSErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true, "retry_after": service.EmailResendSeconds})
}

func (h *AuthHandler) RegisterEmail(c *gin.Context) {
	var in service.EmailRegisterInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	if err := h.svc.RegisterEmail(c.Request.Context(), in); err != nil {
		switch {
		case errors.Is(err, service.ErrEmailUnavailable), errors.Is(err, service.ErrEmailCode), errors.Is(err, service.ErrEmailTaken), errors.Is(err, service.ErrEmailInitialization), errors.Is(err, mailcode.ErrAddress), errors.Is(err, service.ErrOAuthNativeTerms), errors.Is(err, service.ErrUsernameFormat), errors.Is(err, service.ErrUsernameIsPhone), errors.Is(err, service.ErrUsernameTaken), errors.Is(err, service.ErrPasswordLength), errors.Is(err, service.ErrPasswordBytes):
			response.BadRequest(c, err.Error())
		default:
			response.ServerError(c, "注册失败，请稍后重新获取验证码再试")
		}
		return
	}
	response.OK(c, gin.H{"ok": true})
}
