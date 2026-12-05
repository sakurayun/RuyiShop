// Package align 中的 phasecorr 实现：基于 FFT 的相位相关法（Phase Correlation）。
//
// 与 ORB+RANSAC 相比，相位相关法**不需要** OpenCV / cgo / 特征点：纯 Go + gonum FFT 即可，
// 是 align_stub.go 模式（无 -tags gocv）下唯一可用的几何对齐手段。
//
// 能做：
//   - 检测两幅同尺寸灰度图之间的纯**平移**（O(N log N)）。返回的 (dx, dy) 是 b 相对于 a 的偏移。
//
// 不能做：
//   - 旋转 / 缩放（需要 log-polar 域 phase corr，留给 #5 FMT provider）
//
// 调用场景：在 watermark.Verify 失败 fallback 路径里，用 PhaseShift 找出"剪裁后水印块的整体偏移"，
// 然后把 stolen 图按反偏移 roll 回去再尝试 Extract。
package align

import (
	"image"
	"math"
	"math/cmplx"

	"gonum.org/v1/gonum/dsp/fourier"
)

// PhaseShift 估计 b 相对 a 的整像素平移。
//
// 算法：
//
//	C(u,v) = F(a) · conj(F(b)) / |F(a) · conj(F(b))|
//	c(x,y) = IFFT(C)
//	(dx, dy) = argmax c(x,y)
//
// 返回的 (dx, dy) 满足：把 b 整体 roll 回 (-dx, -dy) 大致就能与 a 对齐。
//
// 两图尺寸不一致时按较小的中心裁剪做 padding；尺寸均自动 round 到 2 的幂以加速 FFT。
func PhaseShift(a, b image.Image) (dx, dy int, peak float64) {
	w, h := commonPow2(a.Bounds(), b.Bounds())
	if w < 8 || h < 8 {
		return 0, 0, 0
	}
	A := imageToGray(a, w, h)
	B := imageToGray(b, w, h)

	fft2 := fourier.NewCmplxFFT(w * h) // 1D FFT 复用做 2D：手工实现行/列两次

	specA := fft2D(A, w, h, false)
	specB := fft2D(B, w, h, false)

	// 计算归一化交叉功率谱 R(u,v) = (A · conj(B)) / |A · conj(B)|
	cross := make([]complex128, w*h)
	for i, av := range specA {
		bv := specB[i]
		cv := av * cmplx.Conj(bv)
		mag := cmplx.Abs(cv)
		if mag < 1e-12 {
			cross[i] = 0
			continue
		}
		cross[i] = cv / complex(mag, 0)
	}

	corr := fft2D(cross, w, h, true) // 逆 FFT
	_ = fft2

	// 找最大值索引
	maxIdx := 0
	maxVal := real(corr[0])
	for i, v := range corr {
		r := real(v)
		if r > maxVal {
			maxVal = r
			maxIdx = i
		}
	}
	x := maxIdx % w
	y := maxIdx / w
	// 把 [0, w) 折回 (-w/2, w/2]
	if x > w/2 {
		x -= w
	}
	if y > h/2 {
		y -= h
	}
	return x, y, maxVal
}

// fft2D 把 1D 数据按 (w, h) 当作行优先的 2D 矩阵跑 2D FFT（forward 或 inverse）。
//
// 实现：先对每行做 1D FFT，再对每列做 1D FFT。inverse 时同样两次倒序。
// 输入是已经按 RGBA -> 实部填充好的 complex128 切片，长度 = w * h。
func fft2D(in []complex128, w, h int, inverse bool) []complex128 {
	out := make([]complex128, len(in))
	copy(out, in)
	row := make([]complex128, w)
	rowFFT := fourier.NewCmplxFFT(w)
	for y := 0; y < h; y++ {
		copy(row, out[y*w:(y+1)*w])
		var trans []complex128
		if inverse {
			trans = rowFFT.Coefficients(nil, row)
			// gonum 的 Coefficients 是 forward；用 Sequence 做 inverse
			trans = rowFFT.Sequence(nil, row)
		} else {
			trans = rowFFT.Coefficients(nil, row)
		}
		copy(out[y*w:(y+1)*w], trans)
	}
	col := make([]complex128, h)
	colFFT := fourier.NewCmplxFFT(h)
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			col[y] = out[y*w+x]
		}
		var trans []complex128
		if inverse {
			trans = colFFT.Sequence(nil, col)
		} else {
			trans = colFFT.Coefficients(nil, col)
		}
		for y := 0; y < h; y++ {
			out[y*w+x] = trans[y]
		}
	}
	if inverse {
		// gonum Sequence 已做 1/N 归一化；这里做 2D 时需把 1/(w*h) 再除一次
		scale := complex(1.0/float64(w*h), 0)
		for i := range out {
			out[i] *= scale
		}
	}
	return out
}

// imageToGray 把 src 重采样到 (w, h) 大小的灰度并展开为 complex128 切片（虚部=0）。
//
// 不依赖 golang.org/x/image/draw，纯 stdlib：双线性插值。
func imageToGray(src image.Image, w, h int) []complex128 {
	out := make([]complex128, w*h)
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw == 0 || sh == 0 {
		return out
	}
	for y := 0; y < h; y++ {
		fy := float64(y) * float64(sh-1) / float64(h-1)
		y0 := int(math.Floor(fy))
		y1 := y0 + 1
		if y1 >= sh {
			y1 = sh - 1
		}
		ry := fy - float64(y0)
		for x := 0; x < w; x++ {
			fx := float64(x) * float64(sw-1) / float64(w-1)
			x0 := int(math.Floor(fx))
			x1 := x0 + 1
			if x1 >= sw {
				x1 = sw - 1
			}
			rx := fx - float64(x0)
			c00 := luma(src.At(b.Min.X+x0, b.Min.Y+y0))
			c10 := luma(src.At(b.Min.X+x1, b.Min.Y+y0))
			c01 := luma(src.At(b.Min.X+x0, b.Min.Y+y1))
			c11 := luma(src.At(b.Min.X+x1, b.Min.Y+y1))
			top := c00*(1-rx) + c10*rx
			bot := c01*(1-rx) + c11*rx
			out[y*w+x] = complex(top*(1-ry)+bot*ry, 0)
		}
	}
	return out
}

func luma(c interface{ RGBA() (r, g, b, a uint32) }) float64 {
	r, g, b, _ := c.RGBA()
	return 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(b>>8)
}

// commonPow2 取两矩形短边的最大 2 的幂；上限 512 避免大图 FFT 过慢。
func commonPow2(ra, rb image.Rectangle) (w, h int) {
	short := func(r image.Rectangle) int {
		s := r.Dx()
		if r.Dy() < s {
			s = r.Dy()
		}
		return s
	}
	s := short(ra)
	if short(rb) < s {
		s = short(rb)
	}
	if s > 512 {
		s = 512
	}
	// round down to power of 2
	p := 1
	for p*2 <= s {
		p *= 2
	}
	return p, p
}

// RollImage 把 src 整体按 (dx, dy) 偏移产生新图（torus wrap）。
//
// PhaseShift 解出的偏移 (dx, dy) 后，调用方可用此函数把"被剪裁后水印块偏移"反 roll 回去，
// 让 grid 切分回到水印实际位置。
func RollImage(src image.Image, dx, dy int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := ((y-dy)%h + h) % h
		for x := 0; x < w; x++ {
			sx := ((x-dx)%w + w) % w
			out.Set(x, y, src.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return out
}
