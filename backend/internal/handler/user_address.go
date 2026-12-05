package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type UserAddressHandler struct {
	svc *service.UserAddressService
}

func NewUserAddress(svc *service.UserAddressService) *UserAddressHandler {
	return &UserAddressHandler{svc: svc}
}

func (h *UserAddressHandler) needUID(c *gin.Context) (uint, bool) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return 0, false
	}
	return uid, true
}

func mapAddressErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAddressNotFound), errors.Is(err, service.ErrLabelNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrAddressForbid):
		response.Forbidden(c, err.Error())
	default:
		response.BadRequest(c, err.Error())
	}
}

// === 地址 ===

func (h *UserAddressHandler) List(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	rows, err := h.svc.List(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *UserAddressHandler) Create(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	var in service.AddressInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Create(uid, in)
	if err != nil {
		mapAddressErr(c, err)
		return
	}
	response.OK(c, row)
}

func (h *UserAddressHandler) Update(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var in service.AddressInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Update(uid, uint(id), in)
	if err != nil {
		mapAddressErr(c, err)
		return
	}
	response.OK(c, row)
}

func (h *UserAddressHandler) Delete(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if err := h.svc.Delete(uid, uint(id)); err != nil {
		mapAddressErr(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}

func (h *UserAddressHandler) SetDefault(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if err := h.svc.SetDefault(uid, uint(id)); err != nil {
		mapAddressErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// 识别请求的上限：一段收件信息远小于此；更长的输入不发给付费的上游。
const (
	addressParseMaxBody  = 16 << 10
	addressParseMaxRunes = 500
)

// Parse POST /me/addresses/parse  body: { raw: "..." }
func (h *UserAddressHandler) Parse(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	var body struct {
		Raw string `json:"raw" binding:"required"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, addressParseMaxBody)
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "请先粘贴要识别的地址")
		return
	}
	if strings.TrimSpace(body.Raw) == "" {
		response.BadRequest(c, "请先粘贴要识别的地址")
		return
	}
	if utf8.RuneCountInString(body.Raw) > addressParseMaxRunes {
		response.BadRequest(c, "地址太长了，请只粘贴收件人、电话和地址")
		return
	}
	if err := h.svc.CheckParseRate(uid); err != nil {
		response.TooManyRequests(c, err.Error())
		return
	}
	parsed, err := h.svc.Parse(c.Request.Context(), uid, body.Raw)
	if errors.Is(err, service.ErrAddressParseQuota) {
		response.TooManyRequests(c, err.Error())
		return
	}
	if errors.Is(err, service.ErrAddressParserNotConfigured) {
		// 后台没填识别服务的凭据：不调用上游，直接告诉用户这个功能还没开通。
		response.BadRequest(c, "地址识别暂未开通，请手动填写")
		return
	}
	if err != nil {
		// 第三方接口报错（地址、返回内容）只写日志。
		if logger.L != nil {
			logger.L.Warn("address parse failed", "user", uid, "err", err)
		}
		response.BadRequest(c, "暂时无法识别这段地址，请手动填写")
		return
	}
	response.OK(c, parsed)
}

// === 标签 ===

func (h *UserAddressHandler) ListLabels(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListLabels(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *UserAddressHandler) CreateLabel(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	var in service.LabelInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.CreateLabel(uid, in)
	if err != nil {
		mapAddressErr(c, err)
		return
	}
	response.OK(c, row)
}

func (h *UserAddressHandler) UpdateLabel(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var in service.LabelInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateLabel(uid, uint(id), in)
	if err != nil {
		mapAddressErr(c, err)
		return
	}
	response.OK(c, row)
}

func (h *UserAddressHandler) DeleteLabel(c *gin.Context) {
	uid, ok := h.needUID(c)
	if !ok {
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if err := h.svc.DeleteLabel(uid, uint(id)); err != nil {
		mapAddressErr(c, err)
		return
	}
	response.OK(c, gin.H{"deleted": true})
}
