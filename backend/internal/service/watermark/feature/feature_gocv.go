//go:build gocv

package feature

import (
	"image"
	"image/color"
	"sort"
	"unsafe"

	"gocv.io/x/gocv"
)

func availableImpl() bool { return true }

// computeImpl 用 gocv ORB 提取最多 MaxKeypoints 个特征点的描述子。
//
// 步骤：
//  1. image.Image → gocv.Mat (BGR)
//  2. 转灰度
//  3. ORB.DetectAndCompute → keypoints + descriptors
//  4. 按 response 排序取前 K，写入 SignatureView
//  5. 关闭所有 Mat 资源
func computeImpl(img image.Image) *SignatureView {
	if img == nil {
		return nil
	}
	mat, err := imageToMat(img)
	if err != nil || mat.Empty() {
		return nil
	}
	defer mat.Close()

	gray := gocv.NewMat()
	defer gray.Close()
	gocv.CvtColor(mat, &gray, gocv.ColorBGRToGray)

	orb := gocv.NewORBWithParams(500, 1.2, 8, 31, 0, 2, gocv.ORBScoreTypeHarris, 31, 20)
	defer orb.Close()

	mask := gocv.NewMat()
	defer mask.Close()
	keypoints, desc := orb.DetectAndCompute(gray, mask)
	defer desc.Close()

	if len(keypoints) == 0 || desc.Empty() {
		return nil
	}

	// 按 response 降序，取前 MaxKeypoints
	type idxResp struct {
		i    int
		resp float32
	}
	idxs := make([]idxResp, len(keypoints))
	for i, kp := range keypoints {
		idxs[i] = idxResp{i: i, resp: float32(kp.Response)}
	}
	sort.Slice(idxs, func(a, b int) bool { return idxs[a].resp > idxs[b].resp })
	if len(idxs) > MaxKeypoints {
		idxs = idxs[:MaxKeypoints]
	}

	W := float32(gray.Cols())
	H := float32(gray.Rows())
	if W <= 0 || H <= 0 {
		return nil
	}

	sig := &SignatureView{
		Descriptors: make([]byte, len(idxs)*DescriptorBytes),
		XNorm:       make([]float32, len(idxs)),
		YNorm:       make([]float32, len(idxs)),
		Count:       len(idxs),
	}

	descBytes, err := desc.DataPtrUint8()
	if err != nil {
		return nil
	}
	rowSize := desc.Cols()
	if rowSize < DescriptorBytes {
		return nil
	}
	for k, ix := range idxs {
		row := ix.i
		offset := row * rowSize
		if offset+DescriptorBytes > len(descBytes) {
			continue
		}
		copy(sig.Descriptors[k*DescriptorBytes:(k+1)*DescriptorBytes],
			descBytes[offset:offset+DescriptorBytes])
		kp := keypoints[ix.i]
		sig.XNorm[k] = float32(kp.X) / W
		sig.YNorm[k] = float32(kp.Y) / H
	}
	return sig
}

// imageToMat 把 image.Image 转 BGR Mat。最简通路：先到 RGBA，再 swap channels。
func imageToMat(img image.Image) (gocv.Mat, error) {
	b := img.Bounds()
	W, H := b.Dx(), b.Dy()
	rgba := image.NewRGBA(image.Rect(0, 0, W, H))
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			r, g, bb, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			rgba.SetRGBA(x, y, color.RGBA{
				R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(bb >> 8), A: uint8(a >> 8),
			})
		}
	}
	mat, err := gocv.NewMatFromBytes(H, W, gocv.MatTypeCV8UC4, rgba.Pix)
	if err != nil {
		return mat, err
	}
	out := gocv.NewMat()
	gocv.CvtColor(mat, &out, gocv.ColorRGBAToBGR)
	mat.Close()
	return out, nil
}

// 防止 unsafe 与 sort 报未使用
var _ = sort.Slice
var _ = unsafe.Pointer(nil)
