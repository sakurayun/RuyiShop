package binarytag

import (
	"bytes"
	"compress/zlib"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"runtime"
	"testing"
)

// zlibBomb 压缩后很小、解压后有 inflated 字节的 zlib body（JSON 字符串里塞满空格）。
func zlibBomb(t *testing.T, inflated int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	_, _ = zw.Write([]byte(`{"uid":1,"n":"`))
	chunk := bytes.Repeat([]byte(" "), 64<<10)
	for written := 0; written < inflated; written += len(chunk) {
		_, _ = zw.Write(chunk)
	}
	_, _ = zw.Write([]byte(`"}`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func frame(magic string, zb, sig []byte) []byte {
	out := []byte(magic)
	out = binary.BigEndian.AppendUint64(out, uint64(len(zb)))
	out = append(out, zb...)
	out = append(out, sig...)
	out = binary.BigEndian.AppendUint64(out, uint64(len(zb)))
	return append(out, magic...)
}

// NV-65：调用方上传的 trailer 解压有上限（v1 与签名无效的 v2 都一样），不会按膨胀后的大小分配内存。
func TestTrailerInflateCapped(t *testing.T) {
	zb := zlibBomb(t, 8<<20) // 8 MiB 解压后；压缩后只有几 KiB
	if len(zb) > 64<<10 {
		t.Fatalf("bomb too big: %d", len(zb))
	}
	secret := []byte("server-secret-0123456789abcdef!!")
	wrong := hmac.New(sha256.New, []byte("attacker"))
	wrong.Write(zb)
	cases := map[string][]byte{
		"v1":         frame(trailerMagicV1, zb, nil),
		"v2-bad-sig": frame(trailerMagicV2, zb, wrong.Sum(nil)),
	}
	for name, tail := range cases {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, err := ExtractTrailerAuto(tail, secret)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, ErrPayloadTooLarge) {
			t.Fatalf("%s: err = %v, want ErrPayloadTooLarge", name, err)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 1<<20 {
			t.Fatalf("%s: allocated %d bytes inflating a capped payload", name, grew)
		}
	}
}

// 签名用别的密钥做的正常 v2 帧：照常解出载荷，报告签名无效（取证端据此提示「已篡改」）。
func TestTrailerV2WrongSecretStillDecodes(t *testing.T) {
	p := samplePayload()
	tr, err := BuildSignedTrailer(p, []byte("some-other-secret-0123456789abcd"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ExtractTrailerAuto(append([]byte("file-bytes"), tr...), []byte("server-secret-0123456789abcdef!!"))
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if !got.SignaturePresent || got.SignatureValid || got.Payload == nil || got.Payload.UID != p.UID {
		t.Fatalf("got %+v", got)
	}
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for i := range img.Pix {
		img.Pix[i] = byte(i)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 64, 48))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	img.Set(1, 1, color.Gray{Y: 3})
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// NV-64：流式输出与整文件版逐字节一致（含 JPEG COM / PNG tEXt 插入与 trailer），长度预先可知，摘要正确；
// 源文件比声明短时报 ErrSourceSize。
func TestSignedStreamMatchesEmbedSigned(t *testing.T) {
	secret := []byte("server-secret-0123456789abcdef!!")
	big := bytes.Repeat([]byte{0x00, 0x11, 0x22, 0x33, 0x44}, 50_000) // 250 KB，超过文件头窗口
	cases := []struct {
		name, mime string
		src        []byte
		strategy   string
	}{
		{"png", "image/png", testPNG(t), "png+trailer-v2"},
		{"jpeg", "image/jpeg", testJPEG(t), "jpeg+trailer-v2"},
		{"jpeg-sniffed", "application/octet-stream", append(testJPEG(t), big...), "jpeg+trailer-v2"},
		{"generic-large", "application/zip", big, "trailer-v2"},
		{"tiny", "image/png", []byte{0x89, 'P'}, "trailer-v2"},
	}
	for _, tc := range cases {
		want, strat, sum, size, err := EmbedSigned(bytes.NewReader(tc.src), tc.mime, samplePayload(), secret)
		if err != nil {
			t.Fatalf("%s: EmbedSigned: %v", tc.name, err)
		}
		if strat != tc.strategy {
			t.Fatalf("%s: strategy = %q, want %q", tc.name, strat, tc.strategy)
		}
		st, err := NewSignedStream(bytes.NewReader(tc.src), int64(len(tc.src)), tc.mime, samplePayload(), secret)
		if err != nil {
			t.Fatalf("%s: NewSignedStream: %v", tc.name, err)
		}
		if st.Size() != size || st.Strategies() != strat {
			t.Fatalf("%s: size/strategy = %d %q, want %d %q", tc.name, st.Size(), st.Strategies(), size, strat)
		}
		var out bytes.Buffer
		n, err := st.WriteTo(&out)
		if err != nil || n != size {
			t.Fatalf("%s: WriteTo = %d %v", tc.name, n, err)
		}
		if !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("%s: streamed bytes differ from EmbedSigned", tc.name)
		}
		h := sha256.Sum256(out.Bytes())
		if st.Sum() != sum || st.Sum() != hex.EncodeToString(h[:]) {
			t.Fatalf("%s: sum = %s, want %s", tc.name, st.Sum(), sum)
		}
		ext, err := ExtractTrailerAuto(out.Bytes(), secret)
		if err != nil || !ext.SignatureValid {
			t.Fatalf("%s: extract = %+v %v", tc.name, ext, err)
		}
	}
	// 嵌入后的图片仍能正常解码
	for _, tc := range cases[:2] {
		out, _, _, _, _ := EmbedSigned(bytes.NewReader(tc.src), tc.mime, samplePayload(), secret)
		if _, _, err := image.Decode(bytes.NewReader(out)); err != nil {
			t.Fatalf("%s: decode watermarked: %v", tc.name, err)
		}
	}

	// 声明长度比实际长：读文件头时或拷贝时报错
	if _, err := NewSignedStream(bytes.NewReader(big[:100]), 1000, "", samplePayload(), secret); !errors.Is(err, ErrSourceSize) {
		t.Fatalf("short head err = %v", err)
	}
	st, err := NewSignedStream(bytes.NewReader(big[:200_000]), int64(len(big)), "", samplePayload(), secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WriteTo(io.Discard); !errors.Is(err, ErrSourceSize) || st.Sum() != "" {
		t.Fatalf("short body err = %v sum = %q", err, st.Sum())
	}
}

// 流式输出只缓冲文件头：输出 32 MiB 的产物，分配量远小于文件大小。
func TestSignedStreamBoundedMemory(t *testing.T) {
	const size = 32 << 20
	src := io.LimitReader(zeroReader{}, size)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	st, err := NewSignedStream(src, size, "image/jpeg", samplePayload(), []byte("k"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WriteTo(io.Discard); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
		t.Fatalf("streaming %d bytes allocated %d", size, grew)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
