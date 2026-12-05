package database

import (
	"encoding/json"
	"testing"
)

// NV-02：种子默认值里不能带第三方凭据（会被编进每个发布二进制，并写进每个新部署的库）。
func TestSeedSettingsCarryNoThirdPartyCredentials(t *testing.T) {
	for name, raw := range map[string]string{
		"logistics.showapi": defaultLogisticsShowapiValue,
		"address.parser":    defaultAddressParserValue,
	} {
		var v map[string]any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("%s: invalid default json: %v", name, err)
		}
		for _, k := range []string{"app_code", "app_key", "app_secret"} {
			s, _ := v[k].(string)
			if s != "" {
				t.Errorf("%s: 默认值 %s 必须为空（当前长度 %d）", name, k, len(s))
			}
		}
		if ep, _ := v["endpoint"].(string); ep == "" {
			t.Errorf("%s: endpoint default lost", name)
		}
	}
}
