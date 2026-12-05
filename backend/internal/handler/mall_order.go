package handler

import (
	"encoding/csv"
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MallOrderHandler struct {
	pricing   *service.PricingService
	orders    *service.OrderService
	logistics *service.LogisticsService
	addrChg   *service.OrderAddressService
	batch     *service.BatchOrderService
	gifts     *service.GiftService
}

func NewMallOrder(pricing *service.PricingService, orders *service.OrderService, logistics *service.LogisticsService) *MallOrderHandler {
	return &MallOrderHandler{pricing: pricing, orders: orders, logistics: logistics}
}

// AttachAddressChange 注入地址改址服务，用于发货前置校验。
func (h *MallOrderHandler) AttachAddressChange(svc *service.OrderAddressService) {
	h.addrChg = svc
}

// AttachGifts 注入商品赠送服务：赠送订单的详情附带赠送信息（谁送的、时长、到期 / 撤销）。
func (h *MallOrderHandler) AttachGifts(svc *service.GiftService) {
	h.gifts = svc
}

// AttachBatchOrder 注入批量派单服务，用于在订单详情附带礼物订单改址状态。
func (h *MallOrderHandler) AttachBatchOrder(svc *service.BatchOrderService) {
	h.batch = svc
}

// Preview godoc
// @Summary  下单价格预览（实时）
// @Tags     mall-order
// @Security BearerAuth
// @Param    body body service.PreviewInput true "preview"
// @Success  200 {object} response.Body
// @Router   /api/v1/mall/orders/preview [post]
func (h *MallOrderHandler) Preview(c *gin.Context) {
	var in service.PreviewInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	pv, err := h.pricing.Preview(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, pv)
}

// Create 下单 = 立即扣款 + completed
func (h *MallOrderHandler) Create(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	var in service.CreateOrderInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	order, pv, err := h.orders.Create(c.Request.Context(), uid, in)
	if err != nil {
		if errors.Is(err, service.ErrOrderInvalid) {
			c.JSON(400, gin.H{"code": 400, "msg": service.ViolationMessage(pv), "data": pv})
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"order": order, "preview": pv})
}

// ClaimFree 免费领取：0 元规格一键下单。同一规格已经有了就返回那笔订单（already=true）。
// POST /api/v1/mall/orders/free-claim {sku_code}
func (h *MallOrderHandler) ClaimFree(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	var in struct {
		SkuCode string `json:"sku_code"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.SkuCode == "" {
		response.BadRequest(c, "请选择要领取的规格")
		return
	}
	res, err := h.orders.ClaimFree(c.Request.Context(), uid, in.SkuCode)
	if err != nil {
		if errors.Is(err, service.ErrFreeClaimSku) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	if res.Order != nil {
		buyerOrder(res.Order)
	}
	response.OK(c, res)
}

// CreateBatch 购物车一次性下单：所有 items 合并到一个订单。
// POST /api/v1/mall/orders/batch
func (h *MallOrderHandler) CreateBatch(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	var in service.BatchOrderInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	order, previews, err := h.orders.CreateBatch(c.Request.Context(), uid, in)
	if err != nil {
		if errors.Is(err, service.ErrOrderInvalid) {
			c.JSON(400, gin.H{"code": 400, "msg": service.ViolationMessage(previews...), "data": previews})
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"order": order, "previews": previews})
}

// MyList 当前用户订单（附 product_type + shipment 摘要）
func (h *MallOrderHandler) MyList(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.orders.ListEnriched(service.OrderListInput{
		BuyerUserID:    uid,
		Status:         c.Query("status"),
		ProductType:    c.Query("product_type"),
		ShipmentStatus: c.Query("shipment_status"),
		Page:           page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	for i := range rows {
		buyerOrder(&rows[i].Order)
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// buyerOrder 买家看到的订单：去掉经办人、批量派单任务这些后台字段。
func buyerOrder(o *model.Order) {
	o.AssigneeUserID, o.BatchTaskID = 0, 0
}

// buyerShipment 买家看到的物流：不带店主的寄件手机号和发货备注。
func buyerShipment(ship *model.OrderShipment) *model.OrderShipment {
	if ship == nil {
		return nil
	}
	cp := *ship
	cp.SenderPhone, cp.Note = "", ""
	return &cp
}

// AdminList 管理订单视图（附 product_type + shipment 摘要 + 各状态计数）
func (h *MallOrderHandler) AdminList(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	merchantID, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)
	in := service.OrderListInput{
		MerchantID:     uint(merchantID),
		Status:         c.Query("status"),
		ProductType:    c.Query("product_type"),
		ShipmentStatus: c.Query("shipment_status"),
		Channel:        c.Query("channel"),
		Keyword:        c.Query("q"),
		Page:           page, Size: size,
	}
	in, err := h.orders.ScopeListInput(middleware.CurrentUserID(c), service.MerchantActionRead, in)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	rows, total, err := h.orders.ListEnriched(in)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	// 运营信息：来源 / B站兑换 / 应用授权；概况只看店铺范围，不随筛选变化
	if err := h.orders.AttachOps(c.Request.Context(), rows); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	opsSummary, err := h.orders.OpsSummary(c.Request.Context(), in)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	// 统计按 status 计数时忽略 status 过滤本身（否则非当前 tab 永远是 0）
	countIn := in
	countIn.Status = ""
	statusCounts, err := h.orders.CountByStatus(countIn)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{
		"items":         rows,
		"total":         total,
		"page":          page,
		"size":          size,
		"status_counts": statusCounts,
		"ops_summary":   opsSummary,
	})
}

// AdminSetStatus 管理员直接修改订单状态（在订单列表行内 inline 切换用）。
func (h *MallOrderHandler) AdminSetStatus(c *gin.Context) {
	code := c.Param("code")
	var in struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.orders.CanAccessOrderCode(c.Request.Context(), middleware.CurrentUserID(c), code, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	order, err := h.orders.AdminSetStatus(c.Request.Context(), code, in.Status)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, order)
}

// Get 用户侧订单详情（附 product_type / shipment）。
func (h *MallOrderHandler) Get(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	d, err := h.orders.GetByCode(code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if d.Order.BuyerUserID != uid {
		response.Forbidden(c, "not your order")
		return
	}
	h.writeOrderDetail(c, code, d, nil, true)
}

// AdminGet 管理侧订单详情，鉴权由路由层的 mall:order:read 权限控制。
func (h *MallOrderHandler) AdminGet(c *gin.Context) {
	code := c.Param("code")
	d, err := h.orders.GetByCode(code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if err := h.orders.CanAccessMerchantID(c.Request.Context(), middleware.CurrentUserID(c), d.Order.MerchantID, service.MerchantActionRead); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	// 管理侧附买家概要（昵称 / 头像 / B站 UID），与订单列表一致
	extra := gin.H{}
	if buyer, err := h.orders.BuyerSummary(d.Order.BuyerUserID); err == nil && buyer != nil {
		extra["buyer"] = buyer
	}
	// 运营信息：来源、B站兑换、应用授权
	if ops, err := h.orders.AdminOrderOps(c.Request.Context(), &d.Order); err == nil {
		extra["ops"] = ops
	}
	h.writeOrderDetail(c, code, d, extra, false)
}

// writeOrderDetail 统一输出订单详情，避免用户侧和管理侧响应结构漂移；extra 是某一侧额外附带的字段。
// buyer：买家自己看——去掉后台字段（见 buyerOrder）、店主的寄件手机号与发货备注、赠送的经办人与备注。
func (h *MallOrderHandler) writeOrderDetail(c *gin.Context, code string, d *service.OrderDetail, extra gin.H, buyer bool) {
	if buyer {
		buyerOrder(&d.Order)
	}
	resp := gin.H{"order": d.Order, "items": d.Items}
	for k, v := range extra {
		resp[k] = v
	}
	if d.Address != nil {
		resp["address"] = d.Address
	}
	// 商品类型
	_, product, err := h.orders.LoadOrderWithProduct(c.Request.Context(), code)
	if err == nil && product != nil {
		resp["product_type"] = product.ProductType
		resp["product_name"] = product.Name
	}
	// 附 shipment（若有）
	if h.logistics != nil {
		if ship, err := h.logistics.GetByOrderCode(c.Request.Context(), code); err == nil {
			if buyer {
				ship = buyerShipment(ship)
			}
			resp["shipment"] = ship
		}
	}
	// 礼物订单：附改址状态（是否可改址 + 截止时间）
	if h.batch != nil {
		if st := h.batch.GiftAddressStatusForOrder(&d.Order); st != nil {
			resp["gift_address_editable"] = st.Editable
			if st.Deadline != nil {
				resp["gift_address_deadline"] = st.Deadline
			}
		}
	}
	if h.gifts != nil && d.Order.Source == model.OrderSourceGift {
		if g, err := h.gifts.ForOrder(c.Request.Context(), d.Order.ID); err == nil && g != nil {
			if buyer {
				g.Note, g.GrantedBy, g.RevokedBy, g.Granter, g.Revoker = "", 0, nil, nil, nil
			}
			resp["gift"] = g
		}
	}
	if flag, err := h.orders.OrderHasDeckPluginClientDelivery(&d.Order); err == nil {
		resp["deck_plugin_client_delivery"] = flag
	}
	if flag, err := h.orders.OrderHasApplicationDelivery(&d.Order); err == nil {
		resp["application_delivery"] = flag
	}
	if d.MerchantCode != "" {
		resp["merchant_code"] = d.MerchantCode
	}
	if d.MerchantName != "" {
		resp["merchant_name"] = d.MerchantName
	}
	if d.MerchantLogoURL != "" {
		resp["merchant_logo_url"] = d.MerchantLogoURL
	}
	response.OK(c, resp)
}

// ListAssets 列出"已支付订单"的虚拟礼物可下载素材。
// 未登录 → 401；非买家 → 404（不暴露订单存在性）；未支付 → {paid:false, items:[]}。
func (h *MallOrderHandler) ListAssets(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	res, err := h.orders.ListOrderAssets(code, uid)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, res)
}

// GetShipment 用户侧读取自己订单物流（缓存）。
func (h *MallOrderHandler) GetShipment(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	d, err := h.orders.GetByCode(code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if d.Order.BuyerUserID != uid {
		response.Forbidden(c, "not your order")
		return
	}
	ship, err := h.logistics.GetByOrderCode(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrShipmentNotFound) {
			response.NotFound(c, "shipment not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, buyerShipment(ship))
}

// ShipmentRefreshInput 刷新物流的可选请求体：用户 / 管理员在弹窗或抽屉里补填的收件人手机号后四位。
type ShipmentRefreshInput struct {
	PhoneTail string `json:"phone_tail"`
}

// UserRefreshShipment 用户手动刷新（带冷却）。
func (h *MallOrderHandler) UserRefreshShipment(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	// 请求体可选（不带 = 用自动推断的手机尾号）。
	var body ShipmentRefreshInput
	_ = c.ShouldBindJSON(&body)
	// 验证订单归属
	d, err := h.orders.GetByCode(code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if d.Order.BuyerUserID != uid {
		response.Forbidden(c, "not your order")
		return
	}
	ship, err := h.logistics.GetByOrderCode(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrShipmentNotFound) {
			response.NotFound(c, "shipment not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	updated, err := h.logistics.Refresh(c.Request.Context(), ship, service.RefreshOptions{
		Force: true, IsAdmin: false, UserID: uid, PhoneTail: body.PhoneTail,
	})
	if err != nil {
		if errors.Is(err, service.ErrUserRefreshCooldown) {
			response.TooManyRequests(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrLogisticsPhoneRequired) {
			response.ShipmentPhoneRequired(c, err.Error())
			return
		}
		// 物流接口没配置、额度用完、第三方报错：买家只看到查不到，原因写日志（后台的「刷新物流」照常给原因）。
		if logger.L != nil {
			logger.L.Warn("buyer shipment refresh failed", "order", c.Param("code"), "err", err)
		}
		if errors.Is(err, service.ErrDailyQuotaExceeded) {
			response.TooManyRequests(c, "暂时查不到物流信息，请稍后再试")
			return
		}
		response.BadRequest(c, "暂时查不到物流信息，请稍后再试")
		return
	}
	response.OK(c, buyerShipment(updated))
}

// AdminDispatch 管理员发货：实体商品需要单号。
type AdminDispatchInput struct {
	CarrierCode    string `json:"carrier_code"`
	CarrierName    string `json:"carrier_name"`
	TrackingNumber string `json:"tracking_number"`
	SenderPhone    string `json:"sender_phone"`
	ReceiverPhone  string `json:"receiver_phone"`
	Note           string `json:"note"`
}

func (h *MallOrderHandler) AdminDispatch(c *gin.Context) {
	code := c.Param("code")
	var in AdminDispatchInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	order, product, err := h.orders.LoadOrderWithProduct(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if err := h.orders.CanAccessMerchantID(c.Request.Context(), middleware.CurrentUserID(c), order.MerchantID, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if err := h.orders.CanDispatch(order, product); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if h.addrChg != nil {
		pending, _ := h.addrChg.HasPending(order.ID)
		if pending {
			response.BadRequest(c, "订单存在待审批的改址申请，请先处理")
			return
		}
	}
	if in.TrackingNumber == "" {
		response.BadRequest(c, "tracking_number required")
		return
	}
	ship, err := h.logistics.EnsureShipment(c.Request.Context(), order, service.DispatchInput{
		CarrierCode:    in.CarrierCode,
		CarrierName:    in.CarrierName,
		TrackingNumber: in.TrackingNumber,
		SenderPhone:    in.SenderPhone,
		ReceiverPhone:  in.ReceiverPhone,
		Note:           in.Note,
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.orders.MarkOrderInProgress(c.Request.Context(), order.ID); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	// 立即拉一次远端（失败不阻塞；店铺管理员重复发货受同运单冷却和店铺份额限制）
	if updated, refreshErr := h.logistics.Refresh(c.Request.Context(), ship, service.RefreshOptions{
		Force: true, IsAdmin: true, Platform: h.platformCaller(c)}); refreshErr == nil {
		ship = updated
	}
	response.OK(c, ship)
}

// platformCaller 调用者是否超管（平台）：刷新物流时不受店铺冷却和店铺份额限制（NV-55）。
// 查询失败按店铺管理员处理（更严）。
func (h *MallOrderHandler) platformCaller(c *gin.Context) bool {
	scope, err := h.orders.MerchantScope(middleware.CurrentUserID(c), service.MerchantActionWrite)
	return err == nil && scope.Super
}

// AdminUpdateShipment 管理员修改单号 / 电话（不发起远端调用）。
func (h *MallOrderHandler) AdminUpdateShipment(c *gin.Context) {
	code := c.Param("code")
	var in AdminDispatchInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	order, _, err := h.orders.LoadOrderWithProduct(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if err := h.orders.CanAccessMerchantID(c.Request.Context(), middleware.CurrentUserID(c), order.MerchantID, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	ship, err := h.logistics.EnsureShipment(c.Request.Context(), order, service.DispatchInput{
		CarrierCode:    in.CarrierCode,
		CarrierName:    in.CarrierName,
		TrackingNumber: in.TrackingNumber,
		SenderPhone:    in.SenderPhone,
		ReceiverPhone:  in.ReceiverPhone,
		Note:           in.Note,
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, ship)
}

// AdminRefreshShipment 管理员强制刷新单条。
func (h *MallOrderHandler) AdminRefreshShipment(c *gin.Context) {
	code := c.Param("code")

	// 请求体可选（不带 = 用自动推断的手机尾号）。
	var body ShipmentRefreshInput
	_ = c.ShouldBindJSON(&body)
	if err := h.orders.CanAccessOrderCode(c.Request.Context(), middleware.CurrentUserID(c), code, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	ship, err := h.logistics.GetByOrderCode(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrShipmentNotFound) {
			response.NotFound(c, "shipment not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	updated, err := h.logistics.Refresh(c.Request.Context(), ship, service.RefreshOptions{
		Force: true, IsAdmin: true, Platform: h.platformCaller(c), PhoneTail: body.PhoneTail,
	})
	if err != nil {
		if errors.Is(err, service.ErrLogisticsPhoneRequired) {
			response.ShipmentPhoneRequired(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrUserRefreshCooldown) || errors.Is(err, service.ErrDailyQuotaExceeded) {
			response.TooManyRequests(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}

	response.OK(c, updated)
}

// AdminListShipments 跨订单物流列表（管理页用）。
func (h *MallOrderHandler) AdminListShipments(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	scope, err := h.orders.MerchantScope(middleware.CurrentUserID(c), service.MerchantActionRead)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	rows, total, err := h.logistics.ListShipments(c.Request.Context(), service.ShipmentListInput{
		Status:              c.Query("status"),
		CarrierCode:         c.Query("carrier_code"),
		Keyword:             c.Query("keyword"),
		MerchantIDs:         scope.MerchantIDs,
		RestrictMerchantIDs: !scope.Super,
		Page:                page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// AdminImportShipments 批量导入：identifier_type=order_code|bili_uid
func (h *MallOrderHandler) AdminImportShipments(c *gin.Context) {
	var in service.ImportInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	scope, err := h.orders.MerchantScope(middleware.CurrentUserID(c), service.MerchantActionWrite)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	if !scope.Super {
		response.Forbidden(c, service.ErrOrderForbidden.Error())
		return
	}
	rep, err := h.logistics.BulkImport(c.Request.Context(), in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, rep)
}

// AdminBatchRefresh 批量刷新。
func (h *MallOrderHandler) AdminBatchRefresh(c *gin.Context) {
	var in service.BatchRefreshInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	scope, err := h.orders.MerchantScope(middleware.CurrentUserID(c), service.MerchantActionWrite)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	in.MerchantIDs = scope.MerchantIDs
	in.RestrictMerchantIDs = !scope.Super
	in.Platform = scope.Super
	rep, err := h.logistics.BatchRefresh(c.Request.Context(), in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, rep)
}

// AdminTestLogistics 后台"测试连接"：对单条任意单号直接调远端（不写库）。
type AdminTestLogisticsInput struct {
	CarrierCode    string `json:"carrier_code"`
	TrackingNumber string `json:"tracking_number"`
	ReceiverPhone  string `json:"receiver_phone"`
	SenderPhone    string `json:"sender_phone"`
}

func (h *MallOrderHandler) AdminTestLogistics(c *gin.Context) {
	var in AdminTestLogisticsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if in.TrackingNumber == "" {
		response.BadRequest(c, "tracking_number required")
		return
	}
	// 临时构造 shipment 不入库 → 直接走 fetchRemote 不太方便；这里复用 Refresh 走 transient 对象。
	ship := service.NewTransientShipment(in.CarrierCode, in.TrackingNumber, in.SenderPhone, in.ReceiverPhone)
	updated, err := h.logistics.RefreshTransient(c.Request.Context(), ship)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, updated)
}

// AdminExportCSV 按当前过滤条件导出订单 CSV（含商品类型 + 物流摘要）
func (h *MallOrderHandler) AdminExportCSV(c *gin.Context) {
	merchantID, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)
	in := service.OrderListInput{
		MerchantID:     uint(merchantID),
		Status:         c.Query("status"),
		ProductType:    c.Query("product_type"),
		ShipmentStatus: c.Query("shipment_status"),
		Channel:        c.Query("channel"),
	}
	in, err := h.orders.ScopeListInput(middleware.CurrentUserID(c), service.MerchantActionRead, in)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	w := csv.NewWriter(c.Writer)
	defer w.Flush()
	// 第一行数据（或确认没有数据）时才写响应头：取第一页就出错时还能返回错误响应。
	started := false
	start := func() {
		if started {
			return
		}
		started = true
		filename := "orders_" + time.Now().UTC().Format("20060102_150405") + ".csv"
		c.Header("Content-Type", "text/csv; charset=utf-8")
		c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
		// UTF-8 BOM 让 Excel 正确识别中文
		_, _ = c.Writer.Write([]byte{0xEF, 0xBB, 0xBF})
		_ = w.Write([]string{
			"order_code", "status", "product_type",
			"currency", "subtotal", "addon_amount", "total_amount",
			"buyer_user_id", "merchant_id", "product_id",
			"placed_at", "paid_at", "closed_at",
			"shipment_status", "carrier_code", "carrier_name", "tracking_number",
			"note",
		})
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	// 逐页导出全部匹配的订单（上限 service.OrderExportMaxRows）。
	_, err = h.orders.ForEachExportRow(in, func(o service.OrderListRow) error {
		start()
		paid := ""
		if o.PaidAt != nil {
			paid = o.PaidAt.Format(time.RFC3339)
		}
		closed := ""
		if o.ClosedAt != nil {
			closed = o.ClosedAt.Format(time.RFC3339)
		}
		// 买家 / 店铺 / 物流商写的自由文本经 csvSafeCell，避免表格软件把它当公式。
		return w.Write([]string{
			o.Code, o.Status, o.ProductType,
			o.CurrencyCode,
			o.Subtotal, o.AddonAmount, o.TotalAmount,
			strconv.FormatUint(uint64(o.BuyerUserID), 10),
			strconv.FormatUint(uint64(o.MerchantID), 10),
			strconv.FormatUint(uint64(o.ProductID), 10),
			o.PlacedAt.Format(time.RFC3339),
			paid, closed,
			deref(o.ShipmentStatus),
			csvSafeCell(deref(o.CarrierCode)),
			csvSafeCell(deref(o.CarrierName)),
			csvSafeCell(deref(o.TrackingNumber)),
			csvSafeCell(o.Note),
		})
	})
	if err != nil && !started {
		response.ServerError(c, err.Error())
		return
	}
	start()
}

// csvSafeCell 中和表格公式：首字符是 = + - @ 制表符 回车 时前面加 '，表格软件按文本显示。
// 只用于自由文本列；服务端生成的编号、金额、时间、枚举列保持原样。
func csvSafeCell(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}
