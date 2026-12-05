package handler

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type RoleHandler struct{ svc *service.RoleService }

func NewRole(svc *service.RoleService) *RoleHandler { return &RoleHandler{svc: svc} }

// List godoc
// @Summary  角色列表
// @Tags     role
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/roles [get]
func (h *RoleHandler) List(c *gin.Context) {
	rs, err := h.svc.List()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rs)
}

// Get godoc
// @Summary  角色详情
// @Tags     role
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/roles/{id} [get]
func (h *RoleHandler) Get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	r, err := h.svc.Get(id)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	response.OK(c, r)
}

// Create godoc
// @Summary  创建角色
// @Tags     role
// @Security BearerAuth
// @Param    body body service.RoleInput true "role"
// @Success  200 {object} response.Body
// @Router   /api/v1/roles [post]
func (h *RoleHandler) Create(c *gin.Context) {
	var in service.RoleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	r, err := h.svc.Create(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, r)
}

// Update godoc
// @Summary  更新角色
// @Tags     role
// @Security BearerAuth
// @Param    id path int true "id"
// @Param    body body service.RoleInput true "role"
// @Success  200 {object} response.Body
// @Router   /api/v1/roles/{id} [put]
func (h *RoleHandler) Update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.RoleInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	r, err := h.svc.Update(id, in)
	if err != nil {
		if errors.Is(err, service.ErrSensitiveRoleImmutable) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, r)
}

// Delete godoc
// @Summary  删除角色
// @Tags     role
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/roles/{id} [delete]
func (h *RoleHandler) Delete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(id); err != nil {
		if errors.Is(err, service.ErrSensitiveRoleImmutable) {
			response.Forbidden(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AssignPermissions godoc
// @Summary  设置权限节点（覆盖）
// @Tags     role
// @Security BearerAuth
// @Param    id   path int true "id"
// @Param    body body idsReq true "permission ids"
// @Success  200 {object} response.Body
// @Router   /api/v1/roles/{id}/permissions [post]
func (h *RoleHandler) AssignPermissions(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in idsReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	op := middleware.CurrentUserID(c)
	if err := h.svc.AssignPermissions(c.Request.Context(), op, id, in.IDs); err != nil {
		if errors.Is(err, service.ErrForbiddenSensitiveRole) {
			response.Forbidden(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
