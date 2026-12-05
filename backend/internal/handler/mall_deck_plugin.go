package handler

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/pkg/vtdplugin"
	"github.com/pointshop/backend/internal/service"
)

type MallDeckPluginHandler struct {
	svc *service.DeckPluginService
}

func NewMallDeckPlugin(svc *service.DeckPluginService) *MallDeckPluginHandler {
	return &MallDeckPluginHandler{svc: svc}
}

func (h *MallDeckPluginHandler) List(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	view, err := h.svc.List(c.Request.Context(), pid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallDeckPluginHandler) Upload(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	header, err := c.FormFile("file")
	if err != nil {
		response.BadRequest(c, "请上传 .vtdplugin 文件")
		return
	}
	uid := middleware.CurrentUserID(c)
	view, err := h.svc.Upload(c.Request.Context(), pid, header, uid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallDeckPluginHandler) SyncCover(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	view, err := h.svc.SyncCoverFromLatest(c.Request.Context(), pid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallDeckPluginHandler) Delete(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	version := strings.TrimSpace(c.Query("version"))
	if version == "" {
		response.BadRequest(c, "version 不能为空")
		return
	}
	uid := middleware.CurrentUserID(c)
	view, err := h.svc.DeleteVersion(c.Request.Context(), pid, version, uid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallDeckPluginHandler) ListBuyer(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	rows, err := h.svc.ListBuyerReleases(uid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	if rows == nil {
		rows = []service.BuyerDeckPluginRelease{}
	}
	response.OK(c, rows)
}

func (h *MallDeckPluginHandler) Verify(c *gin.Context) {
	var body struct {
		PluginID string `json:"plugin_id"`
		Version  string `json:"version"`
		MD5      string `json:"md5"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	view, err := h.svc.Verify(c.Request.Context(), uid, body.PluginID, body.Version, body.MD5)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallDeckPluginHandler) BuyerDownload(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	blob, name, err := h.svc.BuyerDownload(c.Request.Context(), c.Param("code"), uid, c.Query("version"))
	if err != nil {
		h.writeErr(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeFilename(name)))
	c.Data(http.StatusOK, "application/zip", blob)
}

func (h *MallDeckPluginHandler) writeErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrDeckPluginNotFound),
		errors.Is(err, service.ErrDeckPluginNoPackage),
		errors.Is(err, service.ErrFileNotFound),
		errors.Is(err, service.ErrProductNotFound),
		errors.Is(err, service.ErrOrderNotFound),
		errors.Is(err, service.ErrDeckPluginVerifyFail):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrDeckPluginWrongCategory),
		errors.Is(err, service.ErrDeckPluginExt),
		errors.Is(err, service.ErrDeckPluginIDLocked),
		errors.Is(err, service.ErrDeckPluginIDTaken),
		errors.Is(err, service.ErrDeckPluginLastRelease),
		errors.Is(err, service.ErrDeckPluginNoRelease),
		errors.Is(err, service.ErrDeckPluginNoCover),
		errors.Is(err, service.ErrFileTooLarge),
		errors.Is(err, service.ErrMimeNotAllowed),
		errors.Is(err, service.ErrExtNotAllowed),
		errors.Is(err, vtdplugin.ErrTooLarge),
		errors.Is(err, vtdplugin.ErrBadZip),
		errors.Is(err, vtdplugin.ErrTooManyEntries),
		errors.Is(err, vtdplugin.ErrNeedManifest),
		errors.Is(err, vtdplugin.ErrUnsafePath),
		errors.Is(err, vtdplugin.ErrUncompressed),
		errors.Is(err, vtdplugin.ErrBadJSON),
		errors.Is(err, vtdplugin.ErrAPIVersion),
		errors.Is(err, vtdplugin.ErrMissingID),
		errors.Is(err, vtdplugin.ErrBadID),
		errors.Is(err, vtdplugin.ErrMissingVersion),
		errors.Is(err, vtdplugin.ErrBadVersion),
		errors.Is(err, vtdplugin.ErrNeedReadme),
		errors.Is(err, vtdplugin.ErrNeedIcon),
		errors.Is(err, vtdplugin.ErrMissingIconFile),
		errors.Is(err, vtdplugin.ErrBadIconPath),
		errors.Is(err, vtdplugin.ErrBadCoverPath),
		errors.Is(err, vtdplugin.ErrMissingCoverFile),
		errors.Is(err, vtdplugin.ErrReadmeTooLarge),
		errors.Is(err, vtdplugin.ErrIconTooLarge):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrUploadForbidden),
		errors.Is(err, service.ErrDeckPluginNotPurchased),
		errors.Is(err, service.ErrDeckPluginLicenseExpired),
		errors.Is(err, service.ErrDeckPluginClientOnly),
		errors.Is(err, service.ErrOrderForbidden):
		response.Forbidden(c, err.Error())
	case errors.Is(err, service.ErrAuthRequired):
		response.Unauthorized(c, err.Error())
	default:
		response.ServerError(c, err.Error())
	}
}
