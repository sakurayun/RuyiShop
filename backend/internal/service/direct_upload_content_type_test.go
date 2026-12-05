package service

import (
	"context"
	"testing"

	"github.com/pointshop/backend/internal/config"
)

// NV-44：直传时客户端声明的 MIME 不能成为对象的 Content-Type。
// 声明 image/svg+xml、文件名 .png：预签名只能带服务端按扩展名选的 image/png，
// 完成后对象上的类型与记录的 files.mime 一致，不是客户端声明的脚本类型。
func TestDirectUploadIgnoresDeclaredContentType(t *testing.T) {
	f := newStorageFixture(t, config.Storage{})
	ctx := context.Background()
	st := f.s3Settings("s3")
	st.CloudFront.Enabled = false
	st.Defaults.SinglePutMax = 1 << 20
	if _, err := f.settings.Save(ctx, st, 1); err != nil {
		t.Fatal(err)
	}
	f.policy.Invalidate()
	fs := NewFile(f.db, f.mux, f.scenes)
	fs.AttachStorage(f.mux, f.policy)
	const uid = 5

	body := testPNG(t, 4, 4)
	v, err := fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "image", Filename: "a.png", Size: int64(len(body)),
		Mime: "image/svg+xml", SHA256: shaHex(body)})
	if err != nil || v.Mode != "single" {
		t.Fatalf("init = %+v %v", v, err)
	}
	if ct := v.Headers["Content-Type"]; ct != "image/png" {
		t.Fatalf("presigned Content-Type = %q, want server-chosen image/png", ct)
	}
	putPresigned(t, v.URL, v.Headers, body)
	done, err := fs.CompleteDirectUpload(ctx, uid, v.UploadID)
	if err != nil || done.File == nil {
		t.Fatalf("complete = %+v %v", done, err)
	}
	_, store, _, err := f.mux.Locate(ctx, done.File.StorageKey)
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.Stat(ctx, done.File.StorageKey)
	if err != nil {
		t.Fatal(err)
	}
	if info.ContentType != done.File.Mime || info.ContentType == "image/svg+xml" {
		t.Fatalf("stored Content-Type = %q, recorded mime = %q", info.ContentType, done.File.Mime)
	}

	// 未知 / 脚本类扩展名：对象类型落成 octet-stream。
	v, err = fs.InitDirectUpload(ctx, uid, DirectUploadInput{Scene: "image", Filename: "b.svg", Size: int64(len(body)),
		Mime: "image/svg+xml", SHA256: shaHex(body)})
	if err != nil {
		t.Fatalf("init svg = %+v %v", v, err)
	}
	if v.Mode == "single" && v.Headers["Content-Type"] != "application/octet-stream" {
		t.Fatalf("svg presigned Content-Type = %q, want application/octet-stream", v.Headers["Content-Type"])
	}
}
