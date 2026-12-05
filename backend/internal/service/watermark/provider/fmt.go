// Package provider 中的 FMT-style 实现：基于 FFT 幅度谱的水印。
//
// 设计要点：
//
//   - FFT 幅度谱 |F(u,v)| 对**纯平移不变**（剪裁/平移后水印仍能解出）。
//   - 在中频环带（避免 DC 与高频噪声）按 seed 派生的随机位置打 bit。
//   - 保留共轭对称：在 (u,v) 与 (-u,-v) 双向打同号增量，否则逆 FFT 不是实数。
//   - 幅度修改后用原相位重建 → 逆 FFT → 替回亮度通道，色彩保持。
//
// 为何不是真·Fourier-Mellin（旋转/缩放不变）：
//
//	完整 FMT 需要 log-polar 域 + 同步模板 + cross-correlation 反推 (旋转, 缩放)，
//	实现量是这套代码的 5-10 倍。当前这版只承诺"平移不变 + 中等剪裁鲁棒 + 小角度旋转兜底"，
//	对剧烈旋转仍要靠 align/phasecorr 与 watermark.Verify 的翻转穷举兜底。
package provider

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/rand"

	"gonum.org/v1/gonum/dsp/fourier"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service/watermark/ecc"
)

// NameFMT 频域幅度谱水印 provider。
const NameFMT = "fft-mag"

func init() {
	register(fmtMagProvider{})
}

type fmtMagProvider struct{}

// 配置常量
//
// RS 包装：audit_id（32 hex）经 hex.Decode 得 16 byte → RS(34, 16) → 34 byte = 272 bit。
// 可纠任意 9 byte 翻转；恰好等长于原本的 fmtBitCount，无需扩容容器。
const (
	fmtN          = 256 // 工作 FFT 尺寸
	fmtRingMin    = 24  // 中频环带最内层半径
	fmtRingMax    = 96  // 中频环带最外层半径
	fmtBitCount   = 272 // = 34 byte * 8（RS 输出长度）
	fmtStrength   = 6.0 // 单 bit 幅度调制强度
	fmtRedundancy = 3   // 每 bit 写 3 个位置，提升单点丢失容错

	// RS 参数：n=34, k=16, parity=18 → 可纠 ⌊18/2⌋ = 9 byte 错。
	rsDataBytes   = 16
	rsParityBytes = 18
	rsTotalBytes  = rsDataBytes + rsParityBytes // 34
)

func (fmtMagProvider) Name() string { return NameFMT }

func (fmtMagProvider) DefaultParams() Params {
	return Params{
		BlockW: fmtN,
		BlockH: fmtN,
		D1:     int(fmtStrength * 100), // 用 D1 缩放因子；除 100 还原
		D2:     fmtRedundancy,
		Mode:   0,
	}
}

// Embed 把 payload 经 RS 编码后嵌入 FFT 幅度谱中频环带。
//
// payload 必须是 32 字符 hex（标准 audit_id 格式）；其它格式会被截断/补齐到 16 byte。
func (p fmtMagProvider) Embed(
	ctx context.Context,
	src image.Image,
	payload string,
	key *model.WatermarkKey,
) (image.Image, error) {
	if len(payload) == 0 {
		return src, nil
	}
	rsBlock, err := encodePayloadWithRS(payload)
	if err != nil {
		return nil, err
	}
	bits := bytesToBits(rsBlock)
	if len(bits) > fmtBitCount {
		return nil, fmt.Errorf("fmt provider: payload too long (%d bits > %d)", len(bits), fmtBitCount)
	}

	// 把图统一 resize 到 N×N 灰度（嵌入工作尺寸），保留色度分量用于复原。
	yChan, cb, cr, srcW, srcH := imageToYCbCrResized(src, fmtN, fmtN)

	// 跑 2D FFT
	F := fft2DReal(yChan, fmtN, fmtN)

	// 调制幅度
	rng := rand.New(rand.NewSource(key.Seed))
	positions := pickRingPositions(rng, fmtN, fmtRingMin, fmtRingMax, fmtBitCount*fmtRedundancy)

	avgMag := averageMagnitude(F)
	strength := fmtStrength * avgMag / 1000 // 经验缩放
	if strength <= 0 {
		strength = 0.5
	}

	for i := 0; i < fmtBitCount && i < len(bits); i++ {
		sign := -1.0
		if bits[i] == 1 {
			sign = 1.0
		}
		for r := 0; r < fmtRedundancy; r++ {
			idx := positions[i*fmtRedundancy+r]
			modulateMagnitudePair(F, fmtN, idx.U, idx.V, sign*strength)
		}
	}

	// 逆 FFT
	yOut := ifft2DReal(F, fmtN, fmtN)

	// 重组 YCbCr → RGBA → resize 回原尺寸
	final := composeYCbCr(yOut, cb, cr, fmtN, fmtN, srcW, srcH)
	return final, nil
}

// Extract 从被盗图的幅度谱中读出 RS 码字并尝试纠错还原 audit_id。
//
// payloadCharLen 必须是 32（标准 audit_id 长度）。返回 32 字符 hex 字符串。
//
// 流程：读 272 bit → 重组 34 byte RS 码字 → ecc.Decode（容忍 ≤9 byte 翻转）→
// 16 byte 数据 → hex 编码 → 32 字符 audit_id。RS 解码失败时退化返回硬判决结果，
// 由调用方用 looksLikeAuditID 拒绝。
func (p fmtMagProvider) Extract(
	ctx context.Context,
	src image.Image,
	payloadCharLen int,
	key *model.WatermarkKey,
) (string, error) {
	if payloadCharLen <= 0 || payloadCharLen > 64 {
		return "", errors.New("fmt provider: payloadCharLen out of range (1-64)")
	}
	yChan, _, _, _, _ := imageToYCbCrResized(src, fmtN, fmtN)
	F := fft2DReal(yChan, fmtN, fmtN)

	rng := rand.New(rand.NewSource(key.Seed))
	positions := pickRingPositions(rng, fmtN, fmtRingMin, fmtRingMax, fmtBitCount*fmtRedundancy)
	ringAvg := ringAverage(F, fmtN, fmtRingMin, fmtRingMax)

	bits := make([]byte, fmtBitCount)
	for i := 0; i < fmtBitCount; i++ {
		votes := 0
		for r := 0; r < fmtRedundancy; r++ {
			idx := positions[i*fmtRedundancy+r]
			mag := magnitudeAt(F, fmtN, idx.U, idx.V)
			if mag > ringAvg {
				votes++
			} else {
				votes--
			}
		}
		if votes > 0 {
			bits[i] = 1
		} else {
			bits[i] = 0
		}
	}
	rsBlock := bitsToBytes(bits)
	if len(rsBlock) < rsTotalBytes {
		return "", errors.New("fmt provider: bit stream too short")
	}
	// 试 RS 解码；失败时退化返回硬判决数据段（调用方做合法性校验）
	data, err := ecc.Decode(rsBlock[:rsTotalBytes], rsParityBytes)
	if err != nil {
		// 没纠成功：直接返回硬判决前 16 byte 的 hex；调用方应该会 reject
		data = rsBlock[:rsDataBytes]
	}
	out := hex.EncodeToString(data)
	if payloadCharLen <= len(out) {
		out = out[:payloadCharLen]
	}
	return out, nil
}

// encodePayloadWithRS 把 32 字符 hex audit_id 编码为 34 byte RS 码字。
//
// 非 hex 输入会按字节截取/零填充到 16 byte 后再过 RS。
func encodePayloadWithRS(payload string) ([]byte, error) {
	var data [rsDataBytes]byte
	if len(payload) == rsDataBytes*2 {
		decoded, err := hex.DecodeString(payload)
		if err != nil {
			// 非 hex：按 ASCII 字节截取
			copy(data[:], []byte(payload))
		} else {
			copy(data[:], decoded)
		}
	} else {
		copy(data[:], []byte(payload))
	}
	return ecc.Encode(data[:], rsParityBytes), nil
}

// === 工具：YCbCr / FFT / 幅度 / 位置选取 ===

// posUV 在 FFT 网格上选定一个 (u, v) 频率坐标。
type posUV struct{ U, V int }

// pickRingPositions 在中频环带内选 count 个伪随机位置（去重 + 半域，避免与共轭对冲突）。
func pickRingPositions(rng *rand.Rand, N, rMin, rMax, count int) []posUV {
	out := make([]posUV, 0, count)
	seen := map[uint32]struct{}{}
	tries := 0
	maxTries := count * 200
	for len(out) < count && tries < maxTries {
		tries++
		// 选 (u, v) 落在环带内的整数坐标
		u := rng.Intn(N) - N/2
		v := rng.Intn(N) - N/2
		r := math.Hypot(float64(u), float64(v))
		if r < float64(rMin) || r > float64(rMax) {
			continue
		}
		// 半域去重：(u, v) 与 (-u, -v) 等价，统一选 v>0 或 v=0 && u>0 的代表
		uu, vv := u, v
		if vv < 0 || (vv == 0 && uu < 0) {
			uu, vv = -uu, -vv
		}
		// FFT 数组里把负频率折回 [0, N)
		idxU := (uu + N) % N
		idxV := (vv + N) % N
		hash := uint32(idxU)<<16 | uint32(idxV)
		if _, dup := seen[hash]; dup {
			continue
		}
		seen[hash] = struct{}{}
		out = append(out, posUV{U: idxU, V: idxV})
	}
	// 不足时用 padding 兜底（多取也无害，extract 只读前 N 个）
	for len(out) < count {
		out = append(out, posUV{U: 0, V: 0})
	}
	return out
}

// modulateMagnitudePair 在 (u, v) 与 (-u, -v) 共轭位置同时调整幅度，保持实信号性质。
//
// 调整方法：mag' = mag + delta，相位保持不变。delta 可正可负。
func modulateMagnitudePair(F []complex128, N, u, v int, delta float64) {
	apply := func(uu, vv int) {
		i := vv*N + uu
		c := F[i]
		mag := real(c)*real(c) + imag(c)*imag(c)
		mag = math.Sqrt(mag)
		newMag := mag + delta
		if newMag < 0 {
			newMag = 0
		}
		// 相位 = atan2(imag, real)；保持相位，缩放幅度
		if mag < 1e-12 {
			// 原始幅度近 0：直接置为正实数
			F[i] = complex(newMag, 0)
			return
		}
		scale := newMag / mag
		F[i] = complex(real(c)*scale, imag(c)*scale)
	}
	apply(u, v)
	if u != 0 || v != 0 {
		// 共轭对称位置
		uu := (N - u) % N
		vv := (N - v) % N
		apply(uu, vv)
	}
}

func magnitudeAt(F []complex128, N, u, v int) float64 {
	c := F[v*N+u]
	return math.Hypot(real(c), imag(c))
}

func averageMagnitude(F []complex128) float64 {
	sum := 0.0
	for _, c := range F {
		sum += math.Hypot(real(c), imag(c))
	}
	return sum / float64(len(F))
}

func ringAverage(F []complex128, N, rMin, rMax int) float64 {
	sum := 0.0
	cnt := 0
	for v := 0; v < N; v++ {
		vv := v
		if vv > N/2 {
			vv -= N
		}
		for u := 0; u < N; u++ {
			uu := u
			if uu > N/2 {
				uu -= N
			}
			r := math.Hypot(float64(uu), float64(vv))
			if r < float64(rMin) || r > float64(rMax) {
				continue
			}
			c := F[v*N+u]
			sum += math.Hypot(real(c), imag(c))
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

// imageToYCbCrResized 用最近邻把 src resize 到 (w, h)，并拆出 Y/Cb/Cr 三个通道。
//
// Cb/Cr 用于 compose 时复原色彩；srcW/srcH 是原尺寸供逆 resize 用。
func imageToYCbCrResized(src image.Image, w, h int) (y, cb, cr []float64, srcW, srcH int) {
	b := src.Bounds()
	srcW, srcH = b.Dx(), b.Dy()
	y = make([]float64, w*h)
	cb = make([]float64, w*h)
	cr = make([]float64, w*h)
	if srcW == 0 || srcH == 0 {
		return
	}
	for j := 0; j < h; j++ {
		sy := j * srcH / h
		for i := 0; i < w; i++ {
			sx := i * srcW / w
			r, g, bb, _ := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
			rf := float64(r >> 8)
			gf := float64(g >> 8)
			bf := float64(bb >> 8)
			yi, cbi, cri := rgbToYCbCr(rf, gf, bf)
			y[j*w+i] = yi
			cb[j*w+i] = cbi
			cr[j*w+i] = cri
		}
	}
	return
}

func rgbToYCbCr(r, g, b float64) (y, cb, cr float64) {
	y = 0.299*r + 0.587*g + 0.114*b
	cb = -0.168736*r - 0.331264*g + 0.5*b + 128
	cr = 0.5*r - 0.418688*g - 0.081312*b + 128
	return
}

func yCbCrToRGB(y, cb, cr float64) (r, g, b float64) {
	cb -= 128
	cr -= 128
	r = y + 1.402*cr
	g = y - 0.344136*cb - 0.714136*cr
	b = y + 1.772*cb
	return
}

// fft2DReal 对长度 w*h 的实数信号（虚部=0）做 2D FFT，返回 complex128 频谱。
func fft2DReal(in []float64, w, h int) []complex128 {
	c := make([]complex128, len(in))
	for i, v := range in {
		c[i] = complex(v, 0)
	}
	return fft2DComplex(c, w, h, false)
}

// ifft2DReal 对频谱做逆 FFT 取实部返回 float64 切片。
func ifft2DReal(F []complex128, w, h int) []float64 {
	c := fft2DComplex(F, w, h, true)
	out := make([]float64, len(c))
	for i, v := range c {
		out[i] = real(v)
	}
	return out
}

// fft2DComplex 复数 2D FFT，inverse=true 时做逆变换并归一化 1/(w*h)。
func fft2DComplex(in []complex128, w, h int, inverse bool) []complex128 {
	out := make([]complex128, len(in))
	copy(out, in)
	rowFFT := fourier.NewCmplxFFT(w)
	row := make([]complex128, w)
	for j := 0; j < h; j++ {
		copy(row, out[j*w:(j+1)*w])
		var trans []complex128
		if inverse {
			trans = rowFFT.Sequence(nil, row)
		} else {
			trans = rowFFT.Coefficients(nil, row)
		}
		copy(out[j*w:(j+1)*w], trans)
	}
	colFFT := fourier.NewCmplxFFT(h)
	col := make([]complex128, h)
	for i := 0; i < w; i++ {
		for j := 0; j < h; j++ {
			col[j] = out[j*w+i]
		}
		var trans []complex128
		if inverse {
			trans = colFFT.Sequence(nil, col)
		} else {
			trans = colFFT.Coefficients(nil, col)
		}
		for j := 0; j < h; j++ {
			out[j*w+i] = trans[j]
		}
	}
	if inverse {
		scale := complex(1.0/float64(w*h), 0)
		for i := range out {
			out[i] *= scale
		}
	}
	return out
}

// composeYCbCr 把修改过的 Y 通道 + 原 Cb/Cr 转回 RGBA，再 resize 回原尺寸。
func composeYCbCr(y, cb, cr []float64, w, h, dstW, dstH int) image.Image {
	work := image.NewRGBA(image.Rect(0, 0, w, h))
	for j := 0; j < h; j++ {
		for i := 0; i < w; i++ {
			yi := clamp01(y[j*w+i])
			cbi := cb[j*w+i]
			cri := cr[j*w+i]
			r, g, b := yCbCrToRGB(yi, cbi, cri)
			work.SetRGBA(i, j, color.RGBA{
				R: clampU8(r), G: clampU8(g), B: clampU8(b), A: 255,
			})
		}
	}
	if dstW == w && dstH == h {
		return work
	}
	// 最近邻 resize 回原尺寸（足够：水印已经在频域写入，重采样精度差异可忽略）
	out := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for j := 0; j < dstH; j++ {
		sy := j * h / dstH
		for i := 0; i < dstW; i++ {
			sx := i * w / dstW
			out.SetRGBA(i, j, work.RGBAAt(sx, sy))
		}
	}
	return out
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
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

func bytesToBits(b []byte) []byte {
	out := make([]byte, len(b)*8)
	for i, v := range b {
		for j := 0; j < 8; j++ {
			out[i*8+j] = (v >> uint(7-j)) & 1
		}
	}
	return out
}

func bitsToBytes(bits []byte) []byte {
	n := (len(bits) + 7) / 8
	out := make([]byte, n)
	for i := 0; i < len(bits); i++ {
		out[i/8] |= bits[i] << uint(7-(i%8))
	}
	return out
}
