package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MallFormHandler struct {
	schema    *service.FormSchemaService
	orderForm *service.OrderFormService
	orders    *service.OrderService
}

func NewMallForm(schema *service.FormSchemaService, orderForm *service.OrderFormService, orders *service.OrderService) *MallFormHandler {
	return &MallFormHandler{schema: schema, orderForm: orderForm, orders: orders}
}

// === Owner: SKU 表单 ===

func (h *MallFormHandler) AdminGetSkuForm(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, _ := strconv.ParseUint(c.Param("skuId"), 10, 64)
	view, err := h.schema.GetBySubject(c.Request.Context(), pid, model.FormSubjectSku, uint(skuID))
	if err != nil {
		if errors.Is(err, service.ErrFormSubjectNotInProduct) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if view == nil {
		response.OK(c, nil)
		return
	}
	response.OK(c, view)
}

func (h *MallFormHandler) AdminPutSkuForm(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, _ := strconv.ParseUint(c.Param("skuId"), 10, 64)
	var in service.FormSchemaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.schema.Upsert(c.Request.Context(), pid, model.FormSubjectSku, uint(skuID), in)
	if err != nil {
		if errors.Is(err, service.ErrFormSubjectNotInProduct) || errors.Is(err, service.ErrAttachmentNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, view)
}

func (h *MallFormHandler) AdminDeleteSkuForm(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, _ := strconv.ParseUint(c.Param("skuId"), 10, 64)
	if err := h.schema.Delete(c.Request.Context(), pid, model.FormSubjectSku, uint(skuID)); err != nil {
		if errors.Is(err, service.ErrFormSubjectNotInProduct) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === Owner: 增项选项表单 ===

func (h *MallFormHandler) AdminGetAddonForm(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	optID, _ := strconv.ParseUint(c.Param("optionId"), 10, 64)
	view, err := h.schema.GetBySubject(c.Request.Context(), pid, model.FormSubjectAddon, uint(optID))
	if err != nil {
		if errors.Is(err, service.ErrFormSubjectNotInProduct) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if view == nil {
		response.OK(c, nil)
		return
	}
	response.OK(c, view)
}

func (h *MallFormHandler) AdminPutAddonForm(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	optID, _ := strconv.ParseUint(c.Param("optionId"), 10, 64)
	var in service.FormSchemaInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.schema.Upsert(c.Request.Context(), pid, model.FormSubjectAddon, uint(optID), in)
	if err != nil {
		if errors.Is(err, service.ErrFormSubjectNotInProduct) || errors.Is(err, service.ErrAttachmentNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, view)
}

func (h *MallFormHandler) AdminDeleteAddonForm(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	optID, _ := strconv.ParseUint(c.Param("optionId"), 10, 64)
	if err := h.schema.Delete(c.Request.Context(), pid, model.FormSubjectAddon, uint(optID)); err != nil {
		if errors.Is(err, service.ErrFormSubjectNotInProduct) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 公共预览 ===

// PreviewByCodes GET /mall/products/:code/forms-preview?sku_code=&addon_option_codes=a,b,c
func (h *MallFormHandler) PreviewByCodes(c *gin.Context) {
	shop, code := publicShopAndProduct(c)
	skuCode := c.Query("sku_code")
	addonsParam := c.Query("addon_option_codes")
	var addonCodes []string
	if addonsParam != "" {
		for _, p := range splitCSV(addonsParam) {
			if p != "" {
				addonCodes = append(addonCodes, p)
			}
		}
	}
	views, err := h.schema.PreviewByCodes(c.Request.Context(), shop, code, skuCode, addonCodes)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, views)
}

// === 用户：订单填表 ===

// AdminListEntries GET /admin/mall/orders/:code/forms — 管理员只读查看用户已填表单
func (h *MallFormHandler) AdminListEntries(c *gin.Context) {
	code := c.Param("code")
	order, _, err := h.orders.LoadOrderWithProduct(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	// 店铺成员只能看自己店的订单表单（与 AdminGet 一致）；别家店的订单按不存在处理。
	if err := h.orders.CanAccessOrderCode(c.Request.Context(), middleware.CurrentUserID(c), code, service.MerchantActionRead); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) || errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	rows, err := h.orderForm.ListEntries(c.Request.Context(), order.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	summary, err := h.orderForm.GetSummary(c.Request.Context(), order.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "summary": summary})
}

// MyListEntries GET /mall/orders/:code/forms
func (h *MallFormHandler) MyListEntries(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	order, _, err := h.orders.LoadOrderWithProduct(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if order.BuyerUserID != uid {
		response.Forbidden(c, "not your order")
		return
	}
	rows, err := h.orderForm.ListEntries(c.Request.Context(), order.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	summary, err := h.orderForm.GetSummary(c.Request.Context(), order.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "summary": summary})
}

// MySummary GET /mall/orders/:code/forms/summary
func (h *MallFormHandler) MySummary(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	order, _, err := h.orders.LoadOrderWithProduct(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if order.BuyerUserID != uid {
		response.Forbidden(c, "not your order")
		return
	}
	summary, err := h.orderForm.GetSummary(c.Request.Context(), order.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, summary)
}

// SubmitEntry PUT /mall/orders/:code/forms/:entryId
func (h *MallFormHandler) SubmitEntry(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	entryID, _ := strconv.ParseUint(c.Param("entryId"), 10, 64)

	order, product, err := h.orders.LoadOrderWithProduct(c.Request.Context(), code)
	if err != nil {
		if errors.Is(err, service.ErrOrderNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if order.BuyerUserID != uid {
		response.Forbidden(c, "not your order")
		return
	}
	var in struct {
		Response map[string]any `json:"response"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if in.Response == nil {
		in.Response = map[string]any{}
	}
	entry, justFilled, err := h.orderForm.SubmitEntry(c.Request.Context(), order, product.ProductType, uint(entryID), in.Response)
	if err != nil {
		if errors.Is(err, service.ErrFormEntryNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrFormEntryAlreadySubmitted) {
			response.BadRequest(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"entry": entry, "just_filled": justFilled})
}

// === 工具 ===

func splitCSV(s string) []string {
	out := []string{}
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ',' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}
