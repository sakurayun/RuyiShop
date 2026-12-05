package handler

import (
	"errors"
	_ "image/jpeg"
	_ "image/png"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
)

// WatermarkHandler 后台频域水印管理。
type WatermarkHandler struct {
	wm   *wmsvc.Service
	auth *service.AuthService
	file *service.FileService // 用于按 file_id 取原图字节做几何对齐
}

func NewWatermark(wm *wmsvc.Service, auth *service.AuthService, file *service.FileService) *WatermarkHandler {
	return &WatermarkHandler{wm: wm, auth: auth, file: file}
}

// GetConfig godoc
// @Summary  读取频域水印配置（不包含密钥）
// @Tags     watermark
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/system/settings/watermark [get]
func (h *WatermarkHandler) GetConfig(c *gin.Context) {
	cfg, err := h.wm.LoadConfig(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	keys, err := h.wm.ListKeys(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	var activeFp, activeProvider string
	for _, k := range keys {
		if k.Active {
			activeFp = k.Fingerprint
			activeProvider = k.Provider
			break
		}
	}
	response.OK(c, gin.H{
		"config":              cfg,
		"active_fingerprint":  activeFp,
		"active_provider":     activeProvider,
		"available_providers": h.wm.AvailableProviders(),
		"has_active":          activeFp != "",
		"history_keys_count":  len(keys),
		"align_available":     h.wm.AlignAvailable(),
	})
}

// PutConfig godoc
// @Summary  保存频域水印配置（不涉及密钥）
// @Tags     watermark
// @Security BearerAuth
// @Router   /api/v1/admin/system/settings/watermark [put]
func (h *WatermarkHandler) PutConfig(c *gin.Context) {
	var in wmsvc.Config
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.wm.SaveConfig(c.Request.Context(), in, uid); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	cfg, _ := h.wm.LoadConfig(c.Request.Context())
	response.OK(c, gin.H{"config": cfg})
}

// ListKeys godoc
// @Summary  历史密钥列表（仅指纹，不含明文）
// @Tags     watermark
// @Security BearerAuth
// @Router   /api/v1/admin/watermark/keys [get]
func (h *WatermarkHandler) ListKeys(c *gin.Context) {
	keys, err := h.wm.ListKeys(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": keys, "total": len(keys)})
}

// rotateInput 必须包含超管自己的当前密码做二次确认。
// Provider 可选；不传则继承当前 active 的 provider。
type rotateInput struct {
	Password string `json:"password" binding:"required,min=1"`
	Provider string `json:"provider"`
}

// RotateKey godoc
// @Summary  生成并切换为新密钥（保留旧密钥用于历史校验）
// @Tags     watermark
// @Security BearerAuth
// @Router   /api/v1/admin/watermark/keys/rotate [post]
func (h *WatermarkHandler) RotateKey(c *gin.Context) {
	var in rotateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.auth.VerifyPassword(uid, in.Password); err != nil {
		switch {
		case errors.Is(err, service.ErrChangePwdUserNotFound):
			response.Unauthorized(c, "登录态失效")
		case errors.Is(err, service.ErrOldPasswordRequired):
			response.BadRequest(c, "请先到 个人中心 → 安全 设置登录密码后再轮换密钥")
		case errors.Is(err, service.ErrOldPasswordWrong):
			response.Unauthorized(c, "密码不正确")
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	k, err := h.wm.RotateKey(c.Request.Context(), uid, wmsvc.RotateOpts{Provider: in.Provider})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{
		"id":          k.ID,
		"fingerprint": k.Fingerprint,
		"provider":    k.Provider,
		"active":      true,
		"created_at":  k.CreatedAt,
	})
}

// switchProviderInput 与 rotateInput 类似，但 Provider 必填。
type switchProviderInput struct {
	Password string `json:"password" binding:"required,min=1"`
	Provider string `json:"provider" binding:"required,min=1"`
}

// SwitchProvider godoc
// @Summary  切换嵌入库（语义化别名，等价于 rotate + 强制 provider）
// @Tags     watermark
// @Security BearerAuth
// @Router   /api/v1/admin/watermark/keys/switch-provider [post]
func (h *WatermarkHandler) SwitchProvider(c *gin.Context) {
	var in switchProviderInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.auth.VerifyPassword(uid, in.Password); err != nil {
		switch {
		case errors.Is(err, service.ErrChangePwdUserNotFound):
			response.Unauthorized(c, "登录态失效")
		case errors.Is(err, service.ErrOldPasswordRequired):
			response.BadRequest(c, "请先到 个人中心 → 安全 设置登录密码后再切换嵌入库")
		case errors.Is(err, service.ErrOldPasswordWrong):
			response.Unauthorized(c, "密码不正确")
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	k, err := h.wm.RotateKey(c.Request.Context(), uid, wmsvc.RotateOpts{Provider: in.Provider})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{
		"id":          k.ID,
		"fingerprint": k.Fingerprint,
		"provider":    k.Provider,
		"active":      true,
		"created_at":  k.CreatedAt,
	})
}

// VerifyImage godoc
// @Summary  上传被盗图，遍历所有历史密钥尝试解码并反查访问者
// @Tags     watermark
// @Security BearerAuth
// @Accept   multipart/form-data
// @Param    file formData file true "图片"
// @Router   /api/v1/admin/watermark/verify [post]
func (h *WatermarkHandler) VerifyImage(c *gin.Context) {
	fh, err := c.FormFile("file")
	if err != nil {
		response.BadRequest(c, "缺少 file 表单字段")
		return
	}
	if fh.Size > 25*1024*1024 {
		response.BadRequest(c, "图片过大（>25MB）")
		return
	}
	src, err := fh.Open()
	if err != nil {
		response.BadRequest(c, "读取上传失败")
		return
	}
	defer src.Close()
	img, _, err := wmsvc.DecodeBounded(src)
	if err != nil {
		response.BadRequest(c, "无法识别为图片："+err.Error())
		return
	}
	hits, err := h.wm.Verify(c.Request.Context(), img)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"hits": hits, "matched": len(hits) > 0})
}

// VerifyAlignedImage godoc
// @Summary  对齐校验：上传被盗图 + original_file_id（已知原图），用 ORB+RANSAC 几何校正后再解码
// @Tags     watermark
// @Security BearerAuth
// @Accept   multipart/form-data
// @Param    file              formData file   true  "被盗图"
// @Param    original_file_id  formData int    true  "已知原图的 file id"
// @Router   /api/v1/admin/watermark/verify-aligned [post]
func (h *WatermarkHandler) VerifyAlignedImage(c *gin.Context) {
	if !h.wm.AlignAvailable() {
		response.BadRequest(c, "服务端未启用 OpenCV 对齐能力（编译时需带 -tags gocv）")
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		response.BadRequest(c, "缺少 file 表单字段")
		return
	}
	if fh.Size > 25*1024*1024 {
		response.BadRequest(c, "图片过大（>25MB）")
		return
	}
	origIDStr := c.PostForm("original_file_id")
	origID, err := strconv.ParseUint(origIDStr, 10, 64)
	if err != nil || origID == 0 {
		response.BadRequest(c, "original_file_id 非法")
		return
	}

	// 解码被盗图
	src, err := fh.Open()
	if err != nil {
		response.BadRequest(c, "读取上传失败")
		return
	}
	defer src.Close()
	stolen, _, err := wmsvc.DecodeBounded(src)
	if err != nil {
		response.BadRequest(c, "无法识别为图片："+err.Error())
		return
	}

	// 从 FileService 拉原图字节
	_, _, rc, err := h.file.Open(c.Request.Context(), uint(origID))
	if err != nil {
		response.NotFound(c, "原图不存在或读取失败："+err.Error())
		return
	}
	defer rc.Close()
	original, _, err := wmsvc.DecodeBounded(rc)
	if err != nil {
		// 关流后再读取错误：rc 已被 decoder 部分消费，无法再用，直接报
		response.BadRequest(c, "无法解码原图（可能不是 png/jpeg）")
		return
	}

	hits, err := h.wm.VerifyAligned(c.Request.Context(), stolen, original)
	if err != nil {
		response.OK(c, gin.H{
			"hits":    hits,
			"matched": len(hits) > 0,
			"warning": err.Error(),
		})
		return
	}
	response.OK(c, gin.H{
		"hits":    hits,
		"matched": len(hits) > 0,
	})
}

// previewInput 明水印效果预览入参；config 字段透传到 wmsvc.VisibleConfig。
type previewInput struct {
	Config   wmsvc.VisibleConfig `json:"config"`
	Username string              `json:"username"`
	UserID   uint                `json:"user_id"`
	IP       string              `json:"ip"`
	Width    int                 `json:"width"`
	Height   int                 `json:"height"`
}

// VisiblePreview godoc
// @Summary  明水印效果预览（合成渐变图 + 即时叠加，不依赖任何真实文件）
// @Tags     watermark
// @Security BearerAuth
// @Router   /api/v1/admin/watermark/visible/preview [post]
func (h *WatermarkHandler) VisiblePreview(c *gin.Context) {
	var in previewInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if !h.wm.VisibleAvailable() {
		response.BadRequest(c, "明水印未启用：服务端未挂载字体加载器")
		return
	}
	// 缺省替换为当前操作员，避免预览出现 guest@…
	if in.Username == "" {
		in.Username = middleware.CurrentUsername(c)
	}
	if in.UserID == 0 {
		in.UserID = middleware.CurrentUserID(c)
	}
	if in.IP == "" {
		in.IP = c.ClientIP()
	}
	acc := wmsvc.Accessor{UserID: in.UserID, Username: in.Username, IP: in.IP}
	png, err := h.wm.PreviewVisible(in.Config, acc, in.Width, in.Height)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(200, "image/png", png)
}

// fixedPreviewInput 固定文字水印效果预览入参；config 透传到 wmsvc.FixedConfig。
// 与明水印预览不同：固定水印与访问者无关，故无 username/uid/ip 字段。
type fixedPreviewInput struct {
	Config wmsvc.FixedConfig `json:"config"`
	Width  int               `json:"width"`
	Height int               `json:"height"`
}

// FixedPreview godoc
// @Summary  固定文字水印效果预览（合成渐变图 + 即时叠加，不依赖任何真实文件、与访问者无关）
// @Tags     watermark
// @Security BearerAuth
// @Router   /api/v1/admin/watermark/fixed/preview [post]
func (h *WatermarkHandler) FixedPreview(c *gin.Context) {
	var in fixedPreviewInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if !h.wm.VisibleAvailable() {
		response.BadRequest(c, "固定水印未启用：服务端未挂载字体加载器")
		return
	}
	png, err := h.wm.PreviewFixed(in.Config, in.Width, in.Height)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(200, "image/png", png)
}

// AuditDetail godoc
// @Summary  审计日志详情
// @Tags     watermark
// @Security BearerAuth
// @Param    id path int true "audit row id"
// @Router   /api/v1/admin/watermark/audits/{id} [get]
func (h *WatermarkHandler) AuditDetail(c *gin.Context) {
	idStr := c.Param("id")
	id, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil {
		response.BadRequest(c, "id 非法")
		return
	}
	hit, ok := h.wm.AuditByID(c.Request.Context(), uint(id))
	if !ok {
		response.NotFound(c, "审计记录不存在")
		return
	}
	response.OK(c, hit)
}
