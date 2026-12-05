package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// 批量操作：状态 / 库存 / 价格。逐条尽力执行，返回 success+failed 明细。

type bulkStatusReq struct {
	SkuIDs []uint `json:"sku_ids"`
	Status string `json:"status"`
}

func (h *MallSkuHandler) BulkSetStatus(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in bulkStatusReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.BulkSetStatus(pid, in.SkuIDs, in.Status)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, res)
}

type bulkRowsReq struct {
	Rows []service.SkuRowUpdate `json:"rows"`
}

// BulkUpdateRows PUT /:id/skus/bulk：逐行改价 / 改库存 / 改状态 / 备注（SKU 表格里直接改，MCP sku_update_batch）。
func (h *MallSkuHandler) BulkUpdateRows(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in bulkRowsReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.BulkUpdateRows(pid, in.Rows)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, res)
}

type bulkStockReq struct {
	SkuIDs []uint `json:"sku_ids"`
	Mode   string `json:"mode"`
	Value  int    `json:"value"`
}

func (h *MallSkuHandler) BulkSetStock(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in bulkStockReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.BulkSetStock(pid, in.SkuIDs, in.Mode, in.Value)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, res)
}

type bulkPricesReq struct {
	SkuIDs     []uint                 `json:"sku_ids"`
	Currencies []service.SkuPriceItem `json:"currencies"`
}

func (h *MallSkuHandler) BulkSetPrices(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in bulkPricesReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.BulkSetPrices(pid, in.SkuIDs, in.Currencies)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, res)
}
