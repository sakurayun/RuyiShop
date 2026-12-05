package handler

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"hash"
	"hash/crc32"
	"math/rand"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
	"github.com/pointshop/backend/internal/service/watermark/binarytag"
)

// oversizedPNG 声明 8200×8200 的灰度 PNG（压缩后几十 KB，完整解码约 64 MiB）。
func oversizedPNG(t *testing.T) []byte {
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
	return buf.Bytes()
}

// NV-52：管理端 /admin/watermark/verify 对声明尺寸超过上限的图直接 400，不解码、不进 Verify。
func TestWatermarkVerifyImageRejectsOversized(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := NewWatermark(wmsvc.New(nil, nil), nil, nil)
	r := gin.New()
	r.POST("/verify", h.VerifyImage)

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("file", "bomb.png")
	_, _ = part.Write(oversizedPNG(t))
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/verify", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	runtime.ReadMemStats(&after)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 16<<20 {
		t.Fatalf("rejecting oversized upload allocated %d bytes", grew)
	}
}

// hashingWriter 只算摘要、不留响应体（测服务端自己的分配量），并保留最后 64 KiB 用来解 trailer。
type hashingWriter struct {
	header http.Header
	status int
	n      int64
	all    hash.Hash
	prefix hash.Hash // 前 prefixLen 字节
	plen   int64
	tail   []byte
}

func newHashingWriter(prefixLen int64) *hashingWriter {
	return &hashingWriter{header: http.Header{}, all: sha256.New(), prefix: sha256.New(), plen: prefixLen}
}

func (w *hashingWriter) Header() http.Header { return w.header }
func (w *hashingWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
}
func (w *hashingWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.all.Write(p)
	if w.n < w.plen {
		end := min(int64(len(p)), w.plen-w.n)
		w.prefix.Write(p[:end])
	}
	w.n += int64(len(p))
	w.tail = append(w.tail, p...)
	if len(w.tail) > 64<<10 {
		w.tail = append(w.tail[:0], w.tail[len(w.tail)-(64<<10):]...)
	}
	return len(p), nil
}

// NV-64：虚拟礼物单文件下载流式输出——服务端分配量远小于文件大小；Content-Length 与实际长度一致；
// 原文件字节原样在前、trailer 在末尾且载荷指向下载者；审计行的 sha256 与输出一致。
// 同一用户同时进行的下载超过上限时 429。
func TestVirtualGiftDownloadStreams(t *testing.T) {
	fx := newFileScopeFixture(t)
	const size = 8 << 20
	data := make([]byte, size)
	rand.New(rand.NewSource(1)).Read(data)
	f, err := fx.files.StoreOwnedBytes(context.Background(), "mall-virtual-gift", "gift.bin", data, fx.uid("adminA"), "test",
		service.ForMerchant(fx.shopA.ID))
	if err != nil {
		t.Fatal(err)
	}
	att := model.ProductAttachment{ProductID: fx.prodA.ID, Name: "gift.bin", URL: fileURL(f), ContentType: "application/octet-stream",
		Scope: model.AttachmentScopeVirtualGift}
	fx.mustCreate(&att)
	fx.freeAttachment(att.ID)
	data = nil
	path := fmt.Sprintf("/api/v1/mall/attachments/%d/download", att.ID)
	get := func(w http.ResponseWriter) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+fx.tokens["buyer"])
		fx.r.ServeHTTP(w, req)
	}
	get(newHashingWriter(0)) // 预热（建连接、缓存 scene 等），不计入

	w := newHashingWriter(f.Size)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	get(w)
	runtime.ReadMemStats(&after)
	if w.status != http.StatusOK {
		t.Fatalf("status = %d", w.status)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 6<<20 {
		t.Fatalf("downloading %d bytes allocated %d bytes on the server", size, grew)
	}
	if cl, _ := strconv.ParseInt(w.header.Get("Content-Length"), 10, 64); cl != w.n || cl <= f.Size {
		t.Fatalf("Content-Length = %s, wrote %d", w.header.Get("Content-Length"), w.n)
	}
	if got := hex.EncodeToString(w.prefix.Sum(nil)); got != f.SHA256 {
		t.Fatalf("original bytes not passed through unchanged: %s vs %s", got, f.SHA256)
	}
	ext, err := binarytag.ExtractTrailerAuto(w.tail, nil)
	if err != nil || ext.Payload.UID != fx.uid("buyer") || ext.Payload.AttachmentID != att.ID {
		t.Fatalf("trailer = %+v %v", ext, err)
	}
	sum := hex.EncodeToString(w.all.Sum(nil))
	var row model.VirtualGiftFile
	if err := fx.db.Where("attachment_id = ? AND watermarked_sha256 = ?", att.ID, sum).First(&row).Error; err != nil {
		t.Fatalf("audit row with streamed sha256: %v", err)
	}
	if row.WatermarkedSize != w.n || row.JobID != 0 {
		t.Fatalf("audit row = %+v", row)
	}

	// 同一用户已有 2 个下载在进行：第 3 个 429；释放后照常
	r1, _ := vgiftDownloadGate.Acquire(context.Background(), fx.uid("buyer"))
	r2, _ := vgiftDownloadGate.Acquire(context.Background(), fx.uid("buyer"))
	busy := newHashingWriter(0)
	get(busy)
	r1()
	r2()
	if busy.status != http.StatusTooManyRequests {
		t.Fatalf("third concurrent download status = %d", busy.status)
	}
	ok := newHashingWriter(0)
	get(ok)
	if ok.status != http.StatusOK {
		t.Fatalf("after release status = %d", ok.status)
	}
}
