package binarytag

import (
	"encoding/binary"
)

// jpegCommentSegment 生成插到 JPEG SOI(0xFFD8) 之后的 COM (0xFFFE) 段。
//
// 协议：JPEG 文件以 SOI(0xFFD8) 开头，紧跟若干段（marker + 长度 + 数据）。
// 在 SOI 之后插入一个 COM 段不破坏图像数据。head 只需是文件开头（≥ 4 字节）。
//
// 失败（不是 JPEG 等）时返回 false，调用方走通用 trailer 兜底。
func jpegCommentSegment(head []byte, payload []byte) ([]byte, bool) {
	if len(head) < 4 || head[0] != 0xFF || head[1] != 0xD8 {
		return nil, false
	}
	// COM 段最大数据长度 = 65533（length 字段 2B 含自身）
	if len(payload) > 65533 {
		payload = payload[:65533]
	}
	// FF FE [length 2B BE] [payload]
	seg := make([]byte, 0, len(payload)+4)
	seg = append(seg, 0xFF, 0xFE)
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	seg = append(seg, payload...)
	return seg, true
}

// embedJPEGComment 把 payload 注入到 JPEG 的 COM 段（整文件版）。
func embedJPEGComment(in []byte, payload []byte) ([]byte, bool) {
	seg, ok := jpegCommentSegment(in, payload)
	if !ok {
		return nil, false
	}
	out := make([]byte, 0, len(in)+len(seg))
	out = append(out, in[:2]...)
	out = append(out, seg...)
	out = append(out, in[2:]...)
	return out, true
}

// isJPEG 简单嗅探。
func isJPEG(in []byte) bool {
	return len(in) >= 3 && in[0] == 0xFF && in[1] == 0xD8 && in[2] == 0xFF
}
