package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
)

// 通用文件的客户端直传（见 service/storage_upload.go）。都在登录后的 /api/v1/file-uploads 下。

func (h *FileHandler) directUploadErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrSceneNotFound), errors.Is(err, service.ErrUploadSession):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrUploadExpired):
		response.Fail(c, http.StatusGone, http.StatusGone, err.Error())
	case errors.Is(err, service.ErrFileTooLarge), errors.Is(err, service.ErrMimeNotAllowed), errors.Is(err, service.ErrExtNotAllowed),
		errors.Is(err, service.ErrUploadSize), errors.Is(err, service.ErrUploadParts), errors.Is(err, service.ErrUploadSHA256),
		errors.Is(err, service.ErrUploadPartSize), errors.Is(err, storage.ErrChecksumMismatch),
		errors.Is(err, service.ErrUploadMerchantRequired):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrUploadForbidden):
		response.Forbidden(c, err.Error())
	case errors.Is(err, service.ErrAuthRequired):
		response.Unauthorized(c, err.Error())
	case errors.Is(err, service.ErrUploadQuotaExceeded):
		response.TooManyRequests(c, err.Error())
	default:
		response.ServerError(c, err.Error())
	}
}

// InitDirectUpload POST /file-uploads {scene, filename, size, mime, sha256?, owner_type?}
// 返回 mode=proxy 时客户端改用 POST /files 上传。
func (h *FileHandler) InitDirectUpload(c *gin.Context) {
	var in service.DirectUploadInput
	if err := c.ShouldBindJSON(&in); err != nil || in.Scene == "" {
		response.BadRequest(c, "scene / filename / size 不能为空")
		return
	}
	if !tokenMayUpload(c, in.Scene) {
		response.Forbidden(c, "this upload scene is not accessible via OAuth token")
		return
	}
	mid, ok := uploadMerchantHeader(c, in.Scene)
	if !ok {
		return
	}
	in.RequestedMerchantID = mid
	v, err := h.svc.InitDirectUpload(c.Request.Context(), middleware.CurrentUserID(c), in)
	if err != nil {
		h.directUploadErr(c, err)
		return
	}
	response.OK(c, v)
}

// SignUploadParts POST /file-uploads/:id/parts {parts: [{n, sha256}]}
func (h *FileHandler) SignUploadParts(c *gin.Context) {
	var in struct {
		Parts []service.UploadPartRequest `json:"parts"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	urls, err := h.svc.SignUploadParts(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), in.Parts)
	if err != nil {
		h.directUploadErr(c, err)
		return
	}
	response.OK(c, gin.H{"urls": urls})
}

// UploadPartProxy PUT /file-uploads/:id/parts/:n（请求头 X-Chunk-Sha256）：连不上 S3 时由服务端代传这一片。
func (h *FileHandler) UploadPartProxy(c *gin.Context) {
	n, err := strconv.Atoi(c.Param("n"))
	if err != nil {
		response.BadRequest(c, "invalid part number")
		return
	}
	if err := h.svc.UploadPartProxy(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"), n, c.Request.Body,
		c.GetHeader("X-Chunk-Sha256")); err != nil {
		h.directUploadErr(c, err)
		return
	}
	response.OK(c, gin.H{"n": n})
}

// CompleteDirectUpload POST /file-uploads/:id/complete
func (h *FileHandler) CompleteDirectUpload(c *gin.Context) {
	// 不用请求体，但客户端可能带一个（例如 {} + Connection: close）：先读掉，否则回应 200 时连接可能被重置，客户端以为失败。
	drainRequestBody(c)
	v, err := h.svc.CompleteDirectUpload(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		h.directUploadErr(c, err)
		return
	}
	response.OK(c, v)
}

// GetDirectUpload GET /file-uploads/:id
func (h *FileHandler) GetDirectUpload(c *gin.Context) {
	v, err := h.svc.GetDirectUpload(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id"))
	if err != nil {
		h.directUploadErr(c, err)
		return
	}
	response.OK(c, v)
}

// AbortDirectUpload DELETE /file-uploads/:id
func (h *FileHandler) AbortDirectUpload(c *gin.Context) {
	if err := h.svc.AbortDirectUpload(c.Request.Context(), middleware.CurrentUserID(c), c.Param("id")); err != nil {
		h.directUploadErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}
