package binarytag

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
)

// PNG 文件结构：8B signature + 一系列 chunk { length(4) | type(4) | data | CRC(4) }
// 在 IHDR chunk 之后插入一个 tEXt chunk 即可保留水印；keyword 用 ASCII 不超过 79 字节。

var pngSignature = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}

func isPNG(in []byte) bool {
	return len(in) >= 8 && bytes.Equal(in[:8], pngSignature)
}

// pngTextChunk 生成插在 IHDR 之后的 tEXt chunk，返回插入位置（IHDR 结束处）。head 只需是文件开头。
//
// tEXt: keyword "PSGW" + 0x00 + payload；
// chunk = [length(4) BE][type "tEXt"][data][CRC(4) BE over (type+data)]
func pngTextChunk(head []byte, payload []byte) (at int, chunk []byte, ok bool) {
	if !isPNG(head) {
		return 0, nil, false
	}
	// IHDR 紧跟在 signature 之后；其 length 字段（4B BE）在 [8:12]
	if len(head) < 33 {
		return 0, nil, false
	}
	ihdrLen := binary.BigEndian.Uint32(head[8:12])
	// IHDR 总占用 = 12 (length+type+CRC 占 4+4+4) + ihdrLen，从 offset 8 起
	ihdrEnd := 8 + 4 + 4 + int64(ihdrLen) + 4
	if ihdrEnd > int64(len(head)) {
		return 0, nil, false
	}

	keyword := []byte("PSGW")
	data := make([]byte, 0, len(keyword)+1+len(payload))
	data = append(data, keyword...)
	data = append(data, 0x00)
	data = append(data, payload...)

	chunkType := []byte("tEXt")
	chunk = make([]byte, 0, 4+4+len(data)+4)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(data)))
	chunk = append(chunk, chunkType...)
	chunk = append(chunk, data...)
	crc := crc32.NewIEEE()
	_, _ = crc.Write(chunkType)
	_, _ = crc.Write(data)
	chunk = binary.BigEndian.AppendUint32(chunk, crc.Sum32())
	return int(ihdrEnd), chunk, true
}

// embedPNGTextChunk 在 IHDR 之后插入 tEXt chunk（整文件版）。
func embedPNGTextChunk(in []byte, payload []byte) ([]byte, bool) {
	at, chunk, ok := pngTextChunk(in, payload)
	if !ok {
		return nil, false
	}
	out := make([]byte, 0, len(in)+len(chunk))
	out = append(out, in[:at]...)
	out = append(out, chunk...)
	out = append(out, in[at:]...)
	return out, true
}
