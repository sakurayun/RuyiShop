package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/mailcode"
	"github.com/pointshop/backend/internal/pkg/secretbox"
)

const SettingKeyAuthEmail = "auth.email"

type EmailTestInput struct {
	AuthEmailSettingsInput
	Recipient string `json:"recipient"`
}

// TestEmailSettings 使用表单草稿，不保存配置，也不要求开放注册。
func (s *AuthService) TestEmailSettings(ctx context.Context, in EmailTestInput) error {
	if s.emailSettings == nil {
		return errors.New("邮件设置服务尚未初始化")
	}
	recipient, err := mailcode.Normalize(in.Recipient)
	if err != nil {
		return err
	}
	in.Enabled = true
	c, err := s.emailSettings.prepare(ctx, in.AuthEmailSettingsInput, s.emailSMTP)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return c.smtp().SendTest(ctx, recipient)
}

// AuthEmailSettings 持久化SMTP设置，Password入库前通过secretbox封装。
type AuthEmailSettings struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	From     string `json:"from"`
	Password string `json:"password,omitempty"`
}
type AuthEmailSettingsInput struct {
	AuthEmailSettings
	ClearPassword bool `json:"clear_password"`
}
type AuthEmailSettingsView struct {
	AuthEmailSettings
	PasswordConfigured bool   `json:"password_configured"`
	Source             string `json:"source"`
	Ready              bool   `json:"ready"`
	Problem            string `json:"problem,omitempty"`
}

type EmailSettingsService struct {
	settings *SettingService
	key      []byte
}

func NewEmailSettings(settings *SettingService) *EmailSettingsService {
	return &EmailSettingsService{settings: settings}
}
func (s *EmailSettingsService) SetSecretKey(key []byte) { s.key = append([]byte(nil), key...) }

func (c AuthEmailSettings) smtp() mailcode.Config {
	return mailcode.Config{Enabled: c.Enabled, Host: c.Host, Port: c.Port, Username: c.Username, From: c.From, Password: c.Password}
}

// stored 不使用60秒缓存，后台保存后下一次请求在所有实例上读取最新值。
func (s *EmailSettingsService) stored(ctx context.Context, fallback mailcode.Config) (AuthEmailSettings, string, error) {
	var rows []model.SystemSetting
	if e := s.settings.db.WithContext(ctx).Where("key = ?", SettingKeyAuthEmail).Limit(1).Find(&rows).Error; e != nil {
		return AuthEmailSettings{}, "", e
	}
	if len(rows) == 0 {
		c := AuthEmailSettings{Enabled: fallback.Enabled, Host: fallback.Host, Port: fallback.Port, Username: fallback.Username, From: fallback.From, Password: fallback.Password}
		return c, "config", nil
	}
	var c AuthEmailSettings
	e := json.Unmarshal([]byte(rows[0].Value), &c)
	return c, "settings", e
}
func (s *EmailSettingsService) decrypt(c AuthEmailSettings, source string) (AuthEmailSettings, error) {
	if source == "settings" {
		var e error
		c.Password, e = secretbox.Open(s.key, c.Password, SettingKeyAuthEmail)
		if e != nil {
			return c, errors.New("SMTP密码无法解密，请重新填写密码后保存")
		}
	}
	return c, nil
}
func (s *EmailSettingsService) Current(ctx context.Context, fallback mailcode.Config) (mailcode.Config, error) {
	c, source, e := s.stored(ctx, fallback)
	if e != nil {
		return mailcode.Config{}, e
	}
	c, e = s.decrypt(c, source)
	return c.smtp(), e
}
func (s *EmailSettingsService) View(ctx context.Context, fallback mailcode.Config) (AuthEmailSettingsView, error) {
	c, source, e := s.stored(ctx, fallback)
	if e != nil {
		return AuthEmailSettingsView{}, e
	}
	out := AuthEmailSettingsView{AuthEmailSettings: c, Source: source, PasswordConfigured: c.Password != ""}
	out.Password = ""
	// 仅给表单提供默认端口，不能让尚未保存的运行配置意外变为可用。
	if out.Port == 0 {
		out.Port = 465
	}
	plain, e := s.decrypt(c, source)
	if e != nil {
		out.Problem = e.Error()
	} else {
		out.Ready = plain.smtp().Configured()
	}
	return out, nil
}
func (s *EmailSettingsService) prepare(ctx context.Context, in AuthEmailSettingsInput, fallback mailcode.Config) (AuthEmailSettings, error) {
	c := in.AuthEmailSettings
	c.Host = strings.TrimSpace(c.Host)
	c.Username = strings.TrimSpace(c.Username)
	c.From = strings.TrimSpace(c.From)
	if in.ClearPassword {
		c.Password = ""
	} else if c.Password == "" {
		old, source, e := s.stored(ctx, fallback)
		if e != nil {
			return AuthEmailSettings{}, e
		}
		old, e = s.decrypt(old, source)
		if e != nil {
			return AuthEmailSettings{}, e
		}
		c.Password = old.Password
	}
	if len(c.Host) > 253 || strings.ContainsAny(c.Host, "/ \t\r\n") || (strings.Contains(c.Host, ":") && net.ParseIP(c.Host) == nil) {
		return AuthEmailSettings{}, errors.New("SMTP地址只填写主机名或IP，不包含协议和端口")
	}
	if c.Port != 465 && c.Port != 25 && c.Port != 80 {
		return AuthEmailSettings{}, errors.New("当前支持SMTP端口465（TLS）、25或80（STARTTLS）")
	}
	if len(c.Username) > 320 || len(c.Password) > 4096 {
		return AuthEmailSettings{}, errors.New("SMTP账号或密码过长")
	}
	if c.From != "" {
		var e error
		c.From, e = mailcode.Normalize(c.From)
		if e != nil {
			return AuthEmailSettings{}, errors.New("请填写有效的发信邮箱")
		}
	}
	if c.Enabled && !c.smtp().Configured() {
		return AuthEmailSettings{}, errors.New("开启邮箱注册前请完整配置SMTP主机、账号、发信邮箱和密码")
	}
	return c, nil
}

func (s *EmailSettingsService) Save(ctx context.Context, in AuthEmailSettingsInput, fallback mailcode.Config, operator uint) (AuthEmailSettingsView, error) {
	c, e := s.prepare(ctx, in, fallback)
	if e != nil {
		return AuthEmailSettingsView{}, e
	}
	sealed, e := secretbox.Seal(s.key, c.Password, SettingKeyAuthEmail)
	if e != nil {
		return AuthEmailSettingsView{}, errors.New("无法保存SMTP密码，请检查服务端设置密钥")
	}
	c.Password = sealed
	if e = s.settings.Set(ctx, SettingKeyAuthEmail, c, operator, "邮箱注册与SMTP邮件服务"); e != nil {
		return AuthEmailSettingsView{}, e
	}
	return s.View(ctx, fallback)
}

func (s *AuthService) SetEmailSettings(v *EmailSettingsService) { s.emailSettings = v }
func (s *AuthService) emailConfig(ctx context.Context) (mailcode.Config, error) {
	if s.emailSettings == nil {
		return s.emailSMTP, nil
	}
	return s.emailSettings.Current(ctx, s.emailSMTP)
}
func (s *AuthService) EmailEnabledContext(ctx context.Context) bool {
	c, e := s.emailConfig(ctx)
	return e == nil && c.Configured()
}
func (s *AuthService) EmailSettingsView(ctx context.Context) (AuthEmailSettingsView, error) {
	if s.emailSettings == nil {
		return AuthEmailSettingsView{}, errors.New("邮件设置服务尚未初始化")
	}
	return s.emailSettings.View(ctx, s.emailSMTP)
}
func (s *AuthService) SaveEmailSettings(ctx context.Context, in AuthEmailSettingsInput, operator uint) (AuthEmailSettingsView, error) {
	if s.emailSettings == nil {
		return AuthEmailSettingsView{}, errors.New("邮件设置服务尚未初始化")
	}
	return s.emailSettings.Save(ctx, in, s.emailSMTP, operator)
}
