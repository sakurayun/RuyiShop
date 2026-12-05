package storage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 直接验证 HTTP 头，避免模拟 S3 对部分元数据不持久化的限制。
func TestS3ReplicaMetadataCompatible(t *testing.T) {
	var saved http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			saved = r.Header.Clone()
			io.Copy(io.Discard, r.Body)
			w.Header().Set("ETag", `"etag"`)
		case http.MethodHead:
			for _, k := range []string{"Content-Type", "Cache-Control", "Content-Disposition", "Content-Encoding", "X-Amz-Meta-Origin"} {
				w.Header().Set(k, saved.Get(k))
			}
			w.Header().Set("Content-Length", "3")
			w.Header().Set("ETag", `"etag"`)
		}
	}))
	defer srv.Close()
	st, e := NewS3(context.Background(), S3Config{Region: "ap-hongkong", Bucket: "test", Endpoint: srv.URL, PathStyle: true, AccessKeyID: "id", SecretAccessKey: "secret", Compatible: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	e = st.Put(context.Background(), "x", strings.NewReader("abc"), 3, func(o *PutOptions) {
		o.ContentType = "text/plain"
		o.CacheControl = "private,max-age=60"
		o.ContentDisposition = "attachment"
		o.ContentEncoding = "gzip"
		o.Metadata = map[string]string{"origin": "s3"}
	})
	if e != nil {
		t.Fatal(e)
	}
	info, e := st.Stat(context.Background(), "x")
	if e != nil || info.CacheControl != "private,max-age=60" || info.ContentEncoding != "gzip" || info.ContentDisposition != "attachment" || info.Metadata["origin"] != "s3" {
		t.Fatalf("元数据丢失: %+v %v", info, e)
	}
	if saved.Get("X-Amz-Trailer") != "" {
		t.Fatal("COS 上传不应依赖 AWS trailer checksum")
	}
}
