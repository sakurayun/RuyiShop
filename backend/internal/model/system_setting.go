package model

// SystemSetting 通用 KV 配置表（管理员可在后台修改），值为 JSON。
//
// 已知 key：
//   - logistics.showapi : 物流 showapi 接入参数
type SystemSetting struct {
	Base
	Key         string `gorm:"size:80;uniqueIndex;not null" json:"key"`
	Value       string `gorm:"type:jsonb;not null;default:'{}'" json:"value"`
	Description string `gorm:"size:200" json:"description"`
	UpdatedBy   uint   `json:"updated_by"`
}

const (
	SettingKeyLogisticsShowapi = "logistics.showapi"
	SettingKeyAddressParser    = "address.parser"
	// SettingKeyTelemetry OpenTelemetry → SigNoz 运行时配置（可在后台可视化增改，热重载生效）。
	SettingKeyTelemetry = "telemetry.config"
)
