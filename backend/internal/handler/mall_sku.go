package handler

import (
	"errors"
	"io"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MallSkuHandler struct{ svc *service.SkuService }

func NewMallSku(svc *service.SkuService) *MallSkuHandler {
	return &MallSkuHandler{svc: svc}
}

func (h *MallSkuHandler) ListByProduct(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListByProduct(pid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallSkuHandler) Get(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, ok := parseSkuID(c)
	if !ok {
		return
	}
	row, err := h.svc.Get(pid, skuID)
	if err != nil {
		if errors.Is(err, service.ErrSkuNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallSkuHandler) Create(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in service.SkuInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// 编码一律由后端生成（auto_code.go），不收用户填的。
	in.Code = ""
	row, err := h.svc.Create(pid, in)
	if err != nil {
		if errors.Is(err, service.ErrComboDuplicate) {
			response.Fail(c, 409, 409, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallSkuHandler) Update(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, ok := parseSkuID(c)
	if !ok {
		return
	}
	var in service.SkuUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// SKU 编码由后端生成，建好后不能改（订单、B站绑定都按它对应）。
	in.Code = ""
	row, err := h.svc.UpdateMeta(pid, skuID, in)
	if err != nil {
		if errors.Is(err, service.ErrSkuNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallSkuHandler) SetStock(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, ok := parseSkuID(c)
	if !ok {
		return
	}
	var body struct {
		StockTotal int `json:"stock_total"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.SetStock(pid, skuID, body.StockTotal)
	if err != nil {
		if errors.Is(err, service.ErrSkuNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallSkuHandler) SetPrices(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, ok := parseSkuID(c)
	if !ok {
		return
	}
	var in service.ReplacePricesInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	rows, err := h.svc.ReplacePrices(pid, skuID, in)
	if err != nil {
		if errors.Is(err, service.ErrSkuNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallSkuHandler) Delete(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, ok := parseSkuID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(pid, skuID); err != nil {
		if errors.Is(err, service.ErrSkuNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Rebuild 生成（补齐）SKU：按规格笛卡尔积补上缺的组合；没有规格时建一个默认 SKU。
// body 可选：{dry_run, defaults: {status, stock_total, prices}}——带默认值时新 SKU 直接可售；不带保持旧行为。
func (h *MallSkuHandler) Rebuild(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var opts service.RebuildOptions
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&opts); err != nil && !errors.Is(err, io.EOF) {
			response.BadRequest(c, err.Error())
			return
		}
	}
	res, err := h.svc.RebuildWith(pid, opts)
	if err != nil {
		// 必选轴无可用选项、价格 / 币种 / 状态不对 → 业务级配置错误，让前端展示原始错误而不是 500
		if errors.Is(err, service.ErrAxisHasNoEnabledOption) || errors.Is(err, service.ErrInvalidSkuStatus) ||
			errors.Is(err, service.ErrCurrencyMissing) || errors.Is(err, service.ErrInvalidPrice) ||
			errors.Is(err, service.ErrSkuInput) {
			response.BadRequest(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, res)
}

func parseSkuID(c *gin.Context) (uint, bool) {
	idStr := c.Param("skuId")
	if idStr == "" {
		idStr = c.Param("id")
	}
	id64, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid sku id")
		return 0, false
	}
	return uint(id64), true
}
