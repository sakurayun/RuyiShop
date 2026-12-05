package storage

import (
	"context"
	"errors"
	"io"
)

// SeekReader 基于分段读取的 io.ReadSeeker，给 http.ServeContent 用（S3 的返回流不能 Seek）。
// Seek 只改位置不发请求；Read 时按需 OpenRange 一个窗口，顺序读时复用同一个流，窗口逐步放大。
type SeekReader struct {
	ctx    context.Context
	st     Storage
	key    string
	size   int64
	pos    int64
	body   io.ReadCloser
	bodyAt int64 // body 下一个字节对应的位置
	bodyTo int64 // body 窗口的结束位置（不含）
	window int64
}

const (
	seekWindowMin = 16 << 20
	seekWindowMax = 256 << 20
)

// NewSeekReader size 是对象大小（调用方已经从登记表或 Stat 拿到）。
func NewSeekReader(ctx context.Context, st Storage, key string, size int64) *SeekReader {
	return &SeekReader{ctx: ctx, st: st, key: key, size: size, window: seekWindowMin}
}

func (r *SeekReader) Read(p []byte) (int, error) {
	if r.pos >= r.size {
		return 0, io.EOF
	}
	if r.body == nil || r.bodyAt != r.pos || r.bodyAt >= r.bodyTo {
		sequential := r.body != nil && r.bodyAt == r.pos
		r.closeBody()
		if sequential && r.window < seekWindowMax {
			r.window *= 2
		} else if !sequential {
			r.window = seekWindowMin
		}
		n := min(r.window, r.size-r.pos)
		body, err := r.st.OpenRange(r.ctx, r.key, r.pos, n)
		if err != nil {
			return 0, err
		}
		r.body, r.bodyAt, r.bodyTo = body, r.pos, r.pos+n
	}
	if rest := r.bodyTo - r.bodyAt; int64(len(p)) > rest {
		p = p[:rest]
	}
	n, err := r.body.Read(p)
	r.pos += int64(n)
	r.bodyAt += int64(n)
	if errors.Is(err, io.EOF) {
		if r.bodyAt < r.bodyTo {
			return n, io.ErrUnexpectedEOF
		}
		err = nil
	}
	return n, err
}

func (r *SeekReader) Seek(offset int64, whence int) (int64, error) {
	var abs int64
	switch whence {
	case io.SeekStart:
		abs = offset
	case io.SeekCurrent:
		abs = r.pos + offset
	case io.SeekEnd:
		abs = r.size + offset
	default:
		return 0, errors.New("storage: invalid whence")
	}
	if abs < 0 {
		return 0, errors.New("storage: negative position")
	}
	r.pos = abs
	return abs, nil
}

func (r *SeekReader) closeBody() {
	if r.body != nil {
		r.body.Close()
		r.body = nil
	}
}

func (r *SeekReader) Close() error {
	r.closeBody()
	return nil
}

// OpenSeekable 打开一个可以 Seek 的读取器（给 http.ServeContent 做 Range / 断点续传）：
// 对象在本地时直接用文件句柄；在 S3 等其他后端时返回按需分段读取的 SeekReader（不预先请求）。
func OpenSeekable(ctx context.Context, st Storage, key string, size int64) (io.ReadCloser, error) {
	switch s := st.(type) {
	case *Mux:
		name, _, _, err := s.Locate(ctx, key)
		if err != nil {
			return nil, err
		}
		if name != BackendLocal {
			return NewSeekReader(ctx, s, key, size), nil
		}
	case *S3Storage:
		return NewSeekReader(ctx, s, key, size), nil
	}
	return st.Open(ctx, key)
}
