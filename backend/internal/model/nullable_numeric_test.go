package model

import "testing"

// NullableNumeric 的核心：空白串落库为 NULL，非空原样下发；读回 NULL 呈现空串。
// 这层逻辑不依赖 DB，任何环境都会执行，是 22P02 修复的最后一道守护。

func TestNullableNumeric_Value(t *testing.T) {
	cases := []struct {
		in   NullableNumeric
		want any // driver.Value：nil 表示 SQL NULL
	}{
		{"", nil},    // 空串 → NULL（正是 compare_at_price 无划线价的场景）
		{"   ", nil}, // 纯空白也视作空 → NULL
		{"0", "0"},   // 金额 0 不是空，必须原样保留而非被当成 NULL
		{"50.00", "50.00"},
	}
	for _, c := range cases {
		got, err := c.in.Value()
		if err != nil {
			t.Fatalf("Value(%q) unexpected err: %v", string(c.in), err)
		}
		if got != c.want {
			t.Fatalf("Value(%q) = %#v, want %#v", string(c.in), got, c.want)
		}
	}
}

func TestNullableNumeric_Scan(t *testing.T) {
	var n NullableNumeric
	if err := n.Scan(nil); err != nil || n != "" {
		t.Fatalf("Scan(nil) = %q, err=%v; want empty string", string(n), err)
	}
	if err := n.Scan("12.34"); err != nil || n != "12.34" {
		t.Fatalf("Scan(string) = %q, err=%v; want 12.34", string(n), err)
	}
	if err := n.Scan([]byte("5.6")); err != nil || n != "5.6" {
		t.Fatalf("Scan([]byte) = %q, err=%v; want 5.6", string(n), err)
	}
}
