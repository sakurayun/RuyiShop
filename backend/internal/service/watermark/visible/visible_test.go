package visible

import (
	"image"
	"image/color"
	"sync"
	"testing"

	"golang.org/x/image/font/basicfont"
)

// FaceFor 为每次调用返回独立 face；并发渲染各用各的，opentype 栅格化不再共享内部缓冲。
// 用 -race 跑可证明无数据竞争（旧的 SetPath+共享 Face 会在此处触发 race / 花字）。
func TestFaceFor_ConcurrentRenderNoRace(t *testing.T) {
	l := NewLoader("", DefaultFallbacks()...)
	src := image.NewRGBA(image.Rect(0, 0, 200, 150))
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			face, err := l.FaceFor("embed:misans", 22)
			if err != nil {
				t.Errorf("FaceFor: %v", err)
				return
			}
			out := Render(src, Options{Text: "并发\nconcurrent", Opacity: 90, StrokeWidth: 1, StrokeColor: color.NRGBA{0, 0, 0, 255}}, face)
			if out == nil {
				t.Error("nil output")
			}
		}()
	}
	wg.Wait()
}

// 用 basicfont（仅 ASCII，免外部 TTF）确保 Render 在没有 CJK 字体时也能跑通流水线。
// 真实部署仍需配 TTF；这里只断言"输出可生成且像素被改动"。
func TestRender_AltersPixels(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			src.Set(x, y, color.RGBA{200, 200, 200, 255})
		}
	}

	out := Render(src, Options{
		Text:     "tester #42\n2026-05-08 10:00",
		Opacity:  100,
		AngleDeg: -30,
	}, basicfont.Face7x13)

	if out == nil {
		t.Fatal("nil output")
	}
	if out.Bounds().Dx() != 320 || out.Bounds().Dy() != 240 {
		t.Fatalf("size changed: %v", out.Bounds())
	}

	diff := 0
	for y := 0; y < 240; y++ {
		for x := 0; x < 320; x++ {
			r1, g1, b1, _ := src.At(x, y).RGBA()
			r2, g2, b2, _ := out.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 {
				diff++
			}
		}
	}
	if diff < 100 {
		t.Fatalf("watermark left only %d changed pixels, expected many", diff)
	}
}

func TestRender_EmptyTextNoop(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 32, 32))
	out := Render(src, Options{Text: ""}, basicfont.Face7x13)
	if out != image.Image(src) {
		t.Fatal("expected pass-through for empty text")
	}
}

// 固定水印的核心性质：相同 Options + 相同源图 → 字节级一致（与「访问者」无关）。
// 这保证 CDN 缓存命中时所有用户拿到完全相同的产物。
func TestRender_DeterministicForFixed(t *testing.T) {
	mk := func() image.Image {
		src := image.NewRGBA(image.Rect(0, 0, 256, 192))
		for i := range src.Pix {
			src.Pix[i] = 180
		}
		opts := Options{
			Text:        "© BrandMark\nALL RIGHTS",
			Color:       color.NRGBA{255, 255, 255, 255},
			Opacity:     120,
			AngleDeg:    -24,
			StrokeWidth: 2,
			StrokeColor: color.NRGBA{0, 0, 0, 255},
			Shadow:      ShadowOptions{Enabled: true, Dx: 3, Dy: 3, Blur: 4, Color: color.NRGBA{0, 0, 0, 255}, Opacity: 160},
			Distort:     DistortOptions{Amplitude: 4, Wavelength: 40},
		}
		return Render(src, opts, basicfont.Face7x13)
	}
	a, ok1 := mk().(*image.RGBA)
	b, ok2 := mk().(*image.RGBA)
	if !ok1 || !ok2 {
		t.Fatal("expected *image.RGBA outputs")
	}
	if len(a.Pix) != len(b.Pix) {
		t.Fatalf("size mismatch: %d vs %d", len(a.Pix), len(b.Pix))
	}
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			t.Fatalf("non-deterministic output at byte %d: %d vs %d", i, a.Pix[i], b.Pix[i])
		}
	}
}

// 描边/阴影/扭曲在较大图上不应 panic 或越界。
func TestRender_StylesNoPanic(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 800, 600))
	cases := []Options{
		{Text: "stroke0", Opacity: 80, StrokeWidth: 0, StrokeColor: color.NRGBA{0, 0, 0, 255}},
		{Text: "stroke5", Opacity: 80, StrokeWidth: 5, StrokeColor: color.NRGBA{10, 20, 30, 255}},
		{Text: "shadow", Opacity: 80, Shadow: ShadowOptions{Enabled: true, Dx: -6, Dy: 5, Blur: 12, Opacity: 200}},
		{Text: "warp", Opacity: 80, Distort: DistortOptions{Amplitude: 9, Wavelength: 25}},
		{Text: "wl0-guard", Opacity: 80, Distort: DistortOptions{Amplitude: 9, Wavelength: 0}},
	}
	for i, opts := range cases {
		out := Render(src, opts, basicfont.Face7x13)
		if out == nil || out.Bounds().Dx() != 800 || out.Bounds().Dy() != 600 {
			t.Fatalf("case %d: bad output bounds %v", i, out.Bounds())
		}
	}
}

// StrokeWidth=0 且 StrokeColor 不透明 → 真正不描边（不落入旧默认 1px 黑边兼容分支）。
func TestRender_StrokeZeroDisablesOutline(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 120, 60))
	// 纯黑背景 + 白字无描边：若错误地加了黑描边，对结果像素分布会有可观测差异。
	withStroke := Render(src, Options{Text: "X", Opacity: 255, StrokeWidth: 3, StrokeColor: color.NRGBA{0, 0, 0, 255}}, basicfont.Face7x13).(*image.RGBA)
	noStroke := Render(src, Options{Text: "X", Opacity: 255, StrokeWidth: 0, StrokeColor: color.NRGBA{0, 0, 0, 255}}, basicfont.Face7x13).(*image.RGBA)
	same := true
	for i := range withStroke.Pix {
		if withStroke.Pix[i] != noStroke.Pix[i] {
			same = false
			break
		}
	}
	if same {
		t.Fatal("stroke width 3 vs 0 produced identical output; stroke param not taking effect")
	}
}
