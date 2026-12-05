package handler

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type NotificationHandler struct{ svc *service.NotificationService }

func NewNotification(svc *service.NotificationService) *NotificationHandler {
	return &NotificationHandler{svc: svc}
}

// Send godoc
// @Summary  管理员发送通知
// @Tags     notification
// @Security BearerAuth
// @Param    body body service.NotificationSendInput true "send"
// @Router   /api/v1/notifications/send [post]
func (h *NotificationHandler) Send(c *gin.Context) {
	var in service.NotificationSendInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	n, err := h.svc.Send(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"sent": n})
}

// MineList godoc
// @Summary  我的通知列表
// @Tags     notification
// @Security BearerAuth
// @Param    page query int false "page"
// @Param    size query int false "size"
// @Param    category query string false "category"
// @Param    only_unread query bool false "仅未读"
// @Router   /api/v1/me/notifications [get]
func (h *NotificationHandler) MineList(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	f := service.NotificationListFilter{
		Page: page, Size: size,
		Category:   c.Query("category"),
		OnlyUnread: c.Query("only_unread") == "true" || c.Query("only_unread") == "1",
	}
	items, total, err := h.svc.ListMine(uid, f)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items, "total": total, "page": page, "size": size})
}

// MineUnreadCount godoc
// @Summary  我的通知未读数
// @Tags     notification
// @Security BearerAuth
// @Router   /api/v1/me/notifications/unread-count [get]
func (h *NotificationHandler) MineUnreadCount(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	n, err := h.svc.UnreadCount(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"unread": n})
}

// MarkRead godoc
// @Summary  通知标记已读
// @Tags     notification
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/me/notifications/{id}/read [post]
func (h *NotificationHandler) MarkRead(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.svc.MarkRead(uid, id); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// MarkAllRead godoc
// @Summary  通知全部已读
// @Tags     notification
// @Security BearerAuth
// @Router   /api/v1/me/notifications/read-all [post]
func (h *NotificationHandler) MarkAllRead(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if err := h.svc.MarkAllRead(uid); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Delete godoc
// @Summary  删除通知
// @Tags     notification
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/me/notifications/{id} [delete]
func (h *NotificationHandler) Delete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.svc.Delete(uid, id); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// ===== 模板管理 =====

// TemplateList godoc
// @Summary  通知模板列表
// @Tags     notification
// @Security BearerAuth
// @Param    q query string false "keyword"
// @Router   /api/v1/notification-templates [get]
func (h *NotificationHandler) TemplateList(c *gin.Context) {
	items, err := h.svc.TemplateList(c.Query("q"))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items})
}

// TemplateCreate godoc
// @Summary  创建通知模板
// @Tags     notification
// @Security BearerAuth
// @Param    body body service.TemplateInput true "template"
// @Router   /api/v1/notification-templates [post]
func (h *NotificationHandler) TemplateCreate(c *gin.Context) {
	var in service.TemplateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	t, err := h.svc.TemplateCreate(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, t)
}

// TemplateUpdate godoc
// @Summary  更新通知模板
// @Tags     notification
// @Security BearerAuth
// @Param    id path int true "id"
// @Param    body body service.TemplateInput true "template"
// @Router   /api/v1/notification-templates/{id} [put]
func (h *NotificationHandler) TemplateUpdate(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.TemplateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	t, err := h.svc.TemplateUpdate(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, t)
}

// TemplateDelete godoc
// @Summary  删除通知模板
// @Tags     notification
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/notification-templates/{id} [delete]
func (h *NotificationHandler) TemplateDelete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.TemplateDelete(id); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
