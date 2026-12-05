package handler

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

// NV-04：通用 :key 接口是白名单。带凭据或只给超管改的设置一律不开放（含 telemetry.config；已移除模块的历史键 owl.*、qqbot.config 库里可能还留着凭据，同样不开放）。
func TestGenericSettingKeysExcludeSecretBearingKeys(t *testing.T) {
	for _, key := range []string{
		service.SettingKeyVirtualGiftHMAC,
		service.SettingKeyDeckPluginHMAC,
		service.SettingKeyAppUpdaterHMAC,
		service.SettingKeyAuthSMS,
		"owl.share",
		"owl.codes",
		model.SettingKeyStorage,
		model.SettingKeyTelemetry,
		model.SettingKeyLogisticsShowapi,
		model.SettingKeyAddressParser,
		"qqbot.config",
		"update.policy",
		"legal.terms",
		"filescene.visibility_hardened_at",
		"",
		"unknown.key",
	} {
		if isGenericSettingKey(key) {
			t.Errorf("%q must not be served by the generic settings endpoint", key)
		}
	}
	for _, key := range []string{model.SettingKeyAppearance, model.SettingKeyWatermark} {
		if !isGenericSettingKey(key) {
			t.Errorf("%q should stay available on the generic settings endpoint", key)
		}
	}
}
