package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type OrderAddressHandler struct {
	svc *service.OrderAddressService
}

func NewOrderAddress(svc *service.OrderAddressService) *OrderAddressHandler {
	return &OrderAddressHandler{svc: svc}
}

func mapAddrChangeErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAddrChangeNotFound), errors.Is(err, service.ErrOrderNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrOrderForbidden):
		response.Forbidden(c, err.Error())
	case errors.Is(err, service.ErrAddrChangeForbid),
		errors.Is(err, service.ErrAddressForbid),
		errors.Is(err, service.ErrGiftAddrNotAllowed):
		response.Forbidden(c, err.Error())
	case errors.Is(err, service.ErrAddrChangeBadStatus),
		errors.Is(err, service.ErrAddrChangePending),
		errors.Is(err, service.ErrAddrChangeShipped),
		errors.Is(err, service.ErrAddrOrderNoAddress),
		errors.Is(err, service.ErrAddrAlreadySet),
		errors.Is(err, service.ErrAddrOrderNotPhysical),
		errors.Is(err, service.ErrAddrOrderNotEditable),
		errors.Is(err, service.ErrAddressNotFound):
		response.BadRequest(c, err.Error())
	default:
		response.BadRequest(c, err.Error())
	}
}

// === 用户侧 ===

// MyList GET /api/v1/mall/orders/:code/address-changes  列出某订单的改址记录（用户）。
func (h *OrderAddressHandler) MyList(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	rows, err := h.svc.ListByOrder(code)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	// 简单越权校验：只要订单确实有任意属于该用户的请求，或当前用户是该订单 buyer，否则置空
	// service.ListByOrder 不带身份过滤；这里做个旁路校验：
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		if r.RequestedBy == uid {
			out = append(out, r)
		}
	}
	response.OK(c, out)
}

// MyCreate POST /api/v1/mall/orders/:code/address-changes
func (h *OrderAddressHandler) MyCreate(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	var in service.CreateChangeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.CreateRequest(code, uid, in)
	if err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	response.OK(c, row)
}

// MyCancel POST /api/v1/mall/orders/:code/address-changes/:id/cancel
func (h *OrderAddressHandler) MyCancel(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if err := h.svc.CancelRequest(code, uid, uint(id)); err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// MySetAddress PUT /api/v1/mall/orders/:code/address  body: { address_id }
// 用户为"未关联收货地址的实体订单"补录地址（无审批）。
func (h *OrderAddressHandler) MySetAddress(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	var body struct {
		AddressID uint `json:"address_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.SetAddressIfMissing(code, uid, body.AddressID)
	if err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	response.OK(c, row)
}

// MyGiftSetAddress PUT /api/v1/mall/orders/:code/gift-address
// 礼物订单专属：截止时间前用户直接改址（无审批，可多次）。
func (h *OrderAddressHandler) MyGiftSetAddress(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	var in service.CreateChangeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	addr, err := h.svc.DirectChangeGiftAddress(code, uid, in)
	if err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	response.OK(c, addr)
}

// === 商家/管理员侧 ===

// AdminList GET /api/v1/admin/mall/orders/:code/address-changes
func (h *OrderAddressHandler) AdminList(c *gin.Context) {
	code := c.Param("code")
	if err := h.svc.EnsureAdminOrderAccess(code, middleware.CurrentUserID(c), service.MerchantActionRead); err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	rows, err := h.svc.ListByOrder(code)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

type reviewBody struct {
	Note string `json:"note"`
}

// AdminSetAddress PUT /api/v1/admin/mall/orders/:code/address
// 管理员后台直接修改该订单的收货地址（仅此订单生效，无需审批）。
func (h *OrderAddressHandler) AdminSetAddress(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	code := c.Param("code")
	if err := h.svc.EnsureAdminOrderAccess(code, uid, service.MerchantActionWrite); err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	var in service.CreateChangeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	addr, err := h.svc.AdminSetAddress(code, uid, in)
	if err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	response.OK(c, addr)
}

// AdminApprove POST /api/v1/admin/mall/orders/:code/address-changes/:id/approve
func (h *OrderAddressHandler) AdminApprove(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	code := c.Param("code")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var body reviewBody
	_ = c.ShouldBindJSON(&body)
	if err := h.svc.EnsureAdminOrderAccess(code, uid, service.MerchantActionWrite); err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	if err := h.svc.Approve(code, uid, uint(id), body.Note); err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AdminReject POST /api/v1/admin/mall/orders/:code/address-changes/:id/reject
func (h *OrderAddressHandler) AdminReject(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	code := c.Param("code")
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var body reviewBody
	_ = c.ShouldBindJSON(&body)
	if err := h.svc.EnsureAdminOrderAccess(code, uid, service.MerchantActionWrite); err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	if err := h.svc.Reject(code, uid, uint(id), body.Note); err != nil {
		mapAddrChangeErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}
