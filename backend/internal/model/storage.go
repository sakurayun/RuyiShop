package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"
)

// SettingKeyStorage 存储与 CDN 配置（S3 / CloudFront），密钥加密存放（见 service/storage_settings.go）。
const SettingKeyStorage = "storage.config"

// SettingKeyStorageChecksumProbe 最近一次连接测试对「存储会不会校验 SHA-256」的结论（S3 后端指纹 + 结论 + 时间，
// 不含任何密钥；见 service/storage_checksum_trust.go）。
const SettingKeyStorageChecksumProbe = "storage.checksum_probe"

// 存储后端与下发方式。
const (
	StorageBackendInherit = ""
	StorageBackendLocal   = "local"
	StorageBackendS3      = "s3"

	DeliveryInherit     = ""
	DeliveryCDNSigned   = "cdn_signed"   // 302 到 CloudFront 签名地址
	DeliveryCDNPublic   = "cdn_public"   // 302 到 CloudFront 公开地址（仅 public 场景）
	DeliveryS3Presigned = "s3_presigned" // 302 到 S3 预签名地址
	DeliveryProxy       = "proxy"        // 服务端读出后转发
)

// SceneStorage 文件场景的存储与 CDN 设置（file_scenes.storage）。空值 = 继承全局设置。
type SceneStorage struct {
	Backend      string `json:"backend,omitempty"`
	Delivery     string `json:"delivery,omitempty"`
	KeyPrefix    string `json:"key_prefix,omitempty"`
	StorageClass string `json:"storage_class,omitempty"`
	SSE          string `json:"sse,omitempty"`
	KMSKeyID     string `json:"kms_key_id,omitempty"`
	// 秒；0 = 继承。
	UploadURLTTL   int `json:"upload_url_ttl,omitempty"`
	DownloadURLTTL int `json:"download_url_ttl,omitempty"`
	URLQuantize    int `json:"url_quantize,omitempty"`
	// DirectUpload 是否允许客户端直传（nil = 继承）。
	DirectUpload *bool `json:"direct_upload,omitempty"`
	// SinglePutMax 不超过这个大小用单次 PUT，否则分片（字节，0 = 继承）。
	SinglePutMax int64  `json:"single_put_max,omitempty"`
	PartSize     int64  `json:"part_size,omitempty"`
	CacheControl string `json:"cache_control,omitempty"`
	// ContentDisposition inline / attachment（空 = 继承）。
	ContentDisposition string `json:"content_disposition,omitempty"`
	// ExpireDays 上传后多少天自动删除（0 = 不过期）。
	ExpireDays int `json:"expire_days,omitempty"`
}

func (s SceneStorage) Value() (driver.Value, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (s *SceneStorage) Scan(v any) error {
	switch x := v.(type) {
	case nil:
		*s = SceneStorage{}
		return nil
	case []byte:
		return s.unmarshal(x)
	case string:
		return s.unmarshal([]byte(x))
	}
	return errors.New("SceneStorage: unsupported scan type")
}

func (s *SceneStorage) unmarshal(b []byte) error {
	*s = SceneStorage{}
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, s)
}

// StorageObject 对象登记表：每个存储 key 在哪个后端、多大、属于哪个子系统 / 场景。
// 没有登记的 key 是改造前写在本地磁盘的旧文件。
type StorageObject struct {
	ID           uint       `gorm:"primaryKey" json:"id"`
	Key          string     `gorm:"size:1024;not null;uniqueIndex" json:"key"`
	Backend      string     `gorm:"size:16;not null;index:idx_storage_obj_sub,priority:2" json:"backend"`
	Size         int64      `gorm:"not null;default:0" json:"size"`
	SHA256       string     `gorm:"column:sha256;size:64;not null;default:''" json:"sha256"`
	ETag         string     `gorm:"column:etag;size:128;not null;default:''" json:"etag"`
	ContentType  string     `gorm:"size:128;not null;default:''" json:"content_type"`
	StorageClass string     `gorm:"size:32;not null;default:''" json:"storage_class"`
	Subsystem    string     `gorm:"size:32;not null;default:'';index:idx_storage_obj_sub,priority:1" json:"subsystem"`
	SceneCode    string     `gorm:"size:64;not null;default:'';index" json:"scene_code"`
	OwnerID      uint       `gorm:"not null;default:0;index" json:"owner_id"`
	MigratedAt   *time.Time `json:"migrated_at,omitempty"`
	CreatedAt    time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// 直传会话的用途与状态。
const (
	UploadPurposeFile     = "file"
	UploadPurposeAppBlob  = "app-blob"

	UploadModeSingle    = "single"
	UploadModeMultipart = "multipart"

	UploadStateUploading  = "uploading"
	UploadStateCompleting = "completing"
	UploadStateDone       = "done"
	UploadStateFailed     = "failed"
	UploadStateAborted    = "aborted"
	UploadStateExpired    = "expired"
)

// StorageUpload 客户端直传会话（单次 PUT 或分片上传到 S3）。
type StorageUpload struct {
	ID         string `gorm:"size:36;primaryKey" json:"id"`
	Purpose    string `gorm:"size:16;not null;index" json:"purpose"`
	UserID     uint   `gorm:"not null;default:0;index" json:"user_id"`
	ProductID  uint   `gorm:"not null;default:0" json:"product_id,omitempty"`
	SceneCode  string `gorm:"size:64;not null;default:''" json:"scene_code"`
	Subsystem  string `gorm:"size:32;not null;default:''" json:"subsystem"`
	Mode       string `gorm:"size:16;not null" json:"mode"`
	ObjectKey  string `gorm:"size:1024;not null" json:"object_key"`
	StagingKey string `gorm:"size:1024;not null;default:''" json:"staging_key,omitempty"`
	S3UploadID string `gorm:"column:s3_upload_id;size:1024;not null;default:''" json:"-"`
	Size       int64  `gorm:"not null" json:"size"`
	PartSize   int64  `gorm:"not null;default:0" json:"part_size"`
	PartCount  int    `gorm:"not null;default:0" json:"part_count"`
	// SHA256Declared 客户端声明的整文件 SHA-256；SHA256Actual 存储端校验后的。
	SHA256Declared string     `gorm:"column:sha256_declared;size:64;not null;default:''" json:"sha256_declared,omitempty"`
	SHA256Actual   string     `gorm:"column:sha256_actual;size:64;not null;default:''" json:"sha256_actual,omitempty"`
	Mime           string     `gorm:"size:128;not null;default:''" json:"mime"`
	Filename       string     `gorm:"size:255;not null;default:''" json:"filename"`
	OwnerType      string     `gorm:"size:64;not null;default:''" json:"owner_type,omitempty"`
	State          string     `gorm:"size:16;not null;index" json:"state"`
	Error          string     `gorm:"size:500;not null;default:''" json:"error,omitempty"`
	ResultFileID   uint       `gorm:"not null;default:0" json:"result_file_id,omitempty"`
	ExpiresAt      time.Time  `gorm:"not null;index" json:"expires_at"`
	CompletedAt    *time.Time `json:"completed_at,omitempty"`
	CreatedAt      time.Time  `gorm:"index" json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	// MerchantID 开始直传时已校验过的文件归属店铺（0 = 不绑定），完成时写进 files.merchant_id（S6）。
	MerchantID uint `gorm:"not null;default:0" json:"merchant_id,omitempty"`
}

// 迁移任务。
const (
	MigrationKindLocalToS3   = "local_to_s3"
	MigrationKindDeleteLocal = "delete_local"

	MigrationStatePending   = "pending"
	MigrationStateRunning   = "running"
	MigrationStatePaused    = "paused"
	MigrationStateDone      = "done"
	MigrationStateFailed    = "failed"
	MigrationStateCancelled = "cancelled"
)

// StorageMigrationJob 一键迁移任务（本地磁盘 / 数据库里的文件 → S3）。
type StorageMigrationJob struct {
	ID         uint       `gorm:"primaryKey" json:"id"`
	Kind       string     `gorm:"size:24;not null" json:"kind"`
	State      string     `gorm:"size:16;not null;index" json:"state"`
	Options    string     `gorm:"type:jsonb;not null;default:'{}'" json:"options"`
	Cursor     string     `gorm:"type:jsonb;not null;default:'{}'" json:"cursor"`
	Total      int64      `gorm:"not null;default:0" json:"total"`
	Done       int64      `gorm:"not null;default:0" json:"done"`
	Skipped    int64      `gorm:"not null;default:0" json:"skipped"`
	Failed     int64      `gorm:"not null;default:0" json:"failed"`
	TotalBytes int64      `gorm:"not null;default:0" json:"total_bytes"`
	DoneBytes  int64      `gorm:"not null;default:0" json:"done_bytes"`
	Error      string     `gorm:"type:text;not null;default:''" json:"error"`
	CreatedBy  uint       `gorm:"not null;default:0" json:"created_by"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// StorageMigrationFailure 迁移失败的对象（可重试）。
type StorageMigrationFailure struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	JobID     uint      `gorm:"not null;index" json:"job_id"`
	Source    string    `gorm:"size:32;not null" json:"source"` // 子系统或数据库表
	Ref       string    `gorm:"size:1024;not null" json:"ref"`  // 存储 key 或 表:主键
	Error     string    `gorm:"type:text;not null;default:''" json:"error"`
	Attempts  int       `gorm:"not null;default:1" json:"attempts"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}
