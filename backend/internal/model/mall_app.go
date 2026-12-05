package model

import "time"

const (
	AppReleaseStatusDraft     = "draft"
	AppReleaseStatusPublished = "published"

	AppAssetKindInstaller = "installer"
	AppAssetKindUpdater   = "updater"

	AppTargetWindows = "windows"
	AppTargetDarwin  = "darwin"
	AppTargetLinux   = "linux"

	AppArchX86_64  = "x86_64"
	AppArchAArch64 = "aarch64"
	AppArchI686    = "i686"
	AppArchARMv7   = "armv7"

	AppLicenseTokenPrefix = "psapp_"
)

// ProductAppRelease 应用程序商品的一个 semver 版本（changelog + 平台制品集合）。
type ProductAppRelease struct {
	Base
	ProductID uint      `gorm:"not null;uniqueIndex:uk_app_release_product_version,priority:1;index" json:"product_id"`
	Version   string    `gorm:"size:64;not null;uniqueIndex:uk_app_release_product_version,priority:2" json:"version"`
	Notes     string    `gorm:"type:text" json:"notes"`
	PubDate   time.Time `json:"pub_date"`
	Status    string    `gorm:"size:16;not null;default:draft;index" json:"status"`
	IsLatest  bool      `gorm:"not null;default:false;index" json:"is_latest"`
	// Channel stable 正式版 | beta 测试版（测试版用户也会收到更新的正式版；Tauri 更新与网页下载只看正式版）。
	Channel string `gorm:"size:16;not null;default:stable;index" json:"channel"`
	// Pinned 永久保留：旧包自动清理跳过这个版本的安装包 / 更新包 / 热更清单，也不占保留名额。
	Pinned bool `gorm:"not null;default:false" json:"pinned"`
}

// ProductAppRetention 应用商品的旧包清理设置；没有记录时保留最近 2 个已发布版本、自动清理。
type ProductAppRetention struct {
	ProductID uint `gorm:"primaryKey;autoIncrement:false" json:"product_id"`
	// KeepReleases 每个平台、每种包保留最近几个已发布版本（1~20）。
	KeepReleases int `gorm:"not null" json:"keep_releases"`
	// AutoPrune 发布新版本 / 上传包 / 每小时巡检时自动清理；关掉后只能在后台手动清理。
	AutoPrune bool      `gorm:"not null" json:"auto_prune"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ProductAppAsset 某一版本下某一平台的安装包或 Tauri 更新包。
type ProductAppAsset struct {
	Base
	ReleaseID uint   `gorm:"not null;index" json:"release_id"`
	ProductID uint   `gorm:"not null;index" json:"product_id"`
	Target    string `gorm:"size:16;not null;index" json:"target"`
	Arch      string `gorm:"size:16;not null;index" json:"arch"`
	Kind      string `gorm:"size:16;not null;index" json:"kind"`
	// Variant 同一个平台下的并行版本，用来区分「带哪代显卡 SDK」：
	// 空串 = 增量包（只有主程序，程序内更新默认走它）；
	// rtx30 / rtx40 / rtx50 = 含对应 TensorRT engine 的完整包。
	// 客户端按本机有没有 SDK、是哪代卡来挑，网页下载则直接给完整包。
	Variant          string `gorm:"size:32;not null;default:'';index" json:"variant"`
	FileID           uint   `gorm:"not null;index" json:"file_id"`
	Signature        string `gorm:"type:text" json:"signature"`
	OriginalFilename string `gorm:"size:255" json:"original_filename"`
	SHA256           string `gorm:"size:64" json:"sha256"`
	Size             int64  `json:"size"`
}

// ProductAppLicense 已购应用的更新/下载许可证。明文 token 仅经买家订单 API 返回。
type ProductAppLicense struct {
	Base
	ProductID uint       `gorm:"not null;uniqueIndex:uk_app_license_user_product_order,priority:2;index" json:"product_id"`
	UserID    uint       `gorm:"not null;uniqueIndex:uk_app_license_user_product_order,priority:1;index" json:"user_id"`
	OrderID   uint       `gorm:"not null;uniqueIndex:uk_app_license_user_product_order,priority:3;index" json:"order_id"`
	Token     string     `gorm:"size:96;not null;uniqueIndex" json:"token"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
}

// ProductAppDownloadLog 每次 Web 下载请求一条记录；issued 仅代表链接已签发，不代表客户端已下载完成。
type ProductAppDownloadLog struct {
	Base
	UserID       uint   `gorm:"not null;index" json:"user_id"`
	ProductID    uint   `gorm:"not null;index" json:"product_id"`
	AssetID      uint   `gorm:"not null;index" json:"asset_id"`
	ReleaseID    uint   `gorm:"not null;index" json:"release_id"`
	FileID       uint   `gorm:"not null" json:"file_id"`
	Version      string `gorm:"size:64" json:"version"`
	Filename     string `gorm:"size:255" json:"filename"`
	Entry        string `gorm:"size:16;not null" json:"entry"`
	OrderCode    string `gorm:"size:80" json:"order_code,omitempty"`
	IP           string `gorm:"size:64" json:"ip"`
	UserAgent    string `gorm:"size:500" json:"user_agent"`
	Status       string `gorm:"size:16;not null;index" json:"status"`
	FailureStage string `gorm:"size:32" json:"failure_stage,omitempty"`
}

func AppTargetAllowed(target string) bool {
	switch target {
	case AppTargetWindows, AppTargetDarwin, AppTargetLinux:
		return true
	default:
		return false
	}
}

func AppArchAllowed(arch string) bool {
	switch arch {
	case AppArchX86_64, AppArchAArch64, AppArchI686, AppArchARMv7:
		return true
	default:
		return false
	}
}

func AppAssetKindAllowed(kind string) bool {
	return kind == AppAssetKindInstaller || kind == AppAssetKindUpdater
}

// AppAssetVariantAllowed 变体名：空串或短横线小写标识（rtx30 / rtx40 / rtx50 …）。
// 不做白名单——将来出新一代显卡时不该还要改后端才能发包。
func AppAssetVariantAllowed(variant string) bool {
	if len(variant) > 32 {
		return false
	}
	for _, r := range variant {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func AppReleaseStatusAllowed(status string) bool {
	return status == AppReleaseStatusDraft || status == AppReleaseStatusPublished
}

func AppPlatformKey(target, arch string) string {
	return target + "-" + arch
}
