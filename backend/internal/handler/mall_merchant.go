package handler

import (
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MallMerchantHandler struct {
	svc     *service.MerchantService
	offline *service.OfflineTradeService
}

func NewMallMerchant(svc *service.MerchantService, offline *service.OfflineTradeService) *MallMerchantHandler {
	return &MallMerchantHandler{svc: svc, offline: offline}
}

// === 单商家：店铺信息 ===

// PublicShop 公共：返回默认商家信息（用于商城页脚 / 头部）
func (h *MallMerchantHandler) PublicShop(c *gin.Context) {
	row, err := h.svc.GetDefault()
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	response.OK(c, row)
}

// AdminGetShop 管理：返回当前店铺（X-Merchant-Id）
func (h *MallMerchantHandler) AdminGetShop(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionRead)
	if !ok {
		return
	}
	response.OK(c, row)
}

// AdminUpdateShop 管理：更新当前店铺
func (h *MallMerchantHandler) AdminUpdateShop(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionWrite)
	if !ok {
		return
	}
	var in service.MerchantInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	out, err := h.svc.UpdateAs(c.Request.Context(), middleware.CurrentUserID(c), row.ID, in)
	if err != nil {
		if errors.Is(err, service.ErrMerchantEnabledSuperOnly) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, out)
}

// AdminListShopMembers 管理：当前店铺成员
func (h *MallMerchantHandler) AdminListShopMembers(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionRead)
	if !ok {
		return
	}
	rows, err := h.svc.ListMembers(row.ID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// AdminAddShopMember 管理：添加店铺成员
func (h *MallMerchantHandler) AdminAddShopMember(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionWrite)
	if !ok {
		return
	}
	var in service.MemberInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	out, err := h.svc.AddMember(c.Request.Context(), row.ID, in, middleware.CurrentUserID(c))
	if err != nil {
		memberErr(c, err)
		return
	}
	response.OK(c, out)
}

// AdminRemoveShopMember 管理：移除店铺成员
func (h *MallMerchantHandler) AdminRemoveShopMember(c *gin.Context) {
	row, ok := h.currentMerchant(c, service.MerchantActionWrite)
	if !ok {
		return
	}
	uidParam := c.Param("userId")
	uid64, err := strconv.ParseUint(uidParam, 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}
	if err := h.svc.RemoveMember(c.Request.Context(), row.ID, uint(uid64), middleware.CurrentUserID(c)); err != nil {
		memberErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 公共：启用商家列表（用于商城大厅筛选） ===
func (h *MallMerchantHandler) PublicGetByCode(c *gin.Context) {
	row, err := h.svc.GetByCode(c.Param("shopCode"))
	if err != nil {
		if errors.Is(err, service.ErrMerchantNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if !row.IsEnabled {
		response.NotFound(c, service.ErrMerchantNotFound.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallMerchantHandler) PublicList(c *gin.Context) {
	// category_code：只要在这个分类下有上架商品的店铺（按分类筛选店铺）。
	// 前台隐藏的店铺不出现在列表里；ids=1,2 点名查（购物车按商品所属店铺显示店名）时照常返回。
	ids := parsePublicMerchantIDs(c.Query("ids"))
	rows, _, err := h.svc.List(service.MerchantListInput{
		OnlyEnabled: true, OnlyListed: len(ids) == 0, IDs: ids,
		SortSeed:     c.Query("sort_seed"),
		CategoryCode: c.Query("category_code"), Page: 1, Size: 200,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// parsePublicMerchantIDs 解析 ids=1,2,3（最多 200 个，非法项忽略）。
func parsePublicMerchantIDs(raw string) []uint {
	var ids []uint
	for _, part := range strings.Split(raw, ",") {
		if len(ids) >= 200 {
			break
		}
		if id, err := strconv.ParseUint(strings.TrimSpace(part), 10, 64); err == nil && id > 0 {
			ids = append(ids, uint(id))
		}
	}
	return ids
}

// === 管理：CRUD ===

func (h *MallMerchantHandler) AdminList(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.svc.ListScoped(middleware.CurrentUserID(c), service.MerchantListInput{
		Keyword: c.Query("q"), Page: page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

func (h *MallMerchantHandler) AdminGet(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	row, err := h.svc.Get(id)
	if err != nil {
		if errors.Is(err, service.ErrMerchantNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallMerchantHandler) AdminCreate(c *gin.Context) {
	var in struct {
		service.MerchantInput
		OwnerUserID uint `json:"owner_user_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if in.OwnerUserID == 0 {
		response.BadRequest(c, "owner_user_id 不能为空")
		return
	}
	row, err := h.svc.Create(in.MerchantInput, in.OwnerUserID)
	if err != nil {
		if errors.Is(err, service.ErrMerchantCodeTaken) {
			response.BadRequest(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallMerchantHandler) AdminUpdate(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.MerchantInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateAs(c.Request.Context(), middleware.CurrentUserID(c), id, in)
	if err != nil {
		if errors.Is(err, service.ErrMerchantNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrMerchantEnabledSuperOnly) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallMerchantHandler) AdminSetEnabled(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetEnabled(id, body.Enabled); err != nil {
		if errors.Is(err, service.ErrMerchantNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AdminSetHidden 超管：前台隐藏 / 显示店铺（店铺照常营业，成员仍是合作创作者）。
func (h *MallMerchantHandler) AdminSetHidden(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body struct {
		Hidden bool `json:"hidden"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetHidden(id, body.Hidden); err != nil {
		if errors.Is(err, service.ErrMerchantNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true, "is_hidden": body.Hidden})
}

func (h *MallMerchantHandler) AdminDelete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(id); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 成员管理 ===

func (h *MallMerchantHandler) ListMembers(c *gin.Context) {
	mid, ok := parseMerchantID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListMembers(mid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallMerchantHandler) AddMember(c *gin.Context) {
	mid, ok := parseMerchantID(c)
	if !ok {
		return
	}
	var in service.MemberInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.AddMember(c.Request.Context(), mid, in, middleware.CurrentUserID(c))
	if err != nil {
		memberErr(c, err)
		return
	}
	response.OK(c, row)
}

func (h *MallMerchantHandler) RemoveMember(c *gin.Context) {
	mid, ok := parseMerchantID(c)
	if !ok {
		return
	}
	uidParam := c.Param("userId")
	uid64, err := strconv.ParseUint(uidParam, 10, 64)
	if err != nil {
		response.BadRequest(c, "invalid user id")
		return
	}
	if err := h.svc.RemoveMember(c.Request.Context(), mid, uint(uid64), middleware.CurrentUserID(c)); err != nil {
		memberErr(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// memberErr 成员管理的错误：成员不存在 404，等级不够 403（NV-16），其余 400。
func memberErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrMemberNotFound), errors.Is(err, service.ErrMerchantNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrMemberRankForbidden):
		response.Forbidden(c, err.Error())
	default:
		response.BadRequest(c, err.Error())
	}
}

// Transfer 转让 owner。要求 body 给出 new_owner_user_id；当前 owner = 调用者本人或 super-admin。
func (h *MallMerchantHandler) Transfer(c *gin.Context) {
	mid, ok := parseMerchantID(c)
	if !ok {
		return
	}
	var body struct {
		NewOwnerUserID uint `json:"new_owner_user_id"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	current := middleware.CurrentUserID(c)
	// 简化：guard 已校验 write 权限；如果是 super-admin 穿透，需要拿到当前实际 owner
	mb := middleware.CurrentMembership(c)
	if mb != nil && mb.Role != "owner" {
		response.Forbidden(c, "only owner can transfer")
		return
	}
	if mb == nil {
		// super-admin 穿透：找当前 owner 当 current
		var owner struct{ UserID uint }
		err := h.svc.OwnerUserID(mid, &owner.UserID)
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		current = owner.UserID
	}
	if err := h.svc.Transfer(mid, current, body.NewOwnerUserID); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

func parseMerchantID(c *gin.Context) (uint, bool) {
	idStr := c.Param("merchantId")
	if idStr == "" {
		idStr = c.Param("id")
	}
	id64, err := strconv.ParseUint(idStr, 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid merchant id")
		return 0, false
	}
	return uint(id64), true
}

func (h *MallMerchantHandler) currentMerchant(c *gin.Context, action string) (*model.Merchant, bool) {
	raw := c.GetHeader("X-Merchant-Id")
	if raw == "" {
		raw = c.Query("merchant_id")
	}
	if raw == "" {
		response.BadRequest(c, "missing X-Merchant-Id")
		return nil, false
	}
	id64, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid merchant id")
		return nil, false
	}
	uid := middleware.CurrentUserID(c)
	ok, err := h.svc.CanAccess(uid, uint(id64), action)
	if err != nil {
		response.ServerError(c, err.Error())
		return nil, false
	}
	if !ok {
		response.NotFound(c, "merchant not found")
		return nil, false
	}
	row, err := h.svc.Get(uint(id64))
	if err != nil {
		if errors.Is(err, service.ErrMerchantNotFound) {
			response.NotFound(c, err.Error())
			return nil, false
		}
		response.ServerError(c, err.Error())
		return nil, false
	}
	return row, true
}
