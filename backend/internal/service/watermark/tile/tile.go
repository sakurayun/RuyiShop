// Package tile 给频域水印做"分块重复嵌入 (Tile Embedding)"和"多尺度重采样扫描"。
//
// 嵌入侧：把原图按 N×M 栅格切成独立小图，每块各自嵌入相同 payload 后再拼回。
// 这样即便被盗图被裁掉一部分、或某块被严重压缩破坏，**任何一块**仍能解出 audit_id，
// 整体溯源不丢。
//
// 提取侧：按相同栅格切被盗图，每块独立尝试解；同时对整图做多尺度重采样
// （如 1.0/0.5/2.0/0.75/1.333），多个尺度内迭代分块解码，第一个命中即返回。
//
// 老 key 默认 TileN=TileM=1（栅格退化为 1×1=不分块），完全保持旧行为。
package tile

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"runtime"
	"sync"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service/watermark/provider"
)

// Grid 表示 N（列）× M（行）的嵌入栅格。
type Grid struct{ N, M int }

// MaxGridDim 单维度上限。8×8 = 64 块，是经验证可工作的最大密度。
const MaxGridDim = 8

// MinTilePixels 单 tile 短边像素下限。低于这个尺寸 DCT/DWT 嵌入容量不够，
// SmartGrid 会自动降一档。allanpk716 / yyyoichi 都需要 ≥ ~256px 才能稳定嵌入 272 bit。
const MinTilePixels = 256

// Sane 把不合理值（<1 或 >MaxGridDim）兜底成 1×1。
func (g Grid) Sane() Grid {
	n, m := g.N, g.M
	if n < 1 || n > MaxGridDim {
		n = 1
	}
	if m < 1 || m > MaxGridDim {
		m = 1
	}
	return Grid{n, m}
}

// FromKey 从 model.WatermarkKey 读取 TileN/TileM 构造 Grid。
func FromKey(k *model.WatermarkKey) Grid {
	return Grid{N: k.TileN, M: k.TileM}.Sane()
}

// SmartGrid 给定原图尺寸，把 grid 自动降级到"每个 tile 短边 ≥ MinTilePixels"的最大档。
//
// 例：图 1024×1024，请求 8×8 → 单 tile 128px 不够，逐档退到 4×4 (256px)，仍 OK 即返。
//
// 这一步在嵌入侧自动跑；解码侧不需要降级（解码就按 key 里存的 grid 切，反正解码扫描
// 是 best-effort）。
func SmartGrid(orig Grid, imgW, imgH int) Grid {
	g := orig.Sane()
	if imgW <= 0 || imgH <= 0 {
		return Grid{1, 1}
	}
	short := imgW
	if imgH < short {
		short = imgH
	}
	for g.N > 1 || g.M > 1 {
		tileShort := short / max2(g.N, g.M)
		if tileShort >= MinTilePixels {
			return g
		}
		// 降一档：把更大的那一维 -1
		if g.N >= g.M && g.N > 1 {
			g.N--
		} else if g.M > 1 {
			g.M--
		} else {
			break
		}
	}
	return g
}

func max2(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// rect 计算第 (i, j) 块在 bounds 中的子矩形（最右/最下一块吸收余数像素）。
func (g Grid) rect(bounds image.Rectangle, i, j int) image.Rectangle {
	W, H := bounds.Dx(), bounds.Dy()
	tileW, tileH := W/g.N, H/g.M
	x0 := bounds.Min.X + i*tileW
	y0 := bounds.Min.Y + j*tileH
	x1 := x0 + tileW
	y1 := y0 + tileH
	if i == g.N-1 {
		x1 = bounds.Max.X
	}
	if j == g.M-1 {
		y1 = bounds.Max.Y
	}
	return image.Rect(x0, y0, x1, y1)
}

// Split 把 src 切成 N*M 张独立的 RGBA 子图（深拷贝，不是 view）。
// 顺序：先左到右，再上到下；index = j*N + i。
func Split(src image.Image, g Grid) []image.Image {
	g = g.Sane()
	bounds := src.Bounds()
	out := make([]image.Image, 0, g.N*g.M)
	for j := 0; j < g.M; j++ {
		for i := 0; i < g.N; i++ {
			r := g.rect(bounds, i, j)
			sub := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
			draw.Draw(sub, sub.Bounds(), src, r.Min, draw.Src)
			out = append(out, sub)
		}
	}
	return out
}

// Join 把若干 tile 按相同 grid 拼回完整图。tile 的尺寸应与 Split 的输出一致。
// dstBounds 是最终画布范围（建议直接用原图 Bounds）。
func Join(tiles []image.Image, g Grid, dstBounds image.Rectangle) image.Image {
	g = g.Sane()
	canvas := image.NewRGBA(dstBounds)
	idx := 0
	for j := 0; j < g.M; j++ {
		for i := 0; i < g.N; i++ {
			if idx >= len(tiles) {
				return canvas
			}
			r := g.rect(dstBounds, i, j)
			draw.Draw(canvas, r, tiles[idx], image.Point{}, draw.Src)
			idx++
		}
	}
	return canvas
}

// Embed 用 provider 把同一个 payload 写到 N×M 个分块各自的水印里，再拼回完整图。
//
// 智能降级：若 key 里指定的 grid 在当前图片尺寸下每个 tile 短边 < MinTilePixels，
// 自动降到能工作的最大档（例如：key 是 8×8 但图只有 1024×1024 → 实际用 4×4）。
//
// 并发策略：每块 p.Embed 独立、CPU 密集（DWT+DCT+SVD），用受 GOMAXPROCS 控制的
// worker pool 并发跑。任意块失败立即取消其余 worker 并把第一个错误冒上去。
// 默认 worker 上限 = GOMAXPROCS（不留 CPU 给其它请求；若 backend 是单实例水印密集
// 服务这是合理的，否则可调小）。
func Embed(
	ctx context.Context,
	p provider.Provider,
	src image.Image,
	payload string,
	key *model.WatermarkKey,
) (image.Image, error) {
	requested := FromKey(key)
	b := src.Bounds()
	g := SmartGrid(requested, b.Dx(), b.Dy())
	if g.N == 1 && g.M == 1 {
		return p.Embed(ctx, src, payload, key)
	}
	tiles := Split(src, g)
	out := make([]image.Image, len(tiles))

	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}
	if workers > len(tiles) {
		workers = len(tiles)
	}

	// errCh 缓冲 = 1，只保留第一个错误；其它 worker 通过 cancelCtx 提前退出。
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errCh := make(chan error, 1)
	jobs := make(chan int, len(tiles))
	for i := range tiles {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// worker goroutine 里的 panic 请求的 Recover 接不住：转成错误，按第一个错误处理。
			defer func() {
				if r := recover(); r != nil {
					select {
					case errCh <- fmt.Errorf("watermark tile embed: panic: %v", r):
						cancel()
					default:
					}
				}
			}()
			for i := range jobs {
				if cancelCtx.Err() != nil {
					return
				}
				marked, err := p.Embed(cancelCtx, tiles[i], payload, key)
				if err != nil {
					select {
					case errCh <- err:
						cancel()
					default:
					}
					return
				}
				out[i] = marked
			}
		}()
	}
	wg.Wait()

	select {
	case err := <-errCh:
		return nil, err
	default:
	}
	return joinOverSrc(src, out, g), nil
}

// joinOverSrc 把若干 marked tile 拼回画布，且用 src 做底板。
//
// 为什么不直接用 Join：yyyoichi/watermark_zero 在做 DWT + blockShape 分块时
// 会把每个 tile 内部尺寸向下取整到 (2 × blockShape) 的倍数，导致返回的 marked
// 图像在右/下边可能比输入 tile 少 1-7 个像素。Join 用 NewRGBA 零值起手，未覆盖
// 的像素会留在 RGBA(0,0,0,0)，JPEG 编码后呈现为**纯黑**——8×8 栅格时这些细缝
// 在每个 tile 边界都被绘成一条黑线，肉眼一眼可见。
//
// 这里改成"先把整张原图画到画布、再用 marked 覆盖各自 tile 区域、且只覆盖
// marked 实际尺寸"，那么 yyyoichi 截掉的几行/几列回退到原图像素，视觉上不再
// 出现网格黑线（代价：那些像素没被嵌入水印——但 7 个像素列丢失，对整张图的
// 解码冗余几乎没影响）。
func joinOverSrc(src image.Image, tiles []image.Image, g Grid) image.Image {
	g = g.Sane()
	bounds := src.Bounds()
	canvas := image.NewRGBA(bounds)
	// 1) 底板：原图（draw.Src 不混合 α，纯覆盖）
	draw.Draw(canvas, bounds, src, bounds.Min, draw.Src)
	// 2) 覆盖每块 marked，按其实际 bounds 尺寸对齐到 tile rect 的左上角
	idx := 0
	for j := 0; j < g.M; j++ {
		for i := 0; i < g.N; i++ {
			if idx >= len(tiles) {
				return canvas
			}
			marked := tiles[idx]
			idx++
			if marked == nil {
				continue
			}
			r := g.rect(bounds, i, j)
			mb := marked.Bounds()
			// 把 marked 的左上角对齐到 r.Min；多出 r 范围的部分会被自动裁掉
			target := image.Rect(r.Min.X, r.Min.Y, r.Min.X+mb.Dx(), r.Min.Y+mb.Dy())
			if target.Max.X > r.Max.X {
				target.Max.X = r.Max.X
			}
			if target.Max.Y > r.Max.Y {
				target.Max.Y = r.Max.Y
			}
			draw.Draw(canvas, target, marked, mb.Min, draw.Src)
		}
	}
	return canvas
}
