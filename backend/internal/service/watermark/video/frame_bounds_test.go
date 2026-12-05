package video

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"runtime"
	"testing"
)

// NV-52：ffmpeg 抽出的帧按视频原始分辨率输出，尺寸由上传者决定。超过像素上限的帧不解码。
func TestDecodeFrameRejectsOversizedFrame(t *testing.T) {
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
	const w, h = 8200, 8200
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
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

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	img, err := decodeFrame(bytes.NewReader(buf.Bytes()))
	runtime.ReadMemStats(&after)
	if err == nil || img != nil {
		t.Fatalf("decodeFrame(oversized) = %v, %v", img, err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
		t.Fatalf("rejecting oversized frame allocated %d bytes", grew)
	}

	// 正常帧照常解码
	var ok bytes.Buffer
	_ = png.Encode(&ok, image.NewGray(image.Rect(0, 0, 64, 36)))
	if got, err := decodeFrame(&ok); err != nil || got.Bounds().Dx() != 64 {
		t.Fatalf("decodeFrame(normal) = %v %v", got, err)
	}
}
