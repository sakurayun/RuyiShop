package handler

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
	"github.com/pointshop/backend/internal/service/watermark/binarytag"
)

// 虚拟礼物单文件下载的资源上限（NV-64）。文件最大可到 2 GiB，绝不整文件读进内存：
// 只有要做频域水印的图片、要算 pHash 签名的视频（都有大小上限）才在内存里处理，其余边读边写。
const (
	// 全站同时进行的虚拟礼物单文件下载数、每个用户同时进行的数；全站名额满时最多排队多久。
	vgiftDownloadConcurrency = 4
	vgiftDownloadPerUser     = 2
	vgiftDownloadQueueWait   = 15 * time.Second

	// 需要整文件读进内存的处理（图片频域水印要整张解码、视频签名要把整段交给 ffmpeg）全站同时最多几个、最多排队多久。
	vgiftBufferedConcurrency = 2
	vgiftBufferedQueueWait   = time.Minute
	// 图片频域水印只对这个大小以内的图做（与水印解析接口的上传上限一致）；更大的只嵌 COM / tEXt 段与 trailer。
	vgiftFreqMaxBytes = 25 << 20
	// 视频 pHash 签名只对这个大小以内的视频做；更大的只追加 trailer。
	vgiftVideoSigMaxBytes = 100 << 20

	// 写超时：每次写出最多等客户端 vgiftWriteIdleTimeout；整个响应按不低于 vgiftWriteMinRate 字节/秒
	// 加 vgiftWriteBaseTimeout 计算总时限，防止慢读客户端长时间占着名额。
	vgiftWriteIdleTimeout = time.Minute
	vgiftWriteBaseTimeout = 2 * time.Minute
	vgiftWriteMinRate     = 64 << 10
)

var (
	vgiftDownloadGate = middleware.NewConcurrencyGate(vgiftDownloadConcurrency, vgiftDownloadPerUser, vgiftDownloadQueueWait)
	vgiftBufferedGate = middleware.NewConcurrencyGate(vgiftBufferedConcurrency, 0, vgiftBufferedQueueWait)
)

// serveVirtualGift 虚拟礼物附件的单文件下载：每次下载都嵌入溯源水印。
//
// 与批量加密包路径不同的是：单文件下载不带订单号上下文（按附件 id 直接拉），
// 因此走 best-effort：用 LookupBuyerOrder 反查买家最近一笔已付订单补 OrderCode。
// 嵌入后落一行 VirtualGiftFile 审计（JobID=0 表示单文件分支），便于事后用 sha256 反查泄漏来源。
//
// 输出是流式的：JPEG COM / PNG tEXt 段插在文件前部，其余字节原样拷贝并经 sha256，末尾追加 trailer，
// Content-Length 事先算好（binarytag.SignedStream）。
func (h *MallProductContentHandler) serveVirtualGift(c *gin.Context, att *model.ProductAttachment, f *model.File,
	scene *model.FileScene, contentType, filename string, uid uint) {
	ctx := c.Request.Context()
	if f.Size <= 0 {
		logger.L.WarnContext(ctx, "virtual gift download: file size unknown", "file_id", f.ID)
		response.ServerError(c, "file size unknown")
		return
	}
	release, err := vgiftDownloadGate.Acquire(ctx, uid)
	if err != nil {
		middleware.AbortGateBusy(c, err)
		return
	}
	defer release()

	rc, err := h.files.OpenForProxy(ctx, f, scene)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	defer rc.Close()

	db := h.dl.DB()
	var user model.User
	_ = db.First(&user, uid).Error
	uname := user.Nickname
	if uname == "" {
		uname = user.Username
	}

	var orderCode string
	var orderID uint
	if ord := h.dl.LookupBuyerOrder(uid, att.ProductID, att.SkuID); ord != nil {
		orderCode = ord.Code
		orderID = ord.ID
	}

	var nonceB [16]byte
	_, _ = rand.Read(nonceB[:])
	payload := binarytag.Payload{
		UID:          uid,
		Username:     uname,
		OrderCode:    orderCode,
		OrderID:      orderID,
		AttachmentID: att.ID,
		Timestamp:    time.Now().UTC(),
		Nonce:        hex.EncodeToString(nonceB[:]),
		Version:      1,
	}
	accessor := wmsvc.Accessor{
		UserID:    uid,
		Username:  uname,
		IP:        c.ClientIP(),
		UserAgent: c.Request.UserAgent(),
	}
	extraForWM := map[string]any{
		"order_code":    orderCode,
		"order_id":      orderID,
		"attachment_id": att.ID,
		"source":        "single_download",
	}

	// 默认直接流式输出存储里的原文件；下面两种情况先在内存里处理（大小有上限，并发受 vgiftBufferedGate 限制）。
	var src io.Reader = rc
	srcSize := f.Size
	outMime := contentType
	freqAuditID, videoAuditID := "", ""
	wantFreq := h.watermark != nil && wmsvc.IsImageMime(contentType) && f.Size <= vgiftFreqMaxBytes
	wantVideo := h.watermark != nil && wmsvc.IsVideoMime(contentType) && h.watermark.VideoBackendAvailable() &&
		f.Size <= vgiftVideoSigMaxBytes
	if wantFreq || wantVideo {
		releaseBuf, gerr := vgiftBufferedGate.Acquire(ctx, 0)
		if gerr != nil {
			middleware.AbortGateBusy(c, gerr)
			return
		}
		raw, rerr := io.ReadAll(io.LimitReader(rc, f.Size+1))
		if rerr != nil {
			releaseBuf()
			response.ServerError(c, rerr.Error())
			return
		}
		if int64(len(raw)) != f.Size {
			releaseBuf()
			logger.L.WarnContext(ctx, "virtual gift download: stored size mismatch", "file_id", f.ID, "want", f.Size, "got", len(raw))
			response.ServerError(c, "stored file size mismatch")
			return
		}
		// 第一层（图片专属）：频域盲水印——改像素，剪裁/重存大概率仍可解出 audit_id。
		if wantFreq {
			ob, om, aid, _ := h.watermark.EmbedForVirtualGift(ctx, raw, contentType, accessor, extraForWM, f)
			raw, outMime, freqAuditID = ob, om, aid
			if freqAuditID != "" {
				payload.Nonce = freqAuditID + "/" + payload.Nonce
			}
		}
		// 视频专属：pHash 视频签名（不改字节，落 audit）
		if wantVideo {
			videoAuditID, _ = h.watermark.EmbedForVideoVirtualGift(ctx, raw, contentType, accessor, extraForWM, f)
			if videoAuditID != "" {
				payload.Nonce = videoAuditID + "/" + payload.Nonce
			}
		}
		releaseBuf()
		src = bytes.NewReader(raw)
		srcSize = int64(len(raw))
	}

	// 第二层：格式专属段 + 通用 trailer + HMAC
	var secret []byte
	if h.settings != nil {
		if s, serr := h.settings.GetVirtualGiftSecret(ctx); serr == nil {
			secret = s
		}
	}
	st, err := binarytag.NewSignedStream(src, srcSize, outMime, payload, secret)
	if err != nil {
		if errors.Is(err, binarytag.ErrSourceSize) {
			logger.L.WarnContext(ctx, "virtual gift download: stored size mismatch", "file_id", f.ID, "want", srcSize)
		}
		response.ServerError(c, err.Error())
		return
	}

	c.Header("Content-Type", outMime)
	c.Header("Content-Length", strconv.FormatInt(st.Size(), 10))
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeFilename(filename)))
	c.Header("Cache-Control", "private, no-store, max-age=0")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(http.StatusOK)

	w := newDeadlineWriter(c.Writer, st.Size())
	_, werr := st.WriteTo(w)
	w.finish()
	if werr != nil && errors.Is(werr, binarytag.ErrSourceSize) {
		logger.L.WarnContext(ctx, "virtual gift download: stored file shorter than recorded", "file_id", f.ID, "want", srcSize)
	}

	// 审计行（写完之后落；客户端中途断开时没有完整产物，WatermarkedSHA256 留空）
	pj, _ := json.Marshal(payload)
	strategyFull := st.Strategies() + "+single"
	if freqAuditID != "" {
		strategyFull = "freq+" + strategyFull
	}
	if videoAuditID != "" {
		strategyFull = "vphash+" + strategyFull
	}
	_ = db.Create(&model.VirtualGiftFile{
		JobID:             0, // 0 = 单文件下载分支
		AttachmentID:      att.ID,
		OriginalFileID:    f.ID,
		OriginalSHA256:    f.SHA256,
		OriginalSize:      f.Size,
		WatermarkedSHA256: st.Sum(),
		WatermarkedSize:   st.Size(),
		WatermarkPayload:  string(pj),
		EmbedStrategy:     strategyFull,
	}).Error
}

// deadlineWriter 给下载响应设置写超时（http.ResponseController）：每次写出把截止时间推到
// 「现在 + vgiftWriteIdleTimeout」，但不超过按最低速率算出的总时限。写不动的客户端会被断开，释放名额。
type deadlineWriter struct {
	w     http.ResponseWriter
	rc    *http.ResponseController
	final time.Time
	ok    bool // 底层连接支持写超时
}

func newDeadlineWriter(w http.ResponseWriter, size int64) *deadlineWriter {
	d := &deadlineWriter{
		w:     w,
		rc:    http.NewResponseController(w),
		final: time.Now().Add(vgiftWriteBaseTimeout + time.Duration(size/vgiftWriteMinRate)*time.Second),
	}
	d.ok = d.rc.SetWriteDeadline(d.next()) == nil
	return d
}

func (d *deadlineWriter) next() time.Time {
	t := time.Now().Add(vgiftWriteIdleTimeout)
	if t.After(d.final) {
		return d.final
	}
	return t
}

func (d *deadlineWriter) Write(p []byte) (int, error) {
	if d.ok {
		_ = d.rc.SetWriteDeadline(d.next())
	}
	return d.w.Write(p)
}

// finish 把缓冲里剩下的字节在时限内写出，然后清掉写超时（连接可能被 keep-alive 复用给下一个请求）。
func (d *deadlineWriter) finish() {
	if !d.ok {
		return
	}
	_ = d.rc.SetWriteDeadline(d.next())
	_ = d.rc.Flush()
	_ = d.rc.SetWriteDeadline(time.Time{})
}
