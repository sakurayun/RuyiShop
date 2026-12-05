package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// 全局订单兑换、兑换状态，以及超管的「兑换统计」（见 service/workshop_redeem_any.go）。

func redeemMeta(c *gin.Context) service.WorkshopRedeemMeta {
	return service.WorkshopRedeemMeta{ClientID: middleware.OAuthClientID(c), IP: c.ClientIP()}
}

// redeemError 被禁用时 403（客户端据此提示联系管理员），其余 400。
func redeemError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrWorkshopRedeemBlocked) {
		response.Forbidden(c, err.Error())
		return
	}
	response.BadRequest(c, err.Error())
}

// RedeemAny POST /mall/workshop/redeem：只输入B站订单号，在全部已接入店铺里查单并兑换。
func (h *BiliWorkshopHandler) RedeemAny(c *gin.Context) {
	var in service.WorkshopRedeemAnyInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	res, err := h.svc.RedeemAnyGuarded(c.Request.Context(), middleware.CurrentUserID(c), in, redeemMeta(c))
	if err != nil {
		redeemError(c, err)
		return
	}
	if res.Order != nil {
		buyerOrder(res.Order)
	}
	response.OK(c, res)
}

// MyRedeemStatus GET /me/workshop-redeem-status：是否被禁用、已连续失败几次。
func (h *BiliWorkshopHandler) MyRedeemStatus(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	st, err := h.svc.RedeemStatus(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, st)
}

// ===== 超管：兑换统计 =====

func (h *BiliWorkshopHandler) AdminRedeemStats(c *gin.Context) {
	st, err := h.svc.AdminRedeemStats()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, st)
}

func (h *BiliWorkshopHandler) AdminRedeemAttempts(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))
	uid, _ := strconv.ParseUint(c.Query("user_id"), 10, 64)
	rows, total, err := h.svc.AdminRedeemAttempts(service.WorkshopRedeemAttemptFilter{
		UserID: uint(uid), Result: c.Query("result"), Entry: c.Query("entry"), Keyword: c.Query("keyword"), Page: page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

func (h *BiliWorkshopHandler) AdminRedeemGuards(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))
	rows, total, err := h.svc.AdminRedeemGuards(service.WorkshopRedeemGuardFilter{
		Status: c.Query("status"), Keyword: c.Query("keyword"), Page: page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// AdminRedeemReset POST /redeem/guards/:userID/reset {note}：解除禁用并清零。
func (h *BiliWorkshopHandler) AdminRedeemReset(c *gin.Context) { h.adminRedeemSet(c, false) }

// AdminRedeemBlock POST /redeem/guards/:userID/block {note}：手动禁用兑换。
func (h *BiliWorkshopHandler) AdminRedeemBlock(c *gin.Context) { h.adminRedeemSet(c, true) }

func (h *BiliWorkshopHandler) adminRedeemSet(c *gin.Context, block bool) {
	uid, err := strconv.ParseUint(c.Param("userID"), 10, 64)
	if err != nil || uid == 0 {
		response.BadRequest(c, "无效用户")
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	_ = c.ShouldBindJSON(&in)
	op := middleware.CurrentUserID(c)
	var g any
	if block {
		g, err = h.svc.AdminBlockRedeemGuard(op, uint(uid), in.Note)
	} else {
		g, err = h.svc.AdminResetRedeemGuard(op, uint(uid), in.Note)
	}
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, g)
}
