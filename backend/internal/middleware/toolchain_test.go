package middleware

import (
	"net/url"
	"runtime"
	"strings"
	"testing"
)

// NV-49：发布二进制必须用带 net/url 参数个数上限（go1.25.6 起，默认 10000）的工具链构建；
// backend/go.mod 的 toolchain 指令固定了版本。匿名的 /oauth/token 表单解析依赖这个上限。
func TestToolchainLimitsURLQueryParams(t *testing.T) {
	q := strings.Repeat("a=1&", 10001)
	if _, err := url.ParseQuery(q); err == nil {
		t.Fatalf("%s parses more than 10000 query parameters; build with the toolchain pinned in backend/go.mod (>= go1.25.6)", runtime.Version())
	}
	if _, err := url.ParseQuery(strings.Repeat("a=1&", 100)); err != nil {
		t.Fatalf("small query rejected: %v", err)
	}
}
