package tile

import (
	"context"
	"image"
	stdraw "image/draw"

	"golang.org/x/image/draw"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service/watermark/provider"
)

// imageDrawSrc 用 image/draw 把 src 的指定起点拷到 dst 的目标矩形。
// 仅在 scan.go 内部使用，封一层让 OverlapScan 不直接 import 两个 draw 包。
func imageDrawSrc(dst *image.RGBA, dstRect image.Rectangle, src image.Image, srcMin image.Point) {
	stdraw.Draw(dst, dstRect, src, srcMin, stdraw.Src)
}

// DefaultScales 多尺度扫描的尝试因子。1.0 优先（覆盖未变换情况），其余覆盖常见缩放：
//   - 0.5 / 2.0：截图常见 2× DPI 翻倍
//   - 0.75 / 1.333：移动端常见 ~75% 缩略
//   - 0.667 / 1.5：另一档常见缩放
var DefaultScales = []float64{1.0, 0.5, 2.0, 0.75, 1.333, 0.667, 1.5}

// AcceptFunc 用于校验"提取出的字符串是否是合法 payload"。命中即返回 true，扫描整体短路返回。
type AcceptFunc func(decoded string) bool

// TryExtractWithScales 多尺度 + 分块联合扫描。命中即返回，否则尝试下一组合。
//
// 对每个 scale：
//  1. 把整图按 scale 重采样
//  2. 按 key 的 TileN×TileM 切块，对每块跑一次 provider.Extract
//  3. accept 校验通过就立即返回 (decoded, true)
//
// payloadCharLen 是原始字符长度（如 32 hex 的 audit_id）；scales 为 nil 时用 DefaultScales。
//
// 需要注意：scale 仅作用于解码阶段，不改变 key.TileN/TileM；即便缩放后图变小，
// 仍按原 N×M 切块——因为水印是在嵌入时整图缩放到一定维度切的，缩放后栅格能更接近原图坐标。
func TryExtractWithScales(
	ctx context.Context,
	p provider.Provider,
	stolen image.Image,
	payloadCharLen int,
	key *model.WatermarkKey,
	scales []float64,
	accept AcceptFunc,
) (string, bool) {
	if len(scales) == 0 {
		scales = DefaultScales
	}
	g := FromKey(key)

	for _, s := range scales {
		var img image.Image = stolen
		if s != 1.0 {
			img = resize(stolen, s)
		}
		// 1×1：直接对整图做一次 Extract
		if g.N == 1 && g.M == 1 {
			if got, ok := tryOne(ctx, p, img, payloadCharLen, key, accept); ok {
				return got, true
			}
			continue
		}
		// N×M：每块各 try 一次
		for _, t := range Split(img, g) {
			if got, ok := tryOne(ctx, p, t, payloadCharLen, key, accept); ok {
				return got, true
			}
		}
	}
	return "", false
}

// TryExtractWithOverlapScan 重叠窗口扫描：用于"中度剪裁 / 水印块偏离 grid"的场景。
//
// 思路：嵌入是非重叠 N×M 网格；提取时在被盗图上以 (tile_w/2, tile_h/2) 为 stride 滑窗，
// 任何窗口尺寸接近原始 tile 的位置都尝试 Extract，第一个 accept 通过即返回。
//
// 当被盗图边界与原 grid 错开（比如左上被裁掉一个非整数倍的边）时，原本的"严格 grid 切分"
// 必然命中失败，但重叠扫描有 4× 概率覆盖到完整水印块。
//
// 调用方：当严格 grid 扫描失败、且仍想再尝试一次时使用。耗时 ≈ 4-9 倍单次 Extract，
// 故只在 fallback 阶段调用，不进首次扫描热路径。
func TryExtractWithOverlapScan(
	ctx context.Context,
	p provider.Provider,
	stolen image.Image,
	payloadCharLen int,
	key *model.WatermarkKey,
	accept AcceptFunc,
) (string, bool) {
	if p == nil || stolen == nil {
		return "", false
	}
	g := FromKey(key)
	if g.N == 1 && g.M == 1 {
		// 1×1 没有"块偏移"概念，但仍可在不同区域裁切尝试：取中心 50% / 70% 子图各试一次
		for _, frac := range []float64{0.7, 0.5} {
			if got, ok := tryOne(ctx, p, centerCrop(stolen, frac), payloadCharLen, key, accept); ok {
				return got, true
			}
		}
		return "", false
	}
	bounds := stolen.Bounds()
	W, H := bounds.Dx(), bounds.Dy()
	tileW := W / g.N
	tileH := H / g.M
	if tileW < 64 || tileH < 64 {
		return "", false
	}
	strideX := tileW / 2
	strideY := tileH / 2
	if strideX < 1 {
		strideX = 1
	}
	if strideY < 1 {
		strideY = 1
	}
	// 滑窗：覆盖 [0, W-tileW] × [0, H-tileH]，含末位
	for y := 0; y+tileH <= H; y += strideY {
		for x := 0; x+tileW <= W; x += strideX {
			r := image.Rect(bounds.Min.X+x, bounds.Min.Y+y, bounds.Min.X+x+tileW, bounds.Min.Y+y+tileH)
			sub := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
			drawSub(sub, stolen, r)
			if got, ok := tryOne(ctx, p, sub, payloadCharLen, key, accept); ok {
				return got, true
			}
		}
	}
	return "", false
}

// centerCrop 取中心 frac 比例的子图（frac=0.7 即裁出中心 70%×70%）。
func centerCrop(src image.Image, frac float64) image.Image {
	if frac >= 1.0 {
		return src
	}
	if frac < 0.1 {
		frac = 0.1
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	cw := int(float64(w) * frac)
	ch := int(float64(h) * frac)
	x0 := b.Min.X + (w-cw)/2
	y0 := b.Min.Y + (h-ch)/2
	r := image.Rect(x0, y0, x0+cw, y0+ch)
	out := image.NewRGBA(image.Rect(0, 0, cw, ch))
	drawSub(out, src, r)
	return out
}

// drawSub 用 stdlib image/draw 把 src 的 r 区域复制到 dst（原点对齐）。
// 抽出来主要为了避免在 scan.go 顶部多 import 一次 image/draw。
func drawSub(dst *image.RGBA, src image.Image, r image.Rectangle) {
	imageDrawSrc(dst, dst.Bounds(), src, r.Min)
}

// MinExtractPixels 分块 / 裁切短边低于这个像素数就不尝试提取。小图切出来的分块可能是 0 宽或 0 高，
// 交给 provider 会在第三方库里 panic；这么小的块本来也装不下水印。
const MinExtractPixels = 16

func tryOne(
	ctx context.Context,
	p provider.Provider,
	img image.Image,
	payloadCharLen int,
	key *model.WatermarkKey,
	accept AcceptFunc,
) (got string, ok bool) {
	if p == nil || img == nil {
		return "", false
	}
	if b := img.Bounds(); b.Dx() < MinExtractPixels || b.Dy() < MinExtractPixels {
		return "", false
	}
	// 同步执行的 provider 在调用方 goroutine（可能是 Verify 起的后台 goroutine）里 panic 时，
	// 当作这一块没解出来，不让它结束进程。
	defer func() {
		if r := recover(); r != nil {
			got, ok = "", false
		}
	}()
	got, err := p.Extract(ctx, img, payloadCharLen, key)
	if err != nil {
		return "", false
	}
	if accept != nil && !accept(got) {
		return "", false
	}
	return got, true
}

// resize 用高质量 CatmullRom 把 src 缩放到 scale 倍。CatmullRom 比 NearestNeighbor 更接近原始
// 频谱分布，更利于频域水印保留。
func resize(src image.Image, scale float64) image.Image {
	bounds := src.Bounds()
	w := int(float64(bounds.Dx())*scale + 0.5)
	h := int(float64(bounds.Dy())*scale + 0.5)
	if w < 64 || h < 64 {
		// 太小没意义，返回原图让上层在 1.0 那一档已经试过
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)
	return dst
}
