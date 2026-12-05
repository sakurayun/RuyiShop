package tile

import (
	"context"
	"image"
	"image/color"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service/watermark/provider"
)

func solid(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 80, B: 40, A: 255})
		}
	}
	return img
}

// NV-51：比栅格还窄的图会切出 0 宽 / 0 高的分块；1×1 密钥的中心裁切会把 1 像素边裁成 0。
// 修复前这些块交给 allanpk716 在它自己的 goroutine 里 panic（gonum 零维矩阵），整个测试进程直接退出；
// 修复后跳过过小的块、provider 返回错误，调用方只是「没解出来」。
func TestExtractSkipsDegenerateTiles(t *testing.T) {
	p, err := provider.Get(provider.NameAllanpk716)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	k2 := &model.WatermarkKey{Provider: provider.NameAllanpk716, Seed: 1, TileN: 2, TileM: 2}
	k1 := &model.WatermarkKey{Provider: provider.NameAllanpk716, Seed: 1, TileN: 1, TileM: 1}
	thin := solid(1, 8)

	if got, ok := TryExtractWithScales(ctx, p, thin, 32, k2, []float64{1.0}, nil); ok || got != "" {
		t.Fatalf("2x2 scan on 1x8 image = %q %v", got, ok)
	}
	if got, ok := TryExtractWithOverlapScan(ctx, p, thin, 32, k1, nil); ok || got != "" {
		t.Fatalf("1x1 overlap scan on 1x8 image = %q %v", got, ok)
	}
	if _, err := p.Extract(ctx, image.NewRGBA(image.Rect(0, 0, 0, 8)), 32, k1); err == nil {
		t.Fatal("extract on a zero-width image must return an error")
	}
	if _, err := p.Embed(ctx, image.NewRGBA(image.Rect(0, 0, 8, 0)), "payload", k1); err == nil {
		t.Fatal("embed on a zero-height image must return an error")
	}
}

// 过了尺寸下限但仍装不下水印的小图：库内部越界时 provider 把 panic 转成错误（不结束进程）。
func TestExtractTinyImagesDoNotCrash(t *testing.T) {
	p, err := provider.Get(provider.NameAllanpk716)
	if err != nil {
		t.Fatal(err)
	}
	k1 := &model.WatermarkKey{Provider: provider.NameAllanpk716, Seed: 1, TileN: 1, TileM: 1}
	for _, side := range []int{8, 9, 16, 17, 24} {
		// 返回错误或空结果都可以，只要不 panic 出 goroutine
		got, _ := p.Extract(context.Background(), solid(side, side), 32, k1)
		if len(got) == 32 {
			t.Fatalf("%dpx: unexpected payload %q", side, got)
		}
	}
}

type panicProvider struct{}

func (panicProvider) Name() string                   { return "panic" }
func (panicProvider) DefaultParams() provider.Params { return provider.Params{} }
func (panicProvider) Embed(context.Context, image.Image, string, *model.WatermarkKey) (image.Image, error) {
	panic("embed boom")
}
func (panicProvider) Extract(context.Context, image.Image, int, *model.WatermarkKey) (string, error) {
	panic("extract boom")
}

// 同步执行的 provider 在扫描 / 分块嵌入的 worker goroutine 里 panic：扫描当作没命中，嵌入返回错误。
func TestProviderPanicsContained(t *testing.T) {
	ctx := context.Background()
	k := &model.WatermarkKey{TileN: 2, TileM: 2}
	img := solid(1024, 1024)
	if _, ok := TryExtractWithScales(ctx, panicProvider{}, img, 32, k, []float64{1.0}, nil); ok {
		t.Fatal("panicking provider must not report a hit")
	}
	if _, err := Embed(ctx, panicProvider{}, img, "payload", k); err == nil {
		t.Fatal("panicking provider must surface an error from tile embed")
	}
}
