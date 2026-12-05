package model

import "time"

// WatermarkKey 频域盲水印密钥历史表。
//
// 任何时刻仅一条 Active=true。轮换时旧行 Active=false 并写 RetiredAt，新行 Active=true。
// Seed 字段是 provider 私有的 PRNG 种子，等同"密钥"——
// **该字段绝不通过任何 REST API 出库**，仅 service 内部读取用于 Embed/Extract。
// 前端只能看见 Fingerprint（Seed 的 sha256 hex 前 16 位）。
//
// Provider 决定该密钥用哪个底层水印库生成；新加 provider 时老行靠
// gorm 默认值 'yyyoichi' 自动回填，老密钥校验旧水印图仍然可用。
type WatermarkKey struct {
	Base
	Seed     int64  `gorm:"not null" json:"-"` // JSON 始终隐藏
	Provider string `gorm:"size:32;index;not null;default:'yyyoichi'" json:"provider"`
	// === 以下为 provider 私有参数，统一存表方便 schema 平铺；具体含义见各 provider 实现 ===
	BlockW int `gorm:"not null;default:8" json:"-"`  // yyyoichi: BlockShape.Width
	BlockH int `gorm:"not null;default:6" json:"-"`  // yyyoichi: BlockShape.Height
	D1     int `gorm:"not null;default:36" json:"-"` // yyyoichi: WithD1D2 第一参
	D2     int `gorm:"not null;default:20" json:"-"` // yyyoichi: WithD1D2 第二参
	Mode   int `gorm:"not null;default:0" json:"-"`  // allanpk716: ModeFast(0)/ModeNormal(1)

	// 分块重复嵌入（Tile Embedding）：把图切成 TileN×TileM 个独立小图，每块各自完整嵌入相同 payload。
	// 提取时按相同栅格切再多尺度扫描，提高对裁剪/缩放/局部破坏的鲁棒性。
	// 老行默认 1×1（不分块、原行为完全兼容）；新轮换的 key 由 system_settings.watermark.freq.tile_grid 决定。
	TileN int `gorm:"not null;default:1" json:"tile_n"`
	TileM int `gorm:"not null;default:1" json:"tile_m"`

	Active      bool       `gorm:"index;not null" json:"active"`
	Fingerprint string     `gorm:"size:32;index" json:"fingerprint"`
	CreatedBy   uint       `json:"created_by"`
	RetiredAt   *time.Time `json:"retired_at,omitempty"`
}

// TableName 显式表名（同包默认即 watermark_keys，写明便于排查）。
func (WatermarkKey) TableName() string { return "watermark_keys" }

// WatermarkAudit 每次水印嵌入时写入的审计日志。
//
// 嵌入到图片里的 32 字符 hex 即 AuditID，从被盗图反推时用于反查本表。
type WatermarkAudit struct {
	Base
	AuditID   string `gorm:"size:32;uniqueIndex;not null" json:"audit_id"`
	UserID    uint   `gorm:"index" json:"user_id"` // 0 = 匿名访问公开图
	Username  string `gorm:"size:64" json:"username"`
	BiliUID   string `gorm:"size:32" json:"bili_uid"`
	FileID    uint   `gorm:"index;not null" json:"file_id"`
	SceneCode string `gorm:"size:64;index" json:"scene_code"`
	// Extra 业务侧追加上下文（订单号 / 商品 code 等），存 JSON 文本（pg jsonb）。
	Extra     string `gorm:"type:jsonb;default:'{}'" json:"extra"`
	KeyID     uint   `gorm:"index;not null" json:"key_id"`
	AccessIP  string `gorm:"size:45" json:"access_ip"`
	UserAgent string `gorm:"size:255" json:"user_agent"`
	// Provider 嵌入时的 provider name，便于直接 SQL 排查（值 = 当时 KeyID 行的 Provider）。
	// 老行不回填，允许为空。
	Provider string `gorm:"size:32;index" json:"provider"`
}

func (WatermarkAudit) TableName() string { return "watermark_audits" }

// 新增系统设置 Key（频域水印总开关 / 缓存配置 / 编码默认值）。
const SettingKeyWatermark = "watermark.freq"
