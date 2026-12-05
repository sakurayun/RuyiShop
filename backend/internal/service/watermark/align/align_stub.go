//go:build !gocv

package align

import "image"

// Available 反映当前二进制是否启用了 OpenCV 对齐。
func Available() bool { return false }

// Align 在未启用 gocv 时仅返回 ErrNotAvailable，让上层回退到直接 Extract。
func Align(_ image.Image, _ image.Image) (image.Image, error) {
	return nil, ErrNotAvailable
}
