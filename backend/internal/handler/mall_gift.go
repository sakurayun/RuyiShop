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

// MallGiftHandler 商品赠送：店铺所有者 / 管理员（本店商品）与超管（任意商品）把商品送给某个用户，可撤销。
// 路由都在 /admin/mall/products/:id 下，由 mall:gift:* 权限 + 商品所属店铺守卫（写需所有者 / 管理员）把关。
type MallGiftHandler struct{ svc *service.GiftService }

func NewMallGift(s *service.GiftService) *MallGiftHandler { return &MallGiftHandler{s} }

func giftError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(c, "赠送记录不存在")
	case errors.Is(err, service.ErrProductNotFound):
		response.NotFound(c, err.Error())
	default:
		response.BadRequest(c, err.Error())
	}
}

// List GET /admin/mall/products/:id/gifts：这个商品的全部赠送。
func (h *MallGiftHandler) List(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.List(c.Request.Context(), id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// Create POST /admin/mall/products/:id/gifts {user_id, sku_id?, permanent, days, hours, note}：赠送给用户（生成赠送订单）。
func (h *MallGiftHandler) Create(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.GiftInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	v, err := h.svc.Create(c.Request.Context(), middleware.CurrentUserID(c), id, in)
	if err != nil {
		giftError(c, err)
		return
	}
	response.OK(c, v)
}

// Revoke POST /admin/mall/products/:id/gifts/:giftId/revoke {reason}：撤销赠送（订单关闭、收回授权）。
func (h *MallGiftHandler) Revoke(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	giftID, err := strconv.ParseUint(c.Param("giftId"), 10, 64)
	if err != nil || giftID == 0 {
		response.BadRequest(c, "赠送记录无效")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	v, err := h.svc.Revoke(c.Request.Context(), middleware.CurrentUserID(c), id, uint(giftID), body.Reason)
	if err != nil {
		giftError(c, err)
		return
	}
	response.OK(c, v)
}

// Users GET /admin/mall/products/:id/gifts/users?q=：找收件人（ID / 手机号 / 用户名 / 昵称）。
func (h *MallGiftHandler) Users(c *gin.Context) {
	rows, err := h.svc.SearchRecipients(c.Request.Context(), c.Query("q"))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}
