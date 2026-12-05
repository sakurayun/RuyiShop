//go:build gocv

package align

import (
	"fmt"
	"image"
	"strings"

	"gocv.io/x/gocv"
)

// 调参：所有阈值都是经验值，可在后续根据 case 调整或外置。
const (
	loweRatio = 0.75 // Lowe 比率：0.7~0.8 之间，越严格匹配越少
	// 少于这么多 match 拒绝估计 homography。RANSAC 估单应矩阵理论下限 4 点，
	// 留 2× 余量 = 8；旧版 12 在网页截图（文本/UI 内容）下经常打不到。
	minGoodMatches     = 8
	ransacReprojThresh = 5.0 // RANSAC 内点阈值（像素）
	ransacMaxIters     = 2000
	ransacConfidence   = 0.995

	// ORB 参数：默认特征数从 500 提到 2000，在缩到 300px 的缩略图上仍能找到足够匹配。
	orbNFeatures = 2000

	// SIFT 参数：nFeatures=0 = 不限。SIFT 自身有完整的尺度空间金字塔 + DoG 极值，
	// 对网页截图（文本/UI/反锯齿）这类"渲染合成内容"的描述子稳定性远好于 ORB。
	// 我们走 fallback 而非默认 SIFT：ORB 在自然图片上又快又准，没坏处。
	siftNFeatures = 0

	// CLAHE 对比度自适应直方图均衡：网页截图常见"白底黑字 + 局部高亮 banner / 阴影"，
	// 全图直方图压在两端，特征点描述子被光照覆盖。CLAHE 按 tile 局部均衡，把
	// 文本与图形元素重新拉到中等对比度，所有 detector 的描述子稳定性都涨一截。
	claheClipLimit  = 2.0
	claheTileGridSz = 8 // tile = 8×8 子块

	// alignWorkMaxSide：特征检测 / 匹配前先把两张图各自缩放到长边 ≤ 此值。
	// ORB+BFMatcher 在 4K 原图上 ~3-8s，缩到 1024 ~0.4-0.8s，命中率几乎无差异
	// （ORB / SIFT 自身都有金字塔多尺度，缩小后仍能稳定捕捉到结构关键点）。
	// 最终 RANSAC 估出的 H 会按下采样比例还原到全尺寸坐标系，warp 仍在全尺寸上做。
	alignWorkMaxSide = 1024
)

// Available 反映当前二进制是否启用了 OpenCV 对齐。
func Available() bool { return true }

// Align 用 ORB+RANSAC 把 stolen 图反向变换到 original 图的坐标系。
//
// 返回的 image.Image 尺寸 = original.Bounds().Dx() × original.Bounds().Dy()，
// 这样上层 watermark_zero.Extract 就能在原图块网格上重新解码。
func Align(original, stolen image.Image) (image.Image, error) {
	if original == nil || stolen == nil {
		return nil, fmt.Errorf("watermark/align: nil image")
	}

	origMat, err := gocv.ImageToMatRGB(original)
	if err != nil {
		return nil, fmt.Errorf("watermark/align: original to mat: %w", err)
	}
	defer origMat.Close()

	stolenMat, err := gocv.ImageToMatRGB(stolen)
	if err != nil {
		return nil, fmt.Errorf("watermark/align: stolen to mat: %w", err)
	}
	defer stolenMat.Close()

	origGrayFull := gocv.NewMat()
	defer origGrayFull.Close()
	stolenGrayFull := gocv.NewMat()
	defer stolenGrayFull.Close()
	gocv.CvtColor(origMat, &origGrayFull, gocv.ColorBGRToGray)
	gocv.CvtColor(stolenMat, &stolenGrayFull, gocv.ColorBGRToGray)

	// 降采样到工作尺寸：ORB / 匹配 / RANSAC 都跑在小图上，最后把 H 还原到全尺寸坐标系。
	// origScale / stolenScale ∈ (0, 1]，表示 small = full × scale。
	origGray, origScale := downscaleGray(origGrayFull, alignWorkMaxSide)
	defer origGray.Close()
	stolenGray, stolenScale := downscaleGray(stolenGrayFull, alignWorkMaxSide)
	defer stolenGray.Close()

	// 特征检测 fallback 网格：(预处理 variant) × (detector)
	//
	// Variant 维度：
	//   raw   —— 原灰度，自然图片首选；
	//   clahe —— 局部对比度均衡后的灰度，针对网页截图 / 低对比 UI / 白底黑字。
	// Detector 维度（按"成本递增 × 鲁棒性递增"排序）：
	//   orb   —— ~50-150ms，自然图片首选；
	//   akaze —— ~150-300ms，非线性尺度空间 + MLDB 二值描述子，对模糊/低纹理稳；
	//   sift  —— ~300-500ms，DoG + 梯度方向直方图，对文本/UI/反锯齿最稳。
	//
	// 总共 2×3=6 组合，**遇到任一组合 good ≥ minGoodMatches 立即停止**——
	// 99% 的请求在 raw+orb 就退出；只有真"难"的截图才往后走。
	origCLAHE := applyCLAHE(origGray)
	defer origCLAHE.Close()
	stolenCLAHE := applyCLAHE(stolenGray)
	defer stolenCLAHE.Close()

	type variant struct {
		name         string
		orig, stolen gocv.Mat
	}
	type detector struct {
		name string
		fn   func(orig, stolen gocv.Mat) ([]gocv.Point2f, []gocv.Point2f, matchStats)
	}
	variants := []variant{
		{"raw", origGray, stolenGray},
		{"clahe", origCLAHE, stolenCLAHE},
	}
	detectors := []detector{
		{"orb", detectAndMatchORB},
		{"akaze", detectAndMatchAKAZE},
		{"sift", detectAndMatchSIFT},
	}

	var (
		srcPts, dstPts []gocv.Point2f
		usedTag        string
		attempts       []string
	)
search:
	for _, v := range variants {
		for _, d := range detectors {
			s, ds, st := d.fn(v.orig, v.stolen)
			attempts = append(attempts, fmt.Sprintf("%s+%s=%s", v.name, d.name, st))
			if len(s) >= minGoodMatches {
				srcPts, dstPts = s, ds
				usedTag = v.name + "+" + d.name
				break search
			}
		}
	}
	if len(srcPts) < minGoodMatches {
		return nil, fmt.Errorf("%w: %s", ErrTooFewMatches, strings.Join(attempts, "; "))
	}
	_ = usedTag // 留作未来日志/metrics 用

	srcVec := gocv.NewPoint2fVectorFromPoints(srcPts)
	defer srcVec.Close()
	dstVec := gocv.NewPoint2fVectorFromPoints(dstPts)
	defer dstVec.Close()

	srcMat := gocv.NewMatFromPoint2fVector(srcVec, true)
	defer srcMat.Close()
	dstMat := gocv.NewMatFromPoint2fVector(dstVec, true)
	defer dstMat.Close()

	mask := gocv.NewMat()
	defer mask.Close()
	H := gocv.FindHomography(srcMat, dstMat, gocv.HomographyMethodRANSAC, ransacReprojThresh, &mask, ransacMaxIters, ransacConfidence)
	defer H.Close()
	if H.Empty() || H.Cols() != 3 || H.Rows() != 3 {
		return nil, fmt.Errorf("watermark/align: findHomography failed")
	}

	// 把小图坐标系下估出的 H 还原到全尺寸坐标系：H_full = D_o^-1 · H_small · D_s。
	// D_o = diag(origScale, origScale, 1)，D_s 同理（stolen 侧）。
	// 推导：origSmall = D_o · origFull，origSmall = H_small · stolenSmall = H_small · D_s · stolenFull
	//      → origFull = D_o^-1 · H_small · D_s · stolenFull
	useH := H
	var HFull gocv.Mat
	if origScale < 1.0 || stolenScale < 1.0 {
		HFull = rescaleHomography(H, origScale, stolenScale)
		defer HFull.Close()
		useH = HFull
	}

	// warpPerspective 输出尺寸 = original 尺寸（关键，让 watermark_zero 块网格对齐）。
	// 仍跑在全尺寸彩色 stolenMat 上，保证 watermark 高频分量不被二次重采样污染。
	warped := gocv.NewMat()
	defer warped.Close()
	if err := gocv.WarpPerspective(stolenMat, &warped, useH, image.Pt(origMat.Cols(), origMat.Rows())); err != nil {
		return nil, fmt.Errorf("watermark/align: warpPerspective: %w", err)
	}

	out, err := warped.ToImage()
	if err != nil {
		return nil, fmt.Errorf("watermark/align: mat to image: %w", err)
	}
	return out, nil
}

// matchStats 用于错误消息里报告 detector 的"为什么不够":
//
//	kpO/kpS 两侧关键点数，good 是 Lowe ratio 过滤后剩余对。
type matchStats struct {
	kpO, kpS, good int
}

func (m matchStats) String() string {
	return fmt.Sprintf("kpO=%d kpS=%d good=%d", m.kpO, m.kpS, m.good)
}

// detectAndMatchORB：ORB（二值描述子，Hamming 距离）。
func detectAndMatchORB(origGray, stolenGray gocv.Mat) ([]gocv.Point2f, []gocv.Point2f, matchStats) {
	orb := gocv.NewORBWithParams(
		orbNFeatures,
		1.2,                     // scaleFactor
		8,                       // nLevels
		31,                      // edgeThreshold
		0,                       // firstLevel
		2,                       // WTAK
		gocv.ORBScoreTypeHarris, // scoreType
		31,                      // patchSize
		20,                      // fastThreshold
	)
	defer orb.Close()
	return detectAndMatchWith(origGray, stolenGray, orb.DetectAndCompute, gocv.NormHamming)
}

// detectAndMatchSIFT：SIFT（浮点描述子，L2 距离）。
// gocv.NewSIFT 在底层调 cv::SIFT::create()，要求 OpenCV ≥ 4.4 并把 SIFT 编进主仓库。
// 我们 release.yml 的 cmake 默认就编了 features2d，SIFT 随之可用。
func detectAndMatchSIFT(origGray, stolenGray gocv.Mat) ([]gocv.Point2f, []gocv.Point2f, matchStats) {
	sift := gocv.NewSIFT()
	defer sift.Close()
	return detectAndMatchWith(origGray, stolenGray, sift.DetectAndCompute, gocv.NormL2)
}

// detectAndMatchAKAZE：AKAZE（默认 MLDB 二值描述子，Hamming 距离）。
// 非线性扩散尺度空间 + 局部二值模式，对模糊、噪声、低纹理（大色块、纯色 UI）的鲁棒性
// 介于 ORB 与 SIFT 之间，但速度比 SIFT 快一倍。OpenCV 主仓库自带（features2d）。
func detectAndMatchAKAZE(origGray, stolenGray gocv.Mat) ([]gocv.Point2f, []gocv.Point2f, matchStats) {
	akaze := gocv.NewAKAZE()
	defer akaze.Close()
	return detectAndMatchWith(origGray, stolenGray, akaze.DetectAndCompute, gocv.NormHamming)
}

// applyCLAHE 对灰度图做对比度自适应直方图均衡（Contrast Limited Adaptive Histogram Equalization）。
// 与全图直方图均衡相比，CLAHE 按 tile 局部做并限制对比度增益，避免噪声放大与块边界。
// 对网页截图这种"前景文字 + 背景大色块"的内容，能显著提升所有 detector 的命中率。
func applyCLAHE(gray gocv.Mat) gocv.Mat {
	clahe := gocv.NewCLAHEWithParams(claheClipLimit, image.Pt(claheTileGridSz, claheTileGridSz))
	defer clahe.Close()
	out := gocv.NewMat()
	clahe.Apply(gray, &out)
	return out
}

// detectAndMatchWith 把"检测+描述+BF 匹配+Lowe ratio"模板化，参数只剩 detect 函数与距离范数。
// detect 形参类型与 ORB / SIFT 的 DetectAndCompute 方法签名一致：(img, mask) -> (kps, desc Mat).
func detectAndMatchWith(
	origGray, stolenGray gocv.Mat,
	detect func(src gocv.Mat, mask gocv.Mat) ([]gocv.KeyPoint, gocv.Mat),
	norm gocv.NormType,
) ([]gocv.Point2f, []gocv.Point2f, matchStats) {
	emptyMask := gocv.NewMat()
	defer emptyMask.Close()

	kpOrig, descOrig := detect(origGray, emptyMask)
	defer descOrig.Close()
	kpStolen, descStolen := detect(stolenGray, emptyMask)
	defer descStolen.Close()

	stats := matchStats{kpO: len(kpOrig), kpS: len(kpStolen)}
	if len(kpOrig) < minGoodMatches || len(kpStolen) < minGoodMatches {
		return nil, nil, stats
	}
	if descOrig.Empty() || descStolen.Empty() {
		return nil, nil, stats
	}

	// BF + KNN(2) + Lowe ratio：query=stolen, train=original。
	bf := gocv.NewBFMatcherWithParams(norm, false)
	defer bf.Close()
	matches := bf.KnnMatch(descStolen, descOrig, 2)

	srcPts := make([]gocv.Point2f, 0, len(matches)) // stolen 侧
	dstPts := make([]gocv.Point2f, 0, len(matches)) // original 侧
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		if m[0].Distance < loweRatio*m[1].Distance {
			srcKP := kpStolen[m[0].QueryIdx]
			dstKP := kpOrig[m[0].TrainIdx]
			srcPts = append(srcPts, gocv.NewPoint2f(float32(srcKP.X), float32(srcKP.Y)))
			dstPts = append(dstPts, gocv.NewPoint2f(float32(dstKP.X), float32(dstKP.Y)))
		}
	}
	stats.good = len(srcPts)
	return srcPts, dstPts, stats
}

// downscaleGray 把灰度 Mat 按长边缩到 ≤ maxSide，返回缩放后的 Mat 与缩放比例 scale ∈ (0,1]。
// 调用方需要 Close() 返回的 Mat（即便没缩放也是新分配的 Clone，保持所有权一致）。
func downscaleGray(src gocv.Mat, maxSide int) (gocv.Mat, float64) {
	w, h := src.Cols(), src.Rows()
	longest := w
	if h > longest {
		longest = h
	}
	if longest <= maxSide || maxSide <= 0 {
		// 不需要缩放，Clone 一份保持调用方 Close 语义对称。
		return src.Clone(), 1.0
	}
	scale := float64(maxSide) / float64(longest)
	newW := int(float64(w) * scale)
	newH := int(float64(h) * scale)
	if newW < 1 {
		newW = 1
	}
	if newH < 1 {
		newH = 1
	}
	dst := gocv.NewMat()
	gocv.Resize(src, &dst, image.Pt(newW, newH), 0, 0, gocv.InterpolationLinear)
	return dst, scale
}

// rescaleHomography 把"小图 → 小图"的 H 还原成"全尺寸 stolen → 全尺寸 original"。
//
// 数学：D_o^-1 · H · D_s，其中 D = diag(scale, scale, 1)。
// 实现上等价于：H[i][j] *= s_src(j) / s_dst(i)，s(2)=1。
func rescaleHomography(H gocv.Mat, origScale, stolenScale float64) gocv.Mat {
	out := gocv.NewMatWithSize(3, 3, gocv.MatTypeCV64F)
	for r := 0; r < 3; r++ {
		for c := 0; c < 3; c++ {
			v := H.GetDoubleAt(r, c)
			if c < 2 {
				v *= stolenScale
			}
			if r < 2 {
				v /= origScale
			}
			out.SetDoubleAt(r, c, v)
		}
	}
	return out
}
