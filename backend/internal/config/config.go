package config

import (
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/pointshop/backend/internal/pkg/mailcode"
	"github.com/spf13/viper"
)

// 被跟踪的配置文件里出现过的公开占位值。任何能读到源码或发布包的人都知道它们，
// 生产环境一律按弱密钥拒绝（发布包曾把 config.example.yaml 原样装成 config.yaml）。
const (
	DevJWTSecretPlaceholder      = "change-me-pointshop-jwt-secret"                 // config.dev.yaml
	TemplateJWTSecretPlaceholder = "REPLACE_WITH_A_RANDOM_STRING_AT_LEAST_32_CHARS" // config.example.yaml
)

var knownPlaceholderSecrets = []string{DevJWTSecretPlaceholder, TemplateJWTSecretPlaceholder}

// weakSecretMarkers 出现即视为模板 / 占位写法（小写比较）。
var weakSecretMarkers = []string{"change-me", "change_me", "changeme", "replace", "placeholder", "your-secret", "your_secret"}

// isPublicPlaceholder 是否等于被跟踪文件里出现过的公开占位值（忽略首尾空白与大小写）。
func isPublicPlaceholder(secret string) bool {
	s := strings.TrimSpace(secret)
	for _, p := range knownPlaceholderSecrets {
		if strings.EqualFold(s, p) {
			return true
		}
	}
	return false
}

// isWeakSecret 判断 secret 是否过弱：长度不足 32、等于已知占位值，或带有占位写法。
func isWeakSecret(secret string) bool {
	s := strings.TrimSpace(secret)
	if len(s) < 32 || isPublicPlaceholder(s) {
		return true
	}
	ls := strings.ToLower(s)
	for _, m := range weakSecretMarkers {
		if strings.Contains(ls, m) {
			return true
		}
	}
	return false
}

// LocalOverlayName 主配置同目录下的本机覆盖文件（已 gitignore）。存在时叠加在主配置之上，
// 用来放数据库 / Redis 密码等不能进仓库的值。
const LocalOverlayName = "config.local.yaml"

type App struct {
	Name     string `mapstructure:"name"`
	Env      string `mapstructure:"env"`
	HTTPAddr string `mapstructure:"http_addr"`
	// TrustedProxies 允许设置 X-Forwarded-For 的反向代理（IP / CIDR）。为空时沿用 gin 默认的
	// 「信任所有」，客户端可伪造 XFF 绕过按 IP 限流——部署时应填平台入口的网段。
	// 环境变量 TRUSTED_PROXIES（逗号分隔）。
	TrustedProxies []string `mapstructure:"trusted_proxies"`
	// TrustedPlatform 平台注入的真实 IP 头，如 "cloudflare"（= CF-Connecting-IP）或任意头名。
	// 环境变量 TRUSTED_PLATFORM。
	TrustedPlatform string `mapstructure:"trusted_platform"`
}

type Database struct {
	Host     string `mapstructure:"host"`
	Port     int    `mapstructure:"port"`
	User     string `mapstructure:"user"`
	Password string `mapstructure:"password"`
	DBName   string `mapstructure:"dbname"`
	SSLMode  string `mapstructure:"sslmode"`
	Timezone string `mapstructure:"timezone"`
}

func (d Database) DSN() string {
	return fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s TimeZone=%s",
		d.Host, d.Port, d.User, d.Password, d.DBName, d.SSLMode, d.Timezone,
	)
}

type Redis struct {
	Addr     string `mapstructure:"addr"`
	Password string `mapstructure:"password"`
	DB       int    `mapstructure:"db"`
}

type JWT struct {
	Secret         string `mapstructure:"secret"`
	AccessTTLMin   int    `mapstructure:"access_ttl_min"`
	RefreshTTLHour int    `mapstructure:"refresh_ttl_hour"`
}

// OAuth OAuth2 授权服务参数。各项 <=0 时由 service.NewOAuth 兜底默认值，
// 因此老配置文件缺少本段也能正常启动。
type OAuth struct {
	AccessTTLHour int `mapstructure:"access_ttl_hour"` // OAuth access token 有效期（小时），默认 2
	RefreshTTLDay int `mapstructure:"refresh_ttl_day"` // OAuth refresh token 有效期（天），默认 30
	CodeTTLMin    int `mapstructure:"code_ttl_min"`    // 授权码有效期（分钟），默认 10
	MaxGrantDays  int `mapstructure:"max_grant_days"`  // 用户授权有效期上限（天），默认 365
}

type Frontend struct {
	Enabled         bool     `mapstructure:"enabled"`
	Command         string   `mapstructure:"command"`
	Args            []string `mapstructure:"args"`
	FallbackCommand string   `mapstructure:"fallback_command"`
	FallbackArgs    []string `mapstructure:"fallback_args"`
	Cwd             string   `mapstructure:"cwd"`
	Port            int      `mapstructure:"port"`
}

type CORS struct {
	// AllowOrigins 精确匹配的来源白名单，如 ["http://localhost:5173", "https://app.example.com"]
	AllowOrigins []string `mapstructure:"allow_origins"`
	// AllowOriginPatterns 通配符模式的来源白名单（http(s)://host:port，host/port 支持 *）
	// 示例: ["http://localhost:*", "http://127.0.0.1:*"]
	AllowOriginPatterns []string `mapstructure:"allow_origin_patterns"`
	AllowMethods        []string `mapstructure:"allow_methods"`
	AllowHeaders        []string `mapstructure:"allow_headers"`
	ExposeHeaders       []string `mapstructure:"expose_headers"`
	AllowCredentials    bool     `mapstructure:"allow_credentials"`
	MaxAgeHour          int      `mapstructure:"max_age_hour"`
}

type Storage struct {
	Driver    string `mapstructure:"driver"`
	LocalRoot string `mapstructure:"local_root"`
	// S3 / CloudFront 在配置文件或环境变量里填写时以这里为准，后台「存储与 CDN」页只读显示；
	// 都不填时用后台保存的设置。凭据推荐只放环境变量（STORAGE_S3_ACCESS_KEY_ID 等）。
	S3         StorageS3         `mapstructure:"s3"`
	CloudFront StorageCloudFront `mapstructure:"cloudfront"`
	EdgeOne    StorageEdgeOne    `mapstructure:"edgeone"`
}

// StorageEdgeOne 由部署环境管理，密钥不通过后台页面传输。
type StorageEdgeOne struct {
	Domain     string `mapstructure:"domain"`
	SecretKey  string `mapstructure:"secret_key"`
	TTLSeconds int64  `mapstructure:"ttl_seconds"`
}

type StorageS3 struct {
	Region          string `mapstructure:"region"`
	Bucket          string `mapstructure:"bucket"`
	Endpoint        string `mapstructure:"endpoint"`
	PublicEndpoint  string `mapstructure:"public_endpoint"`
	PathStyle       bool   `mapstructure:"path_style"`
	AccessKeyID     string `mapstructure:"access_key_id"`
	SecretAccessKey string `mapstructure:"secret_access_key"`
	Prefix          string `mapstructure:"prefix"`
}

type StorageCloudFront struct {
	Domain         string `mapstructure:"domain"`
	KeyPairID      string `mapstructure:"key_pair_id"`
	PrivateKey     string `mapstructure:"private_key"`      // PEM 内容
	PrivateKeyFile string `mapstructure:"private_key_file"` // 或者 PEM 文件路径
	PathPrefix     string `mapstructure:"path_prefix"`
	DistributionID string `mapstructure:"distribution_id"`
}

// Configured 配置文件 / 环境变量里提供了 S3。
func (s StorageS3) Configured() bool { return s.Bucket != "" && s.Region != "" }

// Telemetry OpenTelemetry → SigNoz/Collector 接入参数。
// 整体默认关闭（Enabled=false 时进程行为与未接入完全一致）；一旦 Enabled=true，
// 三类信号（Traces/Metrics/Logs）默认全开，可按需显式关闭某一类。缺省兜底见 Load()。
type Telemetry struct {
	Enabled     bool    `mapstructure:"enabled"`
	Endpoint    string  `mapstructure:"endpoint"`     // 后端 → Collector，如 "otel-collector:4317"（gRPC）
	Protocol    string  `mapstructure:"protocol"`     // "grpc"(默认) | "http"
	Insecure    bool    `mapstructure:"insecure"`     // 内网明文传输，默认 true
	ServiceName string  `mapstructure:"service_name"` // 默认 "pointshop-api"
	SampleRatio float64 `mapstructure:"sample_ratio"` // 采样比 0~1，默认 1.0
	Traces      bool    `mapstructure:"traces"`       // 默认 true
	Metrics     bool    `mapstructure:"metrics"`      // 默认 true
	Logs        bool    `mapstructure:"logs"`         // 默认 true
	// CaptureBodies 把 /api/* 请求的「请求头 + 请求体 + 返回体」写进 span（敏感字段脱敏 + 限长）。
	// 默认 false：开启会显著增加 SigNoz 存储，并把请求/响应内容暴露到可观测后端，按需启用。
	CaptureBodies bool `mapstructure:"capture_bodies"`
	// CaptureMaxBytes 单条 body 记录上限（字节），默认 8192；超出截断并标记 *.truncated。
	CaptureMaxBytes int `mapstructure:"capture_max_bytes"`
	// Token 若非空，作为 "Authorization: Bearer <token>" 加到后端 OTLP 导出请求头
	// （如 otlp.example.com 这类需鉴权的入口）。敏感值——建议用环境变量 TELEMETRY_TOKEN 注入，勿写进被跟踪的配置文件。
	Token string `mapstructure:"token"`
	// Headers 额外的 OTLP 导出请求头（除 Token 外的自定义头，如 signoz-ingestion-key）。
	Headers map[string]string `mapstructure:"headers"`
	// BrowserCollectorHTTP 浏览器 RUM 反代目标（Collector 的 OTLP/HTTP，如 "http://otel-collector:4318"）。
	// 后端据此挂载同源反代 POST /otel/v1/traces；留空则不挂载浏览器遥测入口。
	BrowserCollectorHTTP string `mapstructure:"browser_collector_http"`
}

// Dypns 号码认证「短信认证」配置。签名用控制台赠送签名；AK/SK 建议走环境变量。
type Dypns struct {
	Region          string `mapstructure:"region"`
	SignName        string `mapstructure:"sign_name"`
	AccessKeyID     string `mapstructure:"access_key_id"`
	AccessKeySecret string `mapstructure:"access_key_secret"`
	// Fake 开发环境假短信：不发真短信，验证码一律 000000。app.env 不是 dev 时忽略。
	Fake bool `mapstructure:"fake"`
}

func (d Dypns) Ready() bool {
	return strings.TrimSpace(d.SignName) != "" &&
		strings.TrimSpace(d.AccessKeyID) != "" &&
		strings.TrimSpace(d.AccessKeySecret) != ""
}

type Config struct {
	SMTP      mailcode.Config `mapstructure:"smtp"`
	App       App             `mapstructure:"app"`
	Database  Database        `mapstructure:"database"`
	Redis     Redis           `mapstructure:"redis"`
	JWT       JWT             `mapstructure:"jwt"`
	OAuth     OAuth           `mapstructure:"oauth"`
	Dypns     Dypns           `mapstructure:"dypns"`
	Frontend  Frontend        `mapstructure:"frontend"`
	CORS      CORS            `mapstructure:"cors"`
	Storage   Storage         `mapstructure:"storage"`
	Telemetry Telemetry       `mapstructure:"telemetry"`
}

// SettingsSecret 后台系统设置里敏感字段（如阿里云 AccessKey Secret）落库加密用的密钥，
// 从 jwt.secret 派生（与 JWT 签名密钥互相独立）。手动更换 jwt.secret 后需在后台重新填写这些字段；
// 启动时自动轮换公开占位值（见 rotate.go）会把它们迁移到新密钥。
func (c *Config) SettingsSecret() []byte { return settingsSecretFor(c.JWT.Secret) }

func settingsSecretFor(jwtSecret string) []byte {
	k, err := hkdf.Key(sha256.New, []byte(jwtSecret), nil, "pointshop/settings-secret/v1", 32)
	if err != nil {
		panic(err)
	}
	return k
}

func (c *Config) IsDev() bool { return strings.EqualFold(c.App.Env, "dev") }

// Validate 校验会影响启动安全边界的配置项。
// 开发环境保留宽松默认值，非开发环境必须使用显式强凭据，避免示例配置被误部署。
func (c *Config) Validate() error {
	if err := c.validateTTL(); err != nil {
		return err
	}
	if c.IsDev() {
		// dev 仍放行弱密钥以便本地起步，但显式告警：切勿把该配置带去生产，
		// 否则攻击者用已知默认密钥即可伪造任意用户（含超管）的 JWT。
		if isWeakSecret(c.JWT.Secret) {
			log.Printf("[SECURITY] jwt.secret 过弱（dev 放行）；生产必须使用 >=32 位随机密钥，切勿部署 config.dev.yaml")
		}
		return nil
	}
	if isWeakSecret(c.JWT.Secret) {
		return errors.New("jwt.secret is too weak for non-dev environment: 需要至少 32 位随机串，不能用示例或模板里的占位值（也可用环境变量 JWT_SECRET 注入）")
	}
	// 不再校验种子管理员密码：首位注册用户即超管，由 service.AuthService.Register 处理。
	return nil
}

func (c *Config) validateTTL() error {
	if c.JWT.AccessTTLMin <= 0 {
		return errors.New("jwt.access_ttl_min must be greater than 0")
	}
	if c.JWT.RefreshTTLHour <= 0 {
		return errors.New("jwt.refresh_ttl_hour must be greater than 0")
	}
	return nil
}

// EnvOnly 报告是否能在没有配置文件时仅凭环境变量启动（容器 / Zeabur 形态）：
// 平台提供了数据库连接串即视为环境变量驱动。
func EnvOnly() bool {
	return firstEnv("DATABASE_URL", "POSTGRES_URI") != ""
}

// Load 读取并校验配置。path 为空表示无配置文件，完全由环境变量 + 内置默认值驱动。
// 服务启动用 LoadForStartup（多一步：公开占位 jwt.secret 的自动轮换）。
func Load(path string) (*Config, error) {
	cfg, err := load(path)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}
	return cfg, nil
}

// load 读取配置但不校验。
func load(path string) (*Config, error) {
	v := viper.New()
	if path == "" {
		// AutomaticEnv 只覆盖 viper 已知的键，默认值同时起到"声明键"的作用。
		setEnvOnlyDefaults(v)
	} else {
		v.SetConfigFile(path)
		v.SetConfigType("yaml")
	}
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))

	// 显式绑定敏感/常用 telemetry 覆盖项：AutomaticEnv 对嵌套键喂 Unmarshal 不总可靠，
	// BindEnv 保证 TELEMETRY_TOKEN 等环境变量能覆盖配置文件（token 不落盘、走 env 注入）。
	for key, env := range map[string]string{
		"telemetry.enabled":       "TELEMETRY_ENABLED",
		"telemetry.endpoint":      "TELEMETRY_ENDPOINT",
		"telemetry.token":         "TELEMETRY_TOKEN",
		"dypns.access_key_id":     "DYPNS_ACCESS_KEY_ID",
		"dypns.access_key_secret": "DYPNS_ACCESS_KEY_SECRET",
		"dypns.sign_name":         "DYPNS_SIGN_NAME",
	} {
		_ = v.BindEnv(key, env)
	}

	_ = v.BindEnv("jwt.secret", "JWT_SECRET")
	// 数据库 / Redis 密码不进被跟踪的配置文件：用环境变量或 config.local.yaml 提供。
	_ = v.BindEnv("database.password", "DATABASE_PASSWORD")
	_ = v.BindEnv("redis.password", "REDIS_PASSWORD")
	for _, key := range []string{"host", "port", "username", "password", "from", "enabled"} {
		_ = v.BindEnv("smtp."+key, "SMTP_"+strings.ToUpper(key))
	}
	for _, key := range []string{
		"storage.s3.region", "storage.s3.bucket", "storage.s3.endpoint", "storage.s3.public_endpoint", "storage.s3.path_style",
		"storage.s3.access_key_id", "storage.s3.secret_access_key", "storage.s3.prefix",
		"storage.cloudfront.domain", "storage.cloudfront.key_pair_id", "storage.cloudfront.private_key",
		"storage.cloudfront.private_key_file", "storage.cloudfront.path_prefix", "storage.cloudfront.distribution_id",
		"storage.edgeone.domain", "storage.edgeone.secret_key", "storage.edgeone.ttl_seconds",
	} {
		_ = v.BindEnv(key, strings.ToUpper(strings.ReplaceAll(key, ".", "_")))
	}

	if path != "" {
		if err := v.ReadInConfig(); err != nil {
			return nil, fmt.Errorf("read config %s: %w", path, err)
		}
		if err := mergeLocalOverlay(v, path); err != nil {
			return nil, err
		}
	}
	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("unmarshal config: %w", err)
	}
	if err := applyPlatformEnv(&cfg); err != nil {
		return nil, err
	}
	applyTelemetryDefaults(&cfg.Telemetry, v)
	return &cfg, nil
}

// mergeLocalOverlay 把主配置同目录下的 config.local.yaml（如存在）叠加到 v 上（嵌套键逐项覆盖）。
// 环境变量的优先级仍高于两者。
func mergeLocalOverlay(v *viper.Viper, path string) error {
	local := localOverlayPath(path)
	if local == "" {
		return nil // 主配置本身就是 config.local.yaml
	}
	f, err := os.Open(local)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open config %s: %w", local, err)
	}
	defer f.Close()
	if err := v.MergeConfig(f); err != nil {
		return fmt.Errorf("read config %s: %w", local, err)
	}
	log.Printf("[config] 已叠加本机覆盖文件 %s", local)
	return nil
}

// localOverlayPath 主配置 path 对应的 config.local.yaml 路径；主配置本身就是它时返回空串。
func localOverlayPath(path string) string {
	local := filepath.Join(filepath.Dir(path), LocalOverlayName)
	if a, err := filepath.Abs(local); err == nil {
		if b, err := filepath.Abs(path); err == nil && a == b {
			return ""
		}
	}
	return local
}

// applyTelemetryDefaults 为 telemetry 段补缺省值。三类信号（traces/metrics/logs）与
// insecure 是布尔，零值即 false，无法区分"未配置"与"显式关闭"，故用 viper.IsSet
// 判断是否在配置/环境中出现：未出现则采用"启用后默认全开"的语义。
func applyTelemetryDefaults(t *Telemetry, v *viper.Viper) {
	if t.ServiceName == "" {
		t.ServiceName = "pointshop-api"
	}
	if t.Protocol == "" {
		t.Protocol = "grpc"
	}
	if t.SampleRatio <= 0 {
		t.SampleRatio = 1.0
	}
	if !v.IsSet("telemetry.insecure") {
		t.Insecure = true
	}
	if !v.IsSet("telemetry.traces") {
		t.Traces = true
	}
	if !v.IsSet("telemetry.metrics") {
		t.Metrics = true
	}
	if !v.IsSet("telemetry.logs") {
		t.Logs = true
	}
	if t.CaptureMaxBytes <= 0 {
		t.CaptureMaxBytes = 8192
	}
}
