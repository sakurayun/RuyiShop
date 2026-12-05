package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// 存储策略：每个文件场景（以及每个内部子系统对应的系统场景 sys-<子系统>）的存储与 CDN 设置，
// 场景没填的项继承「存储与 CDN」页的全局默认值。

// SystemSceneCode 内部子系统对应的系统场景。
func SystemSceneCode(subsystem string) string { return "sys-" + subsystem }

// StoragePolicy 生效后的策略（所有项都已确定）。
type StoragePolicy struct {
	Scene              string        `json:"scene"`
	Subsystem          string        `json:"subsystem"`
	Visibility         string        `json:"visibility"`
	Backend            string        `json:"backend"`
	Delivery           string        `json:"delivery"`
	KeyPrefix          string        `json:"key_prefix"`
	StorageClass       string        `json:"storage_class"`
	SSE                string        `json:"sse"`
	KMSKeyID           string        `json:"kms_key_id"`
	UploadURLTTL       time.Duration `json:"-"`
	DownloadURLTTL     time.Duration `json:"-"`
	URLQuantize        time.Duration `json:"-"`
	DirectUpload       bool          `json:"direct_upload"`
	SinglePutMax       int64         `json:"single_put_max"`
	PartSize           int64         `json:"part_size"`
	CacheControl       string        `json:"cache_control"`
	ContentDisposition string        `json:"content_disposition"`
	ExpireDays         int           `json:"expire_days"`
	// 秒数形式（给前端显示）。
	UploadURLTTLSec   int `json:"upload_url_ttl"`
	DownloadURLTTLSec int `json:"download_url_ttl"`
	URLQuantizeSec    int `json:"url_quantize"`
	// Notes 实际生效值与设置不同时的原因（如 S3 没配置 → 本地）。
	Notes []string `json:"notes,omitempty"`
}

// PutOptions 写入参数（存储类别、加密、缓存头、场景）。
func (p StoragePolicy) PutOptions() []storage.PutOption {
	opts := []storage.PutOption{storage.WithScope(storage.Scope{Subsystem: p.Subsystem, Scene: p.Scene})}
	if p.StorageClass != "" {
		opts = append(opts, storage.WithStorageClass(p.StorageClass))
	}
	if p.SSE != "" {
		opts = append(opts, storage.WithSSE(p.SSE, p.KMSKeyID))
	}
	if p.CacheControl != "" {
		opts = append(opts, storage.WithCacheControl(p.CacheControl))
	}
	return opts
}

// SignOptions 签下载地址的参数。
func (p StoragePolicy) SignOptions(filename string, download bool) storage.SignOptions {
	disp := p.ContentDisposition
	if download {
		disp = "attachment"
	}
	return storage.SignOptions{TTL: p.DownloadURLTTL, Quantize: p.URLQuantize, Disposition: disp, Filename: filename}
}

type StoragePolicyService struct {
	db       *gorm.DB
	settings *StorageSettingsService
	mux      *storage.Mux

	mu       sync.RWMutex
	scenes   map[string]model.FileScene
	loadedAt time.Time
}

const storagePolicyTTL = 30 * time.Second

func NewStoragePolicy(db *gorm.DB, settings *StorageSettingsService, mux *storage.Mux) *StoragePolicyService {
	p := &StoragePolicyService{db: db, settings: settings, mux: mux}
	settings.OnReload(func(StorageSettings) { p.Invalidate() })
	return p
}

// Invalidate 场景或全局设置改了以后调用。
func (p *StoragePolicyService) Invalidate() {
	p.mu.Lock()
	p.scenes = nil
	p.mu.Unlock()
}

func (p *StoragePolicyService) scene(ctx context.Context, code string) (model.FileScene, bool) {
	p.mu.RLock()
	if p.scenes != nil && time.Since(p.loadedAt) < storagePolicyTTL {
		sc, ok := p.scenes[code]
		p.mu.RUnlock()
		return sc, ok
	}
	p.mu.RUnlock()
	var rows []model.FileScene
	if err := p.db.WithContext(ctx).Find(&rows).Error; err != nil {
		return model.FileScene{}, false
	}
	m := make(map[string]model.FileScene, len(rows))
	for _, r := range rows {
		m[r.Code] = r
	}
	p.mu.Lock()
	p.scenes, p.loadedAt = m, time.Now()
	p.mu.Unlock()
	sc, ok := m[code]
	return sc, ok
}

// sceneCodeOf scope 对应的场景：通用文件用自己的场景，内部子系统用系统场景。
func sceneCodeOf(sc storage.Scope) string {
	if sc.Subsystem == "" || sc.Subsystem == storage.SubsystemFiles {
		return sc.Scene
	}
	return SystemSceneCode(sc.Subsystem)
}

// Effective 生效策略。
func (p *StoragePolicyService) Effective(ctx context.Context, sc storage.Scope) StoragePolicy {
	if sc.Subsystem == "" {
		sc.Subsystem = storage.SubsystemFiles
	}
	set := p.settings.Current()
	d := set.Defaults
	code := sceneCodeOf(sc)
	row, _ := p.scene(ctx, code)
	s := row.Storage
	pol := StoragePolicy{Scene: code, Subsystem: sc.Subsystem, Visibility: row.Visibility,
		Backend: orStr(s.Backend, d.Backend), Delivery: orStr(s.Delivery, d.Delivery), KeyPrefix: strings.Trim(s.KeyPrefix, "/"),
		StorageClass: orStr(s.StorageClass, set.S3.StorageClass), SSE: s.SSE, KMSKeyID: s.KMSKeyID,
		DirectUpload: d.DirectUpload == nil || *d.DirectUpload, SinglePutMax: orInt64(s.SinglePutMax, d.SinglePutMax), PartSize: orInt64(s.PartSize, d.PartSize),
		CacheControl: orStr(s.CacheControl, d.CacheControl), ContentDisposition: orStr(s.ContentDisposition, "inline"), ExpireDays: s.ExpireDays}
	if s.DirectUpload != nil {
		pol.DirectUpload = *s.DirectUpload
	}
	pol.UploadURLTTLSec = orInt(s.UploadURLTTL, d.UploadURLTTL)
	pol.DownloadURLTTLSec = orInt(s.DownloadURLTTL, d.DownloadURLTTL)
	pol.URLQuantizeSec = 300
	if d.URLQuantize != nil {
		pol.URLQuantizeSec = *d.URLQuantize
	}
	pol.URLQuantizeSec = orInt(s.URLQuantize, pol.URLQuantizeSec)
	pol.UploadURLTTL = time.Duration(pol.UploadURLTTLSec) * time.Second
	pol.DownloadURLTTL = time.Duration(pol.DownloadURLTTLSec) * time.Second
	pol.URLQuantize = time.Duration(pol.URLQuantizeSec) * time.Second
	// 落到实际能用的值。
	s3 := p.mux.S3()
	if pol.Backend == storage.BackendS3 && s3 == nil {
		pol.Backend = storage.BackendLocal
		pol.Notes = append(pol.Notes, "S3 未启用或配置有误，暂时写到本地")
	}
	switch {
	case pol.Backend == storage.BackendLocal:
		pol.DirectUpload = false
		if pol.Delivery != model.DeliveryProxy {
			pol.Notes = append(pol.Notes, "本地存储只能由服务端转发")
		}
		pol.Delivery = model.DeliveryProxy
	case pol.Delivery == model.DeliveryCDNPublic && row.Visibility != model.SceneVisibilityPublic:
		pol.Delivery = model.DeliveryCDNSigned
		pol.Notes = append(pol.Notes, "只有公开场景能用 CDN 公开地址，改为签名地址")
	}
	if (pol.Delivery == model.DeliveryCDNSigned || pol.Delivery == model.DeliveryCDNPublic) && s3 != nil && s3.CDN() == nil {
		pol.Delivery = model.DeliveryS3Presigned
		pol.Notes = append(pol.Notes, "CloudFront 未启用，改用 S3 预签名地址")
	}
	return pol
}

// Resolver 给 Mux 用：新对象写到哪个后端、带哪些写入参数。
func (p *StoragePolicyService) Resolver() storage.Resolver {
	return func(ctx context.Context, sc storage.Scope) storage.Placement {
		pol := p.Effective(ctx, sc)
		return storage.Placement{Backend: pol.Backend, Opts: pol.PutOptions()}
	}
}

func orStr(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

func orInt(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}

func orInt64(v, def int64) int64 {
	if v > 0 {
		return v
	}
	return def
}

// ValidateSceneStorage 校验场景的存储设置。
func ValidateSceneStorage(s model.SceneStorage, visibility string) error {
	if s.Backend != "" && !validStorageBackends[s.Backend] {
		return errors.New("存储位置只能是 继承 / local / s3")
	}
	if s.Delivery != "" && !validDeliveries[s.Delivery] {
		return errors.New("下发方式无效")
	}
	if s.Delivery == model.DeliveryCDNPublic && visibility != model.SceneVisibilityPublic {
		return errors.New("只有公开（public）场景能用 CDN 公开地址")
	}
	if s.UploadURLTTL < 0 || s.DownloadURLTTL < 0 || s.URLQuantize < 0 || s.ExpireDays < 0 {
		return errors.New("有效期与过期天数不能为负数")
	}
	if s.UploadURLTTL > 7*24*3600 || s.DownloadURLTTL > 7*24*3600 {
		return errors.New("签名有效期最长 7 天")
	}
	if s.PartSize != 0 && (s.PartSize < 5<<20 || s.PartSize > 512<<20) {
		return errors.New("分片大小需要在 5 MiB 到 512 MiB 之间")
	}
	if s.SinglePutMax > storage.MaxSinglePut {
		return errors.New("单次上传上限最大 5 GiB")
	}
	if s.ContentDisposition != "" && s.ContentDisposition != "inline" && s.ContentDisposition != "attachment" {
		return errors.New("默认打开方式只能是 inline / attachment")
	}
	switch s.SSE {
	case "", "AES256", "aws:kms":
	default:
		return errors.New("服务端加密只能是 AES256 / aws:kms")
	}
	if strings.Contains(s.KeyPrefix, "..") {
		return errors.New("key 前缀不能包含 ..")
	}
	return nil
}
