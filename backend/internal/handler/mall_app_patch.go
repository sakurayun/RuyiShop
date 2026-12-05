package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

// MallAppPatchHandler 应用程序的增量补丁：发布端上传文件与清单，客户端检查更新与下载文件。
type MallAppPatchHandler struct {
	svc *service.AppPatchService
	app *MallAppHandler // 复用许可鉴权（parseUpdaterAuth）与错误映射
}

func NewMallAppPatch(svc *service.AppPatchService, app *MallAppHandler) *MallAppPatchHandler {
	return &MallAppPatchHandler{svc: svc, app: app}
}

func (h *MallAppPatchHandler) writeErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAppPatchInput), errors.Is(err, service.ErrAppManifestLock),
		errors.Is(err, service.ErrAppChannelInvalid):
		response.BadRequest(c, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(c, "上传会话或文件不存在")
	default:
		h.app.writeErr(c, err)
	}
}

// ---------- 发布端（后台，mall:app-publish） ----------

func (h *MallAppPatchHandler) MissingBlobs(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in struct {
		SHA256 []string `json:"sha256"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20)
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	missing, err := h.svc.MissingBlobs(c.Request.Context(), pid, in.SHA256)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, gin.H{"missing": missing})
}

func (h *MallAppPatchHandler) InitBlobUpload(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AppBlobUploadInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	v, err := h.svc.InitBlobUpload(c.Request.Context(), pid, middleware.CurrentUserID(c), in)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, v)
}

func (h *MallAppPatchHandler) GetBlobUpload(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	v, err := h.svc.GetBlobUpload(c.Request.Context(), pid, c.Param("uploadId"))
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, v)
}

func (h *MallAppPatchHandler) PutBlobChunk(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	idx, err := strconv.Atoi(c.Param("idx"))
	if err != nil {
		response.BadRequest(c, "分块序号无效")
		return
	}
	want, err := h.svc.ExpectedBlobChunkLen(c.Request.Context(), pid, c.Param("uploadId"), idx)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	if c.Request.ContentLength > want {
		c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, response.Body{Code: 413, Msg: "分块过大"})
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, want)
	if err := h.svc.PutBlobChunk(c.Request.Context(), pid, c.Param("uploadId"), idx, c.GetHeader("X-Chunk-Sha256"), c.Request.Body); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			c.AbortWithStatusJSON(http.StatusRequestEntityTooLarge, response.Body{Code: 413, Msg: "分块过大"})
			return
		}
		h.writeErr(c, err)
		return
	}
	response.OK(c, gin.H{"idx": idx})
}

// SignBlobChunks POST …/uploads/:uploadId/urls {chunks: [{idx, sha256}]}：直传会话的分块签名上传地址。
func (h *MallAppPatchHandler) SignBlobChunks(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in struct {
		Chunks []service.AppBlobChunkSign `json:"chunks"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	urls, err := h.svc.SignBlobChunks(c.Request.Context(), pid, c.Param("uploadId"), in.Chunks)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, gin.H{"urls": urls})
}

func (h *MallAppPatchHandler) CompleteBlobUpload(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	v, err := h.svc.CompleteBlobUpload(c.Request.Context(), pid, c.Param("uploadId"))
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, v)
}

func (h *MallAppPatchHandler) PutManifest(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rid, ok := parseNamedUint(c, "releaseId")
	if !ok {
		return
	}
	var in service.AppManifestInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 24<<20)
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.svc.PutManifest(c.Request.Context(), pid, rid, c.Param("target"), c.Param("arch"), in)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

// AddAssetFromBlob 把分块上传完成的安装包登记到版本上（大文件不走单请求的 /files 上传）。
func (h *MallAppPatchHandler) AddAssetFromBlob(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rid, ok := parseNamedUint(c, "releaseId")
	if !ok {
		return
	}
	var in service.AppAssetFromBlobInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.svc.AddAssetFromBlob(c.Request.Context(), pid, rid, middleware.CurrentUserID(c), in)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

// ---------- 客户端 ----------

// CheckPatch 桌面端检查更新：没有更新时 204。鉴权与 Tauri 更新相同（许可证 / mall:app-license 令牌 / 网页登录）。
func (h *MallAppPatchHandler) CheckPatch(c *gin.Context) {
	userID, licenseToken, ok := h.app.parseUpdaterAuth(c)
	if !ok {
		return
	}
	v, err := h.svc.CheckPatch(c.Request.Context(), c.Param("code"), c.Param("target"), c.Param("arch"),
		c.Query("channel"), c.Query("current"), requestAPIBase(c), userID, licenseToken)
	if err != nil {
		if errors.Is(err, service.ErrAppNoUpdate) {
			c.Status(http.StatusNoContent)
			return
		}
		h.writeErr(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.OK(c, v)
}

// DownloadBlob 凭直链下载一个文件，支持 Range 断点续传。
func (h *MallAppPatchHandler) DownloadBlob(c *gin.Context) {
	expires, _ := strconv.ParseInt(c.Query("expires"), 10, 64)
	r, b, err := h.svc.OpenBlob(c.Request.Context(), c.Param("code"), c.Param("sha256"), expires, c.Query("sig"))
	if err != nil {
		h.writeErr(c, err)
		return
	}
	defer r.Close()
	c.Header("Content-Type", "application/octet-stream")
	c.Header("ETag", `"`+b.SHA256+`"`)
	c.Header("Cache-Control", "private, max-age=3600, immutable")
	if rs, ok := r.(io.ReadSeeker); ok {
		modified := b.CreatedAt
		if b.ReadyAt != nil {
			modified = *b.ReadyAt
		}
		http.ServeContent(c.Writer, c.Request, "", modified, rs)
		return
	}
	c.Header("Accept-Ranges", "none")
	c.DataFromReader(http.StatusOK, b.Size, "application/octet-stream", r, nil)
}
