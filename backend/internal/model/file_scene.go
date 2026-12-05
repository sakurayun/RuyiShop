package model

type FileScene struct {
	Base
	Code         string `gorm:"size:64;uniqueIndex;not null" json:"code"`
	Name         string `gorm:"size:64;not null" json:"name"`
	AllowedMimes string `gorm:"size:512" json:"allowed_mimes"`
	AllowedExts  string `gorm:"size:256" json:"allowed_exts"`
	MaxBytes     int64  `gorm:"not null" json:"max_bytes"`
	Visibility   string `gorm:"size:16;not null;default:authenticated" json:"visibility"`
	UploadPerm   string `gorm:"size:64" json:"upload_perm"`
	ReadPerm     string `gorm:"size:64" json:"read_perm"`
	Description  string `gorm:"size:255" json:"description"`
	// Deprecated: 保留兼容老前端/统计脚本的读取，新代码不再写入。
	// 升级时由 migrateWatermarkSplit 一次性铺到下面三个新字段。
	WatermarkEnabled bool `gorm:"not null;default:false" json:"watermark_enabled"`

	// WatermarkVisibleEnabled 控制"明水印"——平铺文字贴图。仅图片下载链路 (MaybeEmbed) 生效。
	// 还需全局 watermark.freq.visible.enabled=true 才会真正贴。
	WatermarkVisibleEnabled bool `gorm:"not null;default:false" json:"watermark_visible_enabled"`
	// WatermarkBlindEnabled 控制"暗水印"——DCT 频域盲水印（图片）+ pHash audit（视频）。
	// 图片下载链路与虚拟礼物打包链路均生效。还需全局 watermark.freq.enabled=true 才会真正嵌。
	WatermarkBlindEnabled bool `gorm:"not null;default:false" json:"watermark_blind_enabled"`
	// WatermarkBinaryEnabled 控制"文件水印"——HMAC 签名 trailer 追加在字节末尾。
	// 仅虚拟礼物打包链路生效。关闭时该层完全跳过，文件字节保持上一层结果。
	WatermarkBinaryEnabled bool `gorm:"not null;default:false" json:"watermark_binary_enabled"`

	// WatermarkFixedEnabled 控制"固定文字水印"——平铺固定文字贴图（与访问者无关）。
	// 仅图片下载链路 (MaybeEmbed) 生效。还需全局 watermark.freq.fixed.enabled=true 才会真正贴。
	// 当某场景仅启用本层（无暗水印、无动态明水印）时，产物对所有用户字节一致，
	// 下载链路据此输出 public/private + max-age + ETag，让 CDN/浏览器缓存、支持 304，节省带宽。
	WatermarkFixedEnabled bool `gorm:"not null;default:false" json:"watermark_fixed_enabled"`

	// IsSystem 系统场景（sys-*）：内部子系统（应用补丁、礼物打包…）的存储设置，不能删除、不能经通用上传接口写入。
	IsSystem bool `gorm:"not null;default:false" json:"is_system"`
	// Subsystem 系统场景对应的子系统（app-blob / app-manifest / gift-archive / tmp）。
	Subsystem string `gorm:"size:32;not null;default:''" json:"subsystem"`
	// Storage 存储与 CDN 设置（空字段继承全局设置，见 service/storage_policy.go）。
	Storage SceneStorage `gorm:"type:jsonb;not null;default:'{}'" json:"storage"`
}

const (
	SceneVisibilityPublic        = "public"
	SceneVisibilityAuthenticated = "authenticated"
	SceneVisibilityRole          = "role"
)
