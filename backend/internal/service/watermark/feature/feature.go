// Package feature 用 ORB 特征描述子做"全局特征签名"，是另一条"指纹型"溯源链路。
//
// 设计取舍：
//   - ORB 特征点天然抗旋转 / 缩放 / 部分仿射变形（这是 ORB 本身的设计目标）
//   - 我们对每张图取 top-K=64 个最强特征点的 256-bit BRIEF 描述子，拼成签名
//   - 鉴定时同样取 top-K，逐对比汉明距离；多数对低于阈值 → 视为同一张图
//
// 为何只挑 64 个：
//   - 全部 ORB 特征点 (~500) 体积庞大，DB 存不动
//   - 64 个 × 32 byte = 2 KB，可以塞进 watermark_audits.extra JSON
//
// 仅 gocv 启用时可用；缺失时函数全部返回零值（service 层据此判断是否落库 / 鉴定）。
package feature

import "image"

// MaxKeypoints 单张图保留的 ORB 特征点数；越多签名越细，但 DB 越大、对比越慢。
const MaxKeypoints = 64

// DescriptorBytes ORB 描述子长度，固定 32（= 256 bit）。
const DescriptorBytes = 32

// SignatureView 一条特征签名：MaxKeypoints 个 32 byte 描述子拼接 + 各点的 (x_norm, y_norm) ∈ [0,1]。
//
// 落库时序列化为 hex；x_norm/y_norm 各保留 3 位小数。
type SignatureView struct {
	Descriptors []byte    // 长度 = K × 32
	XNorm       []float32 // 长度 = K
	YNorm       []float32 // 长度 = K
	Count       int       // K（可能小于 MaxKeypoints）
}

// Available 与 align.Available 同步：gocv 启用且 OpenCV 安装时返回 true。
func Available() bool { return availableImpl() }

// Compute 计算签名；不可用时返回 nil。
func Compute(img image.Image) *SignatureView { return computeImpl(img) }

// Compare 比较两组签名，返回匹配的特征点对数（0 ≤ matched ≤ min(K_a, K_b)）。
//
// 算法：a 的每个描述子在 b 中找最近邻汉明距离；min ≤ threshold 即算配对。
// threshold 推荐 64（256-bit 中允许 25% 翻转），常规变换都能容忍。
func Compare(a, b *SignatureView, threshold int) int {
	if a == nil || b == nil || a.Count == 0 || b.Count == 0 {
		return 0
	}
	if threshold <= 0 {
		threshold = 64
	}
	matched := 0
	for i := 0; i < a.Count; i++ {
		ad := a.Descriptors[i*DescriptorBytes : (i+1)*DescriptorBytes]
		best := 257
		for j := 0; j < b.Count; j++ {
			bd := b.Descriptors[j*DescriptorBytes : (j+1)*DescriptorBytes]
			d := hammingBytes(ad, bd)
			if d < best {
				best = d
			}
		}
		if best <= threshold {
			matched++
		}
	}
	return matched
}

func hammingBytes(a, b []byte) int {
	d := 0
	for i := 0; i < len(a) && i < len(b); i++ {
		v := a[i] ^ b[i]
		// popcount
		for v != 0 {
			d++
			v &= v - 1
		}
	}
	return d
}
