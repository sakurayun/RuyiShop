package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type CartHandler struct {
	svc *service.CartService
}

func NewCart(svc *service.CartService) *CartHandler { return &CartHandler{svc: svc} }

// ====== 用户侧 ======

// MyList GET /api/v1/me/cart
func (h *CartHandler) MyList(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	items, err := h.svc.List(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, items)
}

// Add POST /api/v1/me/cart/items
func (h *CartHandler) Add(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	var in service.AddCartInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	item, err := h.svc.Add(uid, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, item)
}

// SetQty PUT /api/v1/me/cart/items/:id  {qty?} {currency_code?} {pay_channel?}
func (h *CartHandler) SetQty(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var body service.UpdateCartInput
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	item, err := h.svc.Update(uid, uint(id), body)
	if err != nil {
		if errors.Is(err, service.ErrCartItemNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, item)
}

// SetPayment PUT /api/v1/me/cart/payment  {item_ids, currency_code, pay_channel}
func (h *CartHandler) SetPayment(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	var body service.UpdateCartPaymentInput
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.UpdatePayment(uid, body); err != nil {
		if errors.Is(err, service.ErrCartItemNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	items, err := h.svc.List(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, items)
}

// Remove DELETE /api/v1/me/cart/items/:id
func (h *CartHandler) Remove(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if err := h.svc.Remove(uid, uint(id)); err != nil {
		if errors.Is(err, service.ErrCartItemNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Clear DELETE /api/v1/me/cart
func (h *CartHandler) Clear(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	if err := h.svc.Clear(uid); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// ====== 管理员侧 ======

// AdminListUsers GET /api/v1/admin/carts?user_id&merchant_id&keyword&page&size
func (h *CartHandler) AdminListUsers(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	uid64, _ := strconv.ParseUint(c.Query("user_id"), 10, 64)
	mid64, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)

	rows, total, err := h.svc.AdminListUsers(service.AdminCartListInput{
		UserID:     uint(uid64),
		MerchantID: uint(mid64),
		Keyword:    c.Query("keyword"),
		Page:       page,
		Size:       size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"rows": rows, "total": total, "page": page, "size": size})
}

// AdminGetUserCart GET /api/v1/admin/carts/users/:userId
func (h *CartHandler) AdminGetUserCart(c *gin.Context) {
	uid64, _ := strconv.ParseUint(c.Param("userId"), 10, 64)
	items, err := h.svc.AdminGetUserCart(uint(uid64))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, items)
}

// AdminRemoveItem DELETE /api/v1/admin/carts/items/:id
func (h *CartHandler) AdminRemoveItem(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	if err := h.svc.AdminRemoveItem(uint(id)); err != nil {
		if errors.Is(err, service.ErrCartItemNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
