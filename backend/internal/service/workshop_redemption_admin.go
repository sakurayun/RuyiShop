package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 超管「订单兑换管理」：全局的工坊 / 小店订单兑换记录，以及单条兑换的完整流程
// （提交 → 查单命中 → 规格匹配 → 建单 → 应用授权 → 退款巡检）。

var ErrRedemptionNotFound = errors.New("兑换记录不存在")

// AdminRedemptionFilter 列表筛选。Status：valid / revoked。
type AdminRedemptionFilter struct {
	Keyword    string
	MerchantID uint
	AccountID  uint
	Source     string
	Status     string
	Page, Size int
}

// AdminRedemptionRow 一条兑换（列表与详情共用）。
type AdminRedemptionRow struct {
	ID              uint      `json:"id"`
	ExternalOrderID string    `json:"external_order_id"`
	CreatedAt       time.Time `json:"created_at"`
	Source          string    `json:"source"`
	Qty             int       `json:"qty"`
	ItemID          string    `json:"item_id"`
	ExternalSkuID   string    `json:"external_sku_id"`
	ExternalLabel   string    `json:"external_label"`
	MerchantID      uint      `json:"merchant_id"`
	MerchantName    string    `json:"merchant_name"`
	AccountID       uint      `json:"account_id"`
	AccountLabel    string    `json:"account_label"`
	ShopID          string    `json:"shop_id"`
	BuyerUserID     uint      `json:"buyer_user_id"`
	BuyerUsername   string    `json:"buyer_username"`
	BuyerNickname   string    `json:"buyer_nickname"`
	BiliMid         string    `json:"bili_mid"`
	BiliName        string    `json:"bili_name"`
	BiliFace        string    `json:"bili_face"`
	ProductID       uint      `json:"product_id"`
	ProductCode     string    `json:"product_code"`
	ProductName     string    `json:"product_name"`
	ProductCover    string    `json:"product_cover"`
	OrderID         uint      `json:"order_id"`
	OrderCode       string    `json:"order_code"`
	OrderStatus     string    `json:"order_status"`
	SkuSpecText     string    `json:"sku_spec_text"`
	Attempts        int        `json:"attempts"` // 这个B站订单号被提交兑换的次数（含失败）
	RefundCheckedAt *time.Time `json:"refund_checked_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	RevokeReason    string     `json:"revoke_reason,omitempty"`
}

// AdminRedemptionSummary 当前筛选范围内的汇总。
type AdminRedemptionSummary struct {
	Total        int64 `json:"total"`
	Qty          int64 `json:"qty"`
	Revoked      int64 `json:"revoked"`
	Shop         int64 `json:"shop"`
	Workshop     int64 `json:"workshop"`
}

type AdminRedemptionPage struct {
	Items   []AdminRedemptionRow   `json:"items"`
	Total   int64                  `json:"total"`
	Page    int                    `json:"page"`
	Size    int                    `json:"size"`
	Summary AdminRedemptionSummary `json:"summary"`
}

func (s *BiliWorkshopService) adminRedemptionQuery() *gorm.DB {
	return s.db.Table("bili_workshop_redemptions r").
		Joins("LEFT JOIN orders o ON o.id = r.order_id").
		Joins("LEFT JOIN products p ON p.id = r.product_id").
		Joins("LEFT JOIN users u ON u.id = r.buyer_user_id").
		Joins("LEFT JOIN merchants m ON m.id = r.merchant_id").
		Joins("LEFT JOIN bili_workshop_accounts a ON a.id = r.account_id")
}

const adminRedemptionSelect = `r.id, r.external_order_id, r.created_at, r.source, r.qty, r.item_id, r.external_sku_id, r.external_label,
	r.merchant_id, COALESCE(m.name, '') AS merchant_name,
	r.account_id, COALESCE(NULLIF(a.label, ''), NULLIF(a.shop_name, ''), r.shop_id) AS account_label, r.shop_id,
	r.buyer_user_id, COALESCE(u.username, '') AS buyer_username, COALESCE(u.nickname, '') AS buyer_nickname,
	r.buyer_mid AS bili_mid, r.buyer_name AS bili_name, r.buyer_face AS bili_face,
	r.product_id, COALESCE(p.code, '') AS product_code, COALESCE(p.name, '') AS product_name, COALESCE(p.cover_url, '') AS product_cover,
	r.order_id, COALESCE(o.code, '') AS order_code, COALESCE(o.status, '') AS order_status,
	COALESCE((SELECT oi.sku_spec_text FROM order_items oi WHERE oi.order_id = r.order_id ORDER BY oi.id LIMIT 1), '') AS sku_spec_text,
	(SELECT COUNT(*) FROM workshop_redeem_attempts t WHERE t.external_order_id = r.external_order_id AND t.entry <> 'admin') AS attempts,
	r.refund_checked_at, r.revoked_at, r.revoke_reason`

// AdminRedemptions 全局兑换记录，按兑换时间倒序。
func (s *BiliWorkshopService) AdminRedemptions(f AdminRedemptionFilter) (*AdminRedemptionPage, error) {
	page, size := pageArgs(f.Page, f.Size)
	if size > 100 {
		size = 100
	}
	q := s.adminRedemptionQuery()
	if f.MerchantID > 0 {
		q = q.Where("r.merchant_id = ?", f.MerchantID)
	}
	if f.AccountID > 0 {
		q = q.Where("r.account_id = ?", f.AccountID)
	}
	if src := strings.TrimSpace(f.Source); src != "" {
		q = q.Where("r.source = ?", normalizeWorkshopSource(src))
	}
	switch f.Status {
	case "valid":
		q = q.Where("r.revoked_at IS NULL")
	case "revoked":
		q = q.Where("r.revoked_at IS NOT NULL")
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where(`(r.external_order_id ILIKE ? OR o.code ILIKE ? OR u.username ILIKE ? OR u.nickname ILIKE ? OR r.buyer_name ILIKE ?
			OR r.buyer_mid = ? OR p.name ILIKE ? OR p.code ILIKE ? OR r.external_label ILIKE ?)`,
			like, like, like, like, like, kw, like, like, like)
	}
	out := &AdminRedemptionPage{Items: []AdminRedemptionRow{}, Page: page, Size: size}
	if err := q.Session(&gorm.Session{}).Select(`COUNT(*) AS total, COALESCE(SUM(r.qty), 0) AS qty,
		COUNT(*) FILTER (WHERE r.revoked_at IS NOT NULL) AS revoked,
		COUNT(*) FILTER (WHERE r.source = 'shop') AS shop,
		COUNT(*) FILTER (WHERE r.source <> 'shop') AS workshop`).Scan(&out.Summary).Error; err != nil {
		return nil, err
	}
	out.Total = out.Summary.Total
	if err := q.Session(&gorm.Session{}).Select(adminRedemptionSelect).
		Order("r.created_at DESC, r.id DESC").Offset((page - 1) * size).Limit(size).Scan(&out.Items).Error; err != nil {
		return nil, err
	}
	return out, nil
}

// WorkshopBindingCount 某商城商品的B站绑定数（超管浏览商城商品时标出已绑定的）。
type WorkshopBindingCount struct {
	ProductID  uint  `json:"product_id"`
	MerchantID uint  `json:"merchant_id"`
	Bindings   int64 `json:"bindings"`
	Accounts   int64 `json:"accounts"`
}

// AdminBindingCounts 全部有绑定的商城商品及其绑定数、涉及的B站店铺数。
func (s *BiliWorkshopService) AdminBindingCounts() ([]WorkshopBindingCount, error) {
	out := []WorkshopBindingCount{}
	err := s.db.Table("bili_workshop_bindings b").Joins("JOIN products p ON p.id = b.product_id").
		Select("b.product_id, p.merchant_id, COUNT(*) AS bindings, COUNT(DISTINCT b.account_id) AS accounts").
		Group("b.product_id, p.merchant_id").Scan(&out).Error
	return out, err
}

// AdminRedemptionAccount 命中的B站店铺账号。
type AdminRedemptionAccount struct {
	ID             uint   `json:"id"`
	Label          string `json:"label"`
	ShopName       string `json:"shop_name"`
	ShopID         string `json:"shop_id"`
	ShopMerchantID string `json:"shop_merchant_id"`
	MallShopID     string `json:"mall_shop_id"`
	MerchantName   string `json:"merchant_name"`
	IsEnabled      bool   `json:"is_enabled"`
	Connected      bool   `json:"connected"`
}

// AdminRedemptionBinding 兑换时匹配上的绑定（按命中店铺 + B站规格查当前的绑定；已解除时 Exists=false）。
type AdminRedemptionBinding struct {
	Exists    bool   `json:"exists"`
	ItemName  string `json:"item_name"`
	SpecLabel string `json:"spec_label"`
	Image     string `json:"image"`
	Price     int64  `json:"price"`
	SkuID     uint   `json:"sku_id"`
	SkuCode   string `json:"sku_code"`
	Source    string `json:"source"`
}

type AdminRedemptionOrderItem struct {
	SkuCode     string `json:"sku_code"`
	SkuSpecText string `json:"sku_spec_text"`
	Qty         int    `json:"qty"`
}

type AdminRedemptionOrder struct {
	Code       string     `json:"code"`
	Status     string     `json:"status"`
	PayChannel string     `json:"pay_channel"`
	PlacedAt   time.Time  `json:"placed_at"`
	PaidAt     *time.Time `json:"paid_at,omitempty"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
	Items          []AdminRedemptionOrderItem `json:"items"`
	ProductOwner   string                     `json:"product_merchant"`
}

type AdminRedemptionGrant struct {
	Permanent   bool       `json:"permanent"`
	Seconds     int64      `json:"seconds"`
	EffectiveAt time.Time  `json:"effective_at"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	SuspendedAt *time.Time `json:"suspended_at,omitempty"`
}

// AdminRedemptionDetail 单条兑换的完整流程。
type AdminRedemptionDetail struct {
	Redemption AdminRedemptionRow          `json:"redemption"`
	Attempts   []WorkshopRedeemAttemptView `json:"attempts"`
	Account    *AdminRedemptionAccount     `json:"account,omitempty"`
	Binding    AdminRedemptionBinding      `json:"binding"`
	Order      *AdminRedemptionOrder       `json:"order,omitempty"`
	Grants     []AdminRedemptionGrant      `json:"grants"`
}

// AdminRedemption 单条兑换的完整流程。
func (s *BiliWorkshopService) AdminRedemption(ctx context.Context, id uint) (*AdminRedemptionDetail, error) {
	out := &AdminRedemptionDetail{Attempts: []WorkshopRedeemAttemptView{}, Grants: []AdminRedemptionGrant{}}
	var rows []AdminRedemptionRow
	if err := s.adminRedemptionQuery().Where("r.id = ?", id).Select(adminRedemptionSelect).Limit(1).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrRedemptionNotFound
	}
	r := rows[0]
	out.Redemption = r
	db := s.db.WithContext(ctx)

	// 1. 提交：这个订单号的全部兑换尝试（含别人的失败尝试），按时间正序。
	if err := db.Table("workshop_redeem_attempts t").
		Joins("LEFT JOIN users u ON u.id = t.user_id").
		Joins("LEFT JOIN products p ON p.id = t.product_id").
		Joins("LEFT JOIN orders o ON o.id = t.order_id").
		Joins("LEFT JOIN users op ON op.id = t.operator_id").
		Where("t.external_order_id = ? AND t.entry <> ?", r.ExternalOrderID, model.WorkshopRedeemEntryAdmin).
		Select(`t.*, COALESCE(u.username, '') AS username, COALESCE(u.nickname, '') AS nickname,
			COALESCE(p.name, '') AS product_name, COALESCE(o.code, '') AS order_code, COALESCE(op.username, '') AS operator_username`).
		Order("t.id ASC").Limit(50).Scan(&out.Attempts).Error; err != nil {
		return nil, err
	}

	// 2. 查单命中的店铺账号。
	var acct model.BiliWorkshopAccount
	if err := db.First(&acct, r.AccountID).Error; err == nil {
		var merchantName string
		db.Model(&model.Merchant{}).Where("id = ?", acct.MerchantID).Pluck("name", &merchantName)
		out.Account = &AdminRedemptionAccount{ID: acct.ID, Label: acct.Label, ShopName: acct.ShopName, ShopID: acct.ShopID,
			ShopMerchantID: acct.ShopMerchantID, MallShopID: acct.MallShopID, MerchantName: merchantName,
			IsEnabled: acct.IsEnabled, Connected: acct.Cookie != "" && acct.ShopID != ""}
	}

	// 3. 规格匹配：命中店铺下这个B站规格当前的绑定。
	var b model.BiliWorkshopBinding
	if err := db.Where("account_id = ? AND item_id = ? AND external_sku_id = ? AND product_id = ?", r.AccountID, r.ItemID, r.ExternalSkuID, r.ProductID).
		First(&b).Error; err == nil {
		out.Binding = AdminRedemptionBinding{Exists: true, ItemName: b.ItemName, SpecLabel: b.SpecLabel, Image: b.Image, Price: b.Price,
			SkuID: b.SkuID, Source: b.Source}
		db.Model(&model.Sku{}).Where("id = ?", b.SkuID).Pluck("code", &out.Binding.SkuCode)
	}

	// 4. 商城订单。
	var order model.Order
	if err := db.First(&order, r.OrderID).Error; err == nil {
		o := &AdminRedemptionOrder{Code: order.Code, Status: order.Status, PayChannel: order.PayChannel, PlacedAt: order.PlacedAt,
			PaidAt: order.PaidAt, ClosedAt: order.ClosedAt, Items: []AdminRedemptionOrderItem{}}
		db.Model(&model.OrderItem{}).Where("order_id = ?", order.ID).Order("id").
			Select("sku_code, sku_spec_text, qty").Scan(&o.Items)
		out.Order = o
		// 应用授权入账（应用程序商品）。
		db.Model(&model.ProductAppEntitlementGrant{}).Where("order_id = ?", order.ID).Order("id").
			Select("permanent, seconds, effective_at, revoked_at, suspended_at").Scan(&out.Grants)
	}

	return out, nil
}
