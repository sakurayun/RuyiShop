package watermark

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"hash/crc32"
	"runtime"
	"testing"
)

// bombPNG 声明 w×h、8 位灰度、全 0 的 PNG（压缩后几十 KB；逐行写 zlib，不在内存里构造整张图）。
func bombPNG(t testing.TB, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) {
		_ = binary.Write(&buf, binary.BigEndian, uint32(len(data)))
		buf.WriteString(typ)
		buf.Write(data)
		crc := crc32.NewIEEE()
		crc.Write([]byte(typ))
		crc.Write(data)
		_ = binary.Write(&buf, binary.BigEndian, crc.Sum32())
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8] = 8
	chunk("IHDR", ihdr)
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	row := make([]byte, w+1)
	for y := 0; y < h; y++ {
		_, _ = zw.Write(row)
	}
	_ = zw.Close()
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return buf.Bytes()
}

// NV-52：水印校验入口（VerifyBytes / VerifyImageRegional / VerifyImagePRNU）对声明尺寸超过 maxDecodePixels 的图
// 不解码、不查库，直接当作无结果；分配量与声明尺寸无关。修复前它们直接 image.Decode（分配约 64 MiB 起，
// VerifyBytes 还会再生成 5 份整图 RGBA 副本），再去查库（这里 db 为 nil 会 panic）。
func TestVerifyEntryPointsRejectOversizedImages(t *testing.T) {
	bomb := bombPNG(t, 8200, 8200) // 67.24M 像素，刚过 64M 上限
	s := New(nil, nil)
	ctx := context.Background()
	calls := map[string]func() (bool, error){
		"VerifyBytes": func() (bool, error) {
			hits, err := s.VerifyBytes(ctx, bomb)
			return len(hits) > 0, err
		},
		"VerifyImageRegional": func() (bool, error) {
			hits, err := s.VerifyImageRegional(ctx, bomb)
			return len(hits) > 0, err
		},
		"VerifyImagePRNU": func() (bool, error) {
			hit, err := s.VerifyImagePRNU(ctx, bomb)
			return hit != nil, err
		},
	}
	for name, call := range calls {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		found, err := call()
		runtime.ReadMemStats(&after)
		if found || err != nil {
			t.Fatalf("%s: found=%v err=%v", name, found, err)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
			t.Fatalf("%s allocated %d bytes on an oversized image", name, grew)
		}
	}
	// decodeImage（下载时嵌水印用）同样拒绝
	if _, _, err := decodeImage(bomb, "image/png"); err == nil {
		t.Fatal("decodeImage must reject oversized image")
	}
}
