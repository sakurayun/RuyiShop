package service

import (
	"context"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
)

// recordingSigner 记录 SignGet 收到的参数；嵌入本地存储满足 storage.Storage。
type recordingSigner struct {
	*storage.LocalStorage
	got []storage.SignOptions
}

func (r *recordingSigner) SignGet(_ context.Context, key string, o storage.SignOptions) (storage.SignedURL, error) {
	r.got = append(r.got, o)
	return storage.SignedURL{URL: "https://cdn.example.test/" + key, ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (r *recordingSigner) SignPrefix(context.Context, string, time.Duration) (string, string, time.Time, error) {
	return "", "", time.Time{}, storage.ErrUnsupported
}

// s3Registry 把所有 key 登记在 S3 后端上。
type s3Registry struct{}

func (s3Registry) Lookup(_ context.Context, key string) (storage.ObjectRecord, bool, error) {
	return storage.ObjectRecord{Key: key, Backend: storage.BackendS3}, true, nil
}
func (s3Registry) Save(context.Context, storage.ObjectRecord) error { return nil }
func (s3Registry) Remove(context.Context, string) error             { return nil }

// NV-44：签名下载地址的响应类型必须是记录的 MIME（服务端嗅探结果），不能沿用对象上存的
// （直传时来自客户端声明）；记录为 SVG / HTML / XML 等不能安全 inline 的类型时强制 attachment。
func TestSignObjectURLForcesRecordedTypeAndAttachment(t *testing.T) {
	local, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	signer := &recordingSigner{LocalStorage: local}
	mux := storage.NewMux(local, s3Registry{})
	mux.SetBackend(storage.BackendS3, signer)
	pol := StoragePolicy{Delivery: model.DeliveryCDNSigned, ContentDisposition: "inline", DownloadURLTTL: time.Hour}
	sc := storage.Scope{Subsystem: storage.SubsystemFiles, Scene: "mall"}

	cases := []struct {
		mime     string
		wantDisp string
	}{
		{"image/png", "inline"},
		{"image/jpeg", "inline"},
		{"video/mp4", "inline"},
		{"image/svg+xml", "attachment"},
		{"text/html; charset=utf-8", "attachment"},
		{"application/xhtml+xml", "attachment"},
		{"text/xml", "attachment"},
		{"application/xml", "attachment"},
		{"application/javascript", "attachment"},
		{"application/octet-stream", "attachment"},
	}
	for _, tc := range cases {
		signer.got = nil
		_, ok, err := signObjectURL(context.Background(), mux, pol, sc, "files/k-"+tc.mime, "label", "a.png", tc.mime, 10, false)
		if err != nil || !ok {
			t.Fatalf("%s: sign failed ok=%v err=%v", tc.mime, ok, err)
		}
		if len(signer.got) != 1 {
			t.Fatalf("%s: SignGet calls = %d", tc.mime, len(signer.got))
		}
		o := signer.got[0]
		if o.ContentType != tc.mime {
			t.Errorf("%s: SignOptions.ContentType = %q, want recorded MIME", tc.mime, o.ContentType)
		}
		if o.Disposition != tc.wantDisp {
			t.Errorf("%s: Disposition = %q, want %q", tc.mime, o.Disposition, tc.wantDisp)
		}
	}
}

// NV-44：直传对象上的 Content-Type 由服务端按扩展名决定，脚本类 / 未知类型落成 octet-stream。
func TestDirectUploadObjectMIMEIsServerChosen(t *testing.T) {
	want := map[string]string{
		".png":  "image/png",
		".JPG":  "image/jpeg",
		".webp": "image/webp",
		".mp4":  "video/mp4",
		".svg":  "application/octet-stream",
		".html": "application/octet-stream",
		".xml":  "application/octet-stream",
		".js":   "application/octet-stream",
		"":      "application/octet-stream",
		".bin":  "application/octet-stream",
	}
	for ext, mt := range want {
		if got := directUploadObjectMIME(ext); got != mt {
			t.Errorf("directUploadObjectMIME(%q) = %q, want %q", ext, got, mt)
		}
		if got := directUploadObjectMIME(ext); got != "application/octet-stream" && !inlineSafeMIME(got) && got != "application/zip" {
			t.Errorf("directUploadObjectMIME(%q) = %q is not inline-safe", ext, got)
		}
	}
}
