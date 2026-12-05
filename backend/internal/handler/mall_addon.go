package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MallAddonHandler struct {
	svc      *service.AddonService
	products *service.ProductService
}

func NewMallAddon(svc *service.AddonService, products *service.ProductService) *MallAddonHandler {
	return &MallAddonHandler{svc: svc, products: products}
}

// PublicListByProductCode 通过 product code 转 id，再列出全部启用增项
func (h *MallAddonHandler) PublicListByProductCode(c *gin.Context) {
	shop, code := publicShopAndProduct(c)
	p, err := h.products.ResolvePublic(shop, code)
	if writePublicProductErr(c, err) {
		return
	}
	h.PublicListByProduct(c, p.ID)
}

// === 公共：商品下的全部启用增项 ===

func (h *MallAddonHandler) PublicListByProduct(c *gin.Context, productID uint) {
	groups, err := h.svc.ListByProduct(productID, true)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	type optView struct {
		ID            uint     `json:"id"`
		Code          string   `json:"code"`
		Label         string   `json:"label"`
		Mode          string   `json:"price_delta_mode"`
		Price         string   `json:"price_delta_amount"`
		Rate          string   `json:"price_delta_rate,omitempty"`
		Stock         *int     `json:"stock,omitempty"`
		Apply         string   `json:"applicable_sku_ids,omitempty"`
		ColorHex      string   `json:"color_hex,omitempty"`
		ReplacesMedia bool     `json:"replaces_media"`
		MediaURLs     []string `json:"media_urls,omitempty"`
		CoverURL      string   `json:"cover_url,omitempty"`
	}
	type groupView struct {
		ID, ProductID uint
		Code, Name    string
		Description   string
		SelectMode    string `json:"select_mode"`
		IsRequired    bool   `json:"is_required"`
		MinPick       *int   `json:"min_pick,omitempty"`
		MaxPick       *int   `json:"max_pick,omitempty"`
		DisplayMode   string `json:"display_mode,omitempty"`
		Options       []optView
	}
	out := make([]groupView, 0, len(groups))
	for _, g := range groups {
		// 公开列表：groups 已按 productID 限定，addon 必归属该商品，传 0 跳过二次校验。
		opts, err := h.svc.ListOptionsWithMedia(0, g.ID, true)
		if err != nil {
			response.ServerError(c, err.Error())
			return
		}
		ovs := make([]optView, 0, len(opts))
		for _, o := range opts {
			ovs = append(ovs, optView{
				ID: o.ID, Code: o.Code, Label: o.Label,
				Mode: o.PriceDeltaMode, Price: o.PriceDeltaAmount,
				Rate: o.PriceDeltaRate, Stock: o.Stock, Apply: o.ApplicableSkuIDs,
				ColorHex: o.ColorHex, ReplacesMedia: o.ReplacesMedia, MediaURLs: o.MediaURLs,
				CoverURL: o.CoverURL,
			})
		}
		out = append(out, groupView{
			ID: g.ID, ProductID: g.ProductID, Code: g.Code, Name: g.Name,
			Description: g.Description, SelectMode: g.SelectMode,
			IsRequired: g.IsRequired, MinPick: g.MinPick, MaxPick: g.MaxPick,
			DisplayMode: g.DisplayMode, Options: ovs,
		})
	}
	response.OK(c, out)
}

// === 管理：组 ===

func (h *MallAddonHandler) AdminList(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListByProduct(pid, false)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallAddonHandler) AdminAddAddon(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AddonInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// 编码一律由后端生成（auto_code.go），不收用户填的。
	in.Code = ""
	row, err := h.svc.AddAddon(pid, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallAddonHandler) AdminUpdateAddon(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "addonId")
	if !ok {
		return
	}
	var in service.AddonInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateAddon(pid, aid, in)
	if err != nil {
		if errors.Is(err, service.ErrAddonNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallAddonHandler) AdminDeleteAddon(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "addonId")
	if !ok {
		return
	}
	if err := h.svc.DeleteAddon(pid, aid); err != nil {
		if errors.Is(err, service.ErrAddonNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 管理：选项 ===

func (h *MallAddonHandler) AdminListOptions(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "addonId")
	if !ok {
		return
	}
	rows, err := h.svc.ListOptionsWithMedia(pid, aid, false)
	if err != nil {
		if errors.Is(err, service.ErrAddonNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallAddonHandler) AdminAddOption(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseSubID(c, "addonId")
	if !ok {
		return
	}
	var in service.AddonOptionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// 编码一律由后端生成（auto_code.go），不收用户填的。
	in.Code = ""
	row, err := h.svc.AddOption(pid, aid, in)
	if err != nil {
		if errors.Is(err, service.ErrAddonNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallAddonHandler) AdminUpdateOption(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	oid, ok := parseSubID(c, "optionId")
	if !ok {
		return
	}
	var in service.AddonOptionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateOption(pid, oid, in)
	if err != nil {
		if errors.Is(err, service.ErrAddonOptionNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallAddonHandler) AdminDeleteOption(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	oid, ok := parseSubID(c, "optionId")
	if !ok {
		return
	}
	if err := h.svc.DeleteOption(pid, oid); err != nil {
		if errors.Is(err, service.ErrAddonOptionNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// 占位以避免未使用 strconv（部分 sub handler 在后续 PR 用到）
var _ = strconv.Itoa
