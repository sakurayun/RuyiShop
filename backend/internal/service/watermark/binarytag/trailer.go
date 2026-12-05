package binarytag

import (
	"bytes"
	"compress/zlib"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
)

// 通用尾部 trailer 协议
//
// v1（兼容历史）：仅明文，不抗篡改
//
//	[MAGIC_V1 8B] [Len 8B BE] [zlib(json)] [Len 8B BE] [MAGIC_V1 8B]
//
// v2（HMAC 签名，推荐）：抗篡改
//
//	[MAGIC_V2 8B] [Len 8B BE] [zlib(json)] [HMAC-SHA256 32B] [Len 8B BE] [MAGIC_V2 8B]
//	HMAC = HMAC-SHA256(secret, zlib_body)
//
// 双 Magic + 双 Len 便于从文件末尾固定字节反向定位 zlib body。
// 绝大多数解码器（JPEG/PNG/PDF/MP4/MP3/MKV/ZIP/...）都忽略文件末尾多余字节。
const (
	trailerMagicV1 = "PSGW0001"
	trailerMagicV2 = "PSGW0002"
	trailerMagicLn = 8
	uint64Bytes    = 8
	hmacSize       = 32
	// trailerOverheadV1 = magic*2 + len*2
	trailerOverheadV1 = trailerMagicLn*2 + uint64Bytes*2
	// trailerOverheadV2 = magic*2 + len*2 + hmac
	trailerOverheadV2 = trailerOverheadV1 + hmacSize
)

// trailerMagic 兼容旧调用方（embed.go 之前用过）。
const trailerMagic = trailerMagicV1

// BuildTrailer 输出 v1 明文 trailer（不签名）。仅用于不持有 secret 的场景。
func BuildTrailer(p Payload) ([]byte, error) {
	zb, err := zlibPayload(p)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, trailerOverheadV1+len(zb))
	out = append(out, []byte(trailerMagicV1)...)
	out = binary.BigEndian.AppendUint64(out, uint64(len(zb)))
	out = append(out, zb...)
	out = binary.BigEndian.AppendUint64(out, uint64(len(zb)))
	out = append(out, []byte(trailerMagicV1)...)
	return out, nil
}

// BuildSignedTrailer 输出 v2 trailer：在 zlib(json) 之后追加 HMAC-SHA256(secret, zlib)。
//
// 调用方负责持有并保密 secret。secret 长度建议 ≥ 32 字节；空 secret 会回退到 v1。
func BuildSignedTrailer(p Payload, secret []byte) ([]byte, error) {
	if len(secret) == 0 {
		return BuildTrailer(p)
	}
	zb, err := zlibPayload(p)
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(zb)
	sig := mac.Sum(nil) // 32B

	out := make([]byte, 0, trailerOverheadV2+len(zb))
	out = append(out, []byte(trailerMagicV2)...)
	out = binary.BigEndian.AppendUint64(out, uint64(len(zb)))
	out = append(out, zb...)
	out = append(out, sig...)
	out = binary.BigEndian.AppendUint64(out, uint64(len(zb)))
	out = append(out, []byte(trailerMagicV2)...)
	return out, nil
}

func zlibPayload(p Payload) ([]byte, error) {
	body, err := p.Marshal()
	if err != nil {
		return nil, err
	}
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	if _, err := zw.Write(body); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return zbuf.Bytes(), nil
}

// ExtractedTrailer 解析结果。Version=2 时 SignaturePresent=true；
// 调用方传入 secret 后由 ExtractTrailerV2 校验 SignatureValid。
type ExtractedTrailer struct {
	Payload          *Payload
	Version          int
	SignaturePresent bool
	SignatureValid   bool
}

// ExtractTrailer 兼容旧调用方：自动检测 v2/v1，未传 secret 则不验签。
func ExtractTrailer(tail []byte) (*Payload, error) {
	r, err := ExtractTrailerAuto(tail, nil)
	if err != nil {
		return nil, err
	}
	return r.Payload, nil
}

// ExtractTrailerAuto 自动识别 v2 / v1 格式。
//   - 末尾 magic = v2 → 走 v2 解析；secret 非空时验签
//   - 末尾 magic = v1 → 走 v1 解析（永远 SignaturePresent=false）
//   - 都不是 → ErrNoTrailer
func ExtractTrailerAuto(tail []byte, secret []byte) (*ExtractedTrailer, error) {
	if len(tail) < trailerOverheadV1 {
		return nil, ErrNoTrailer
	}
	end := len(tail)
	mag := string(tail[end-trailerMagicLn : end])
	switch mag {
	case trailerMagicV2:
		return extractV2(tail, secret)
	case trailerMagicV1:
		p, err := extractV1(tail)
		if err != nil {
			return nil, err
		}
		return &ExtractedTrailer{Payload: p, Version: 1}, nil
	default:
		return nil, ErrNoTrailer
	}
}

func extractV1(tail []byte) (*Payload, error) {
	end := len(tail)
	bodyLen := binary.BigEndian.Uint64(tail[end-trailerMagicLn-uint64Bytes : end-trailerMagicLn])
	if bodyLen == 0 || bodyLen > uint64(end-trailerOverheadV1) {
		return nil, ErrNoTrailer
	}
	bodyEnd := end - trailerMagicLn - uint64Bytes
	bodyStart := bodyEnd - int(bodyLen)
	if bodyStart < trailerMagicLn+uint64Bytes {
		return nil, ErrNoTrailer
	}
	headLen := binary.BigEndian.Uint64(tail[bodyStart-uint64Bytes : bodyStart])
	if headLen != bodyLen {
		return nil, ErrNoTrailer
	}
	if string(tail[bodyStart-uint64Bytes-trailerMagicLn:bodyStart-uint64Bytes]) != trailerMagicV1 {
		return nil, ErrNoTrailer
	}
	return decodeZlibJSON(tail[bodyStart:bodyEnd])
}

func extractV2(tail []byte, secret []byte) (*ExtractedTrailer, error) {
	end := len(tail)
	if end < trailerOverheadV2 {
		return nil, ErrNoTrailer
	}
	bodyLen := binary.BigEndian.Uint64(tail[end-trailerMagicLn-uint64Bytes : end-trailerMagicLn])
	if bodyLen == 0 || bodyLen > uint64(end-trailerOverheadV2) {
		return nil, ErrNoTrailer
	}
	sigEnd := end - trailerMagicLn - uint64Bytes
	sigStart := sigEnd - hmacSize
	bodyEnd := sigStart
	bodyStart := bodyEnd - int(bodyLen)
	if bodyStart < trailerMagicLn+uint64Bytes {
		return nil, ErrNoTrailer
	}
	headLen := binary.BigEndian.Uint64(tail[bodyStart-uint64Bytes : bodyStart])
	if headLen != bodyLen {
		return nil, ErrNoTrailer
	}
	if string(tail[bodyStart-uint64Bytes-trailerMagicLn:bodyStart-uint64Bytes]) != trailerMagicV2 {
		return nil, ErrNoTrailer
	}
	zb := tail[bodyStart:bodyEnd]
	sig := tail[sigStart:sigEnd]
	// 先验签再解压：HMAC 只算压缩后的 body，代价固定；签名无效的帧（被篡改 / 伪造 / 密钥已轮换）
	// 仍照常解出载荷报给取证端，但解压同样受 maxInflatedPayload 上限约束。
	valid := false
	if len(secret) > 0 {
		mac := hmac.New(sha256.New, secret)
		mac.Write(zb)
		valid = hmac.Equal(mac.Sum(nil), sig)
	}
	p, err := decodeZlibJSON(zb)
	if err != nil {
		return nil, err
	}
	return &ExtractedTrailer{Payload: p, Version: 2, SignaturePresent: true, SignatureValid: valid}, nil
}

// maxInflatedPayload 载荷 JSON 解压后的上限。正常载荷是九个短字段的紧凑 JSON（< 1 KiB），
// 64 KiB 足够宽裕；body 来自调用方上传的文件尾部，不设上限的话 1 MiB 的 zlib 能膨胀到 GB 级。
const maxInflatedPayload = 64 << 10

// ErrPayloadTooLarge 载荷解压后超过 maxInflatedPayload（不是本系统写入的水印）。
var ErrPayloadTooLarge = errors.New("binarytag: trailer payload too large")

func decodeZlibJSON(zb []byte) (*Payload, error) {
	zr, err := zlib.NewReader(bytes.NewReader(zb))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, maxInflatedPayload+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxInflatedPayload {
		return nil, ErrPayloadTooLarge
	}
	return Unmarshal(raw)
}

// ErrNoTrailer 文件末尾未找到 trailer。
var ErrNoTrailer = errors.New("binarytag: trailer not found")
