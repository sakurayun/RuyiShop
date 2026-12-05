package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type LocalStorage struct {
	root string
}

func NewLocal(root string) (*LocalStorage, error) {
	if root == "" {
		return nil, errors.New("storage root must not be empty")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve storage root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("create storage root: %w", err)
	}
	return &LocalStorage{root: abs}, nil
}

// resolve 将逻辑 key 映射到磁盘路径，并防止 ../ 越界。
func (s *LocalStorage) resolve(key string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean("/" + key))
	if strings.Contains(clean, "..") {
		return "", errors.New("invalid storage key")
	}
	rel := strings.TrimPrefix(clean, "/")
	full := filepath.Join(s.root, filepath.FromSlash(rel))
	if !strings.HasPrefix(full, s.root) {
		return "", errors.New("storage key escapes root")
	}
	return full, nil
}

// Put 先写临时文件再改名（原子替换）。给了 ChecksumSHA256 时边写边算，不一致则放弃写入（与 S3 行为一致）。
func (s *LocalStorage) Put(ctx context.Context, key string, r io.Reader, size int64, opts ...PutOption) error {
	o := ApplyPutOptions(opts)
	full, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	rollback := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), r); err != nil {
		rollback()
		return err
	}
	if o.ChecksumSHA256 != "" && !strings.EqualFold(o.ChecksumSHA256, hex.EncodeToString(h.Sum(nil))) {
		rollback()
		return ErrChecksumMismatch
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, full); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func (s *LocalStorage) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	full, err := s.resolve(key)
	if err != nil {
		return nil, err
	}
	return os.Open(full)
}

// OpenRange 读取 [off, off+n)。
func (s *LocalStorage) OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error) {
	full, err := s.resolve(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	if off > 0 {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
	}
	if n < 0 {
		return f, nil
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(f, n), f}, nil
}

func (s *LocalStorage) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	full, err := s.resolve(key)
	if err != nil {
		return ObjectInfo{}, err
	}
	st, err := os.Stat(full)
	if err != nil {
		return ObjectInfo{}, err
	}
	return ObjectInfo{Key: key, Size: st.Size(), ModTime: st.ModTime()}, nil
}

// Copy 复制到新 key（同样先写临时文件再改名）。
func (s *LocalStorage) Copy(ctx context.Context, src, dst string, opts ...PutOption) (ObjectInfo, error) {
	r, err := s.Open(ctx, src)
	if err != nil {
		return ObjectInfo{}, err
	}
	defer r.Close()
	if err := s.Put(ctx, dst, r, -1, opts...); err != nil {
		return ObjectInfo{}, err
	}
	return s.Stat(ctx, dst)
}

func (s *LocalStorage) Delete(ctx context.Context, key string) error {
	full, err := s.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Walk 遍历 prefix 下的文件（跳过写入中的临时文件）。
func (s *LocalStorage) Walk(ctx context.Context, prefix string, fn func(ObjectInfo) error) error {
	start, err := s.resolve(prefix)
	if err != nil {
		return err
	}
	if _, err := os.Stat(start); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(start, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".upload-") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(s.root, path)
		if err != nil {
			return err
		}
		return fn(ObjectInfo{Key: filepath.ToSlash(rel), Size: info.Size(), ModTime: info.ModTime()})
	})
}
