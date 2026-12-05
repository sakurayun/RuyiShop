package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MallCategoryHandler struct{ svc *service.CategoryService }

func NewMallCategory(svc *service.CategoryService) *MallCategoryHandler {
	return &MallCategoryHandler{svc: svc}
}

// === 公共 ===

// PublicList 商城前台用：启用 + 自身或子孙含 listed/有库存商品的分类才返回；前端自行组树。
func (h *MallCategoryHandler) PublicList(c *gin.Context) {
	merchantID, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)
	rows, err := h.svc.ListVisibleForPublic(uint(merchantID))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// === 后台 ===

func (h *MallCategoryHandler) AdminList(c *gin.Context) {
	rows, err := h.svc.ListForAdmin(middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallCategoryHandler) AdminCreate(c *gin.Context) {
	var in service.CategoryInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Create(in)
	if err != nil {
		if errors.Is(err, service.ErrCategoryCodeTaken) {
			response.Fail(c, 409, 409, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallCategoryHandler) AdminUpdate(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.CategoryInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Update(id, in)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrCategoryNotFound):
			response.NotFound(c, err.Error())
		case errors.Is(err, service.ErrCategoryCodeTaken),
			errors.Is(err, service.ErrCategoryReserved):
			response.Fail(c, 409, 409, err.Error())
		case errors.Is(err, service.ErrCategoryParentInvalid):
			response.BadRequest(c, err.Error())
		default:
			response.BadRequest(c, err.Error())
		}
		return
	}
	response.OK(c, row)
}

func (h *MallCategoryHandler) AdminSetStatus(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetEnabled(id, body.Enabled); err != nil {
		if errors.Is(err, service.ErrCategoryNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrCategoryReserved) {
			response.Fail(c, 409, 409, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AdminSetSuperOnly 设置「仅超管可选」；include_children 时整支一起设。
func (h *MallCategoryHandler) AdminSetSuperOnly(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body struct {
		SuperOnly       bool `json:"super_only"`
		IncludeChildren bool `json:"include_children"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	n, err := h.svc.SetSuperOnly(id, body.SuperOnly, body.IncludeChildren)
	if err != nil {
		if errors.Is(err, service.ErrCategoryNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"updated": n})
}

// AdminReorder 拖动排序：按 ids 顺序重排 parent_id 下的全部子分类。
func (h *MallCategoryHandler) AdminReorder(c *gin.Context) {
	var body struct {
		ParentID *uint  `json:"parent_id"`
		IDs      []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.Reorder(body.ParentID, body.IDs); err != nil {
		if errors.Is(err, service.ErrCategoryReorderStale) {
			response.Fail(c, 409, 409, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

func (h *MallCategoryHandler) AdminDelete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(id); err != nil {
		switch {
		case errors.Is(err, service.ErrCategoryNotFound):
			response.NotFound(c, err.Error())
		case errors.Is(err, service.ErrCategoryHasChildren),
			errors.Is(err, service.ErrCategoryHasProducts),
			errors.Is(err, service.ErrCategoryReserved):
			response.Fail(c, 409, 409, err.Error())
		default:
			response.BadRequest(c, err.Error())
		}
		return
	}
	response.OK(c, gin.H{"ok": true})
}
