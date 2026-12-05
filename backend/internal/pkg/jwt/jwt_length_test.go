package jwt

import (
	"errors"
	"runtime"
	"strings"
	"testing"

	gojwt "github.com/golang-jwt/jwt/v5"

	"github.com/pointshop/backend/internal/config"
)

func allocDuring(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// NV-48：超长令牌在解析前拒绝；库本身（≥ v5.2.2）对畸形令牌的切分也不再按分隔符数分配内存。
func TestParseRejectsOversizedTokenWithoutAllocation(t *testing.T) {
	m := New(config.JWT{Secret: "dummy-test-secret-0123456789abcdef", AccessTTLMin: 5, RefreshTTLHour: 1})

	huge := strings.Repeat(".", 1<<20)
	var err error
	if n := allocDuring(func() { _, err = m.Parse(huge) }); n > 64<<10 {
		t.Fatalf("Parse of a 1 MiB dotted string allocated %d bytes", n)
	}
	if !errors.Is(err, ErrTokenTooLong) {
		t.Fatalf("Parse(1 MiB) err = %v, want ErrTokenTooLong", err)
	}
	if !TooLong(huge) || TooLong(strings.Repeat("a", MaxTokenLen)) {
		t.Fatal("TooLong boundary wrong")
	}

	// 刚好在上限内的畸形令牌交给库处理：返回 malformed，分配量与分隔符个数无关。
	under := strings.Repeat(".", MaxTokenLen)
	if n := allocDuring(func() { _, err = m.Parse(under) }); n > 32<<10 {
		t.Fatalf("Parse of an %d-byte dotted string allocated %d bytes", MaxTokenLen, n)
	}
	if !errors.Is(err, gojwt.ErrTokenMalformed) {
		t.Fatalf("Parse(dots) err = %v, want ErrTokenMalformed", err)
	}

	// 正常令牌不受影响。
	pair, err := m.Issue(7, "u", 1)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := m.Parse(pair.AccessToken); err != nil || c.UserID != 7 {
		t.Fatalf("valid token rejected: %v", err)
	}
}
