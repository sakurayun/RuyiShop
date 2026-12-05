package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/telemetry"
	"gorm.io/gorm"
)

// SettingKeyVirtualGiftHMAC 虚拟礼物水印 HMAC-SHA256 签名密钥。
//
// 首次访问时若不存在会自动生成 32 字节随机值并持久化；之后所有节点共享。
// 永远不通过任何 REST 接口对外返回；只暴露 fingerprint（hex 前 8 字符）用于轮换审计。
// SettingKeyVirtualGiftHMAC 虚拟礼物水印 HMAC-SHA256 签名密钥。
//
// 首次访问时若不存在会自动生成 32 字节随机值并持久化；之后所有节点共享。
// 永远不通过任何 REST 接口对外返回；只暴露 fingerprint（hex 前 8 字符）用于轮换审计。
const SettingKeyVirtualGiftHMAC = "virtual_gift.hmac_secret"

// SettingKeyDeckPluginHMAC Deck 插件包 HMAC-SHA256 签发密钥。永不经 REST 返回。
const SettingKeyDeckPluginHMAC = "deck_plugin.hmac_secret"

// SettingKeyAppUpdaterHMAC 应用程序 Tauri 更新制品签名 URL 的 HMAC 密钥。永不经 REST 返回。
const SettingKeyAppUpdaterHMAC = "app_updater.hmac_secret"

// SettingService 通用 KV 系统设置（DB 持久化 + 内存 TTL 缓存）。
//
// 缓存策略：所有 key 共用一个 sync.Map；每次 Set 后失效；Get 命中则直接返回；超过 TTL 重新加载。

var ErrSettingNotFound = errors.New("系统设置项不存在")

const settingCacheTTL = 60 * time.Second

type settingCacheEntry struct {
	loadedAt time.Time
	row      *model.SystemSetting
}

type SettingService struct {
	db    *gorm.DB
	cache sync.Map // key:string -> *settingCacheEntry
}

func NewSettingService(db *gorm.DB) *SettingService {
	return &SettingService{db: db}
}

// Get 取整行（含 raw value JSON 字符串）。
func (s *SettingService) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if v, ok := s.cache.Load(key); ok {
		entry := v.(*settingCacheEntry)
		if time.Since(entry.loadedAt) < settingCacheTTL {
			if entry.row == nil {
				return nil, ErrSettingNotFound
			}
			return entry.row, nil
		}
	}
	// 没保存过的设置项是常态（走默认值）：用 Find 而不是 First（不产生 record not found 日志），
	// 并且把「不存在」也缓存起来，否则每个读它的请求都要查一次库。Set 会让缓存失效。
	var rows []model.SystemSetting
	if err := s.db.WithContext(ctx).Where("key = ?", key).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		s.cache.Store(key, &settingCacheEntry{loadedAt: time.Now()})
		return nil, ErrSettingNotFound
	}
	row := rows[0]
	s.cache.Store(key, &settingCacheEntry{loadedAt: time.Now(), row: &row})
	return &row, nil
}

// GetJSON 解码 value 到 out。
func (s *SettingService) GetJSON(ctx context.Context, key string, out any) error {
	row, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	if row.Value == "" {
		return nil
	}
	return json.Unmarshal([]byte(row.Value), out)
}

// Set 写入或覆盖。
func (s *SettingService) Set(ctx context.Context, key string, value any, operator uint, description string) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var row model.SystemSetting
	err = s.db.WithContext(ctx).Where("key = ?", key).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row = model.SystemSetting{
			Key:         key,
			Value:       string(raw),
			Description: description,
			UpdatedBy:   operator,
		}
		if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		row.Value = string(raw)
		row.UpdatedBy = operator
		if description != "" {
			row.Description = description
		}
		if err := s.db.WithContext(ctx).Save(&row).Error; err != nil {
			return err
		}
	}
	s.cache.Delete(key)
	return nil
}

// === 遥测（OpenTelemetry → SigNoz）强类型配置 ===

// GetTelemetryConfig 读取 telemetry.config；不存在时返回 ErrSettingNotFound
// （调用方据此决定是否用文件/env 种子迁移进 DB）。
func (s *SettingService) GetTelemetryConfig(ctx context.Context) (*telemetry.Config, error) {
	c := &telemetry.Config{}
	if err := s.GetJSON(ctx, model.SettingKeyTelemetry, c); err != nil {
		return nil, err
	}
	c.ApplyDefaults()
	return c, nil
}

// SetTelemetryConfig 持久化 telemetry.config。
func (s *SettingService) SetTelemetryConfig(ctx context.Context, cfg *telemetry.Config, operator uint) error {
	return s.Set(ctx, model.SettingKeyTelemetry, cfg, operator, "OpenTelemetry → SigNoz 遥测配置")
}

// === 第三方接口凭据：读回打码、写入保留 ===

// CredentialMaskPrefix 读接口回显凭据时的打码前缀：已保存的值显示成 "****" + 后 4 位（短值只显示 "****"）。
// 写接口收到空串或以该前缀开头的值时保留已保存的值，前端原样回传不会把凭据冲掉；要清空传 SecretClear。
const CredentialMaskPrefix = "****"

// MaskCredential 凭据打码：空 → 空；超过 8 个字符 → "****" + 后 4 位；否则只给 "****"。
func MaskCredential(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	r := []rune(v)
	if len(r) > 8 {
		return CredentialMaskPrefix + string(r[len(r)-4:])
	}
	return CredentialMaskPrefix
}

// keepCredential 写入合并：空串或打码值 → 保留旧值；SecretClear → 清空；其它 → 新值。
func keepCredential(in, stored string) string {
	in = strings.TrimSpace(in)
	switch {
	case in == "" || strings.HasPrefix(in, CredentialMaskPrefix):
		return stored
	case in == SecretClear:
		return ""
	}
	return in
}

// ErrCredentialReentryRequired 改了接口地址却沿用已保存的 AppCode。不拦的话，能改设置（setting:write）但看不到
// 凭据的管理员可以把地址指向自己的服务器，下一次查询（或「测试连接」）就把已保存的 AppCode 发过去，读接口打码就白做了。
var ErrCredentialReentryRequired = errors.New("修改接口地址时需要重新填写 AppCode（或填 __clear__ 清空）：已保存的 AppCode 不会发往新地址")

// requireCredentialReentry 接口地址变了、AppCode 却是留空或打码回传（即沿用已保存的值）时拒绝。
// 只看 AppCode：两个上游都只用它鉴权，AppKey / AppSecret 不会发出去。
func requireCredentialReentry(inEndpoint, storedEndpoint, inAppCode, storedAppCode string) error {
	if strings.TrimSpace(inEndpoint) == strings.TrimSpace(storedEndpoint) || storedAppCode == "" {
		return nil
	}
	if in := strings.TrimSpace(inAppCode); in == "" || strings.HasPrefix(in, CredentialMaskPrefix) {
		return ErrCredentialReentryRequired
	}
	return nil
}

// === 物流 showapi 强类型配置 ===

type LogisticsConfig struct {
	Endpoint                   string `json:"endpoint"`
	AppCode                    string `json:"app_code"`
	AppKey                     string `json:"app_key"`
	AppSecret                  string `json:"app_secret"`
	TimeoutMS                  int    `json:"timeout_ms"`
	CacheTTLMinutes            int    `json:"cache_ttl_minutes"`
	UserRefreshCooldownSeconds int    `json:"user_refresh_cooldown_seconds"`
	BatchRefreshSize           int    `json:"batch_refresh_size"`
	DailyQuota                 int    `json:"daily_quota"`
}

func (c *LogisticsConfig) ApplyDefaults() {
	if c.Endpoint == "" {
		c.Endpoint = "https://ali-deliver.showapi.com/showapi_expInfo"
	}
	if c.TimeoutMS <= 0 {
		c.TimeoutMS = 8000
	}
	if c.CacheTTLMinutes <= 0 {
		c.CacheTTLMinutes = 30
	}
	if c.UserRefreshCooldownSeconds <= 0 {
		c.UserRefreshCooldownSeconds = 60
	}
	if c.BatchRefreshSize <= 0 || c.BatchRefreshSize > 200 {
		c.BatchRefreshSize = 50
	}
	// 0 / 负数不再表示「不限制」：按默认值，避免一家店驱动无上限的付费查询（NV-55）。
	if c.DailyQuota <= 0 {
		c.DailyQuota = DefaultLogisticsDailyQuota
	}
}

// DefaultLogisticsDailyQuota 物流远端查询全站每日额度的默认值（daily_quota 未填或为 0 时）。
const DefaultLogisticsDailyQuota = 2000

// Configured 已填 AppCode（showapi 只用它鉴权）。没填时物流查询返回 ErrLogisticsNotConfigured，不调用上游。
func (c *LogisticsConfig) Configured() bool { return strings.TrimSpace(c.AppCode) != "" }

// Masked 后台读接口用的副本：凭据打码。
func (c LogisticsConfig) Masked() LogisticsConfig {
	c.AppCode = MaskCredential(c.AppCode)
	c.AppKey = MaskCredential(c.AppKey)
	c.AppSecret = MaskCredential(c.AppSecret)
	return c
}

func (s *SettingService) GetLogisticsConfig(ctx context.Context) (*LogisticsConfig, error) {
	cfg := &LogisticsConfig{}
	if err := s.GetJSON(ctx, model.SettingKeyLogisticsShowapi, cfg); err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			cfg.ApplyDefaults()
			return cfg, nil
		}
		return nil, err
	}
	cfg.ApplyDefaults()
	return cfg, nil
}

// SaveLogisticsConfig 写入 logistics.showapi。凭据字段为空或打码值时保留已保存的值；改接口地址时 AppCode 必须重填
// （ErrCredentialReentryRequired）。返回明文，调用方回显前要 Masked()。
func (s *SettingService) SaveLogisticsConfig(ctx context.Context, in LogisticsConfig, operator uint) (*LogisticsConfig, error) {
	in.ApplyDefaults()
	stored, err := s.GetLogisticsConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireCredentialReentry(in.Endpoint, stored.Endpoint, in.AppCode, stored.AppCode); err != nil {
		return nil, err
	}
	in.AppCode = keepCredential(in.AppCode, stored.AppCode)
	in.AppKey = keepCredential(in.AppKey, stored.AppKey)
	in.AppSecret = keepCredential(in.AppSecret, stored.AppSecret)
	if err := s.Set(ctx, model.SettingKeyLogisticsShowapi, in, operator, "showapi 物流接入参数"); err != nil {
		return nil, err
	}
	return &in, nil
}

// === 地址智能识别 强类型配置 ===

type AddressParserConfig struct {
	Endpoint  string `json:"endpoint"`
	AppCode   string `json:"app_code"`
	AppKey    string `json:"app_key"`
	AppSecret string `json:"app_secret"`
	TimeoutMS int    `json:"timeout_ms"`
}

func (c *AddressParserConfig) ApplyDefaults() {
	if c.Endpoint == "" {
		c.Endpoint = "https://smkddz.market.alicloudapi.com/v2/express_address/query"
	}
	if c.TimeoutMS <= 0 {
		c.TimeoutMS = 8000
	}
}

// Configured 已填 AppCode（上游只用它鉴权）。没填时地址识别返回 ErrAddressParserNotConfigured，不调用上游。
func (c *AddressParserConfig) Configured() bool { return strings.TrimSpace(c.AppCode) != "" }

// Masked 后台读接口用的副本：凭据打码。
func (c AddressParserConfig) Masked() AddressParserConfig {
	c.AppCode = MaskCredential(c.AppCode)
	c.AppKey = MaskCredential(c.AppKey)
	c.AppSecret = MaskCredential(c.AppSecret)
	return c
}

// GetAppearance 强类型读取 appearance.theme（缺失时返回默认红色配置）。
func (s *SettingService) GetAppearance(ctx context.Context) (*model.AppearanceSettings, error) {
	cfg := &model.AppearanceSettings{}
	if err := s.GetJSON(ctx, model.SettingKeyAppearance, cfg); err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			cfg.ApplyDefaults()
			return cfg, nil
		}
		return nil, err
	}
	cfg.ApplyDefaults()
	return cfg, nil
}

// GetVirtualGiftSecret 返回虚拟礼物水印用的 HMAC secret。
//
// 不存在时自动生成 32 字节随机 + 持久化（base64 写入 system_settings.value）。
// 该方法在 giftbox / 单文件下载链路里每次嵌水印前都会调用一次（带 60s 缓存）。
//
// 注意：返回的是原始字节，永远不要把它写到日志 / API 响应里。
func (s *SettingService) GetVirtualGiftSecret(ctx context.Context) ([]byte, error) {
	row, err := s.Get(ctx, SettingKeyVirtualGiftHMAC)
	if err == nil && row.Value != "" {
		// value 是 JSON 字符串（Set 写入时 json.Marshal 包了一层引号）
		var enc string
		if jerr := json.Unmarshal([]byte(row.Value), &enc); jerr == nil && enc != "" {
			b, derr := base64.StdEncoding.DecodeString(enc)
			if derr == nil && len(b) >= 16 {
				return b, nil
			}
		}
	}
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return nil, err
	}
	// 首次：生成 32B 随机
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(raw[:])
	if err := s.Set(ctx, SettingKeyVirtualGiftHMAC, enc, 0,
		"虚拟礼物溯源水印 HMAC-SHA256 密钥；首次启动自动生成，仅用于水印签名"); err != nil {
		return nil, err
	}
	return raw[:], nil
}

// GetDeckPluginSecret 返回 Deck 插件签发 HMAC secret。不存在时自动生成，永不经 REST 返回。
func (s *SettingService) GetDeckPluginSecret(ctx context.Context) ([]byte, error) {
	row, err := s.Get(ctx, SettingKeyDeckPluginHMAC)
	if err == nil && row.Value != "" {
		var enc string
		if jerr := json.Unmarshal([]byte(row.Value), &enc); jerr == nil && enc != "" {
			b, derr := base64.StdEncoding.DecodeString(enc)
			if derr == nil && len(b) >= 16 {
				return b, nil
			}
		}
	}
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return nil, err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(raw[:])
	if err := s.Set(ctx, SettingKeyDeckPluginHMAC, enc, 0, "Deck 插件包 HMAC-SHA256 密钥；首次启动自动生成，仅用于签发"); err != nil {
		return nil, err
	}
	return raw[:], nil
}

// GetAppUpdaterSecret 返回应用更新制品短时 URL 的 HMAC secret。不存在时自动生成。
func (s *SettingService) GetAppUpdaterSecret(ctx context.Context) ([]byte, error) {
	row, err := s.Get(ctx, SettingKeyAppUpdaterHMAC)
	if err == nil && row.Value != "" {
		var enc string
		if jerr := json.Unmarshal([]byte(row.Value), &enc); jerr == nil && enc != "" {
			b, derr := base64.StdEncoding.DecodeString(enc)
			if derr == nil && len(b) >= 16 {
				return b, nil
			}
		}
	}
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return nil, err
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(raw[:])
	if err := s.Set(ctx, SettingKeyAppUpdaterHMAC, enc, 0, "应用程序 Tauri 更新制品 HMAC-SHA256 密钥；首次启动自动生成，仅用于签名下载 URL"); err != nil {
		return nil, err
	}
	return raw[:], nil
}

// RotateVirtualGiftSecret 强制轮换：旧水印将无法验签（视为"被篡改"）。
// 仅在管理员主动触发场景下使用。
func (s *SettingService) RotateVirtualGiftSecret(ctx context.Context, operator uint) ([]byte, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(raw[:])
	if err := s.Set(ctx, SettingKeyVirtualGiftHMAC, enc, operator,
		"虚拟礼物溯源水印 HMAC-SHA256 密钥；管理员轮换"); err != nil {
		return nil, err
	}
	return raw[:], nil
}

func (s *SettingService) GetAddressParserConfig(ctx context.Context) (*AddressParserConfig, error) {
	cfg := &AddressParserConfig{}
	if err := s.GetJSON(ctx, model.SettingKeyAddressParser, cfg); err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			cfg.ApplyDefaults()
			return cfg, nil
		}
		return nil, err
	}
	cfg.ApplyDefaults()
	return cfg, nil
}

// SaveAddressParserConfig 写入 address.parser。凭据字段为空或打码值时保留已保存的值；改接口地址时 AppCode 必须重填
// （ErrCredentialReentryRequired）。返回明文，调用方回显前要 Masked()。
func (s *SettingService) SaveAddressParserConfig(ctx context.Context, in AddressParserConfig, operator uint) (*AddressParserConfig, error) {
	in.ApplyDefaults()
	stored, err := s.GetAddressParserConfig(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireCredentialReentry(in.Endpoint, stored.Endpoint, in.AppCode, stored.AppCode); err != nil {
		return nil, err
	}
	in.AppCode = keepCredential(in.AppCode, stored.AppCode)
	in.AppKey = keepCredential(in.AppKey, stored.AppKey)
	in.AppSecret = keepCredential(in.AppSecret, stored.AppSecret)
	if err := s.Set(ctx, model.SettingKeyAddressParser, in, operator, "阿里云市场地址智能识别接口"); err != nil {
		return nil, err
	}
	return &in, nil
}
