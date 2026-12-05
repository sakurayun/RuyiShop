package binarytag

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Embed 把 Payload 嵌入到 src 字节中并返回新文件字节、嵌入策略名、sha256（hex）、size。
//
// 等价于 EmbedSigned(src, mime, p, nil)：不签名，输出 v1 trailer。保留作向后兼容入口。
func Embed(src io.Reader, mime string, p Payload) (out []byte, strategies string, sum string, size int64, err error) {
	return EmbedSigned(src, mime, p, nil)
}

// EmbedSigned 与 Embed 等价，但若提供 secret 则在尾部 trailer 中追加 HMAC-SHA256 签名（v2 格式）。
//
// 步骤：
//  1. 全量读入 src（giftbox 调用方负责 ≤ scene.MaxBytes 限制以避免 OOM；大文件请用 NewSignedStream 流式输出）。
//  2. 根据 mime / 文件签名嗅探，选择匹配的"格式专属嵌入"（best-effort，失败不阻断）。
//  3. 总是在最末尾追加 trailer：secret 非空 → v2 签名版；否则 → v1 明文版。
//  4. 计算输出 sha256 与 size。
//
// 返回：
//   - out         水印产物字节
//   - strategies  生效的策略列表（"jpeg+trailer-v2"、"png+trailer-v2"、"trailer-v2" …）
//   - sum         out 的 sha256 hex（小写）
//   - size        len(out)
//   - err         仅在 IO / 编码完全失败时返回
func EmbedSigned(src io.Reader, mime string, p Payload, secret []byte) (out []byte, strategies string, sum string, size int64, err error) {
	in, err := io.ReadAll(src)
	if err != nil {
		return nil, "", "", 0, fmt.Errorf("binarytag: read source: %w", err)
	}
	if len(in) == 0 {
		return nil, "", "", 0, errors.New("binarytag: empty source")
	}
	// 与流式输出同一套逻辑：文件头就是整个输入，产物逐字节一致。
	st, err := newSignedStream(in, bytes.NewReader(nil), 0, mime, p, secret)
	if err != nil {
		return nil, "", "", 0, err
	}
	var buf bytes.Buffer
	buf.Grow(int(st.Size()))
	if _, err := st.WriteTo(&buf); err != nil {
		return nil, "", "", 0, err
	}
	return buf.Bytes(), st.Strategies(), st.Sum(), st.Size(), nil
}

// streamHeadMax 流式嵌入时先读入的文件头长度。JPEG COM 段插在 SOI（前 2 字节）之后，
// PNG tEXt 插在 IHDR（正常结束于第 33 字节）之后，64 KiB 绰绰有余。
const streamHeadMax = 64 << 10

// ErrSourceSize 源文件实际长度与声明的大小不符（文件记录与存储对象不一致）。
var ErrSourceSize = errors.New("binarytag: source size mismatch")

// SignedStream 流式输出水印产物：只把文件头读进内存决定格式专属插入，其余字节边读边写，
// 末尾追加 trailer。产物与 EmbedSigned 逐字节一致，长度在写出前就已知（可先发 Content-Length）。
type SignedStream struct {
	parts      [][]byte  // 依次写出：文件头插入点之前、插入段、文件头插入点之后
	src        io.Reader // 文件头之后的其余字节
	restLen    int64     // 还要从 src 原样拷贝的字节数
	trailer    []byte
	size       int64
	strategies string
	sum        string
}

// NewSignedStream 读入 src 的前 streamHeadMax 字节并备好插入段与 trailer。
// srcSize 是 src 的确切长度（文件记录里的大小）；src 比它短时返回 ErrSourceSize。
func NewSignedStream(src io.Reader, srcSize int64, mime string, p Payload, secret []byte) (*SignedStream, error) {
	if srcSize <= 0 {
		return nil, errors.New("binarytag: empty source")
	}
	head := make([]byte, min(srcSize, streamHeadMax))
	if _, err := io.ReadFull(src, head); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, ErrSourceSize
		}
		return nil, fmt.Errorf("binarytag: read source: %w", err)
	}
	return newSignedStream(head, src, srcSize-int64(len(head)), mime, p, secret)
}

func newSignedStream(head []byte, rest io.Reader, restLen int64, mime string, p Payload, secret []byte) (*SignedStream, error) {
	payloadJSON, err := p.Marshal()
	if err != nil {
		return nil, fmt.Errorf("binarytag: marshal payload: %w", err)
	}
	st := &SignedStream{src: rest, restLen: restLen}
	used := []string{}
	if at, seg, name, ok := planInsertion(head, mime, payloadJSON); ok {
		st.parts = [][]byte{head[:at], seg, head[at:]}
		used = append(used, name)
	} else {
		st.parts = [][]byte{head}
	}

	var trailerName string
	if len(secret) > 0 {
		st.trailer, err = BuildSignedTrailer(p, secret)
		trailerName = "trailer-v2"
	} else {
		st.trailer, err = BuildTrailer(p)
		trailerName = "trailer"
	}
	if err != nil {
		return nil, fmt.Errorf("binarytag: build trailer: %w", err)
	}
	used = append(used, trailerName)
	st.strategies = strings.Join(used, "+")
	for _, part := range st.parts {
		st.size += int64(len(part))
	}
	st.size += restLen + int64(len(st.trailer))
	return st, nil
}

// planInsertion 按 mime / 文件头选择格式专属嵌入：返回插入位置（相对文件开头）、插入的段与策略名。
func planInsertion(head []byte, mime string, payloadJSON []byte) (at int, seg []byte, name string, ok bool) {
	mt := strings.ToLower(strings.TrimSpace(mime))
	switch {
	case mt == "image/jpeg" || mt == "image/jpg" || isJPEG(head):
		if seg, ok := jpegCommentSegment(head, payloadJSON); ok {
			return 2, seg, "jpeg", true
		}
	case mt == "image/png" || isPNG(head):
		if at, seg, ok := pngTextChunk(head, payloadJSON); ok {
			return at, seg, "png", true
		}
	}
	return 0, nil, "", false
}

// Size 产物总长度（写出前即可用于 Content-Length）。
func (s *SignedStream) Size() int64 { return s.size }

// Strategies 生效的策略列表，与 EmbedSigned 的返回值相同。
func (s *SignedStream) Strategies() string { return s.strategies }

// Sum 产物的 sha256 hex；WriteTo 完整写完之前为空串。
func (s *SignedStream) Sum() string { return s.sum }

// WriteTo 把完整产物写到 w，同时经 sha256 计算摘要。只能调用一次。
// 源文件比声明的短时返回 ErrSourceSize（此时已写出的字节不完整，调用方应中止响应）。
func (s *SignedStream) WriteTo(w io.Writer) (int64, error) {
	h := sha256.New()
	mw := io.MultiWriter(w, h)
	var n int64
	for _, part := range s.parts {
		m, err := mw.Write(part)
		n += int64(m)
		if err != nil {
			return n, err
		}
	}
	if s.restLen > 0 {
		m, err := io.CopyN(mw, s.src, s.restLen)
		n += m
		if err != nil {
			if errors.Is(err, io.EOF) {
				return n, ErrSourceSize
			}
			return n, err
		}
	}
	m, err := mw.Write(s.trailer)
	n += int64(m)
	if err != nil {
		return n, err
	}
	s.sum = hex.EncodeToString(h.Sum(nil))
	return n, nil
}
