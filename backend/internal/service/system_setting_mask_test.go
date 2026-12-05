package service

import (
	"encoding/json"
	"strings"
	"testing"
)

// NV-02：第三方凭据读回只给 "****" + 后 4 位（短值只给 "****"），写入时空值 / 打码值保留旧值。
func TestMaskCredential(t *testing.T) {
	cases := map[string]string{
		"":                      "",
		"   ":                   "",
		"short":                 "****",
		"12345678":              "****",
		"TESTONLY-appcode-abcd": "****abcd",
	}
	for in, want := range cases {
		if got := MaskCredential(in); got != want {
			t.Errorf("MaskCredential(len=%d) = %q, want %q", len(in), got, want)
		}
	}
}

func TestKeepCredential(t *testing.T) {
	const stored = "TESTONLY-stored-secret-wxyz"
	if got := keepCredential("", stored); got != stored {
		t.Error("empty input must keep stored value")
	}
	if got := keepCredential(MaskCredential(stored), stored); got != stored {
		t.Error("masked echo must keep stored value")
	}
	if got := keepCredential(SecretClear, stored); got != "" {
		t.Error("__clear__ must clear")
	}
	if got := keepCredential("  TESTONLY-new-value  ", stored); got != "TESTONLY-new-value" {
		t.Errorf("new value not applied: %q", got)
	}
}

// 改了接口地址却沿用已保存的 AppCode → 拒绝（否则能改设置的管理员把地址指向自己的服务器即可拿到 AppCode）。
func TestRequireCredentialReentryOnEndpointChange(t *testing.T) {
	const ep, other, stored = "https://upstream.example/api", "https://attacker.invalid/x", "TESTONLY-stored-appcode-wxyz"
	cases := []struct {
		name               string
		inEP, inCode, have string
		wantErr            bool
	}{
		{"same endpoint, masked echo", ep, MaskCredential(stored), stored, false},
		{"same endpoint, empty", ep, "", stored, false},
		{"new endpoint, masked echo", other, MaskCredential(stored), stored, true},
		{"new endpoint, empty", other, "", stored, true},
		{"new endpoint, new code", other, "TESTONLY-new-code", stored, false},
		{"new endpoint, clear", other, SecretClear, stored, false},
		{"new endpoint, nothing stored", other, "", "", false},
	}
	for _, tc := range cases {
		err := requireCredentialReentry(tc.inEP, ep, tc.inCode, tc.have)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err=%v, wantErr=%v", tc.name, err, tc.wantErr)
		}
	}
}

func TestLogisticsAndAddressConfigMaskedNeverLeak(t *testing.T) {
	const code, key, secret = "TESTONLY-appcode-0001", "TESTONLY-appkey-0002", "TESTONLY-appsecret-0003"
	lc := LogisticsConfig{AppCode: code, AppKey: key, AppSecret: secret, DailyQuota: 7}
	ac := AddressParserConfig{AppCode: code, AppKey: key, AppSecret: secret}
	for name, v := range map[string]any{"logistics": lc.Masked(), "address": ac.Masked()} {
		raw, _ := json.Marshal(v)
		for _, s := range []string{code, key, secret} {
			if strings.Contains(string(raw), s) {
				t.Fatalf("%s: masked view still contains a credential", name)
			}
		}
		if !strings.Contains(string(raw), `"****0001"`) {
			t.Fatalf("%s: masked app_code should keep the last 4 chars: %s", name, raw)
		}
	}
	if lc.Masked().DailyQuota != 7 || lc.AppCode != code {
		t.Fatal("Masked must return a copy and keep non-secret fields")
	}
	if (&LogisticsConfig{AppKey: key}).Configured() || !(&lc).Configured() {
		t.Fatal("logistics Configured() must depend on AppCode")
	}
	if (&AddressParserConfig{}).Configured() || !(&ac).Configured() {
		t.Fatal("address parser Configured() must depend on AppCode")
	}
}
