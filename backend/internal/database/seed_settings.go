package database

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 默认 logistics.showapi 配置（首次启动写入；之后修改不再覆盖）。
// 凭据（app_code / app_key / app_secret）一律留空：每个部署在后台「物流接入配置」填自己的，
// 未填时物流查询直接返回「未配置」，不会调用上游。不要在这里写任何真实凭据——它会被编进每个发布二进制。
const defaultLogisticsShowapiValue = `{` +
	`"endpoint":"https://ali-deliver.showapi.com/showapi_expInfo",` +
	`"app_code":"",` +
	`"app_key":"",` +
	`"app_secret":"",` +
	`"timeout_ms":8000,` +
	`"cache_ttl_minutes":30,` +
	`"user_refresh_cooldown_seconds":60,` +
	`"batch_refresh_size":50,` +
	`"daily_quota":2000` +
	`}`

// 默认主题外观（保持原首页红色 Hero，零视觉差升级）
const defaultAppearanceValue = `{` +
	`"primary":"#e10e14",` +
	`"primary_hover":"#c50a10",` +
	`"hero":{` +
	`"mode":"gradient",` +
	`"gradient_from":"#fff5f5",` +
	`"gradient_via":"#ffece8",` +
	`"gradient_to":"#ffe2dc",` +
	`"image_url":"",` +
	`"blob_a":"#e10e14",` +
	`"blob_b":"#ff6b3d"` +
	`},` +
	`"glass":{` +
	`"enabled":false,` +
	`"blur":12,` +
	`"opacity":0.65,` +
	`"saturate":140` +
	`}` +
	`}`

// 默认地址智能识别配置（阿里云市场 smkddz）。凭据同样留空，在后台填写；未填时地址识别返回「未配置」。
const defaultAddressParserValue = `{` +
	`"endpoint":"https://smkddz.market.alicloudapi.com/v2/express_address/query",` +
	`"app_code":"",` +
	`"app_key":"",` +
	`"app_secret":"",` +
	`"timeout_ms":8000` +
	`}`

func upsertSystemSettings(db *gorm.DB) error {
	defaults := []model.SystemSetting{
		{
			Key:         model.SettingKeyLogisticsShowapi,
			Value:       defaultLogisticsShowapiValue,
			Description: "showapi 物流接口接入参数（endpoint/app_code/app_key/app_secret/timeout/缓存/限流）",
		},
		{
			Key:         model.SettingKeyAddressParser,
			Value:       defaultAddressParserValue,
			Description: "阿里云市场地址智能识别接口（endpoint/app_code/app_key/app_secret/timeout）",
		},
		{
			Key:         model.SettingKeyAppearance,
			Value:       defaultAppearanceValue,
			Description: "主题外观：全站主品牌色 + 首页 Hero 渐变/背景图/装饰光斑",
		},
	}
	for i := range defaults {
		s := defaults[i]
		var existing model.SystemSetting
		err := db.Where("key = ?", s.Key).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&s).Error; err != nil {
				return err
			}
		case err == nil:
			// 已存在：保留管理员手工修改，仅补 description（如果空）
			if existing.Description == "" {
				existing.Description = s.Description
				if err := db.Save(&existing).Error; err != nil {
					return err
				}
			}
		default:
			return err
		}
	}
	return nil
}
