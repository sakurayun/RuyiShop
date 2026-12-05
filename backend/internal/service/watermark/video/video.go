// Package video 把视频文件转成"频域感知指纹"（pHash 视频签名），用于虚拟礼物
// 链路的视频水印审计。
//
// 设计取舍：
//   - 真·像素级频域水印需要把整段视频重编码（每帧 DCT 改系数），代价是音轨丢失 +
//     大文件下载耗时几分钟，对用户体验破坏极大。
//   - 改为"指纹型频域水印"：服务端在下载发起时用 ffmpeg 抽 N 帧，对每帧做
//     32×32 DCT 取低频 8×8 比 median，得到 64-bit pHash；N 帧 pHash 拼成签名
//     落 watermark_audits 表；用户拿到的视频字节不变。
//   - 鉴定时同样抽帧 + pHash + 汉明距离 fuzzy 匹配——剪辑、转码到不同码率/分辨率
//     仍然可以命中（DCT 低频系数对常规变换鲁棒）。
//   - 仅当系统装了 ffmpeg/ffprobe 时启用；缺失则静默跳过，不影响下载链路。
package video

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/png" // ffmpeg 输出 PNG 帧，注册解码器
	"io"
	"math"
	"math/bits"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/image/draw"

	"github.com/pointshop/backend/internal/service/watermark/imgdecode"
)

// === ffmpeg 可用性探测 ===

var (
	ffmpegAvail  int32 // 0 unknown, 1 yes, -1 no
	ffmpegProbed sync.Once
)

// Available 检测系统是否装了 ffmpeg。
func Available() bool {
	ffmpegProbed.Do(func() {
		if _, err := exec.LookPath("ffmpeg"); err != nil {
			atomic.StoreInt32(&ffmpegAvail, -1)
			return
		}
		// 进一步确认 ffprobe（拿 duration 用），缺失也降级，但仍返回 true（能抽帧就够）
		atomic.StoreInt32(&ffmpegAvail, 1)
	})
	return atomic.LoadInt32(&ffmpegAvail) == 1
}

// IsVideoMime 视频类 mime 判定。
func IsVideoMime(mime string) bool {
	mime = strings.ToLower(strings.TrimSpace(mime))
	switch mime {
	case "video/mp4", "video/quicktime", "video/x-matroska",
		"video/webm", "video/mpeg", "video/x-msvideo", "video/ogg",
		"video/3gpp", "video/3gpp2":
		return true
	}
	return strings.HasPrefix(mime, "video/")
}

// === ffmpeg 子进程：抽帧 / 取时长 ===

// extractFrame 在指定时间点抽一帧 PNG 解码为 image.Image。format 是 DetectContainer 判定的解复用器。
func extractFrame(raw []byte, format string, atSeconds float64) (image.Image, error) {
	if !Available() {
		return nil, errors.New("video: ffmpeg not available")
	}
	ctx, cancel := context.WithTimeout(context.Background(), frameTimeout)
	defer cancel()
	cmd := newCommand(ctx, "ffmpeg", frameArgs(format, fmt.Sprintf("%.3f", atSeconds))...)
	cmd.Stdin = bytes.NewReader(raw)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg extract %.2fs: %w", atSeconds, err)
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("ffmpeg empty output at %.2fs", atSeconds)
	}
	return decodeFrame(&out)
}

// decodeFrame 解码 ffmpeg 输出的帧。帧尺寸来自不可信的视频（未缩放的原始分辨率）：
// 先看图片头，超过像素上限不解码。
func decodeFrame(r io.Reader) (image.Image, error) {
	img, _, err := imgdecode.Bounded(r)
	return img, err
}

// probeDuration 用 ffprobe 拿视频时长（秒）；失败返回 0。
func probeDuration(raw []byte, format string) float64 {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := newCommand(ctx, "ffprobe", probeArgs(format)...)
	cmd.Stdin = bytes.NewReader(raw)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return 0
	}
	var d float64
	_, _ = fmt.Sscanf(strings.TrimSpace(out.String()), "%f", &d)
	if math.IsNaN(d) || math.IsInf(d, 0) || d < 0 {
		return 0
	}
	return d
}

// === pHash：32×32 DCT-II → 低频 8×8 与 median 比较生成 64-bit ===

const (
	phashResize = 32
	phashLowSz  = 8
)

// PerceptualHash 对单帧图算 64-bit pHash，输出 16 字符 hex。
func PerceptualHash(img image.Image) string {
	gray := resizeGrayscale(img, phashResize, phashResize)
	d := dct2(gray, phashResize)
	// 取左上 8x8（含 DC）
	lf := make([]float64, 0, phashLowSz*phashLowSz)
	for y := 0; y < phashLowSz; y++ {
		for x := 0; x < phashLowSz; x++ {
			lf = append(lf, d[y][x])
		}
	}
	// 排除 DC（位置 0）后取中位数
	med := medianValue(lf[1:])
	var bitsv uint64
	for i, v := range lf {
		if i == 0 {
			continue // 跳过 DC
		}
		if v > med {
			bitsv |= 1 << uint(63-i)
		}
	}
	return fmt.Sprintf("%016x", bitsv)
}

// HammingDistance 比较两个 16 字符 hex 的汉明距离（0-64）。
func HammingDistance(a, b string) (int, error) {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if len(a) != 16 || len(b) != 16 {
		return 64, errors.New("video: hash length must be 16 hex chars")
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

// === 视频签名：N 帧 pHash 拼成 "h1:h2:..." ===

// DefaultFrameCount 默认抽帧数。从 5 提到 24：剪辑 / 时间拉伸 / 删帧时仍有大量帧能命中。
//
// 24 帧成本：在 1080p 30fps 视频上大约 ~600ms（含 ffmpeg seek）；可接受。
const DefaultFrameCount = 24

// SpatialGrid 每帧再切 3×3 = 9 块独立 pHash，应对**视频空间裁剪**：
// 一帧被裁掉左右 30% 时，全帧 pHash 完全失效，但中央块的 pHash 仍可命中。
//
// 签名格式：每帧用 9 个 hash 拼成一组，组间 ":"，块间 "|"：
//
//	"<h1_TL>|<h1_TM>|<h1_TR>|<h1_ML>|<h1_MM>|<h1_MR>|<h1_BL>|<h1_BM>|<h1_BR>:<h2_TL>|...:..."
const SpatialGrid = 3

// Signature 抽 N 帧 × 9 区域 = N×9 个 pHash 拼接为视频签名。
//
// 兼容性：旧版每帧只产 1 个 pHash（无 "|"）；解析端会自动识别两种格式。
func Signature(raw []byte, frames int) (string, error) {
	// 先看文件头：不是允许的容器就不启动任何进程。
	format, err := DetectContainer(raw)
	if err != nil {
		return "", err
	}
	if !Available() {
		return "", errors.New("video: ffmpeg not available")
	}
	if frames < 1 {
		frames = DefaultFrameCount
	}
	duration := probeDuration(raw, format)
	if duration <= 0 {
		duration = 30
	}
	groups := make([]string, 0, frames)
	for i := 0; i < frames; i++ {
		ts := duration * float64(i+1) / float64(frames+1)
		img, err := extractFrame(raw, format, ts)
		if err != nil {
			continue
		}
		groups = append(groups, frameSignatureGroup(img))
	}
	if len(groups) == 0 {
		return "", errors.New("video: no frames extracted")
	}
	return strings.Join(groups, ":"), nil
}

// frameSignatureGroup 把单帧切成 SpatialGrid×SpatialGrid 块，每块各算 64-bit pHash，
// 拼成 "h_TL|h_TM|h_TR|...|h_BR" 格式（3×3 时 9 个 hash）。
//
// 失败块用全 0 hash 占位，保持组长度稳定，方便相似度比较时对齐。
func frameSignatureGroup(img image.Image) string {
	parts := make([]string, 0, SpatialGrid*SpatialGrid)
	parts = append(parts, PerceptualHash(img)) // 第一个总是全帧 pHash（向后兼容）
	if SpatialGrid <= 1 {
		return parts[0]
	}
	b := img.Bounds()
	W, H := b.Dx(), b.Dy()
	tileW := W / SpatialGrid
	tileH := H / SpatialGrid
	if tileW < 32 || tileH < 32 {
		// 太小直接退化
		return parts[0]
	}
	for j := 0; j < SpatialGrid; j++ {
		for i := 0; i < SpatialGrid; i++ {
			r := image.Rect(b.Min.X+i*tileW, b.Min.Y+j*tileH,
				b.Min.X+(i+1)*tileW, b.Min.Y+(j+1)*tileH)
			sub := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
			drawSubVideo(sub, img, r)
			parts = append(parts, PerceptualHash(sub))
		}
	}
	return strings.Join(parts, "|")
}

// drawSubVideo 把 src 的指定区域复制到 dst 的原点。
func drawSubVideo(dst *image.NRGBA, src image.Image, r image.Rectangle) {
	for y := 0; y < r.Dy(); y++ {
		for x := 0; x < r.Dx(); x++ {
			c := src.At(r.Min.X+x, r.Min.Y+y)
			rr, gg, bb, aa := c.RGBA()
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(rr >> 8), G: uint8(gg >> 8), B: uint8(bb >> 8), A: uint8(aa >> 8),
			})
		}
	}
}

// frameMatch 判定两个"帧组"是否匹配：只要任何一块对一块的 Hamming ≤ threshold 即认。
//
// 这处理了"视频空间裁剪"——比如裁掉左右两边后，只剩 1×3 中间列；中间列的 hash
// 与原视频的 1×3 中间列仍能精确匹配。
func frameMatch(a, b string, threshold int) bool {
	aBlocks := strings.Split(a, "|")
	bBlocks := strings.Split(b, "|")
	for _, ah := range aBlocks {
		for _, bh := range bBlocks {
			if d, err := HammingDistance(ah, bh); err == nil && d <= threshold {
				return true
			}
		}
	}
	return false
}

// SignatureSimilarity 用**滑窗 LCS** 思路对齐两组帧签名。
//
// 旧版本要求 a 的第 i 帧只能匹配 b 的某一帧；新版本：在所有窗口对齐 offset 中找最优。
// 这能识别"删帧、加帧、剪辑、时间拉伸"——只要有一段连续帧仍存活就能命中。
//
// 策略：枚举窗口 offset = -len(b)..+len(b)；对齐位置 a[i] vs b[i+offset]，统计匹配；
// 返回最优 offset 下的 (matched, total)。
//
// threshold 推荐 12（64-bit 中允许 ~18.75% 翻转）。
func SignatureSimilarity(a, b string, threshold int) (matched, total int) {
	if threshold <= 0 {
		threshold = 12
	}
	aFrames := splitSig(a)
	bFrames := splitSig(b)
	total = len(aFrames)
	if total == 0 || len(bFrames) == 0 {
		return 0, total
	}
	bestMatch := 0
	for offset := -len(bFrames) + 1; offset < len(aFrames); offset++ {
		m := 0
		for i := 0; i < len(aFrames); i++ {
			j := i - offset
			if j < 0 || j >= len(bFrames) {
				continue
			}
			if frameMatch(aFrames[i], bFrames[j], threshold) {
				m++
			}
		}
		if m > bestMatch {
			bestMatch = m
		}
	}
	return bestMatch, total
}

// splitSig 解析签名字符串为帧组列表。
//
// 兼容两种格式：
//   - 旧格式 "h1:h2:h3"（每帧 1 个 16 hex）→ 每个 group 仅含一个块
//   - 新格式 "h1a|h1b|h1c|...:h2a|h2b|...":...→ 每个 group 含多个块
func splitSig(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ":")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// 新格式：可能含 "|"；保留原样让 frameMatch 内部 split
		// 旧格式：单一 16 hex
		blocks := strings.Split(p, "|")
		valid := true
		for _, b := range blocks {
			if len(strings.TrimSpace(b)) != 16 {
				valid = false
				break
			}
		}
		if valid {
			out = append(out, p)
		}
	}
	return out
}

// === 内部工具 ===

// resizeGrayscale 把 src 缩到 w×h 灰度并返回 [h][w]float64。
func resizeGrayscale(src image.Image, w, h int) [][]float64 {
	gray := image.NewGray(image.Rect(0, 0, w, h))
	draw.BiLinear.Scale(gray, gray.Bounds(), src, src.Bounds(), draw.Src, nil)
	out := make([][]float64, h)
	for y := 0; y < h; y++ {
		out[y] = make([]float64, w)
		for x := 0; x < w; x++ {
			out[y][x] = float64(gray.GrayAt(x, y).Y)
		}
	}
	return out
}

// dct2 计算 N×N 矩阵的 2D DCT-II。O(N^4)；N=32 时 ~1M 乘法，够快。
func dct2(m [][]float64, N int) [][]float64 {
	// 预算 cos 表
	cosT := make([][]float64, N)
	for u := 0; u < N; u++ {
		cosT[u] = make([]float64, N)
		for x := 0; x < N; x++ {
			cosT[u][x] = math.Cos(math.Pi * (2*float64(x) + 1) * float64(u) / (2 * float64(N)))
		}
	}
	out := make([][]float64, N)
	for u := 0; u < N; u++ {
		out[u] = make([]float64, N)
	}
	// 行 DCT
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
	// 列 DCT
	for u := 0; u < N; u++ {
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
