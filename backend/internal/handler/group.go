package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type GroupHandler struct{ svc *service.GroupService }

func NewGroup(svc *service.GroupService) *GroupHandler { return &GroupHandler{svc: svc} }

// List godoc
// @Summary  用户组列表
// @Tags     group
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/groups [get]
func (h *GroupHandler) List(c *gin.Context) {
	gs, err := h.svc.List()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gs)
}

// Get godoc
// @Summary  用户组详情
// @Tags     group
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/groups/{id} [get]
func (h *GroupHandler) Get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	g, err := h.svc.Get(id)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	response.OK(c, g)
}

// Create godoc
// @Summary  创建用户组
// @Tags     group
// @Security BearerAuth
// @Param    body body service.GroupInput true "group"
// @Success  200 {object} response.Body
// @Router   /api/v1/groups [post]
func (h *GroupHandler) Create(c *gin.Context) {
	var in service.GroupInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	g, err := h.svc.Create(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, g)
}

// Update godoc
// @Summary  更新用户组
// @Tags     group
// @Security BearerAuth
// @Param    id path int true "id"
// @Param    body body service.GroupInput true "group"
// @Success  200 {object} response.Body
// @Router   /api/v1/groups/{id} [put]
func (h *GroupHandler) Update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.GroupInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	g, err := h.svc.Update(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, g)
}

// Delete godoc
// @Summary  删除用户组
// @Tags     group
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/groups/{id} [delete]
func (h *GroupHandler) Delete(c *gin.Context) {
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

// AssignUsers godoc
// @Summary  设置用户（覆盖）
// @Tags     group
// @Security BearerAuth
// @Param    id   path int true "id"
// @Param    body body idsReq true "user ids"
// @Success  200 {object} response.Body
// @Router   /api/v1/groups/{id}/users [post]
func (h *GroupHandler) AssignUsers(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in idsReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.AssignUsers(id, in.IDs); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AssignRoles godoc
// @Summary  设置角色（覆盖）
// @Tags     group
// @Security BearerAuth
// @Param    id   path int true "id"
// @Param    body body idsReq true "role ids"
// @Success  200 {object} response.Body
// @Router   /api/v1/groups/{id}/roles [post]
func (h *GroupHandler) AssignRoles(c *gin.Context) {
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
