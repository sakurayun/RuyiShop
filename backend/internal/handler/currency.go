package handler

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"github.com/shopspring/decimal"
)

type CurrencyHandler struct{ svc *service.CurrencyService }

func NewCurrency(svc *service.CurrencyService) *CurrencyHandler {
	return &CurrencyHandler{svc: svc}
}

// === 公共：字典/我的余额/我的流水 ===

// ListEnabled godoc
// @Summary  启用中的币种列表
// @Tags     currency
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/currencies [get]
func (h *CurrencyHandler) ListEnabled(c *gin.Context) {
	rows, err := h.svc.List(true)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// MyBalances godoc
// @Summary  当前用户全部币种余额
// @Tags     currency
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/me/balances [get]
func (h *CurrencyHandler) MyBalances(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "not authenticated")
		return
	}
	rows, err := h.svc.MyBalances(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// MyLedger godoc
// @Summary  当前用户余额流水
// @Tags     currency
// @Security BearerAuth
// @Param    currency_code query string false "币种 code（CNY/USD/points）"
// @Param    page          query int    false "page" default(1)
// @Param    size          query int    false "size" default(20)
// @Success  200 {object} response.Body
// @Router   /api/v1/me/ledger [get]
func (h *CurrencyHandler) MyLedger(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "not authenticated")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.svc.ListLedger(service.LedgerListInput{
		UserID:       uid,
		CurrencyCode: c.Query("currency_code"),
		Page:         page,
		Size:         size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// MyPointBatches godoc
// @Summary  当前用户的积分批次列表
// @Tags     currency
// @Security BearerAuth
// @Param    currency_code query string false "currency code, default points"
// @Param    status        query string false "active / exhausted / expired"
// @Param    page          query int    false "page" default(1)
// @Param    size          query int    false "size" default(50)
// @Success  200 {object} response.Body
// @Router   /api/v1/me/point-batches [get]
func (h *CurrencyHandler) MyPointBatches(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "not authenticated")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))
	cc := c.DefaultQuery("currency_code", "points")
	rows, total, err := h.svc.MyPointBatches(uid, cc, c.Query("status"), page, size)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// MyExpiringSoon godoc
// @Summary  当前用户即将过期积分（摘要 + 批次明细）
// @Tags     currency
// @Security BearerAuth
// @Param    currency_code query string false "currency code, default points"
// @Param    days          query int    false "days, default 30"
// @Success  200 {object} response.Body
// @Router   /api/v1/me/expiring-soon [get]
func (h *CurrencyHandler) MyExpiringSoon(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "not authenticated")
		return
	}
	days, _ := strconv.Atoi(c.DefaultQuery("days", "30"))
	cc := c.DefaultQuery("currency_code", "points")
	res, err := h.svc.MyExpiringSoon(uid, cc, days)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, res)
}

// === 管理：字典 CRUD ===

// AdminList godoc
// @Summary  币种字典（含禁用）
// @Tags     admin-currency
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/currencies [get]
func (h *CurrencyHandler) AdminList(c *gin.Context) {
	rows, err := h.svc.List(false)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// AdminCreate godoc
// @Summary  新增币种
// @Tags     admin-currency
// @Security BearerAuth
// @Param    body body service.CurrencyInput true "currency"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/currencies [post]
func (h *CurrencyHandler) AdminCreate(c *gin.Context) {
	var in service.CurrencyInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Create(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// AdminUpdate godoc
// @Summary  更新币种
// @Tags     admin-currency
// @Security BearerAuth
// @Param    id path int true "id"
// @Param    body body service.CurrencyInput true "currency"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/currencies/{id} [put]
func (h *CurrencyHandler) AdminUpdate(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.CurrencyInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Update(id, in)
	if err != nil {
		if errors.Is(err, service.ErrCurrencyNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// AdminDelete godoc
// @Summary  删除币种
// @Tags     admin-currency
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/currencies/{id} [delete]
func (h *CurrencyHandler) AdminDelete(c *gin.Context) {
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

// === 管理：单用户钱包聚合 ===

// AdminUserSummary godoc
// @Summary  指定用户的钱包聚合（身份 + 各币种余额 + 最近流水）
// @Tags     admin-currency
// @Security BearerAuth
// @Param    id path int true "user id"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/users/{id}/wallet/summary [get]
func (h *CurrencyHandler) AdminUserSummary(c *gin.Context) {
	uid, ok := parseID(c)
	if !ok {
		return
	}
	res, err := h.svc.AdminGetUserSummary(uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, res)
}

// AdminUserLedger godoc
// @Summary  指定用户的余额流水（支持币种 / kind 筛选）
// @Tags     admin-currency
// @Security BearerAuth
// @Param    id            path int    true "user id"
// @Param    currency_code query string false "currency code"
// @Param    kind          query string false "ledger kind"
// @Param    page          query int    false "page" default(1)
// @Param    size          query int    false "size" default(20)
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/users/{id}/wallet/ledger [get]
func (h *CurrencyHandler) AdminUserLedger(c *gin.Context) {
	uid, ok := parseID(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.svc.ListLedger(service.LedgerListInput{
		UserID:       uid,
		CurrencyCode: c.Query("currency_code"),
		Kind:         c.Query("kind"),
		Page:         page,
		Size:         size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// AdminUserBatches godoc
// @Summary  指定用户的积分批次列表
// @Tags     admin-currency
// @Security BearerAuth
// @Param    id            path int    true "user id"
// @Param    currency_code query string false "currency code, default points"
// @Param    status        query string false "active / exhausted / expired"
// @Param    page          query int    false "page" default(1)
// @Param    size          query int    false "size" default(50)
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/users/{id}/wallet/batches [get]
func (h *CurrencyHandler) AdminUserBatches(c *gin.Context) {
	uid, ok := parseID(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))
	cc := c.DefaultQuery("currency_code", "points")
	rows, total, err := h.svc.AdminListUserBatches(uid, cc, c.Query("status"), page, size)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// === 维护：积分到期回收 ===

// RunExpireSweep godoc
// @Summary  立即触发"积分到期回收"
// @Tags     admin-currency
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/maintenance/point-expire-sweep [post]
func (h *CurrencyHandler) RunExpireSweep(c *gin.Context) {
	res, err := h.svc.RunExpireSweep(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, res)
}

// AdminExpireBatch godoc
// @Summary  管理员手动过期某个积分批次
// @Tags     admin-currency
// @Security BearerAuth
// @Param    batchId path int true "point batch id"
// @Param    body    body adminExpireBatchInput false "可选原因"
// @Router   /api/v1/admin/point-batches/:batchId/expire [post]
func (h *CurrencyHandler) AdminExpireBatch(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("batchId"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid batch id")
		return
	}
	var body adminExpireBatchInput
	_ = c.ShouldBindJSON(&body) // 原因可选
	uid := middleware.CurrentUserID(c)
	row, err := h.svc.ExpireBatchManually(c.Request.Context(), uint(id), uid, strings.TrimSpace(body.Reason))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

type adminExpireBatchInput struct {
	Reason string `json:"reason"`
}

// === 管理：调账 ===

type AdjustInput struct {
	CurrencyCode string `json:"currency_code" binding:"required"`
	Change       string `json:"change"      binding:"required"` // 可正可负
	DeltaFrozen  string `json:"delta_frozen"`
	Kind         string `json:"kind"`   // 默认 adjust；管理员也可填 recharge/refund
	RefID        string `json:"ref_id"` // 默认按"adjust:{operator}:{ts}"自动生成
	Memo         string `json:"memo"`
	// 仅积分类币种且 Change > 0 时有效；二者互斥，ExpiresAt 优先。
	// ExpiresAt RFC3339；ValidityDays 表示从 now() 起 N 天后过期。
	ExpiresAt    string `json:"expires_at,omitempty"`
	ValidityDays *int   `json:"validity_days,omitempty"`
}

// AdminAdjust godoc
// @Summary  管理员调整指定用户余额
// @Tags     admin-currency
// @Security BearerAuth
// @Param    id  path int true "user id"
// @Param    body body handler.AdjustInput true "adjust"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/users/{id}/balances/adjust [post]
func (h *CurrencyHandler) AdminAdjust(c *gin.Context) {
	uid, ok := parseID(c)
	if !ok {
		return
	}
	var in AdjustInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	cur, err := h.svc.GetByCode(in.CurrencyCode)
	if err != nil {
		if errors.Is(err, service.ErrCurrencyNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	change, err := decimal.NewFromString(in.Change)
	if err != nil {
		response.BadRequest(c, "invalid change: "+err.Error())
		return
	}
	deltaFroz := decimal.Zero
	if in.DeltaFrozen != "" {
		deltaFroz, err = decimal.NewFromString(in.DeltaFrozen)
		if err != nil {
			response.BadRequest(c, "invalid delta_frozen: "+err.Error())
			return
		}
	}
	kind := in.Kind
	if kind == "" {
		kind = "adjust"
	}
	op := middleware.CurrentUserID(c)
	refID := in.RefID
	if refID == "" {
		refID = "adjust:" + strconv.FormatUint(uint64(op), 10) + ":" + strconv.FormatInt(nowUnixNano(), 10)
	}
	var expiresAt *time.Time
	if in.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, in.ExpiresAt)
		if err != nil {
			response.BadRequest(c, "invalid expires_at: "+err.Error())
			return
		}
		expiresAt = &t
	} else if in.ValidityDays != nil && *in.ValidityDays > 0 {
		t := time.Now().AddDate(0, 0, *in.ValidityDays)
		expiresAt = &t
	}
	led, err := h.svc.Apply(c.Request.Context(), service.ApplyOpts{
		UserID:     uid,
		CurrencyID: cur.ID,
		Kind:       kind,
		Change:     change,
		DeltaFroz:  deltaFroz,
		RefType:    "admin",
		RefID:      refID,
		Memo:       in.Memo,
		Operator:   op,
		ExpiresAt:  expiresAt,
	})
	if err != nil {
		if errors.Is(err, service.ErrInsufficientFunds) || errors.Is(err, service.ErrInsufficientFroz) {
			response.BadRequest(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, led)
}

// === 清零余额（单个 / 批量）===

// AdminResetBalanceInput 单个用户清零；currency_code 为空时表示清零该用户所有启用币种。
type AdminResetBalanceInput struct {
	CurrencyCode string `json:"currency_code"`
	Memo         string `json:"memo"`
}

// AdminResetBalance POST /api/v1/admin/users/:id/balances/reset
// 清零指定用户在指定币种（或全部币种）上的可用余额。
func (h *CurrencyHandler) AdminResetBalance(c *gin.Context) {
	uid, ok := parseID(c)
	if !ok {
		return
	}
	var in AdminResetBalanceInput
	_ = c.ShouldBindJSON(&in)

	var currencyID uint
	if in.CurrencyCode != "" {
		cur, err := h.svc.GetByCode(in.CurrencyCode)
		if err != nil {
			if errors.Is(err, service.ErrCurrencyNotFound) {
				response.NotFound(c, err.Error())
				return
			}
			response.ServerError(c, err.Error())
			return
		}
		currencyID = cur.ID
	}
	op := middleware.CurrentUserID(c)
	rep, err := h.svc.AdminBatchReset(c.Request.Context(),
		[]uint{uid}, currencyID, op, in.Memo)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rep)
}

// AdminBatchResetInput 批量清零：可指定多个 user_id，currency_code 为空 = 全币种。
type AdminBatchResetInput struct {
	UserIDs      []uint `json:"user_ids" binding:"required"`
	CurrencyCode string `json:"currency_code"`
	Memo         string `json:"memo"`
}

// AdminBatchReset POST /api/v1/admin/balances/reset
// 一次性把多个用户在指定币种上的可用余额清零。
func (h *CurrencyHandler) AdminBatchReset(c *gin.Context) {
	var in AdminBatchResetInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if len(in.UserIDs) == 0 {
		response.BadRequest(c, "user_ids required")
		return
	}
	var currencyID uint
	if in.CurrencyCode != "" {
		cur, err := h.svc.GetByCode(in.CurrencyCode)
		if err != nil {
			if errors.Is(err, service.ErrCurrencyNotFound) {
				response.NotFound(c, err.Error())
				return
			}
			response.ServerError(c, err.Error())
			return
		}
		currencyID = cur.ID
	}
	op := middleware.CurrentUserID(c)
	rep, err := h.svc.AdminBatchReset(c.Request.Context(),
		in.UserIDs, currencyID, op, in.Memo)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rep)
}
