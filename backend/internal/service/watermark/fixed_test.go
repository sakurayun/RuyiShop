package watermark

import (
	"image/color"
	"strings"
	"testing"
)

func TestParseHexColor(t *testing.T) {
	def := color.NRGBA{1, 2, 3, 4}
	cases := []struct {
		in   string
		want color.NRGBA
	}{
		{"#FFFFFF", color.NRGBA{255, 255, 255, 255}},
		{"ffffff", color.NRGBA{255, 255, 255, 255}},
		{"#000000", color.NRGBA{0, 0, 0, 255}},
		{"#FF0000", color.NRGBA{255, 0, 0, 255}},
		{"#0080FF", color.NRGBA{0, 128, 255, 255}},
		{"#F00", color.NRGBA{255, 0, 0, 255}},        // 简写 RGB
		{"#11223344", color.NRGBA{17, 34, 51, 68}},   // 带 alpha
		{"  #00ff00  ", color.NRGBA{0, 255, 0, 255}}, // 含空白
		{"", def},       // 非法 → def
		{"#xyz", def},   // 非法 hex
		{"#12345", def}, // 长度非法
	}
	for _, c := range cases {
		got := parseHexColor(c.in, def)
		if got != c.want {
			t.Errorf("parseHexColor(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestFixedConfigVersion_StableAndSensitive(t *testing.T) {
	base := FixedConfig{Text: "hello", Color: "#FFFFFF", Opacity: 30, Angle: -30}
	v1 := base.version(92)
	v2 := base.version(92)
	if v1 != v2 {
		t.Fatalf("version not stable: %s vs %s", v1, v2)
	}
	if len(v1) != 16 {
		t.Fatalf("version len = %d, want 16 hex chars", len(v1))
	}
	// 任一字段变化 → 版本变化（缓存才能正确失效）。
	changed := base
	changed.Opacity = 31
	if changed.version(92) == v1 {
		t.Fatal("version unchanged after editing Opacity; cache would not bust")
	}
	changed2 := base
	changed2.Text = "hello!"
	if changed2.version(92) == v1 {
		t.Fatal("version unchanged after editing Text")
	}
	// JPEG 质量变化也必须改版本（否则改画质后 ETag 不变会误返 304）。
	if base.version(80) == v1 {
		t.Fatal("version unchanged after changing jpeg quality; stale 304 risk")
	}
}

func TestFixedConfigApplyDefaults(t *testing.T) {
	var f FixedConfig
	f.applyDefaults()
	if f.Opacity != 28 || f.Angle != -30 {
		t.Errorf("defaults: opacity=%d angle=%v", f.Opacity, f.Angle)
	}
	if f.Color != "#FFFFFF" || f.StrokeColor != "#000000" || f.Shadow.Color != "#000000" {
		t.Errorf("color defaults wrong: %q %q %q", f.Color, f.StrokeColor, f.Shadow.Color)
	}
	if f.Shadow.Opacity != 50 {
		t.Errorf("shadow opacity default = %d, want 50", f.Shadow.Opacity)
	}
	// 扭曲启用但波长非法 → 应被关闭，防止 Render 内除零。
	g := FixedConfig{Distort: FixedDistortConfig{Enabled: true, Amplitude: 5, Wavelength: 0}}
	g.applyDefaults()
	if g.Distort.Enabled {
		t.Error("distortion with wavelength<=0 should be disabled by defaults")
	}
	// Blur clamp 上界。
	h := FixedConfig{Shadow: FixedShadowConfig{Enabled: true, Blur: 999}}
	h.applyDefaults()
	if h.Shadow.Blur != 64 {
		t.Errorf("blur clamp = %d, want 64", h.Shadow.Blur)
	}
}

// #RRGGBB00（全透明描边色）不得解析成零值后误触发 Render 的旧默认 1px 黑边分支。
func TestFixedToOptions_StrokeColorAlwaysOpaque(t *testing.T) {
	f := FixedConfig{Color: "#FFFFFF", StrokeColor: "#00000000", StrokeWidth: 0}
	opts := f.toOptions(20)
	if opts.StrokeColor.A != 255 {
		t.Fatalf("stroke alpha = %d, want 255 (else falls into legacy outline branch)", opts.StrokeColor.A)
	}
	if (opts.StrokeColor == color.NRGBA{}) {
		t.Fatal("stroke color must not be the zero value (would force 1px black outline in Render)")
	}
}

func TestCacheKeyForFixed_UserInvariant(t *testing.T) {
	// 固定缓存键不应包含任何 user/IP 维度；同 file + 同 version → 同键。
	k1 := cacheKeyForFixed(42, "deadbeefdeadbeef")
	k2 := cacheKeyForFixed(42, "deadbeefdeadbeef")
	if k1 != k2 {
		t.Fatalf("fixed cache key not stable: %s vs %s", k1, k2)
	}
	if !strings.HasPrefix(k1, "fixed:42:") {
		t.Fatalf("unexpected fixed cache key: %s", k1)
	}
	// 版本不同 → 键不同。
	if cacheKeyForFixed(42, "v2") == k1 {
		t.Fatal("different version produced same key")
	}
}

func TestFixedETag_StrongQuotedAndDeterministic(t *testing.T) {
	e1 := fixedETag(7, "abc123", "image/png")
	e2 := fixedETag(7, "abc123", "image/png")
	if e1 != e2 {
		t.Fatalf("etag not deterministic: %s vs %s", e1, e2)
	}
	if !strings.HasPrefix(e1, `"`) || !strings.HasSuffix(e1, `"`) {
		t.Fatalf("etag not quoted (strong): %s", e1)
	}
	if fixedETag(7, "abc123", "image/jpeg") == e1 {
		t.Fatal("etag should change with mime")
	}
	if fixedETag(8, "abc123", "image/png") == e1 {
		t.Fatal("etag should change with file id")
	}
}
