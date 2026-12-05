package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

func (h *MallMerchantHandler) ListOfflinePhrases(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionRead)
	if !ok {
		return
	}
	rows, err := h.offline.ListPhrases(row.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallMerchantHandler) CreateOfflinePhrase(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionWrite)
	if !ok {
		return
	}
	var in service.OfflinePhraseInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	out, err := h.offline.CreatePhrase(row.ID, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, out)
}

func (h *MallMerchantHandler) UpdateOfflinePhrase(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionWrite)
	if !ok {
		return
	}
	id, ok := parseOfflinePhraseID(c)
	if !ok {
		return
	}
	var in service.OfflinePhraseInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	out, err := h.offline.UpdatePhrase(row.ID, id, in)
	if err != nil {
		if errors.Is(err, service.ErrOfflinePhraseNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, out)
}

func (h *MallMerchantHandler) DeleteOfflinePhrase(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionWrite)
	if !ok {
		return
	}
	id, ok := parseOfflinePhraseID(c)
	if !ok {
		return
	}
	if err := h.offline.DeletePhrase(row.ID, id); err != nil {
		if errors.Is(err, service.ErrOfflinePhraseNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

func parseOfflinePhraseID(c *gin.Context) (uint, bool) {
	id64, err := strconv.ParseUint(c.Param("phraseId"), 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid phrase id")
		return 0, false
	}
	return uint(id64), true
}

func (h *MallSkuHandler) SetOfflineTrade(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	skuID, ok := parseSkuID(c)
	if !ok {
		return
	}
	var in service.SkuOfflineTradeInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.SetOfflineTrade(pid, skuID, in)
	if err != nil {
		if errors.Is(err, service.ErrSkuNotFound) || errors.Is(err, service.ErrOfflinePhraseNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}
