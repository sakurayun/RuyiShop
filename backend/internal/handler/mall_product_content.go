package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
)

// MallProductContentHandler 商品内容区：媒体 / 参数 / 交付 / 附件。
type MallProductContentHandler struct {
	svc       *service.ContentService
	dl        *service.AttachmentDownloadService
	files     *service.FileService    // 用于附件下载时的服务端流式回源（防盗链：永不暴露底层 URL）
	settings  *service.SettingService // 拿水印 HMAC secret；可为 nil（回退 v1）
	watermark *wmsvc.Service          // 图片附件再嵌一层频域盲水印
}

func NewMallProductContent(svc *service.ContentService, dl *service.AttachmentDownloadService, files *service.FileService) *MallProductContentHandler {
	return &MallProductContentHandler{svc: svc, dl: dl, files: files}
}

// AttachSettings 由 router 注入；用于水印签名 secret。
func (h *MallProductContentHandler) AttachSettings(s *service.SettingService) {
	h.settings = s
}

// AttachWatermark 注入频域盲水印服务（图片类附件双层水印）。
func (h *MallProductContentHandler) AttachWatermark(w *wmsvc.Service) {
	h.watermark = w
}

// 形如 "/api/v1/files/{token}" 的内部 URL（token=32 位 public_id）；附件 url 由 admin 上传时保存，统一走 file 路由。
var attachInternalFileURL = regexp.MustCompile(`^/api/v1/files/([0-9A-Za-z]{32})$`)

// === 媒体 ===

func (h *MallProductContentHandler) ListMedia(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListMedia(id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallProductContentHandler) AddMedia(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.MediaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.AddMedia(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) UpdateMedia(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	mid, ok := parseSubID(c, "mediaId")
	if !ok {
		return
	}
	var in service.MediaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateMedia(pid, mid, in)
	if err != nil {
		if errors.Is(err, service.ErrMediaNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) DeleteMedia(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	mid, ok := parseSubID(c, "mediaId")
	if !ok {
		return
	}
	if err := h.svc.DeleteMedia(pid, mid); err != nil {
		if errors.Is(err, service.ErrMediaNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 参数 ===

func (h *MallProductContentHandler) ListAttributes(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListAttributes(id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallProductContentHandler) AddAttribute(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AttributeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.AddAttribute(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) UpdateAttribute(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "attrId")
	if !ok {
		return
	}
	var in service.AttributeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateAttribute(pid, aid, in)
	if err != nil {
		if errors.Is(err, service.ErrAttributeNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) DeleteAttribute(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "attrId")
	if !ok {
		return
	}
	if err := h.svc.DeleteAttribute(pid, aid); err != nil {
		if errors.Is(err, service.ErrAttributeNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 交付流程 ===

func (h *MallProductContentHandler) ListSteps(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListDeliverySteps(id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallProductContentHandler) AddStep(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.DeliveryStepInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.AddDeliveryStep(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) UpdateStep(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	sid, ok := parseSubID(c, "stepId")
	if !ok {
		return
	}
	var in service.DeliveryStepInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateDeliveryStep(pid, sid, in)
	if err != nil {
		if errors.Is(err, service.ErrDeliveryStepNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) DeleteStep(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	sid, ok := parseSubID(c, "stepId")
	if !ok {
		return
	}
	if err := h.svc.DeleteDeliveryStep(pid, sid); err != nil {
		if errors.Is(err, service.ErrDeliveryStepNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 附件 CRUD ===

func (h *MallProductContentHandler) ListAttachments(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListAttachments(id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallProductContentHandler) AddAttachment(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AttachmentInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.AddAttachment(id, in, middleware.CurrentUserID(c))
	if err != nil {
		if errors.Is(err, service.ErrFileNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) UpdateAttachment(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "attId")
	if !ok {
		return
	}
	var in service.AttachmentInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateAttachment(pid, aid, in, middleware.CurrentUserID(c))
	if err != nil {
		if errors.Is(err, service.ErrAttachmentNotFound) || errors.Is(err, service.ErrFileNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductContentHandler) DeleteAttachment(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "attId")
	if !ok {
		return
	}
	if err := h.svc.DeleteAttachment(pid, aid); err != nil {
		if errors.Is(err, service.ErrAttachmentNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Download 公共：购买校验 + 流式回源（防盗链）。
//
// 与早期 302 实现的区别：
//   - 永不把底层 file URL 透出到客户端；浏览器面板只能看到 /api/v1/mall/attachments/:id/download
//   - 必须二次校验 Authorize；因此即使猜到 attachment.id 也无法绕过登录/购买校验
//   - 客户端用 fetch + blob 触发原生下载，URL 不出现在 history/Referer
func (h *MallProductContentHandler) Download(c *gin.Context) {
	idStr := c.Param("id")
	id64, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid attachment id")
		return
	}
	att, err := h.svc.GetAttachment(uint(id64))
	if err != nil {
		if errors.Is(err, service.ErrAttachmentNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	if ok, serr := service.ProductInDeckPluginCategory(h.dl.DB(), att.ProductID); serr != nil {
		response.ServerError(c, serr.Error())
		return
	} else if ok {
		response.Forbidden(c, service.ErrDeckPluginClientOnly.Error())
		return
	}
	if h.dl.Authorize(att, uid) != service.DownloadAllow {
		response.Forbidden(c, "purchase required")
		return
	}
	h.dl.LogDownload(att.ID, uid, c.ClientIP(), c.Request.UserAgent())

	// 解析附件 URL → 内部文件 token → 走 storage 流；不直接 302 / 暴露底层路径。
	m := attachInternalFileURL.FindStringSubmatch(att.URL)
	if m == nil || h.files == nil {
		// 兜底：若历史数据存了非内部 URL，仍然 302（不应发生于本期）
		c.Redirect(http.StatusFound, att.URL)
		return
	}
	f, scene, err := h.files.Resolve(m[1])
	if err != nil {
		if errors.Is(err, service.ErrFileNotFound) {
			response.NotFound(c, "file not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	// NV-23：附件只投递属于商品所在店铺的文件（历史数据里可能存着别家店文件的地址）。
	if owned, oerr := service.FileBelongsToProduct(h.dl.DB(), f, att.ProductID); oerr != nil {
		response.ServerError(c, oerr.Error())
		return
	} else if !owned {
		logger.L.Warn("attachment download: file not owned by product shop, refused",
			"attachment_id", att.ID, "product_id", att.ProductID, "file_id", f.ID)
		response.NotFound(c, "file not found")
		return
	}
	// 文件名优先用 attachment.name（管理员命名），保留扩展名；否则回退原始 file.filename
	filename := att.Name
	if filename == "" {
		filename = f.Filename
	}
	// 普通附件在 S3 上：已经做过购买校验与下载记录，302 到短时签名地址，由 CDN 直接下载。
	// 虚拟礼物附件每次下载都要嵌入溯源水印，只能由服务端处理。
	if att.Scope != model.AttachmentScopeVirtualGift {
		if u, ok, serr := h.files.SignedURLFor(c.Request.Context(), f, filename, true); serr == nil && ok {
			c.Header("Cache-Control", "no-store")
			c.Header("X-Storage-Via", u.Via)
			c.Redirect(http.StatusFound, u.URL)
			return
		}
	}
	contentType := att.ContentType
	if contentType == "" {
		contentType = f.Mime
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// === 虚拟礼物：单文件下载也需嵌入溯源水印（流式输出 + 并发闸门，见 serveVirtualGift）===
	if att.Scope == model.AttachmentScopeVirtualGift {
		h.serveVirtualGift(c, att, f, scene, contentType, filename, uid)
		return
	}

	rc, err := h.files.OpenForProxy(c.Request.Context(), f, scene)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	defer rc.Close()

	c.Header("Content-Type", contentType)
	if f.Size > 0 {
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, sanitizeFilename(filename)))
	c.Header("Cache-Control", "private, no-store, max-age=0")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, rc)

	_ = model.AttachmentDownloadLog{}
}

// parseSubID 解析任意路径段；handler 间共享。
func parseSubID(c *gin.Context, key string) (uint, bool) {
	id64, err := strconv.ParseUint(c.Param(key), 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid "+key)
		return 0, false
	}
	return uint(id64), true
}
