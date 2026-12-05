package imgdecode

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"runtime"
	"testing"
)

// BombPNG 生成一张声明 w×h、8 位灰度、全 0 的 PNG：压缩后只有几十 KB，完整解码要 w*h 字节缓冲。
// 逐行写 zlib，不在内存里构造整张图。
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
	ihdr[8] = 8 // bit depth；color type 0 = 灰度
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

// NV-52：声明尺寸超过像素上限的图不解码，分配量与声明尺寸无关；正常图照常解码。
func TestBoundedRejectsOversizedImage(t *testing.T) {
	bomb := bombPNG(t, 8200, 8200) // 67.24M 像素 > 64M
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	img, _, err := Bounded(bytes.NewReader(bomb))
	runtime.ReadMemStats(&after)
	if !errors.Is(err, ErrTooLarge) || img != nil {
		t.Fatalf("Bounded(bomb) = %v, %v", img, err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
		t.Fatalf("rejecting the bomb allocated %d bytes", grew)
	}
	if err := Check(bomb); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Check(bomb) = %v", err)
	}
	if _, _, err := Bounded(bytes.NewReader([]byte("not an image at all"))); err == nil {
		t.Fatal("garbage must be rejected")
	}

	// 正常图：经 DecodeConfig 读过的头部要接回去，解出的内容与直接解码一致
	src := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for i := range src.Pix {
		src.Pix[i] = byte(i * 13)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	got, format, err := Bounded(bytes.NewReader(buf.Bytes()))
	if err != nil || format != "png" || got.Bounds() != src.Bounds() {
		t.Fatalf("Bounded(png) = %v %q %v", got, format, err)
	}
	if !bytes.Equal(got.(*image.NRGBA).Pix, toNRGBA(src).Pix) {
		t.Fatal("decoded pixels differ")
	}
}

func toNRGBA(src *image.RGBA) *image.NRGBA {
	var buf bytes.Buffer
	_ = png.Encode(&buf, src)
	img, _ := png.Decode(&buf)
	return img.(*image.NRGBA)
}
