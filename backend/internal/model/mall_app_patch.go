package model

import "time"

// 应用程序的增量补丁发布（Unity 等桌面端）：
//   - 每个版本每个平台一份清单（ProductAppManifest）：安装目录里每个文件的路径 / sha256 / 大小，
//     加上热更文件列表与 AOT 标识。清单由发布者用自己的私钥签名，服务端只保存、不改动，客户端验签。
//   - 文件内容按 (商品, sha256) 去重存成 ProductAppBlob：同一个文件在所有版本里只上传、存储一次，
//     客户端只下载本机没有的文件。
//   - 大文件分块上传（ProductAppBlobUpload / Chunk），避开 CDN 的单请求体积上限。

const (
	AppChannelStable = "stable"
	AppChannelBeta   = "beta"

	AppBlobUploading  = 0
	AppBlobAssembling = 1
	AppBlobReady      = 2
	AppBlobFailed     = 3
)

func AppChannelAllowed(ch string) bool { return ch == AppChannelStable || ch == AppChannelBeta }

// ProductAppBlob 某个应用商品下的一个文件内容，文件在 storage 的 app-blobs/<product>/<sha256>。
type ProductAppBlob struct {
	Base
	ProductID uint       `gorm:"not null;uniqueIndex:uk_app_blob,priority:1" json:"product_id"`
	SHA256    string     `gorm:"size:64;not null;uniqueIndex:uk_app_blob,priority:2" json:"sha256"`
	Size      int64      `gorm:"not null" json:"size"`
	Status    int        `gorm:"not null;default:0;index" json:"status"`
	ReadyAt   *time.Time `json:"ready_at,omitempty"`
}

// ProductAppBlobUpload 一次分块上传会话（断点续传）。
type ProductAppBlobUpload struct {
	ID         string    `gorm:"size:36;primaryKey" json:"upload_id"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	ProductID  uint      `gorm:"not null;index" json:"product_id"`
	BlobID     uint      `gorm:"not null;index" json:"-"`
	UserID     uint      `gorm:"not null" json:"-"`
	Size       int64     `gorm:"not null" json:"size"`
	ChunkSize  int64     `gorm:"not null" json:"chunk_size"`
	ChunkCount int       `gorm:"not null" json:"chunk_count"`
	State      string    `gorm:"size:16;not null" json:"state"`
	Error      string    `gorm:"size:255;not null;default:''" json:"error,omitempty"`
	ExpiresAt  time.Time `gorm:"not null;index" json:"expires_at"`
	// Transport s3 = 发布端把分块直接传到 S3（分片上传 S3UploadID，暂存在 StagingKey）；空 = 分块经服务端写到本地临时目录。
	Transport  string `gorm:"size:8;not null;default:''" json:"transport,omitempty"`
	StagingKey string `gorm:"size:255;not null;default:''" json:"-"`
	S3UploadID string `gorm:"size:1024;not null;default:''" json:"-"`
}

// ProductAppBlobChunk 已收到的分块。
type ProductAppBlobChunk struct {
	UploadID string `gorm:"size:36;primaryKey"`
	Idx      int    `gorm:"primaryKey;autoIncrement:false"`
	Size     int64  `gorm:"not null"`
	SHA256   string `gorm:"size:64;not null"`
}

// ProductAppManifest 某版本某平台的文件清单（发布者签名）。ManifestGZ 是签名所覆盖的原始 JSON（gzip 存储）。
type ProductAppManifest struct {
	Base
	ReleaseID  uint   `gorm:"not null;uniqueIndex:uk_app_manifest,priority:1" json:"release_id"`
	ProductID  uint   `gorm:"not null;index" json:"product_id"`
	Target     string `gorm:"size:16;not null;uniqueIndex:uk_app_manifest,priority:2" json:"target"`
	Arch       string `gorm:"size:16;not null;uniqueIndex:uk_app_manifest,priority:3" json:"arch"`
	AotID      string `gorm:"size:64;not null;default:''" json:"aot_id"`
	ManifestGZ []byte `gorm:"type:bytea;not null" json:"-"`
	// ManifestKey 清单存在对象存储里时的 key（ManifestGZ 为空）。
	ManifestKey  string `gorm:"size:255;not null;default:''" json:"-"`
	ManifestSize int64  `gorm:"not null;default:0" json:"-"`
	Signature    string `gorm:"type:text;not null" json:"-"`
	FileCount  int    `gorm:"not null" json:"file_count"`
	TotalSize  int64  `gorm:"not null" json:"total_size"`
	HotCount   int    `gorm:"not null;default:0" json:"hot_count"`
	HotSize    int64  `gorm:"not null;default:0" json:"hot_size"`
}

// ProductAppManifestBlob 清单引用的文件；没有任何清单引用的 blob 由清理任务回收。
type ProductAppManifestBlob struct {
	ManifestID uint `gorm:"primaryKey;autoIncrement:false"`
	BlobID     uint `gorm:"primaryKey;autoIncrement:false;index"`
}
