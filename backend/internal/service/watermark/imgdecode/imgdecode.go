// Package imgdecode 带像素上限的图片解码：先只读图片头（DecodeConfig 不分配像素缓冲）检查宽高，
// 超过上限直接拒绝，再解码。水印校验 / 视频抽帧等处理不可信图片的地方都应走这里，
// 不要直接调 image.Decode / png.Decode。
package imgdecode

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
)

// MaxPixels 允许解码的最大像素数（宽*高）。超过则拒绝，防止「解压炸弹」
// ——一张几十 KB 的图声明极大尺寸，解码时膨胀到数 GB 像素缓冲导致 OOM。
// 8000*8000 ≈ 64M 像素，覆盖正常高清图，同时挡住恶意超大图。
const MaxPixels = 64 * 1000 * 1000

// ErrTooLarge 图片声明的尺寸超过 MaxPixels。
var ErrTooLarge = errors.New("image too large")

// Bounded 解码 r 中的图片：图片头读不出来、宽高非法或超过 MaxPixels 时不解码直接返回错误。
// 返回值与 image.Decode 相同（图片、格式名）。
func Bounded(r io.Reader) (image.Image, string, error) {
	// DecodeConfig 读过的字节记在 head 里，解码时从头接上剩下的流，不必把整个输入读进内存。
	var head bytes.Buffer
	cfg, _, err := image.DecodeConfig(io.TeeReader(r, &head))
	if err != nil {
		return nil, "", fmt.Errorf("decode image header: %w", err)
	}
	if err := checkSize(cfg.Width, cfg.Height); err != nil {
		return nil, "", err
	}
	return image.Decode(io.MultiReader(&head, r))
}

// Check 只检查 src 的图片头：读不出来或尺寸超限时返回错误。
func Check(src []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return fmt.Errorf("decode image header: %w", err)
	}
	return checkSize(cfg.Width, cfg.Height)
}

func checkSize(w, h int) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("invalid image size %dx%d", w, h)
	}
	if int64(w)*int64(h) > MaxPixels {
		return fmt.Errorf("%w: %dx%d", ErrTooLarge, w, h)
	}
	return nil
}
