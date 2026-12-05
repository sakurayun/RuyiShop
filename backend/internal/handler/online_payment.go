package handler

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

type OnlinePaymentHandler struct {
	svc *service.OnlinePaymentService
	db  *gorm.DB
}

func NewOnlinePayment(svc *service.OnlinePaymentService, db *gorm.DB) *OnlinePaymentHandler {
	return &OnlinePaymentHandler{svc: svc, db: db}
}

func (h *OnlinePaymentHandler) Access(c *gin.Context) {
	ok, err := h.svc.CanUse(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, "无法读取支付服务状态")
		return
	}
	response.OK(c, gin.H{"allowed": ok})
}

func (h *OnlinePaymentHandler) requireAccess(c *gin.Context) bool {
	ok, err := h.svc.CanUse(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, "无法读取支付服务状态")
		return false
	}
	if !ok {
		response.Forbidden(c, service.ErrOnlinePaymentBeta.Error())
		return false
	}
	return true
}

func (h *OnlinePaymentHandler) Settings(c *gin.Context) {
	cfg, err := h.svc.Settings(c.Request.Context())
	if err != nil {
		response.ServerError(c, "无法读取支付设置")
		return
	}
	response.OK(c, cfg)
}

func (h *OnlinePaymentHandler) SaveSettings(c *gin.Context) {
	var in struct {
		BetaMode *bool `json:"beta_mode"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.BetaMode == nil {
		response.BadRequest(c, "请提供支付内测模式开关")
		return
	}
	cfg := service.OnlinePaymentSettings{BetaMode: *in.BetaMode}
	if err := h.svc.SaveSettings(c.Request.Context(), middleware.CurrentUserID(c), cfg); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, cfg)
}

func (h *OnlinePaymentHandler) Gateways(c *gin.Context) {
	rows, err := h.svc.Gateways()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}
func (h *OnlinePaymentHandler) SaveGateway(c *gin.Context) {
	var in service.GatewayInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	id, parseErr := strconv.ParseUint(c.Param("id"), 10, 64)
	if c.Param("id") != "" && (parseErr != nil || id == 0) {
		response.BadRequest(c, "网关编号无效")
		return
	}
	row, err := h.svc.SaveGateway(uint(id), in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}
func (h *OnlinePaymentHandler) Authorize(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var in struct {
		Authorized bool `json:"authorized"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || id == 0 {
		response.BadRequest(c, "无效的店铺授权请求")
		return
	}
	if err := h.svc.AuthorizeMerchant(uint(id), in.Authorized); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
func (h *OnlinePaymentHandler) merchant(c *gin.Context, action string) (uint, bool) {
	id, _ := strconv.ParseUint(c.GetHeader("X-Merchant-Id"), 10, 64)
	ok, err := service.CanAccessMerchant(h.db, middleware.CurrentUserID(c), uint(id), action)
	if err != nil || id == 0 || !ok {
		response.NotFound(c, "店铺不存在或无权访问")
		return 0, false
	}
	return uint(id), true
}
func (h *OnlinePaymentHandler) ShopConfig(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	id, ok := h.merchant(c, service.MerchantActionRead)
	if !ok {
		return
	}
	cfg, err := h.svc.MerchantConfig(id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	options := []service.OnlineGatewayOption{}
	if cfg.Authorized {
		rows, err := h.svc.Gateways()
		if err != nil {
			response.ServerError(c, err.Error())
			return
		}
		for _, r := range rows {
			if r.IsEnabled {
				options = append(options, service.OnlineGatewayOption{ID: r.ID, Name: r.Name, PayTypes: r.PayTypes})
			}
		}
	}
	response.OK(c, gin.H{"config": cfg, "gateways": options})
}
func (h *OnlinePaymentHandler) SaveShopConfig(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	id, ok := h.merchant(c, service.MerchantActionWrite)
	if !ok {
		return
	}
	var in struct {
		Enabled    bool   `json:"enabled"`
		GatewayIDs []uint `json:"gateway_ids"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.ConfigureMerchant(id, in.Enabled, in.GatewayIDs); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
func (h *OnlinePaymentHandler) Options(c *gin.Context) {
	ok, err := h.svc.CanUse(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, "无法读取支付服务状态")
		return
	}
	if !ok {
		response.OK(c, []service.OnlineGatewayOption{})
		return
	}
	ids := []uint{}
	for _, raw := range strings.Split(c.Query("merchant_ids"), ",") {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 {
			response.BadRequest(c, "店铺参数无效")
			return
		}
		ids = append(ids, uint(id))
	}
	if len(ids) > 200 {
		response.BadRequest(c, "店铺过多")
		return
	}
	rows, err := h.svc.AvailableGateways(ids)
	if err != nil {
		response.BadRequest(c, "无法查询支付方式")
		return
	}
	response.OK(c, rows)
}
func (h *OnlinePaymentHandler) Create(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	var in service.OnlineCheckoutInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Create(c.Request.Context(), middleware.CurrentUserID(c), in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}
func (h *OnlinePaymentHandler) Get(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	row, err := h.svc.Get(c.Request.Context(), middleware.CurrentUserID(c), c.Param("code"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}
func (h *OnlinePaymentHandler) Refresh(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	row, err := h.svc.Refresh(c.Request.Context(), middleware.CurrentUserID(c), c.Param("code"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}
func (h *OnlinePaymentHandler) Cancel(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	if err := h.svc.Cancel(c.Request.Context(), middleware.CurrentUserID(c), c.Param("code")); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
func (h *OnlinePaymentHandler) Notify(c *gin.Context) {
	if err := c.Request.ParseForm(); err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	if err := h.svc.Notify(c.Request.Context(), c.Request.Form); err != nil {
		c.String(http.StatusBadRequest, "fail")
		return
	}
	c.String(http.StatusOK, "success")
}
func (h *OnlinePaymentHandler) OrderRecord(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	var order model.Order
	if err := h.db.Where("code = ?", c.Param("code")).First(&order).Error; err != nil {
		response.NotFound(c, "订单不存在")
		return
	}
	uid := middleware.CurrentUserID(c)
	if order.BuyerUserID != uid {
		ok, err := service.CanAccessMerchant(h.db, uid, order.MerchantID, service.MerchantActionRead)
		if err != nil || !ok {
			response.NotFound(c, "订单不存在")
			return
		}
	}
	row, err := h.svc.OrderRecord(order.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, row)
}
func (h *OnlinePaymentHandler) Settlements(c *gin.Context) {
	if !h.requireAccess(c) {
		return
	}
	id, ok := h.merchant(c, service.MerchantActionRead)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	if page < 1 {
		page = 1
	}
	rows := []model.PaymentAllocation{}
	q := h.db.Model(&model.PaymentAllocation{}).Where("merchant_id = ?", id)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		response.ServerError(c, err.Error())
		return
	}
	var amount string
	if err := h.db.Model(&model.PaymentAllocation{}).Select("COALESCE(SUM(amount),0)::text").Where("merchant_id = ? AND status = ?", id, "payable").Scan(&amount).Error; err != nil {
		response.ServerError(c, err.Error())
		return
	}
	if err := q.Order("id DESC").Offset((page - 1) * 50).Limit(50).Find(&rows).Error; err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"rows": rows, "total": total, "payable_amount": amount, "page": page})
}
