// Package align 把"被盗图"反向矫正回"原图"的坐标系，让频域水印的块网格重新对齐，
// 解决水印在缩放/裁剪/截图后无法解码的问题。
//
// 实现走 OpenCV (gocv)：
//   - ORB 特征检测 + Hamming BFMatcher + Lowe ratio test 筛选好匹配
//   - findHomography(method=RANSAC) 计算单应矩阵，过滤离群点
//   - warpPerspective 把被盗图变换回原图坐标系，输出尺寸=原图尺寸
//
// 使用 build tag 隔离 cgo + OpenCV 依赖：
//   - 默认 build 不带 gocv → 用 align_stub.go，Available()=false，Align 直接报错
//   - 带 -tags gocv build → 用 align_gocv.go 真实实现
//
// 调用方应在 Verify 路径上先尝试直接解（covers 未变换的转发场景），失败再调本包做对齐重试。
package align

import "errors"

// ErrNotAvailable 表示当前二进制没有编译进 gocv（无 -tags gocv），无法做几何对齐。
var ErrNotAvailable = errors.New("watermark/align: not built with -tags gocv (OpenCV unavailable)")

// ErrTooFewMatches 特征匹配数量不足以推断 homography（多见于跨图、不相关图、被盗图过度变换）。
var ErrTooFewMatches = errors.New("watermark/align: not enough good feature matches")
