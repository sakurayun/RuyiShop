package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// BatchOrderHandler 批量派发礼物订单（管理端）。
type BatchOrderHandler struct {
	svc *service.BatchOrderService
}

func NewBatchOrder(svc *service.BatchOrderService) *BatchOrderHandler {
	return &BatchOrderHandler{svc: svc}
}

// mapBatchErr 把 service 错误映射为合适的 HTTP 状态。
func mapBatchErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrBatchTaskNotFound),
		errors.Is(err, service.ErrBatchRecipientNotFound),
		errors.Is(err, service.ErrBatchItemNotFound),
		errors.Is(err, service.ErrBatchSkuNotFound):
		response.NotFound(c, err.Error())
	default:
		response.BadRequest(c, err.Error())
	}
}

func batchIDParam(c *gin.Context, name string) uint {
	v, _ := strconv.ParseUint(c.Param(name), 10, 64)
	return uint(v)
}

func (h *BatchOrderHandler) guardTask(c *gin.Context, action string) bool {
	err := h.svc.CanAccessTask(middleware.CurrentUserID(c), batchIDParam(c, "id"), action)
	if err != nil {
		mapBatchErr(c, err)
		return false
	}
	return true
}

// List GET /api/v1/admin/mall/gift-batches
func (h *BatchOrderHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	merchantID, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)
	rows, total, err := h.svc.ListTasks(middleware.CurrentUserID(c), service.TaskListInput{
		Status:     c.Query("status"),
		MerchantID: uint(merchantID),
		Page:       page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// Create POST /api/v1/admin/mall/gift-batches
func (h *BatchOrderHandler) Create(c *gin.Context) {
	var in service.CreateTaskInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	task, err := h.svc.CreateTask(middleware.CurrentUserID(c), in)
	if err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, task)
}

// Get GET /api/v1/admin/mall/gift-batches/:id
func (h *BatchOrderHandler) Get(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionRead) {
		return
	}
	detail, err := h.svc.GetTask(batchIDParam(c, "id"))
	if err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, detail)
}

// Update PUT /api/v1/admin/mall/gift-batches/:id
func (h *BatchOrderHandler) Update(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	var in service.CreateTaskInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	task, err := h.svc.UpdateTask(batchIDParam(c, "id"), in)
	if err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, task)
}

// Delete DELETE /api/v1/admin/mall/gift-batches/:id
func (h *BatchOrderHandler) Delete(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	if err := h.svc.DeleteTask(batchIDParam(c, "id")); err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// ImportRecipients POST /api/v1/admin/mall/gift-batches/:id/recipients
// body.confirm=true 时跳过"重复 bili_uid"的预检拦截，重复项静默跳过；
// 否则发现重复就返回 requires_confirm=true + duplicates 列表，本次不入库。
func (h *BatchOrderHandler) ImportRecipients(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	var body struct {
		Recipients []service.RecipientInput `json:"recipients"`
		Confirm    bool                     `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if len(body.Recipients) == 0 {
		response.BadRequest(c, "名单为空")
		return
	}
	rep, err := h.svc.ImportRecipients(batchIDParam(c, "id"), body.Recipients, body.Confirm, middleware.CurrentUserID(c))
	if err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, rep)
}

// UpdateRecipient PUT /api/v1/admin/mall/gift-batches/:id/recipients/:rid
func (h *BatchOrderHandler) UpdateRecipient(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	var in service.UpdateRecipientInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	r, err := h.svc.UpdateRecipient(batchIDParam(c, "id"), batchIDParam(c, "rid"), in)
	if err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, r)
}

// RemoveRecipient DELETE /api/v1/admin/mall/gift-batches/:id/recipients/:rid
func (h *BatchOrderHandler) RemoveRecipient(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	if err := h.svc.RemoveRecipient(batchIDParam(c, "id"), batchIDParam(c, "rid")); err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AddItems POST /api/v1/admin/mall/gift-batches/:id/items
func (h *BatchOrderHandler) AddItems(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	var in service.AddItemsInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	added, err := h.svc.AddItems(batchIDParam(c, "id"), in, middleware.CurrentUserID(c))
	if err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, gin.H{"added": added})
}

// UpdateItemQty PUT /api/v1/admin/mall/gift-batches/:id/items/:itemId
func (h *BatchOrderHandler) UpdateItemQty(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	var body struct {
		Qty int `json:"qty"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.UpdateItemQty(batchIDParam(c, "id"), batchIDParam(c, "itemId"), body.Qty); err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// RemoveItem DELETE /api/v1/admin/mall/gift-batches/:id/items/:itemId
func (h *BatchOrderHandler) RemoveItem(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	if err := h.svc.RemoveItem(batchIDParam(c, "id"), batchIDParam(c, "itemId")); err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Publish POST /api/v1/admin/mall/gift-batches/:id/publish
func (h *BatchOrderHandler) Publish(c *gin.Context) {
	if !h.guardTask(c, service.MerchantActionWrite) {
		return
	}
	rep, err := h.svc.Publish(batchIDParam(c, "id"))
	if err != nil {
		mapBatchErr(c, err)
		return
	}
	response.OK(c, rep)
}
