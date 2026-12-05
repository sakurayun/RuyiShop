// Package regional 把图像按 N×N 网格切成区域，每个区域算 64-bit pHash 拼成签名。
//
// 这是"指纹型"溯源（不嵌入水印），专治**截图+拼接 / 局部重组**攻击：
//   - 用户截图截取一半 + 拼接别人的图：保留区域的 pHash 仍与数据库里某次下载吻合
//   - 拼接进来的陌生区域不会匹配任何用户，自然识别为"伪造"
//   - 留 ≥ 25% 原始区域（≥ 4/16 cell）即可命中
//
// 与频域盲水印互补：盲水印改像素需要解码，碎片化攻击下解码概率骤降；
// regional pHash 是"识别 + 指认伪造区"两不误的兜底。
package regional

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"math/bits"
	"sort"
	"strings"

	"golang.org/x/image/draw"
)

// DefaultGridN 4×4 = 16 区域；用于小图（短边 < 256px）。
const DefaultGridN = 4

// DenseGridN 8×8 = 64 区域；每区域 ≥ 32px，最小可识别面积降到约 1/64 ≈ 1.5%。
//
// 推荐用于短边 ≥ 256px 的图。Embed 端通过 SignatureAuto 自动选用。
const DenseGridN = 8

const phashResize = 32

// Signature 切 N×N 网格，每格算 64-bit pHash，拼成 "h_00|h_01|...|h_NN" 格式。
//
// 顺序是行优先：左上 → 右上 → 第二行左 → ...→ 右下；下标 r*N + c。
func Signature(img image.Image, gridN int) (string, error) {
	if gridN < 2 {
		gridN = DefaultGridN
	}
	if gridN > 8 {
		gridN = 8
	}
	b := img.Bounds()
	W, H := b.Dx(), b.Dy()
	if W < gridN*32 || H < gridN*32 {
		// 太小没意义：每格 < 32px 就别玩了
		return "", errors.New("regional: image too small for grid")
	}
	tileW := W / gridN
	tileH := H / gridN
	parts := make([]string, 0, gridN*gridN)
	for r := 0; r < gridN; r++ {
		for c := 0; c < gridN; c++ {
			rect := image.Rect(b.Min.X+c*tileW, b.Min.Y+r*tileH,
				b.Min.X+(c+1)*tileW, b.Min.Y+(r+1)*tileH)
			parts = append(parts, perceptualHash(img, rect))
		}
	}
	return strings.Join(parts, "|"), nil
}

// SignatureAuto 自动选最大可行网格：优先 8×8（密度最高），不够大再退到 4×4。
//
// 返回 (sig, gridN, err)。两档都不行（图太小）才返回错误。
func SignatureAuto(img image.Image) (string, int, error) {
	if sig, err := Signature(img, DenseGridN); err == nil {
		return sig, DenseGridN, nil
	}
	if sig, err := Signature(img, DefaultGridN); err == nil {
		return sig, DefaultGridN, nil
	}
	return "", 0, errors.New("regional: image too small for any grid")
}

// SignatureGridN 解析签名字符串得出网格大小（√cell 数）；返回 0 表示无效。
//
// 用于 verify 阶段：先看 audit row 里的 sig 是几格的，再用同样的网格算 stolen 的签名匹配。
func SignatureGridN(sig string) int {
	hashes := splitSig(sig)
	if len(hashes) == 0 {
		return 0
	}
	n := int(math.Round(math.Sqrt(float64(len(hashes)))))
	if n*n != len(hashes) {
		return 0
	}
	return n
}

// CompareResult 区域级匹配结果。
type CompareResult struct {
	GridN       int     // 网格大小（同 a 与 b 的网格）
	Matched     int     // 匹配格子数
	Total       int     // 总格子数（= GridN*GridN）
	MatchPct    int     // matched/total 百分比
	MatchMask   []bool  // 长度 = Total；true 表示该格匹配
	HammingMin  int     // 所有格子最小汉明距离
	HammingMean float64 // 所有格子平均汉明距离
}

// Compare 比较两条签名，返回逐格匹配结果。
//
// threshold 推荐 14（64-bit 中允许 ~22% 翻转）；JPEG/PNG 重压缩后这一档命中率最稳。
//
// 当 a / b 网格不一致时返回 GridN=0 的空结果。
func Compare(a, b string, threshold int) CompareResult {
	if threshold <= 0 {
		threshold = 14
	}
	aHashes := splitSig(a)
	bHashes := splitSig(b)
	if len(aHashes) == 0 || len(aHashes) != len(bHashes) {
		return CompareResult{}
	}
	gridN := int(math.Round(math.Sqrt(float64(len(aHashes)))))
	if gridN*gridN != len(aHashes) {
		return CompareResult{}
	}
	mask := make([]bool, len(aHashes))
	matched := 0
	totalHam := 0
	minHam := 65
	for i := range aHashes {
		d, err := hammingDistance(aHashes[i], bHashes[i])
		if err != nil {
			continue
		}
		totalHam += d
		if d < minHam {
			minHam = d
		}
		if d <= threshold {
			mask[i] = true
			matched++
		}
	}
	pct := matched * 100 / len(aHashes)
	return CompareResult{
		GridN:       gridN,
		Matched:     matched,
		Total:       len(aHashes),
		MatchPct:    pct,
		MatchMask:   mask,
		HammingMin:  minHam,
		HammingMean: float64(totalHam) / float64(len(aHashes)),
	}
}

// CompareWithRotation 在 4 种朝向（0° / +90° / 180° / -90°）下分别比对签名 a，
// 取匹配率最高的一种返回。（"a" 是 stolen 的签名，"b" 是 DB 中存的原始签名。）
//
// 这个挂钩是为了配合 Verify 的翻转穷举：当 stolen 是被翻转/旋转的，
// 单纯按位置比较会全错；按朝向旋转再比对就能命中。
func CompareWithRotation(a, b string, threshold int) (best CompareResult, rotation int) {
	rotations := []int{0, 90, 180, 270}
	for _, rot := range rotations {
		aRot := rotateSignature(a, rot)
		r := Compare(aRot, b, threshold)
		if r.MatchPct > best.MatchPct {
			best = r
			rotation = rot
		}
	}
	return
}

// rotateSignature 把签名按指定角度旋转重排（仅支持 0/90/180/270）。
func rotateSignature(s string, deg int) string {
	hashes := splitSig(s)
	if len(hashes) == 0 {
		return s
	}
	n := int(math.Round(math.Sqrt(float64(len(hashes)))))
	if n*n != len(hashes) {
		return s
	}
	out := make([]string, len(hashes))
	for r := 0; r < n; r++ {
		for c := 0; c < n; c++ {
			var nr, nc int
			switch deg {
			case 90:
				nr, nc = c, n-1-r
			case 180:
				nr, nc = n-1-r, n-1-c
			case 270:
				nr, nc = n-1-c, r
			default:
				nr, nc = r, c
			}
			out[nr*n+nc] = hashes[r*n+c]
		}
	}
	return strings.Join(out, "|")
}

// === 内部工具 ===

func splitSig(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(strings.TrimSpace(p)) == 16 {
			out = append(out, strings.TrimSpace(p))
		}
	}
	return out
}

func hammingDistance(a, b string) (int, error) {
	if len(a) != 16 || len(b) != 16 {
		return 64, errors.New("hash length must be 16 hex")
	}
	var av, bv uint64
	if _, err := fmt.Sscanf(a, "%016x", &av); err != nil {
		return 64, err
	}
	if _, err := fmt.Sscanf(b, "%016x", &bv); err != nil {
		return 64, err
	}
	return bits.OnesCount64(av ^ bv), nil
}

// perceptualHash 对 src 的 rect 区域算 32×32 DCT-II pHash，输出 16 字符 hex（64-bit）。
func perceptualHash(src image.Image, rect image.Rectangle) string {
	gray := image.NewGray(image.Rect(0, 0, phashResize, phashResize))
	subSrc := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	for y := 0; y < rect.Dy(); y++ {
		for x := 0; x < rect.Dx(); x++ {
			c := src.At(rect.Min.X+x, rect.Min.Y+y)
			r, g, b, _ := c.RGBA()
			subSrc.SetNRGBA(x, y, color.NRGBA{
				R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255,
			})
		}
	}
	draw.BiLinear.Scale(gray, gray.Bounds(), subSrc, subSrc.Bounds(), draw.Src, nil)
	matrix := make([][]float64, phashResize)
	for y := 0; y < phashResize; y++ {
		matrix[y] = make([]float64, phashResize)
		for x := 0; x < phashResize; x++ {
			matrix[y][x] = float64(gray.GrayAt(x, y).Y)
		}
	}
	d := dct2(matrix, phashResize)
	const T = 8
	lf := make([]float64, 0, T*T)
	for y := 0; y < T; y++ {
		for x := 0; x < T; x++ {
			lf = append(lf, d[y][x])
		}
	}
	med := medianValue(lf[1:])
	var bitsv uint64
	for i, v := range lf {
		if i == 0 {
			continue
		}
		if v > med {
			bitsv |= 1 << uint(63-i)
		}
	}
	return fmt.Sprintf("%016x", bitsv)
}

func dct2(m [][]float64, N int) [][]float64 {
	cosT := make([][]float64, N)
	for u := 0; u < N; u++ {
		cosT[u] = make([]float64, N)
		for x := 0; x < N; x++ {
			cosT[u][x] = math.Cos(math.Pi * (2*float64(x) + 1) * float64(u) / (2 * float64(N)))
		}
	}
	row := make([][]float64, N)
	for x := 0; x < N; x++ {
		row[x] = make([]float64, N)
		for v := 0; v < N; v++ {
			s := 0.0
			for y := 0; y < N; y++ {
				s += m[x][y] * cosT[v][y]
			}
			row[x][v] = s
		}
	}
	out := make([][]float64, N)
	for u := 0; u < N; u++ {
		out[u] = make([]float64, N)
		for v := 0; v < N; v++ {
			s := 0.0
			for x := 0; x < N; x++ {
				s += row[x][v] * cosT[u][x]
			}
			cu := 1.0
			if u == 0 {
				cu = 1.0 / math.Sqrt2
			}
			cv := 1.0
			if v == 0 {
				cv = 1.0 / math.Sqrt2
			}
			out[u][v] = 0.25 * cu * cv * s
		}
	}
	return out
}

func medianValue(a []float64) float64 {
	if len(a) == 0 {
		return 0
	}
	cp := append([]float64{}, a...)
	sort.Float64s(cp)
	return cp[len(cp)/2]
}
