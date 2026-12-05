package binarytag

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func samplePayload() Payload {
	return Payload{
		UID: 42, Username: "alice", OrderCode: "PS20260508",
		OrderID: 7, JobID: 99, AttachmentID: 11,
		Timestamp: time.Date(2026, 5, 8, 12, 0, 0, 0, time.UTC),
		Nonce:     "deadbeefdeadbeef",
	}
}

func TestTrailerRoundTrip(t *testing.T) {
	p := samplePayload()
	tr, err := BuildTrailer(p)
	if err != nil {
		t.Fatalf("BuildTrailer: %v", err)
	}
	// 模拟"原始文件 + trailer"
	original := bytes.Repeat([]byte{0xAA, 0xBB, 0xCC}, 200)
	full := append(append([]byte{}, original...), tr...)

	got, err := ExtractTrailer(full)
	if err != nil {
		t.Fatalf("ExtractTrailer: %v", err)
	}
	if got.UID != p.UID || got.OrderCode != p.OrderCode || got.JobID != p.JobID {
		t.Fatalf("payload mismatch: %+v vs %+v", got, p)
	}
}

func TestExtractTrailerNoMagic(t *testing.T) {
	if _, err := ExtractTrailer([]byte("totally unrelated bytes blah blah blah blah")); err == nil {
		t.Fatal("expected ErrNoTrailer")
	}
}

func TestEmbedJPEG(t *testing.T) {
	// 极小的合法 JPEG：SOI + EOI（图像数据可不要，纯结构测试嵌入路径）
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0, 0xFF, 0xD9}
	p := samplePayload()
	out, strat, sum, size, err := Embed(bytes.NewReader(jpeg), "image/jpeg", p)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if !bytes.HasPrefix(out, []byte{0xFF, 0xD8}) {
		t.Fatal("JPEG SOI lost")
	}
	if strat != "jpeg+trailer" {
		t.Fatalf("strategy = %q, want jpeg+trailer", strat)
	}
	if size != int64(len(out)) || sum == "" {
		t.Fatal("size/sum not populated")
	}
	got, err := ExtractTrailer(out)
	if err != nil {
		t.Fatalf("ExtractTrailer: %v", err)
	}
	if got.UID != p.UID {
		t.Fatal("uid mismatch")
	}
}

func TestSignedTrailerRoundTrip(t *testing.T) {
	p := samplePayload()
	secret := []byte("super-secret-32B-pointshop-key-xx")
	tr, err := BuildSignedTrailer(p, secret)
	if err != nil {
		t.Fatalf("BuildSignedTrailer: %v", err)
	}
	original := bytes.Repeat([]byte{0x11, 0x22}, 100)
	full := append(append([]byte{}, original...), tr...)

	got, err := ExtractTrailerAuto(full, secret)
	if err != nil {
		t.Fatalf("ExtractTrailerAuto: %v", err)
	}
	if got.Version != 2 || !got.SignaturePresent || !got.SignatureValid {
		t.Fatalf("expected v2 signed valid; got %+v", got)
	}
	if got.Payload.UID != p.UID {
		t.Fatal("payload mismatch")
	}
}

func TestSignedTrailerTamperDetected(t *testing.T) {
	p := samplePayload()
	secret := []byte("real-secret")
	tr, _ := BuildSignedTrailer(p, secret)
	// 翻转 zlib body 中第一个字节（payload 区）
	bodyStart := trailerMagicLn + uint64Bytes
	tr[bodyStart] ^= 0xFF
	got, err := ExtractTrailerAuto(tr, secret)
	if err != nil && !errors.Is(err, ErrNoTrailer) {
		// zlib 解码可能直接失败：那也算检测到篡改
		return
	}
	if err == nil && got.SignatureValid {
		t.Fatal("tampered trailer must not validate")
	}
}

func TestSignedTrailerWrongSecret(t *testing.T) {
	p := samplePayload()
	tr, _ := BuildSignedTrailer(p, []byte("alpha"))
	got, err := ExtractTrailerAuto(tr, []byte("beta"))
	if err != nil {
		t.Fatalf("ExtractTrailerAuto: %v", err)
	}
	if got.SignatureValid {
		t.Fatal("must not validate under wrong secret")
	}
	if !got.SignaturePresent || got.Version != 2 {
		t.Fatal("should still detect v2 with present signature")
	}
}

func TestV1StillExtractable(t *testing.T) {
	p := samplePayload()
	tr, _ := BuildTrailer(p)
	got, err := ExtractTrailerAuto(tr, []byte("anything"))
	if err != nil {
		t.Fatalf("v1 should still parse: %v", err)
	}
	if got.Version != 1 || got.SignaturePresent {
		t.Fatalf("v1 should be flagged: %+v", got)
	}
}

func TestEmbedSignedFormat(t *testing.T) {
	p := samplePayload()
	in := []byte("arbitrary blob content")
	secret := []byte("the-key")
	out, strat, _, _, err := EmbedSigned(bytes.NewReader(in), "application/octet-stream", p, secret)
	if err != nil {
		t.Fatalf("EmbedSigned: %v", err)
	}
	if strat != "trailer-v2" {
		t.Fatalf("strategy = %q, want trailer-v2", strat)
	}
	got, err := ExtractTrailerAuto(out, secret)
	if err != nil {
		t.Fatalf("ExtractTrailerAuto: %v", err)
	}
	if !got.SignatureValid {
		t.Fatal("expected valid signature")
	}
}

func TestEmbedUnknownFormatStillTrailer(t *testing.T) {
	in := []byte("hello world this is some random binary blob")
	p := samplePayload()
	out, strat, _, _, err := Embed(bytes.NewReader(in), "application/octet-stream", p)
	if err != nil {
		t.Fatalf("Embed: %v", err)
	}
	if strat != "trailer" {
		t.Fatalf("strategy = %q, want trailer", strat)
	}
	if !bytes.HasPrefix(out, in) {
		t.Fatal("original bytes not preserved")
	}
	got, err := ExtractTrailer(out)
	if err != nil {
		t.Fatalf("ExtractTrailer: %v", err)
	}
	if got.OrderCode != p.OrderCode {
		t.Fatal("order code mismatch")
	}
}
