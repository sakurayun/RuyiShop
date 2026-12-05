package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type UserHandler struct{ svc *service.UserService }

func NewUser(svc *service.UserService) *UserHandler { return &UserHandler{svc: svc} }

func parseID(c *gin.Context) (uint, bool) {
	id64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid id")
		return 0, false
	}
	return uint(id64), true
}

// List godoc
// @Summary  用户列表
// @Tags     user
// @Security BearerAuth
// @Param    page  query int false "page" default(1)
// @Param    size  query int false "size" default(20)
// @Param    q     query string false "keyword"
// @Success  200 {object} response.Body
// @Router   /api/v1/users [get]
func (h *UserHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 20
	}
	var status []int
	if value, exists := c.GetQuery("status"); exists {
		n, err := strconv.Atoi(value)
		if err != nil || (n != 0 && n != 1) {
			response.BadRequest(c, "invalid status")
			return
		}
		status = append(status, n)
	}
	users, total, err := h.svc.ListEnriched(c.Request.Context(), middleware.CurrentUserID(c), page, size, c.Query("q"), status...)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": users, "total": total, "page": page, "size": size})
}

// Get godoc
// @Summary  用户详情
// @Tags     user
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/users/{id} [get]
func (h *UserHandler) Get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	u, err := h.svc.Get(id)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	response.OK(c, u)
}

// Create godoc
// @Summary  创建用户
// @Tags     user
// @Security BearerAuth
// @Param    body body service.UserCreateInput true "user"
// @Success  200 {object} response.Body
// @Router   /api/v1/users [post]
func (h *UserHandler) Create(c *gin.Context) {
	var in service.UserCreateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	u, err := h.svc.Create(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, u)
}

// Update godoc
// @Summary  更新用户
// @Tags     user
// @Security BearerAuth
// @Param    id path int true "id"
// @Param    body body service.UserUpdateInput true "user"
// @Success  200 {object} response.Body
// @Router   /api/v1/users/{id} [put]
func (h *UserHandler) Update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.UserUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	op := middleware.CurrentUserID(c)
	u, err := h.svc.Update(c.Request.Context(), op, id, in)
	if err != nil {
		if errors.Is(err, service.ErrForbiddenSensitiveRole) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, u)
}

// Delete godoc 已废弃：用户不允许删除，仅可通过更新 status 进行禁用/启用。

type idsReq struct {
	IDs []uint `json:"ids"`
}

// AssignRoles godoc
// @Summary  分配角色（覆盖）
// @Tags     user
// @Security BearerAuth
// @Param    id   path int true "id"
// @Param    body body idsReq true "role ids"
// @Success  200 {object} response.Body
// @Router   /api/v1/users/{id}/roles [post]
func (h *UserHandler) AssignRoles(c *gin.Context) {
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
	if err := h.svc.AssignRoles(c.Request.Context(), op, id, in.IDs); err != nil {
		if errors.Is(err, service.ErrForbiddenSensitiveRole) {
			response.Forbidden(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
