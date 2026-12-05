package service

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/pkg/aliyuncaptcha"
	"github.com/pointshop/backend/internal/pkg/dypns"
)

// SettingKeyAuthSMS 手机号登录/注册、阿里云短信认证与人机验证的后台配置。
// 含 AccessKey Secret（密文存储），不得经通用 /admin/system/settings/:key 接口读写。
const SettingKeyAuthSMS = "auth.sms"

// SMSDailyLimit 同一手机号每个自然日（北京时间）最多发送的验证码条数，所有场景合计。
const SMSDailyLimit = 5

// 号码认证「短信认证」赠送模板。后台可按场景覆盖成自己申请的模板。
var defaultSMSTemplates = map[string]string{
	SMSSceneLogin:  "100001",
	SMSSceneBind:   "100004",
	SMSSceneRebind: "100002",
	SMSSceneUnbind: "100005",
	SMSSceneReset:  "100003",
	// 换绑前验证当前号码：用赠送的「验证绑定手机号」模板（与解绑相同）。
	SMSSceneRebindOld: "100005",
}

// AuthCaptchaSettings 阿里云验证码 2.0（人机验证）。
type AuthCaptchaSettings struct {
	Enabled bool   `json:"enabled"`
	Region  string `json:"region"` // cn / sgp，与前端 AliyunCaptchaConfig.region 一致
	Prefix  string `json:"prefix"` // 控制台「概览 → 实例基本信息」里的身份标
	SceneID string `json:"scene_id"`
	// AccessKey 留空时复用短信的 AccessKey（需同时授予 AliyunYundunAFSFullAccess）。
	AccessKeyID     string `json:"access_key_id"`
	AccessKeySecret string `json:"access_key_secret"`
}

// AuthSMSSettings 落库结构。AccessKeySecret 字段在库里是密文（enc:v1:...）。
type AuthSMSSettings struct {
	PhoneLoginEnabled    bool                `json:"phone_login_enabled"`
	PhoneRegisterEnabled bool                `json:"phone_register_enabled"`
	AccessKeyID          string              `json:"access_key_id"`
	AccessKeySecret      string              `json:"access_key_secret"`
	SignName             string              `json:"sign_name"`
	Region               string              `json:"region"`
	Templates            map[string]string   `json:"templates"`
	Captcha              AuthCaptchaSettings `json:"captcha"`

	// problem 解密失败等导致凭据不可用的原因，只在内存里，不落库。
	problem error
}

func defaultAuthSMSSettings() AuthSMSSettings {
	return AuthSMSSettings{
		// 与接入后台配置前的行为一致：手机号登录与自动注册默认开启。
		PhoneLoginEnabled:    true,
		PhoneRegisterEnabled: true,
		Region:               "cn-hangzhou",
		Templates:            map[string]string{},
		Captcha:              AuthCaptchaSettings{Region: "cn"},
	}
}

func (c *AuthSMSSettings) applyDefaults() {
	c.AccessKeyID = strings.TrimSpace(c.AccessKeyID)
	c.SignName = strings.TrimSpace(c.SignName)
	c.Region = strings.TrimSpace(c.Region)
	if c.Region == "" {
		c.Region = "cn-hangzhou"
	}
	if c.Templates == nil {
		c.Templates = map[string]string{}
	}
	for k, v := range c.Templates {
		v = strings.TrimSpace(v)
		if _, ok := defaultSMSTemplates[k]; !ok || v == "" {
			delete(c.Templates, k)
			continue
		}
		c.Templates[k] = v
	}
	c.Captcha.Region = strings.TrimSpace(c.Captcha.Region)
	if c.Captcha.Region != "sgp" {
		c.Captcha.Region = "cn"
	}
	c.Captcha.Prefix = strings.TrimSpace(c.Captcha.Prefix)
	c.Captcha.SceneID = strings.TrimSpace(c.Captcha.SceneID)
	c.Captcha.AccessKeyID = strings.TrimSpace(c.Captcha.AccessKeyID)
}

// template 取场景模板：后台覆盖优先，否则用赠送模板。
func (c *AuthSMSSettings) template(scene string) (string, error) {
	if v := strings.TrimSpace(c.Templates[scene]); v != "" {
		return v, nil
	}
	if v, ok := defaultSMSTemplates[scene]; ok {
		return v, nil
	}
	return "", ErrSMSSceneInvalid
}

// smsCredentials 生效的短信凭据：后台填了 AccessKey 就用后台的，否则回落 config.yaml 的 dypns。
func (c *AuthSMSSettings) smsCredentials(fallback config.Dypns) config.Dypns {
	if c.AccessKeyID != "" && c.AccessKeySecret != "" {
		sign := c.SignName
		if sign == "" {
			sign = strings.TrimSpace(fallback.SignName)
		}
		return config.Dypns{Region: c.Region, SignName: sign, AccessKeyID: c.AccessKeyID, AccessKeySecret: c.AccessKeySecret}
	}
	out := fallback
	if c.SignName != "" {
		out.SignName = c.SignName
	}
	return out
}

// captchaCredentials 人机验证 AccessKey：单独填了用单独的，否则复用短信的。
func (c *AuthSMSSettings) captchaCredentials(sms config.Dypns) aliyuncaptcha.Config {
	id, secret := c.Captcha.AccessKeyID, c.Captcha.AccessKeySecret
	if id == "" || secret == "" {
		id, secret = sms.AccessKeyID, sms.AccessKeySecret
	}
	return aliyuncaptcha.Config{AccessKeyID: id, AccessKeySecret: secret, SceneID: c.Captcha.SceneID, Region: c.Captcha.Region}
}

// SMSSettingsService 读写后台短信配置，并按配置缓存阿里云客户端（配置不变就不重建）。
type SMSSettingsService struct {
	settings *SettingService
	fallback config.Dypns
	key      []byte

	mu         sync.Mutex
	smsSig     string
	smsClient  dypns.Client
	capSig     string
	capClient  aliyuncaptcha.Verifier
	capInitErr error
	// fake 开发环境的假短信（验证码固定 000000），设置后取代阿里云客户端。见 UseFakeSMS。
	fake dypns.Client
}

// UseFakeSMS 开发环境用假短信：不发真短信，验证码一律 000000。只能在 dev 配置下调用（见 main）。
func (s *SMSSettingsService) UseFakeSMS() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fake = dypns.NewFake()
}

func NewSMSSettings(settings *SettingService, fallback config.Dypns) *SMSSettingsService {
	return &SMSSettingsService{settings: settings, fallback: fallback}
}

// SetSecretKey 注入落库加密密钥（main 里用 config.SettingsSecret()）。
func (s *SMSSettingsService) SetSecretKey(k []byte) { s.key = append([]byte(nil), k...) }

const secretPrefix = "enc:v1:"

func (s *SMSSettingsService) encrypt(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if len(s.key) != 32 {
		return "", errors.New("服务端未配置加密密钥，无法保存 AccessKey Secret")
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), []byte(SettingKeyAuthSMS))
	return secretPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func (s *SMSSettingsService) decrypt(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, secretPrefix) {
		return "", errors.New("AccessKey Secret 存储格式无效，请在后台重新填写")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, secretPrefix))
	if err != nil || len(s.key) != 32 {
		return "", errors.New("AccessKey Secret 无法解密，请在后台重新填写")
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("AccessKey Secret 无法解密，请在后台重新填写")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(SettingKeyAuthSMS))
	if err != nil {
		// 常见原因：更换了 jwt.secret。
		return "", errors.New("AccessKey Secret 无法解密（可能更换过 jwt.secret），请在后台重新填写")
	}
	return string(plain), nil
}

// loadStored 读库里的原始配置（Secret 仍是密文）；没配置过时返回默认值。
func (s *SMSSettingsService) loadStored(ctx context.Context) (AuthSMSSettings, error) {
	cfg := defaultAuthSMSSettings()
	if s.settings == nil {
		return cfg, nil
	}
	if err := s.settings.GetJSON(ctx, SettingKeyAuthSMS, &cfg); err != nil && !errors.Is(err, ErrSettingNotFound) {
		return cfg, err
	}
	cfg.applyDefaults()
	return cfg, nil
}

// Load 返回解密后的生效配置。解密失败时对应 Secret 置空、原因记在 cfg.problem（配置视为不完整）。
func (s *SMSSettingsService) Load(ctx context.Context) (AuthSMSSettings, error) {
	cfg, err := s.loadStored(ctx)
	if err != nil {
		return cfg, err
	}
	var decErr, capErr error
	if cfg.AccessKeySecret, decErr = s.decrypt(cfg.AccessKeySecret); decErr != nil {
		cfg.AccessKeySecret = ""
		cfg.problem = decErr
	}
	if cfg.Captcha.AccessKeySecret, capErr = s.decrypt(cfg.Captcha.AccessKeySecret); capErr != nil {
		cfg.Captcha.AccessKeySecret = ""
		if cfg.problem == nil {
			cfg.problem = capErr
		}
	}
	return cfg, nil
}

// smsRuntime 一次请求内生效的短信配置快照。
type smsRuntime struct {
	client  dypns.Client
	cfg     AuthSMSSettings
	captcha aliyuncaptcha.Verifier // 未开启人机验证时为 nil
	// captchaErr 开启了人机验证但配置有误：发送一律拒绝（宁可发不出，不可裸奔）。
	captchaErr error
}

func (s *SMSSettingsService) runtime(ctx context.Context) (*smsRuntime, error) {
	cfg, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	creds := cfg.smsCredentials(s.fallback)
	rt := &smsRuntime{cfg: cfg}

	s.mu.Lock()
	defer s.mu.Unlock()
	sig := strings.Join([]string{creds.Region, creds.SignName, creds.AccessKeyID, creds.AccessKeySecret}, "\x00")
	if s.smsClient == nil || sig != s.smsSig {
		s.smsClient, s.smsSig = dypns.New(creds), sig
	}
	rt.client = s.smsClient
	if s.fake != nil {
		rt.client = s.fake
	}

	if cfg.Captcha.Enabled {
		cc := cfg.captchaCredentials(creds)
		csig := strings.Join([]string{cc.Region, cc.SceneID, cc.AccessKeyID, cc.AccessKeySecret}, "\x00")
		if csig != s.capSig {
			s.capClient, s.capInitErr = aliyuncaptcha.New(cc)
			s.capSig = csig
		}
		rt.captcha, rt.captchaErr = s.capClient, s.capInitErr
	}
	return rt, nil
}

// SMSPublicConfig 登录页需要的公开配置（不含任何凭据）。
type SMSPublicConfig struct {
	PhoneLoginEnabled    bool             `json:"phone_login_enabled"`
	PhoneRegisterEnabled bool             `json:"phone_register_enabled"`
	SMSReady             bool             `json:"sms_ready"`
	DailyLimit           int              `json:"daily_limit"`
	Captcha              SMSPublicCaptcha `json:"captcha"`
}

type SMSPublicCaptcha struct {
	Enabled bool   `json:"enabled"`
	Region  string `json:"region"`
	Prefix  string `json:"prefix"`
	SceneID string `json:"scene_id"`
}

func (s *SMSSettingsService) PublicConfig(ctx context.Context) (*SMSPublicConfig, error) {
	rt, err := s.runtime(ctx)
	if err != nil {
		return nil, err
	}
	ready := rt.client != nil && rt.client.Configured()
	out := &SMSPublicConfig{
		PhoneLoginEnabled:    rt.cfg.PhoneLoginEnabled && ready,
		PhoneRegisterEnabled: rt.cfg.PhoneRegisterEnabled,
		SMSReady:             ready,
		DailyLimit:           SMSDailyLimit,
	}
	if rt.cfg.Captcha.Enabled {
		out.Captcha = SMSPublicCaptcha{Enabled: true, Region: rt.cfg.Captcha.Region, Prefix: rt.cfg.Captcha.Prefix, SceneID: rt.cfg.Captcha.SceneID}
	}
	return out, nil
}

// === 后台读写 ===

// SMSSettingsCaptchaView 人机验证配置（后台视图，Secret 只回是否已填）。
type SMSSettingsCaptchaView struct {
	Enabled            bool   `json:"enabled"`
	Region             string `json:"region"`
	Prefix             string `json:"prefix"`
	SceneID            string `json:"scene_id"`
	AccessKeyID        string `json:"access_key_id"`
	AccessKeySecretSet bool   `json:"access_key_secret_set"`
	Ready              bool   `json:"ready"`
	Problem            string `json:"problem,omitempty"`
}

// SMSSettingsView 后台页面读到的配置。
type SMSSettingsView struct {
	PhoneLoginEnabled    bool                   `json:"phone_login_enabled"`
	PhoneRegisterEnabled bool                   `json:"phone_register_enabled"`
	AccessKeyID          string                 `json:"access_key_id"`
	AccessKeySecretSet   bool                   `json:"access_key_secret_set"`
	SignName             string                 `json:"sign_name"`
	Region               string                 `json:"region"`
	Templates            map[string]string      `json:"templates"`
	DefaultTemplates     map[string]string      `json:"default_templates"`
	DailyLimit           int                    `json:"daily_limit"`
	Captcha              SMSSettingsCaptchaView `json:"captcha"`
	// CredentialSource settings = 用后台填写的 AccessKey；config = 回落 config.yaml；none = 都没配。
	CredentialSource string `json:"credential_source"`
	SMSReady         bool   `json:"sms_ready"`
	Problem          string `json:"problem,omitempty"`
}

func (s *SMSSettingsService) AdminView(ctx context.Context) (*SMSSettingsView, error) {
	cfg, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	stored, err := s.loadStored(ctx)
	if err != nil {
		return nil, err
	}
	creds := cfg.smsCredentials(s.fallback)
	v := &SMSSettingsView{
		PhoneLoginEnabled:    cfg.PhoneLoginEnabled,
		PhoneRegisterEnabled: cfg.PhoneRegisterEnabled,
		AccessKeyID:          cfg.AccessKeyID,
		AccessKeySecretSet:   stored.AccessKeySecret != "",
		SignName:             cfg.SignName,
		Region:               cfg.Region,
		Templates:            cfg.Templates,
		DefaultTemplates:     defaultSMSTemplates,
		DailyLimit:           SMSDailyLimit,
		SMSReady:             creds.Ready(),
	}
	switch {
	case cfg.AccessKeyID != "" && cfg.AccessKeySecret != "":
		v.CredentialSource = "settings"
	case s.fallback.Ready():
		v.CredentialSource = "config"
	default:
		v.CredentialSource = "none"
	}
	if cfg.problem != nil {
		v.Problem = cfg.problem.Error()
	} else if !v.SMSReady {
		v.Problem = "短信未配置完整：需要 AccessKey ID、AccessKey Secret 与短信签名"
	}
	cc := cfg.captchaCredentials(creds)
	v.Captcha = SMSSettingsCaptchaView{
		Enabled:            cfg.Captcha.Enabled,
		Region:             cfg.Captcha.Region,
		Prefix:             cfg.Captcha.Prefix,
		SceneID:            cfg.Captcha.SceneID,
		AccessKeyID:        cfg.Captcha.AccessKeyID,
		AccessKeySecretSet: stored.Captcha.AccessKeySecret != "",
	}
	if p := captchaProblem(cfg.Captcha, cc); p != "" {
		v.Captcha.Problem = p
	} else {
		v.Captcha.Ready = true
	}
	return v, nil
}

func captchaProblem(c AuthCaptchaSettings, cc aliyuncaptcha.Config) string {
	switch {
	case c.Prefix == "":
		return "请填写身份标（prefix）"
	case c.SceneID == "":
		return "请填写场景ID"
	case cc.AccessKeyID == "" || cc.AccessKeySecret == "":
		return "请填写人机验证 AccessKey，或先配置短信 AccessKey 以便复用"
	}
	return ""
}

// SMSSettingsInput 后台保存。Secret 字段留空表示「不修改」；Clear* 为 true 时清空。
type SMSSettingsInput struct {
	PhoneLoginEnabled    bool              `json:"phone_login_enabled"`
	PhoneRegisterEnabled bool              `json:"phone_register_enabled"`
	AccessKeyID          string            `json:"access_key_id"`
	AccessKeySecret      string            `json:"access_key_secret"`
	ClearAccessKey       bool              `json:"clear_access_key"`
	SignName             string            `json:"sign_name"`
	Region               string            `json:"region"`
	Templates            map[string]string `json:"templates"`
	Captcha              struct {
		Enabled         bool   `json:"enabled"`
		Region          string `json:"region"`
		Prefix          string `json:"prefix"`
		SceneID         string `json:"scene_id"`
		AccessKeyID     string `json:"access_key_id"`
		AccessKeySecret string `json:"access_key_secret"`
		ClearAccessKey  bool   `json:"clear_access_key"`
	} `json:"captcha"`
}

// ErrSMSSettingsSuperOnly 短信服务商与登录开关只有超管本人能改（NV-08）。
var ErrSMSSettingsSuperOnly = errors.New("只有超级管理员本人可以修改手机号登录与短信配置")

// Update 保存后台短信 / 人机验证配置。服务商账号决定所有账号（含超管）的短信登录与找回，
// 路由已挂 RequireSuperAdmin，这里再按操作者复核一次（委托请求不算超管本人）。
func (s *SMSSettingsService) Update(ctx context.Context, in SMSSettingsInput, operator uint) (*SMSSettingsView, error) {
	if s.settings == nil {
		return nil, errors.New("短信配置服务未初始化")
	}
	super, err := IsSuperAdminDirect(ctx, s.settings.db, operator)
	if err != nil {
		return nil, err
	}
	if !super {
		return nil, ErrSMSSettingsSuperOnly
	}
	stored, err := s.loadStored(ctx)
	if err != nil {
		return nil, err
	}
	next := AuthSMSSettings{
		PhoneLoginEnabled:    in.PhoneLoginEnabled,
		PhoneRegisterEnabled: in.PhoneRegisterEnabled,
		AccessKeyID:          in.AccessKeyID,
		AccessKeySecret:      stored.AccessKeySecret,
		SignName:             in.SignName,
		Region:               in.Region,
		Templates:            in.Templates,
		Captcha: AuthCaptchaSettings{
			Enabled:         in.Captcha.Enabled,
			Region:          in.Captcha.Region,
			Prefix:          in.Captcha.Prefix,
			SceneID:         in.Captcha.SceneID,
			AccessKeyID:     in.Captcha.AccessKeyID,
			AccessKeySecret: stored.Captcha.AccessKeySecret,
		},
	}
	next.applyDefaults()
	if len([]rune(next.SignName)) > 60 || len(next.AccessKeyID) > 128 || len(next.Captcha.AccessKeyID) > 128 ||
		len(next.Captcha.Prefix) > 64 || len(next.Captcha.SceneID) > 64 {
		return nil, errors.New("参数过长，请检查")
	}
	for scene, tpl := range next.Templates {
		if len(tpl) > 40 {
			return nil, fmt.Errorf("场景 %s 的模板编号过长", scene)
		}
	}
	if in.ClearAccessKey {
		next.AccessKeyID, next.AccessKeySecret = "", ""
	} else if sec := strings.TrimSpace(in.AccessKeySecret); sec != "" {
		if next.AccessKeySecret, err = s.encrypt(sec); err != nil {
			return nil, err
		}
	}
	if in.Captcha.ClearAccessKey {
		next.Captcha.AccessKeyID, next.Captcha.AccessKeySecret = "", ""
	} else if sec := strings.TrimSpace(in.Captcha.AccessKeySecret); sec != "" {
		if next.Captcha.AccessKeySecret, err = s.encrypt(sec); err != nil {
			return nil, err
		}
	}
	// 只填了 ID 没有 Secret（或反之）的半截凭据会让回落逻辑失效，直接拦下。
	if (next.AccessKeyID == "") != (next.AccessKeySecret == "") {
		return nil, errors.New("短信 AccessKey ID 与 Secret 需同时填写")
	}
	if (next.Captcha.AccessKeyID == "") != (next.Captcha.AccessKeySecret == "") {
		return nil, errors.New("人机验证 AccessKey ID 与 Secret 需同时填写（都留空则复用短信的）")
	}
	if next.Captcha.Enabled {
		// 开启前校验配置完整：开了却配不全，发送会被一律拒绝。
		probe := next
		plain, derr := s.decrypt(next.AccessKeySecret)
		if derr != nil {
			return nil, derr
		}
		probe.AccessKeySecret = plain
		if probe.Captcha.AccessKeySecret, derr = s.decrypt(next.Captcha.AccessKeySecret); derr != nil {
			return nil, derr
		}
		creds := probe.smsCredentials(s.fallback)
		if p := captchaProblem(probe.Captcha, probe.captchaCredentials(creds)); p != "" {
			return nil, errors.New("开启人机验证前" + p)
		}
	}
	if err := s.settings.Set(ctx, SettingKeyAuthSMS, next, operator, "手机号登录注册、短信认证与人机验证"); err != nil {
		return nil, err
	}
	return s.AdminView(ctx)
}
