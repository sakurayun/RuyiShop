package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

// Lister 能遍历前缀下对象的后端（迁移、对账用）。
type Lister interface {
	Walk(ctx context.Context, prefix string, fn func(ObjectInfo) error) error
}

// spool 把 r 落到临时文件（未知长度的内容上传 S3 前需要知道大小）。返回的文件已回到开头，调用方负责关闭并删除。
func spool(r io.Reader) (*os.File, int64, error) {
	f, n, _, err := spoolHashed(r)
	return f, n, err
}

// spoolHashed 同 spool，并返回十六进制 SHA-256。
func spoolHashed(r io.Reader) (*os.File, int64, string, error) {
	f, err := os.CreateTemp("", "pointshop-spool-*")
	if err != nil {
		return nil, 0, "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), r)
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, 0, "", err
	}
	return f, n, hex.EncodeToString(h.Sum(nil)), nil
}
