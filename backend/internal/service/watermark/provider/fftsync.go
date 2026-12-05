// Package provider 中的 fft-sync provider：fft-mag 的"几何鲁棒"升级版。
//
// 相对 fft-mag 的四处增强：
//
//  1. **同步标记**：在频谱固定位置打 16 个高幅度峰（2 圈 × 8 角），不依赖 seed。
//     提取时在 ±15° / 0.5° 步长内枚举旋转假设，让总同步能量最大者就是真旋转量。
//     拿到 θ 后把 bit 位置同方向旋转回来再解，扛住小角度旋转（拍摄屏幕的相机偏轴）。
//
//  2. **更高冗余**：每 bit 写 5 个位置（fft-mag 是 3），单点丢失容忍度 +66%。
//     5 路投票天然过半即对，比 3 路更抗"摩尔纹把局部频段打成噪声"的拍摄场景。
//
//  3. **更宽环带**：[20, 110]（fft-mag 是 [24, 96]）。多出 30% 频段做 redundancy
//     position 池，去重失败概率降低；同时把同步标记的两个半径 50/90 都包进来，
//     提取时 ringAverage 阈值仍然合理。
//
//  4. **更强嵌入幅度**：8.0（fft-mag 是 6.0）。代价是个别图片可能有可见噪点，
//     但 fft-sync 本身就是面向"对抗强攻击"的高鲁棒档位，不追求最高视觉透明度。
//
// 不能解决的：
//   - 透视畸变（拍摄屏幕的非刚体形变）
//   - 摩尔纹打掉所有中高频
//   - 重度 JPEG (q < 60)
//
// 这些需要深度学习水印（GPU + 神经网络），不是单机数学层面能搞定的。
//
// 实现复用：所有 FFT / YCbCr / 位置选取 / 幅度调制 / bit 编解码助手都来自 fmt.go。
package provider

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"math"
	"math/rand"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service/watermark/ecc"
)

// NameFFTSync fft-sync provider 名。
const NameFFTSync = "fft-sync"

func init() { register(fftSyncProvider{}) }

// fft-sync 私有常量（与 fft-mag 解耦，互不影响）
const (
	syncN           = 256 // 工作 FFT 尺寸（同 fft-mag）
	syncRingMin     = 20  // 比 fft-mag 宽一档
	syncRingMax     = 110
	syncBitCount    = 272 // RS 输出长度
	syncStrength    = 8.0 // 嵌入幅度（vs fft-mag 6.0）
	syncRedundancy  = 5   // 每 bit 5 个位置投票（vs fft-mag 3）
	syncTplAngles   = 8   // 同步标记的角度采样数
	syncRotSearchHi = 15  // 旋转搜索 ±15°
	// 旋转搜索步长（度）。0.5° 是经验上"足够细"vs"枚举量 ≈60 次"的折衷。
	syncRotStepDeg = 0.5
)

// syncTplRadii 同步标记的两条圈半径。错开 fft-mag 的 [24, 96] 主带，避免污染
// 历史 fft-mag 密钥的解码（虽然不同 provider 不会共用 key，但同档思路也求不冲突）。
// 两条而非一条：单半径的角度峰只能算 1D 旋转能量；两半径互相印证，假阳大幅降低。
var syncTplRadii = []int{50, 90}

type fftSyncProvider struct{}

func (fftSyncProvider) Name() string { return NameFFTSync }

func (fftSyncProvider) DefaultParams() Params {
	return Params{
		BlockW: syncN, BlockH: syncN,
		D1: int(syncStrength * 100),
		D2: syncRedundancy,
	}
}

// Embed = (RS 编码 → FFT 嵌 bit → 嵌同步标记 → 逆 FFT)
func (p fftSyncProvider) Embed(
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
	if len(bits) > syncBitCount {
		return nil, fmt.Errorf("fft-sync: payload too long (%d bits > %d)", len(bits), syncBitCount)
	}

	yChan, cb, cr, srcW, srcH := imageToYCbCrResized(src, syncN, syncN)
	F := fft2DReal(yChan, syncN, syncN)

	avgMag := averageMagnitude(F)
	bitStrength := syncStrength * avgMag / 1000
	if bitStrength <= 0 {
		bitStrength = 0.5
	}

	// 1) 嵌 bit
	rng := rand.New(rand.NewSource(key.Seed))
	positions := pickRingPositions(rng, syncN, syncRingMin, syncRingMax, syncBitCount*syncRedundancy)
	for i := 0; i < syncBitCount && i < len(bits); i++ {
		sign := -1.0
		if bits[i] == 1 {
			sign = 1.0
		}
		for r := 0; r < syncRedundancy; r++ {
			idx := positions[i*syncRedundancy+r]
			modulateMagnitudePair(F, syncN, idx.U, idx.V, sign*bitStrength)
		}
	}

	// 2) 嵌同步标记：固定位置 + 3× bit 幅度，提取时容易在噪声中拣出来。
	tplStrength := bitStrength * 3.0
	for _, idx := range syncTemplatePositions() {
		modulateMagnitudePair(F, syncN, idx.U, idx.V, tplStrength)
	}

	// 3) 逆 FFT + 复原
	yOut := ifft2DReal(F, syncN, syncN)
	return composeYCbCr(yOut, cb, cr, syncN, syncN, srcW, srcH), nil
}

// Extract = (FFT → 旋转搜索 → 位置反旋 → 投票 → RS 解码)
func (p fftSyncProvider) Extract(
	ctx context.Context,
	src image.Image,
	payloadCharLen int,
	key *model.WatermarkKey,
) (string, error) {
	if payloadCharLen <= 0 || payloadCharLen > 64 {
		return "", errors.New("fft-sync: payloadCharLen out of range (1-64)")
	}
	yChan, _, _, _, _ := imageToYCbCrResized(src, syncN, syncN)
	F := fft2DReal(yChan, syncN, syncN)

	// 1) 用同步标记搜索最可能的旋转量
	bestTheta := detectRotation(F)

	// 2) 用 seed 重放原始 bit 位置，并按 -bestTheta 旋转回去
	rng := rand.New(rand.NewSource(key.Seed))
	positions := pickRingPositions(rng, syncN, syncRingMin, syncRingMax, syncBitCount*syncRedundancy)
	rotated := rotateUVPositions(positions, syncN, -bestTheta)

	// 3) 投票
	ringAvg := ringAverage(F, syncN, syncRingMin, syncRingMax)
	bits := make([]byte, syncBitCount)
	for i := 0; i < syncBitCount; i++ {
		votes := 0
		for r := 0; r < syncRedundancy; r++ {
			idx := rotated[i*syncRedundancy+r]
			mag := magnitudeAt(F, syncN, idx.U, idx.V)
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
		return "", errors.New("fft-sync: bit stream too short")
	}
	data, err := ecc.Decode(rsBlock[:rsTotalBytes], rsParityBytes)
	if err != nil {
		data = rsBlock[:rsDataBytes] // 硬判决兜底；由调用方做合法性校验
	}
	out := hex.EncodeToString(data)
	if payloadCharLen <= len(out) {
		out = out[:payloadCharLen]
	}
	return out, nil
}

// syncTemplatePositions 返回同步模板的 16 个频率坐标（2 半径 × 8 角度）。
// 不依赖 seed —— 这是公开模板，任何持本 provider 的二进制都按相同位置嵌/读。
func syncTemplatePositions() []posUV {
	out := make([]posUV, 0, len(syncTplRadii)*syncTplAngles)
	for _, radius := range syncTplRadii {
		for k := 0; k < syncTplAngles; k++ {
			angle := 2.0 * math.Pi * float64(k) / float64(syncTplAngles)
			u := int(math.Round(float64(radius) * math.Cos(angle)))
			v := int(math.Round(float64(radius) * math.Sin(angle)))
			uu := (u + syncN) % syncN
			vv := (v + syncN) % syncN
			out = append(out, posUV{U: uu, V: vv})
		}
	}
	return out
}

// detectRotation 在 ±syncRotSearchHi 度内枚举旋转假设，找让同步标记能量总和
// 最大的 θ（弧度）。本质：旋转图像 θ 度 → 频谱也跟着旋转 θ → 模板峰位置移到 (角度+θ)。
//
// 步长 0.5° + 范围 ±15° = 60 次扫描 × 16 个采样位置；纯加法，<1ms。
func detectRotation(F []complex128) float64 {
	bestTheta := 0.0
	bestEnergy := math.Inf(-1)
	for thetaDeg := float64(-syncRotSearchHi); thetaDeg <= float64(syncRotSearchHi); thetaDeg += syncRotStepDeg {
		theta := thetaDeg * math.Pi / 180
		cosT, sinT := math.Cos(theta), math.Sin(theta)
		energy := 0.0
		for _, radius := range syncTplRadii {
			for k := 0; k < syncTplAngles; k++ {
				angle := 2.0 * math.Pi * float64(k) / float64(syncTplAngles)
				baseU := float64(radius) * math.Cos(angle)
				baseV := float64(radius) * math.Sin(angle)
				rotU := baseU*cosT - baseV*sinT
				rotV := baseU*sinT + baseV*cosT
				uu := (int(math.Round(rotU)) + syncN) % syncN
				vv := (int(math.Round(rotV)) + syncN) % syncN
				energy += magnitudeAt(F, syncN, uu, vv)
			}
		}
		if energy > bestEnergy {
			bestEnergy = energy
			bestTheta = theta
		}
	}
	return bestTheta
}

// rotateUVPositions 把所有 (u, v) 频率坐标在频谱平面内旋转 theta（弧度）。
//
// FFT 数组存的是 [0, N)，但频率索引在数学上是 (-N/2, N/2]；旋转必须在带符号坐标系下做，
// 旋完再映射回 [0, N) 的数组下标。
func rotateUVPositions(in []posUV, N int, theta float64) []posUV {
	out := make([]posUV, len(in))
	cosT, sinT := math.Cos(theta), math.Sin(theta)
	half := float64(N / 2)
	for i, p := range in {
		u, v := float64(p.U), float64(p.V)
		if u > half {
			u -= float64(N)
		}
		if v > half {
			v -= float64(N)
		}
		newU := u*cosT - v*sinT
		newV := u*sinT + v*cosT
		uu := (int(math.Round(newU)) + N) % N
		vv := (int(math.Round(newV)) + N) % N
		out[i] = posUV{U: uu, V: vv}
	}
	return out
}
