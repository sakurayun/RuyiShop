package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// 后台「授权发放」：应用程序商品的授权用户列表、入账流水、手动发放与收回、订单授权的撤销与恢复。
// 路由都挂在 /admin/mall/products/:id 下（商品权限 + 商家守卫），子资源一律按 :id 校验归属（C1）。

// ListAppEntitlements godoc
// @Summary  应用程序商品的授权用户列表
// @Tags     mall-app
// @Security BearerAuth
// @Param    id   path  int    true  "商品 ID"
// @Param    q    query string false "用户 ID / 用户名 / 昵称"
// @Param    page query int    false "页码"
// @Param    size query int    false "每页条数"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/app-entitlements [get]
func (h *MallAppHandler) ListAppEntitlements(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("size"))
	items, total, err := h.svc.ListAppEntitlements(c.Request.Context(), pid, c.Query("q"), page, size)
	if err != nil {
		h.writeGrantErr(c, err)
		return
	}
	if page < 1 {
		page = 1
	}
	if size <= 0 || size > 100 {
		size = 20
	}
	response.OK(c, gin.H{"items": items, "total": total, "page": page, "size": size})
}

// ListAppGrants godoc
// @Summary  某用户在本商品下的授权入账流水
// @Tags     mall-app
// @Security BearerAuth
// @Param    id     path int true "商品 ID"
// @Param    userId path int true "用户 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/app-entitlements/{userId}/grants [get]
func (h *MallAppHandler) ListAppGrants(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	uid, ok := parseNamedUint(c, "userId")
	if !ok {
		return
	}
	items, err := h.svc.ListAppGrants(c.Request.Context(), pid, uid)
	if err != nil {
		h.writeGrantErr(c, err)
		return
	}
	response.OK(c, items)
}

// ManualAppGrant godoc
// @Summary  手动发放应用授权时长
// @Tags     mall-app
// @Security BearerAuth
// @Param    id   path int                         true "商品 ID"
// @Param    body body service.AppManualGrantInput true "发放内容"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/app-entitlements/grants [post]
func (h *MallAppHandler) ManualAppGrant(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AppManualGrantInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请选择发放对象")
		return
	}
	row, err := h.svc.ManualAppGrant(c.Request.Context(), pid, middleware.CurrentUserID(c), in)
	if err != nil {
		h.writeGrantErr(c, err)
		return
	}
	response.OK(c, row)
}

// RevokeManualAppGrant godoc
// @Summary  收回一笔手动发放的授权
// @Tags     mall-app
// @Security BearerAuth
// @Param    id      path int true "商品 ID"
// @Param    grantId path int true "入账 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/app-entitlements/grants/{grantId} [delete]
func (h *MallAppHandler) RevokeManualAppGrant(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	gid, ok := parseNamedUint(c, "grantId")
	if !ok {
		return
	}
	row, err := h.svc.RevokeManualAppGrant(c.Request.Context(), pid, gid)
	if err != nil {
		h.writeGrantErr(c, err)
		return
	}
	response.OK(c, row)
}

// SuspendOrderAppGrant godoc
// @Summary  撤销一笔通过下单获得的授权（可恢复）
// @Tags     mall-app
// @Security BearerAuth
// @Param    id      path int                          true  "商品 ID"
// @Param    grantId path int                          true  "入账 ID"
// @Param    body    body service.AppGrantSuspendInput false "撤销原因"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/app-entitlements/grants/{grantId}/suspend [post]
func (h *MallAppHandler) SuspendOrderAppGrant(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	gid, ok := parseNamedUint(c, "grantId")
	if !ok {
		return
	}
	var in service.AppGrantSuspendInput
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&in); err != nil {
			response.BadRequest(c, "请求格式错误")
			return
		}
	}
	row, err := h.svc.SuspendOrderAppGrant(c.Request.Context(), pid, gid, middleware.CurrentUserID(c), in)
	if err != nil {
		h.writeGrantErr(c, err)
		return
	}
	response.OK(c, row)
}

// RestoreOrderAppGrant godoc
// @Summary  恢复一笔被撤销的订单授权
// @Tags     mall-app
// @Security BearerAuth
// @Param    id      path int true "商品 ID"
// @Param    grantId path int true "入账 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/app-entitlements/grants/{grantId}/restore [post]
func (h *MallAppHandler) RestoreOrderAppGrant(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	gid, ok := parseNamedUint(c, "grantId")
	if !ok {
		return
	}
	row, err := h.svc.RestoreOrderAppGrant(c.Request.Context(), pid, gid)
	if err != nil {
		h.writeGrantErr(c, err)
		return
	}
	response.OK(c, row)
}

// SearchAppGrantUsers godoc
// @Summary  搜索发放对象（用户 ID / 用户名 / 昵称）
// @Tags     mall-app
// @Security BearerAuth
// @Param    id path  int    true "商品 ID"
// @Param    q  query string true "关键字"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/app-entitlements/users [get]
func (h *MallAppHandler) SearchAppGrantUsers(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	users, err := h.svc.SearchAppGrantUsers(c.Request.Context(), pid, c.Query("q"))
	if err != nil {
		h.writeGrantErr(c, err)
		return
	}
	response.OK(c, users)
}

func (h *MallAppHandler) writeGrantErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAppGrantNotFound),
		errors.Is(err, service.ErrAppGrantUserNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrAppGrantNotManual),
		errors.Is(err, service.ErrAppGrantNotOrder),
		errors.Is(err, service.ErrAppGrantSuspended),
		errors.Is(err, service.ErrAppGrantNotSuspended),
		errors.Is(err, service.ErrAppGrantRevoked),
		errors.Is(err, service.ErrAppGrantDuration),
		errors.Is(err, service.ErrAppGrantTooLong),
		errors.Is(err, service.ErrAppGrantNoteTooLong):
		response.BadRequest(c, err.Error())
	default:
		h.writeErr(c, err)
	}
}
