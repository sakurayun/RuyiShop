package handler

import "testing"

// NV-46：导出 CSV 的自由文本列（备注、承运商、运单号）首字符是公式触发符时加 ' 前缀。
func TestCSVSafeCell(t *testing.T) {
	cases := map[string]string{
		"":                        "",
		"普通备注":                    "普通备注",
		"SF1234567890":            "SF1234567890",
		"=HYPERLINK(\"x\",\"y\")": "'=HYPERLINK(\"x\",\"y\")",
		"+1+1":                    "'+1+1",
		"-2+3":                    "'-2+3",
		"@SUM(A1)":                "'@SUM(A1)",
		"\t=1":                    "'\t=1",
		"\r=1":                    "'\r=1",
		"a=1":                     "a=1",
		"'already":                "'already",
	}
	for in, want := range cases {
		if got := csvSafeCell(in); got != want {
			t.Errorf("csvSafeCell(%q) = %q, want %q", in, got, want)
		}
	}
}
