package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MenuHandler struct{ svc *service.MenuService }

func NewMenu(svc *service.MenuService) *MenuHandler { return &MenuHandler{svc: svc} }

// MyMenus godoc
// @Summary  当前用户可见菜单（树形）
// @Tags     menu
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/menu [get]
func (h *MenuHandler) MyMenus(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	tree, err := h.svc.MyMenus(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, tree)
}

// List godoc
// @Summary  全部菜单（管理）
// @Tags     menu
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/menus [get]
func (h *MenuHandler) List(c *gin.Context) {
	ms, err := h.svc.ListAll()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, ms)
}

func (h *MenuHandler) Get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	m, err := h.svc.Get(id)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	response.OK(c, m)
}

func (h *MenuHandler) Create(c *gin.Context) {
	var in service.MenuInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	m, err := h.svc.Create(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, m)
}

func (h *MenuHandler) Update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.MenuInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	m, err := h.svc.Update(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, m)
}

func (h *MenuHandler) Delete(c *gin.Context) {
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

func (h *MenuHandler) AssignRoles(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in idsReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.AssignRoles(id, in.IDs); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
