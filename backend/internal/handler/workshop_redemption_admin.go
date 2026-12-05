package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// 超管「订单兑换管理」（见 service/workshop_redemption_admin.go）。

// AdminRedemptions GET /super/redemptions：全局兑换记录。
func (h *BiliWorkshopHandler) AdminRedemptions(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	merchantID, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)
	accountID, _ := strconv.ParseUint(c.Query("account_id"), 10, 64)
	v, err := h.svc.AdminRedemptions(service.AdminRedemptionFilter{
		Keyword: c.Query("keyword"), MerchantID: uint(merchantID), AccountID: uint(accountID),
		Source: c.Query("source"), Status: c.Query("status"), Page: page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}

// AdminBindingCounts GET /super/binding-counts：每个商城商品的B站绑定数。
func (h *BiliWorkshopHandler) AdminBindingCounts(c *gin.Context) {
	v, err := h.svc.AdminBindingCounts()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}

// AdminRedemption GET /super/redemptions/:id：单条兑换的完整流程。
func (h *BiliWorkshopHandler) AdminRedemption(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid id")
		return
	}
	v, err := h.svc.AdminRedemption(c.Request.Context(), uint(id))
	if errors.Is(err, service.ErrRedemptionNotFound) {
		response.NotFound(c, err.Error())
		return
	}
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}
