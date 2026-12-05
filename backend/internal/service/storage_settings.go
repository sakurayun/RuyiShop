package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/secretbox"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 存储与 CDN 设置（后台「系统设置 → 存储与 CDN」）：S3 连接、CloudFront 签名、全局默认策略。
// 保存在 system_settings 的 storage.config，Secret 与私钥用 secretbox 加密；配置文件 / 环境变量里填了 S3 或
// CloudFront 时以配置文件为准（页面只读显示）。保存后热更新：重建 S3 后端并替换 Mux 里的 s3。

// SecretUnchanged 前端回传的掩码：表示保留已保存的值；SecretClear 表示清空。
const (
	SecretUnchanged = "********"
	SecretClear     = "__clear__"
)

type StorageS3Settings struct {
	Enabled         bool   `json:"enabled"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	Endpoint        string `json:"endpoint"`
	PublicEndpoint  string `json:"public_endpoint"`
	PathStyle       bool   `json:"path_style"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	Prefix          string `json:"prefix"`
	StorageClass    string `json:"storage_class"`
	SSE             string `json:"sse"`
	KMSKeyID        string `json:"kms_key_id"`
}

type StorageCloudFrontSettings struct {
	Enabled        bool   `json:"enabled"`
	Domain         string `json:"domain"`
	KeyPairID      string `json:"key_pair_id"`
	PrivateKey     string `json:"private_key"`
	PathPrefix     string `json:"path_prefix"`
	DistributionID string `json:"distribution_id"`
}

// StorageDefaults 全局默认策略（场景没单独设置时使用）。
type StorageDefaults struct {
	Backend        string `json:"backend"`
	Delivery       string `json:"delivery"`
	UploadURLTTL   int    `json:"upload_url_ttl"`
	DownloadURLTTL int    `json:"download_url_ttl"`
	// URLQuantize 签名到期时间取整（秒）；nil = 默认 300，0 = 不取整。
	URLQuantize *int `json:"url_quantize"`
	// DirectUpload 允许客户端直传（nil = 默认允许）。
	DirectUpload *bool  `json:"direct_upload"`
	SinglePutMax int64  `json:"single_put_max"`
	PartSize     int64  `json:"part_size"`
	CacheControl string `json:"cache_control"`
}

type StorageSettings struct {
	// EdgeOne 仅通过部署配置生效，避免写入通用 JSON 设置或输出密钥。
	EdgeOne    config.StorageEdgeOne     `json:"-"`
	S3         StorageS3Settings         `json:"s3"`
	CloudFront StorageCloudFrontSettings `json:"cloudfront"`
	Defaults   StorageDefaults           `json:"defaults"`
	// CORSOrigins 网页端的来源（测试连接时检查 S3 / CloudFront 的 CORS；生成桶 CORS 模板）。
	CORSOrigins []string `json:"cors_origins"`
}

// DefaultStorageDefaults 内置默认值。
func DefaultStorageDefaults() StorageDefaults {
	return StorageDefaults{
		Backend:        storage.BackendLocal,
		Delivery:       model.DeliveryCDNSigned,
		UploadURLTTL:   900,
		DownloadURLTTL: 600,
		URLQuantize:    storageIntPtr(300),
		DirectUpload:   storageBoolPtr(true),
		SinglePutMax:   64 << 20,
		PartSize:       16 << 20,
	}
}

func (d *StorageDefaults) normalize() {
	def := DefaultStorageDefaults()
	if d.Backend == "" {
		d.Backend = def.Backend
	}
	if d.Delivery == "" {
		d.Delivery = def.Delivery
	}
	if d.UploadURLTTL <= 0 {
		d.UploadURLTTL = def.UploadURLTTL
	}
	if d.DownloadURLTTL <= 0 {
		d.DownloadURLTTL = def.DownloadURLTTL
	}
	if d.URLQuantize == nil || *d.URLQuantize < 0 {
		d.URLQuantize = def.URLQuantize
	}
	if d.DirectUpload == nil {
		d.DirectUpload = def.DirectUpload
	}
	if d.SinglePutMax <= 0 {
		d.SinglePutMax = def.SinglePutMax
	}
	if d.PartSize <= 0 {
		d.PartSize = def.PartSize
	}
}

// StorageStatus 当前生效状态。
type StorageStatus struct {
	CDNProvider      string    `json:"cdn_provider,omitempty"`
	CDNDomain        string    `json:"cdn_domain,omitempty"`
	S3Active         bool      `json:"s3_active"`
	CloudFrontActive bool      `json:"cloudfront_active"`
	Error            string    `json:"error,omitempty"`
	ReloadedAt       time.Time `json:"reloaded_at"`
}

// StorageSettingsView 返回给后台的设置（密钥只给掩码）。
type StorageSettingsView struct {
	Settings StorageSettings `json:"settings"`
	// FileManaged 由配置文件 / 环境变量提供、页面不能改的部分：s3 / cloudfront。
	FileManaged []string      `json:"file_managed"`
	Status      StorageStatus `json:"status"`
	// ChecksumTrust 当前生效的 S3 设置有没有经测试连接确认「存储会校验 SHA-256」（决定单次直传完成时是否回读，NV-22）。
	ChecksumTrust StorageChecksumTrust `json:"checksum_trust"`
}

type StorageSettingsService struct {
	settings *SettingService
	mux      *storage.Mux
	file     config.Storage
	key      []byte

	mu      sync.RWMutex
	current StorageSettings // 解密后、合并了配置文件的生效设置
	status  StorageStatus
	onLoad  []func(StorageSettings)
}

func NewStorageSettings(settings *SettingService, mux *storage.Mux, file config.Storage) *StorageSettingsService {
	s := &StorageSettingsService{settings: settings, mux: mux, file: file}
	s.current.Defaults = DefaultStorageDefaults()
	return s
}

// SetSecretKey 注入落库加密密钥（main 里用 config.SettingsSecret()）。
func (s *StorageSettingsService) SetSecretKey(k []byte) { s.key = append([]byte(nil), k...) }

// OnReload 设置生效后回调（策略缓存、统计等）。
func (s *StorageSettingsService) OnReload(f func(StorageSettings)) {
	s.mu.Lock()
	s.onLoad = append(s.onLoad, f)
	s.mu.Unlock()
}

// Current 当前生效的设置（含解密后的密钥，只在服务端用）。
func (s *StorageSettingsService) Current() StorageSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.current
}

func (s *StorageSettingsService) Status() StorageStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// stored 读库里保存的（密钥仍是密文）。
func (s *StorageSettingsService) stored(ctx context.Context) (StorageSettings, error) {
	var st StorageSettings
	err := s.settings.GetJSON(ctx, model.SettingKeyStorage, &st)
	if errors.Is(err, ErrSettingNotFound) {
		err = nil
	}
	return st, err
}

// fileManaged 配置文件 / 环境变量里提供的部分。
func (s *StorageSettingsService) fileManaged() []string {
	var out []string
	if s.file.S3.Configured() {
		out = append(out, "s3")
	}
	if s.file.CloudFront.Domain != "" || s.file.EdgeOne.Domain != "" {
		out = append(out, "cloudfront")
	}
	return out
}

// effective 解密 + 合并配置文件。
func (s *StorageSettingsService) effective(st StorageSettings) (StorageSettings, error) {
	var err error
	if st.S3.SecretAccessKey, err = secretbox.Open(s.key, st.S3.SecretAccessKey, model.SettingKeyStorage); err != nil {
		return st, fmt.Errorf("S3 Secret: %w", err)
	}
	if st.CloudFront.PrivateKey, err = secretbox.Open(s.key, st.CloudFront.PrivateKey, model.SettingKeyStorage); err != nil {
		return st, fmt.Errorf("CloudFront 私钥: %w", err)
	}
	if f := s.file.S3; f.Configured() {
		st.S3 = StorageS3Settings{Enabled: true, Region: f.Region, Bucket: f.Bucket, Endpoint: f.Endpoint, PublicEndpoint: f.PublicEndpoint, PathStyle: f.PathStyle,
			AccessKeyID: f.AccessKeyID, SecretAccessKey: f.SecretAccessKey, Prefix: f.Prefix,
			StorageClass: st.S3.StorageClass, SSE: st.S3.SSE, KMSKeyID: st.S3.KMSKeyID}
	}
	if f := s.file.CloudFront; f.Domain != "" {
		pk := f.PrivateKey
		if pk == "" && f.PrivateKeyFile != "" {
			b, err := os.ReadFile(f.PrivateKeyFile)
			if err != nil {
				return st, fmt.Errorf("读取 CloudFront 私钥文件: %w", err)
			}
			pk = string(b)
		}
		st.CloudFront = StorageCloudFrontSettings{Enabled: true, Domain: f.Domain, KeyPairID: f.KeyPairID, PrivateKey: pk,
			PathPrefix: f.PathPrefix, DistributionID: f.DistributionID}
	}
	if f := s.file.EdgeOne; f.Domain != "" {
		st.EdgeOne = f
		st.CloudFront = StorageCloudFrontSettings{}
	}
	st.Defaults.normalize()
	return st, nil
}

// Load 读设置并生效（启动时、保存后调用）。出错时 S3 后端被移除，读写退回本地（S3 上的对象读不到，状态里给出原因）。
func (s *StorageSettingsService) Load(ctx context.Context) error {
	raw, err := s.stored(ctx)
	if err != nil {
		return err
	}
	cur, err := s.effective(raw)
	status := StorageStatus{ReloadedAt: time.Now()}
	if err == nil {
		var backend *storage.S3Storage
		backend, err = BuildS3Backend(ctx, cur)
		if backend != nil {
			s.mux.SetBackend(storage.BackendS3, backend)
			status.S3Active = true
			if cdn := backend.CDN(); cdn != nil {
				status.CDNProvider, status.CDNDomain = cdn.Provider(), cdn.Domain()
				status.CloudFrontActive = cdn.Provider() == "cloudfront"
			}
		} else {
			s.mux.SetBackend(storage.BackendS3, nil)
		}
	}
	if err != nil {
		status.Error = err.Error()
		cur.Defaults.normalize()
	}
	s.mu.Lock()
	s.current, s.status = cur, status
	hooks := append([]func(StorageSettings){}, s.onLoad...)
	s.mu.Unlock()
	for _, f := range hooks {
		f(cur)
	}
	return err
}

// BuildS3Backend 按设置建 S3 后端；S3 没启用时返回 nil, nil。
func BuildS3Backend(ctx context.Context, st StorageSettings) (*storage.S3Storage, error) {
	if !st.S3.Enabled {
		return nil, nil
	}
	var cdn storage.DownloadCDN
	if st.EdgeOne.Domain != "" {
		var err error
		cdn, err = storage.NewEdgeOneSigner(storage.EdgeOneConfig{Domain: st.EdgeOne.Domain, SecretKey: st.EdgeOne.SecretKey, TTLSeconds: st.EdgeOne.TTLSeconds})
		if err != nil {
			return nil, err
		}
	} else if st.CloudFront.Enabled {
		var err error
		cdn, err = storage.NewCloudFrontSigner(storage.CloudFrontConfig{Domain: st.CloudFront.Domain, KeyPairID: st.CloudFront.KeyPairID,
			PrivateKeyPEM: st.CloudFront.PrivateKey, PathPrefix: st.CloudFront.PathPrefix})
		if err != nil {
			return nil, err
		}
	}
	return storage.NewS3(ctx, storage.S3Config{Region: st.S3.Region, Bucket: st.S3.Bucket, Endpoint: st.S3.Endpoint, PublicEndpoint: st.S3.PublicEndpoint,
		PathStyle: st.S3.PathStyle, AccessKeyID: st.S3.AccessKeyID, SecretAccessKey: st.S3.SecretAccessKey, Prefix: st.S3.Prefix,
		StorageClass: st.S3.StorageClass, SSE: st.S3.SSE, KMSKeyID: st.S3.KMSKeyID}, cdn)
}

func storageIntPtr(v int) *int    { return &v }
func storageBoolPtr(v bool) *bool { return &v }

func mask(v string) string {
	if v == "" {
		return ""
	}
	return SecretUnchanged
}

// View 后台读取（密钥给掩码）。
func (s *StorageSettingsService) View(ctx context.Context) (*StorageSettingsView, error) {
	raw, err := s.stored(ctx)
	if err != nil {
		return nil, err
	}
	cur := s.Current()
	managed := s.fileManaged()
	out := raw
	out.Defaults.normalize()
	for _, m := range managed {
		switch m {
		case "s3":
			out.S3 = cur.S3
		case "cloudfront":
			out.CloudFront = cur.CloudFront
		}
	}
	out.S3.SecretAccessKey = mask(out.S3.SecretAccessKey)
	out.CloudFront.PrivateKey = mask(out.CloudFront.PrivateKey)
	if out.CORSOrigins == nil {
		out.CORSOrigins = []string{}
	}
	if managed == nil {
		managed = []string{}
	}
	return &StorageSettingsView{Settings: out, FileManaged: managed, Status: s.Status(), ChecksumTrust: s.ChecksumTrust(ctx)}, nil
}

// mergeSecrets 保存 / 测试时：掩码表示沿用已保存的值，__clear__ 表示清空。返回的是明文。
func (s *StorageSettingsService) mergeSecrets(ctx context.Context, in StorageSettings) (StorageSettings, error) {
	raw, err := s.stored(ctx)
	if err != nil {
		return in, err
	}
	keep := func(v, stored string) (string, error) {
		switch v {
		case SecretUnchanged:
			return secretbox.Open(s.key, stored, model.SettingKeyStorage)
		case SecretClear:
			return "", nil
		}
		return strings.TrimSpace(v), nil
	}
	if in.S3.SecretAccessKey, err = keep(in.S3.SecretAccessKey, raw.S3.SecretAccessKey); err != nil {
		return in, err
	}
	if in.CloudFront.PrivateKey, err = keep(in.CloudFront.PrivateKey, raw.CloudFront.PrivateKey); err != nil {
		return in, err
	}
	return in, nil
}

var (
	validStorageBackends = map[string]bool{storage.BackendLocal: true, storage.BackendS3: true}
	validDeliveries      = map[string]bool{model.DeliveryCDNSigned: true, model.DeliveryCDNPublic: true,
		model.DeliveryS3Presigned: true, model.DeliveryProxy: true}
)

func validateStorageSettings(st StorageSettings) error {
	if st.S3.Enabled && (strings.TrimSpace(st.S3.Bucket) == "" || strings.TrimSpace(st.S3.Region) == "") {
		return errors.New("启用 S3 需要填写区域和桶名")
	}
	if st.S3.AccessKeyID != "" && st.S3.SecretAccessKey == "" {
		return errors.New("填写了 Access Key ID 时需要同时填写 Secret Access Key")
	}
	if st.CloudFront.Enabled {
		if !st.S3.Enabled {
			return errors.New("CloudFront 需要先启用 S3")
		}
		if _, err := storage.NewCloudFrontSigner(storage.CloudFrontConfig{Domain: st.CloudFront.Domain,
			KeyPairID: st.CloudFront.KeyPairID, PrivateKeyPEM: st.CloudFront.PrivateKey}); err != nil {
			return err
		}
	}
	d := st.Defaults
	if d.Backend != "" && !validStorageBackends[d.Backend] {
		return errors.New("默认存储位置只能是 local 或 s3")
	}
	if d.Backend == storage.BackendS3 && !st.S3.Enabled {
		return errors.New("默认存储位置设为 S3 前需要先启用 S3")
	}
	if d.Delivery != "" && !validDeliveries[d.Delivery] {
		return errors.New("默认下发方式无效")
	}
	if d.UploadURLTTL > 7*24*3600 || d.DownloadURLTTL > 7*24*3600 {
		return errors.New("签名有效期最长 7 天")
	}
	if d.PartSize != 0 && (d.PartSize < 5<<20 || d.PartSize > 512<<20) {
		return errors.New("分片大小需要在 5 MiB 到 512 MiB 之间")
	}
	if d.SinglePutMax > storage.MaxSinglePut {
		return errors.New("单次上传上限最大 5 GiB")
	}
	return nil
}

// Save 保存并热更新。operator 记入设置的更新人。
func (s *StorageSettingsService) Save(ctx context.Context, in StorageSettings, operator uint) (*StorageSettingsView, error) {
	plain, err := s.mergeSecrets(ctx, in)
	if err != nil {
		return nil, err
	}
	// 配置文件管理的部分：保存时不改（存回库里原来的值）。
	raw, _ := s.stored(ctx)
	for _, m := range s.fileManaged() {
		switch m {
		case "s3":
			cls, sse, kms := plain.S3.StorageClass, plain.S3.SSE, plain.S3.KMSKeyID
			plain.S3, _ = s.openS3(raw.S3)
			plain.S3.StorageClass, plain.S3.SSE, plain.S3.KMSKeyID = cls, sse, kms
		case "cloudfront":
			plain.CloudFront, _ = s.openCF(raw.CloudFront)
		}
	}
	check, err := s.effective(sealedCopy(plain, s.key))
	if err != nil {
		return nil, err
	}
	if err := validateStorageSettings(check); err != nil {
		return nil, err
	}
	sealed := sealedCopy(plain, s.key)
	if plain.S3.SecretAccessKey != "" && sealed.S3.SecretAccessKey == "" ||
		plain.CloudFront.PrivateKey != "" && sealed.CloudFront.PrivateKey == "" {
		return nil, secretbox.ErrNoKey
	}
	if err := s.settings.Set(ctx, model.SettingKeyStorage, sealed, operator, "存储与 CDN（S3 / CloudFront）"); err != nil {
		return nil, err
	}
	if err := s.Load(ctx); err != nil {
		return nil, fmt.Errorf("已保存，但生效失败：%w", err)
	}
	return s.View(ctx)
}

func (s *StorageSettingsService) openS3(v StorageS3Settings) (StorageS3Settings, error) {
	var err error
	v.SecretAccessKey, err = secretbox.Open(s.key, v.SecretAccessKey, model.SettingKeyStorage)
	return v, err
}

func (s *StorageSettingsService) openCF(v StorageCloudFrontSettings) (StorageCloudFrontSettings, error) {
	var err error
	v.PrivateKey, err = secretbox.Open(s.key, v.PrivateKey, model.SettingKeyStorage)
	return v, err
}

// sealedCopy 把明文密钥加密（加密失败时留空，由调用方检查）。
func sealedCopy(st StorageSettings, key []byte) StorageSettings {
	st.S3.SecretAccessKey, _ = secretbox.Seal(key, st.S3.SecretAccessKey, model.SettingKeyStorage)
	st.CloudFront.PrivateKey, _ = secretbox.Seal(key, st.CloudFront.PrivateKey, model.SettingKeyStorage)
	return st
}

// Candidate 测试连接用：页面上还没保存的设置 + 已保存的密钥。
func (s *StorageSettingsService) Candidate(ctx context.Context, in StorageSettings) (StorageSettings, error) {
	plain, err := s.mergeSecrets(ctx, in)
	if err != nil {
		return in, err
	}
	return s.effective(sealedCopy(plain, s.key))
}
