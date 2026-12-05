package handler

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/logger"
)

// app_captcha.html：桌面端内嵌浏览器里的人机验证页。独立的小页面，不走商城 SPA——
// SPA 首次打开要拉几十个 JS 分包和根布局的接口，桌面端里点「获取验证码」后要等好几秒。
// 人机验证配置直接写进页面，阿里云组件随 HTML 一起开始加载。协议见页面内注释。
//
//go:embed app_captcha.html
var appCaptchaHTML string

var appCaptchaPage = template.Must(template.New("app_captcha").Parse(appCaptchaHTML))

// appCaptchaConfig 写进页面的公开配置（与 /auth/sms/config 的 captcha 段相同，不含凭据）。
type appCaptchaConfig struct {
	Enabled bool   `json:"enabled"`
	Region  string `json:"region"`
	Prefix  string `json:"prefix"`
	SceneID string `json:"scene_id"`
	Error   string `json:"error,omitempty"`
}

// CaptchaPage GET /app/captcha：桌面端应用内登录发短信前的人机验证页（标题协议 app-captcha|…，见页面内注释）。
func (h *AuthHandler) CaptchaPage(c *gin.Context) {
	var cfg appCaptchaConfig
	if settings := h.svc.SMSSettings(); settings != nil {
		pub, err := settings.PublicConfig(c.Request.Context())
		if err != nil {
			logger.L.Error("app captcha page: sms config", "err", err)
			cfg.Error = "人机验证配置读取失败，请稍后再试"
		} else if pub.Captcha.Enabled {
			cfg = appCaptchaConfig{Enabled: true, Region: pub.Captcha.Region, Prefix: pub.Captcha.Prefix, SceneID: pub.Captcha.SceneID}
		}
	}
	page, err := renderAppCaptcha(cfg)
	if err != nil {
		logger.L.Error("app captcha page: render", "err", err)
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", page)
}

func renderAppCaptcha(cfg appCaptchaConfig) ([]byte, error) {
	var buf bytes.Buffer
	if err := appCaptchaPage.Execute(&buf, cfg); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
