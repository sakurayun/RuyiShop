// Package prnu 实现"PRNU-lite"像素噪声签名：每次下载在亮度通道叠加一段 audit_id+seed
// 派生的低幅度伪随机噪声 pattern；鉴定时用差分滤波取残差，与所有候选 pattern 跑互相关，
// 最高相关者即是当时的下载者。
//
// 与本项目其它溯源手段的对比：
//
//	binarytag trailer：明文/HMAC，存在尾部，剪裁/转码即丢
//	freq watermark：DCT 频域，幅度大但解码硬判决，强干扰下信号丢失
//	regional pHash：感知指纹，识别用户但不嵌任何信号
//	PRNU-lite：极低幅度 (±1) 嵌入空域，**靠 cross-correlation 软判决**——
//	            少量噪声/JPEG 压缩并不会让相关峰消失，比硬判决更鲁棒
//
// 实现简化（与全套 PRNU 取证算法的差异）：
//   - 不去 PRNU 估计真·传感器噪声（那需要十几张原图共享同一相机）
//   - 我们直接生成一份用户专属的伪随机 ±1 pattern 当"指纹"使用
//   - 鉴定时用 5×5 拉普拉斯/中值差分作残差近似，对常见后处理足够
//
// 性能：嵌入端 O(W*H) 一次像素加法；鉴定端 O(N_audit * W * H) 互相关。
// audit 量级到千级别仍可接受（每张 1-2s）。
package prnu

import (
	"image"
	"image/color"
	"math"
	"math/rand"
)

// patternSize 噪声 pattern 工作尺寸；不论原图多大，噪声生成 + 残差比对都缩到这个尺寸。
//
// 把噪声做成"位置不变"还需要 align，但 256×256 经过缩放仍能保持低频空间结构，
// 对中度剪裁/缩放的鲁棒性足够。
const patternSize = 256

// Strength 单像素加性强度（亮度域 0-255）。±1 几乎不可见，加到 ±2 也不影响观感。
const Strength = 1

// GenerateMarker 用 (auditID, keySeed) 派生伪随机 pattern；返回 patternSize×patternSize 的
// ±1 矩阵（保存为 int8 节约内存）。
//
// 同样的 (auditID, keySeed) 永远生成同一份 pattern——这是"指纹一致性"的关键。
func GenerateMarker(auditID string, keySeed int64) []int8 {
	// 用 audit_id 的字节做种子混合 keySeed
	seed := keySeed
	for _, b := range []byte(auditID) {
		seed = seed*1099511628211 ^ int64(b) // FNV-style 混合
	}
	rng := rand.New(rand.NewSource(seed))
	out := make([]int8, patternSize*patternSize)
	for i := range out {
		if rng.Intn(2) == 0 {
			out[i] = -Strength
		} else {
			out[i] = Strength
		}
	}
	return out
}

// Embed 把 marker 加到 src 的亮度通道并返回新图。原图不被修改。
//
//	先把 marker resize 到原图尺寸（最近邻：保留 ±1 的 binary 性质）
//	再把它 ±1 加到 Y 通道
func Embed(src image.Image, marker []int8) image.Image {
	if len(marker) != patternSize*patternSize {
		return src
	}
	b := src.Bounds()
	W, H := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, W, H))
	for y := 0; y < H; y++ {
		sy := y * patternSize / H
		for x := 0; x < W; x++ {
			sx := x * patternSize / W
			delta := int(marker[sy*patternSize+sx])

			r, g, bb, _ := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			rf := float64(r >> 8)
			gf := float64(g >> 8)
			bf := float64(bb >> 8)
			// 转 YCbCr，加噪在 Y 通道
			yi := 0.299*rf + 0.587*gf + 0.114*bf
			cb := -0.168736*rf - 0.331264*gf + 0.5*bf + 128
			cr := 0.5*rf - 0.418688*gf - 0.081312*bf + 128
			yi += float64(delta)
			if yi < 0 {
				yi = 0
			}
			if yi > 255 {
				yi = 255
			}
			// 转回 RGB
			cb -= 128
			cr -= 128
			nr := yi + 1.402*cr
			ng := yi - 0.344136*cb - 0.714136*cr
			nb := yi + 1.772*cb
			out.SetRGBA(x, y, color.RGBA{
				R: clampU8(nr), G: clampU8(ng), B: clampU8(nb), A: 255,
			})
		}
	}
	return out
}

// Residual 用差分滤波估计图像残差噪声，输出 patternSize×patternSize 浮点矩阵（已零均值）。
//
// 算法：
//  1. 把图缩到 patternSize×patternSize 灰度
//  2. 5×5 中值滤波得平滑版本
//  3. 残差 = 原始 - 平滑（保留高频纹理 / 噪声）
func Residual(img image.Image) []float64 {
	gray := imageToGrayResized(img, patternSize, patternSize)
	smooth := median5x5(gray, patternSize)
	out := make([]float64, len(gray))
	mean := 0.0
	for i := range gray {
		out[i] = float64(gray[i]) - float64(smooth[i])
		mean += out[i]
	}
	mean /= float64(len(out))
	for i := range out {
		out[i] -= mean
	}
	return out
}

// Correlate 计算残差与 marker 的归一化互相关 (NCC)，范围 [-1, 1]。
//
// 越接近 1 → 残差中存在该 marker 的强信号；> 0.05 通常已显著高于噪声水平（因为
// pattern 是 ±1 而残差是非二值，相关基线大概 0.0±0.02）。
func Correlate(residual []float64, marker []int8) float64 {
	if len(residual) != len(marker) {
		return 0
	}
	var sumRR, sumMM, sumRM float64
	for i := range residual {
		r := residual[i]
		m := float64(marker[i])
		sumRR += r * r
		sumMM += m * m
		sumRM += r * m
	}
	denom := math.Sqrt(sumRR * sumMM)
	if denom < 1e-12 {
		return 0
	}
	return sumRM / denom
}

// === 内部工具 ===

func imageToGrayResized(src image.Image, w, h int) []uint8 {
	out := make([]uint8, w*h)
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw == 0 || sh == 0 {
		return out
	}
	for y := 0; y < h; y++ {
		sy := y * sh / h
		for x := 0; x < w; x++ {
			sx := x * sw / w
			r, g, bb, _ := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
			yv := 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(bb>>8)
			out[y*w+x] = uint8(yv)
		}
	}
	return out
}

// median5x5 5×5 中值滤波（边界用 clamp 镜像近似）。
func median5x5(in []uint8, n int) []uint8 {
	out := make([]uint8, len(in))
	window := make([]uint8, 0, 25)
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			window = window[:0]
			for dy := -2; dy <= 2; dy++ {
				ny := y + dy
				if ny < 0 {
					ny = 0
				}
				if ny >= n {
					ny = n - 1
				}
				for dx := -2; dx <= 2; dx++ {
					nx := x + dx
					if nx < 0 {
						nx = 0
					}
					if nx >= n {
						nx = n - 1
					}
					window = append(window, in[ny*n+nx])
				}
			}
			out[y*n+x] = quickMedianU8(window)
		}
	}
	return out
}

func quickMedianU8(buf []uint8) uint8 {
	// 25 个元素，桶排序最快
	var bucket [256]int
	for _, v := range buf {
		bucket[v]++
	}
	mid := len(buf) / 2
	cum := 0
	for v := 0; v < 256; v++ {
		cum += bucket[v]
		if cum > mid {
			return uint8(v)
		}
	}
	return 0
}

func clampU8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
