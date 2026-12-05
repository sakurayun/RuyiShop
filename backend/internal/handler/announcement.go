package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

type AnnouncementHandler struct{ svc *service.AnnouncementService }

func NewAnnouncement(svc *service.AnnouncementService) *AnnouncementHandler {
	return &AnnouncementHandler{svc: svc}
}

// ===== 后台管理 =====

// AdminList godoc
// @Summary  公告列表（管理）
// @Tags     announcement
// @Security BearerAuth
// @Param    page  query int false "page" default(1)
// @Param    size  query int false "size" default(20)
// @Param    q     query string false "keyword"
// @Param    status query int false "0草稿/1已发布/2撤回"
// @Success  200 {object} response.Body
// @Router   /api/v1/announcements [get]
func (h *AnnouncementHandler) AdminList(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	f := service.AnnouncementListFilter{Page: page, Size: size, Keyword: c.Query("q")}
	if s := c.Query("status"); s != "" {
		v, err := strconv.Atoi(s)
		if err == nil {
			st := int8(v)
			f.Status = &st
		}
	}
	items, total, err := h.svc.ListAdmin(f)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items, "total": total, "page": page, "size": size})
}

// AdminGet godoc
// @Summary  公告详情（管理）
// @Tags     announcement
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/announcements/{id} [get]
func (h *AnnouncementHandler) AdminGet(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	a, err := h.svc.Get(id)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	response.OK(c, a)
}

// Create godoc
// @Summary  创建公告
// @Tags     announcement
// @Security BearerAuth
// @Param    body body service.AnnouncementInput true "公告"
// @Success  200 {object} response.Body
// @Router   /api/v1/announcements [post]
func (h *AnnouncementHandler) Create(c *gin.Context) {
	var in service.AnnouncementInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	op := middleware.CurrentUserID(c)
	a, err := h.svc.Create(op, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, a)
}

// Update godoc
// @Summary  修改公告
// @Tags     announcement
// @Security BearerAuth
// @Param    id path int true "id"
// @Param    body body service.AnnouncementInput true "公告"
// @Router   /api/v1/announcements/{id} [put]
func (h *AnnouncementHandler) Update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AnnouncementInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	a, err := h.svc.Update(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, a)
}

// Publish godoc
// @Summary  发布公告
// @Tags     announcement
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/announcements/{id}/publish [post]
func (h *AnnouncementHandler) Publish(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Publish(id); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Withdraw godoc
// @Summary  撤回公告
// @Tags     announcement
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/announcements/{id}/withdraw [post]
func (h *AnnouncementHandler) Withdraw(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Withdraw(id); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Delete godoc
// @Summary  删除公告
// @Tags     announcement
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/announcements/{id} [delete]
func (h *AnnouncementHandler) Delete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(id); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// ===== 当前用户视角 =====

// MineList godoc
// @Summary  我的公告列表（含 is_read）
// @Tags     announcement
// @Security BearerAuth
// @Param    page query int false "page"
// @Param    size query int false "size"
// @Param    only_unread query bool false "仅未读"
// @Router   /api/v1/me/announcements [get]
func (h *AnnouncementHandler) MineList(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	onlyUnread := c.Query("only_unread") == "true" || c.Query("only_unread") == "1"
	items, total, err := h.svc.ListMine(uid, page, size, onlyUnread)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items, "total": total, "page": page, "size": size})
}

// MinePopups godoc
// @Summary  我的强制弹窗未读公告
// @Tags     announcement
// @Security BearerAuth
// @Router   /api/v1/me/announcements/popups [get]
func (h *AnnouncementHandler) MinePopups(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	items, err := h.svc.PendingPopups(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items})
}

// MineUnreadCount godoc
// @Summary  我的公告未读数
// @Tags     announcement
// @Security BearerAuth
// @Router   /api/v1/me/announcements/unread-count [get]
func (h *AnnouncementHandler) MineUnreadCount(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	n, err := h.svc.UnreadCount(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"unread": n})
}

// MarkRead godoc
// @Summary  标记公告为已读（静默；首次读入库 ReadAt）
// @Tags     announcement
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/me/announcements/{id}/read [post]
func (h *AnnouncementHandler) MarkRead(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.svc.MarkRead(uid, id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "announcement not visible")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
