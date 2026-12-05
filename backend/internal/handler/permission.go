package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type PermissionHandler struct{ svc *service.PermissionService }

func NewPermission(svc *service.PermissionService) *PermissionHandler {
	return &PermissionHandler{svc: svc}
}

// List godoc
// @Summary  权限节点列表（按 group 分组返回）
// @Tags     permission
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/permissions [get]
func (h *PermissionHandler) List(c *gin.Context) {
	ps, err := h.svc.List()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, ps)
}
