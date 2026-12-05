package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// 商家后台订单页的运营信息：订单来源（购买 / 免费领取 / B站兑换 / 赠送）、B站兑换记录、应用授权。

// 订单来源。
const (
	OrderChannelPurchase       = "purchase"
	OrderChannelFreeClaim      = "free_claim"
	OrderChannelRedeemWorkshop = "redeem_workshop"
	OrderChannelRedeemShop     = "redeem_shop"
	OrderChannelGift           = "gift"
	OrderChannelGiftBatch      = "gift_batch"
)

// 订单列表筛选与运营概况共用的 SQL 片段（别名 o = orders、p = products）。
const (
	orderGiftSQL   = "o.source IN ('gift', 'gift_batch')"
	orderRedeemSQL = "(o.source = 'bili_workshop' OR EXISTS (SELECT 1 FROM bili_workshop_redemptions rd WHERE rd.order_id = o.id))"
	orderZeroSQL   = "o.total_amount = 0"
)

// applyOrderListFilters 订单列表与状态计数共用的筛选。shipAlias 是 order_shipments 的别名。
// ok=false 表示调用方没有可看的店铺，直接返回空结果。
func (s *OrderService) applyOrderListFilters(q *gorm.DB, in OrderListInput, shipAlias string) (*gorm.DB, bool, error) {
	if in.BuyerUserID > 0 {
		q = q.Where("o.buyer_user_id = ?", in.BuyerUserID)
	}
	if in.MerchantID > 0 {
		q = q.Where("o.merchant_id = ?", in.MerchantID)
	} else if in.RestrictMerchantIDs {
		if len(in.MerchantIDs) == 0 {
			return q, false, nil
		}
		q = q.Where("o.merchant_id IN ?", in.MerchantIDs)
	}
	if in.Status != "" {
		q = q.Where("o.status = ?", in.Status)
	}
	if kw := strings.TrimSpace(in.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where(`(o.code ILIKE ? OR EXISTS (SELECT 1 FROM users bu WHERE bu.id = o.buyer_user_id AND
			(bu.username ILIKE ? OR bu.nickname ILIKE ?)) OR EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id AND
			oi.product_name ILIKE ?))`, like, like, like, like)
	}
	if in.ProductType != "" {
		q = q.Where("p.product_type = ?", in.ProductType)
	}
	switch in.ShipmentStatus {
	case "":
	case "none":
		q = q.Where(shipAlias + ".id IS NULL")
	default:
		q = q.Where(shipAlias+".status = ?", in.ShipmentStatus)
	}
	switch in.Channel {
	case "gift":
		q = q.Where(orderGiftSQL)
	case "redeem":
		q = q.Where("NOT " + orderGiftSQL + " AND " + orderRedeemSQL)
	case OrderChannelFreeClaim:
		q = q.Where("NOT " + orderGiftSQL + " AND NOT " + orderRedeemSQL + " AND " + orderZeroSQL)
	case OrderChannelPurchase:
		q = q.Where("NOT " + orderGiftSQL + " AND NOT " + orderRedeemSQL + " AND NOT " + orderZeroSQL)
	}
	return q, true, nil
}

// orderPaid 订单已付款（同 paidOrderSQL / OrderIsPaid）。
func orderPaid(o *model.Order) bool { return OrderIsPaid(o) }

func amountIsZero(s string) bool {
	v, err := strconv.ParseFloat(s, 64)
	return err == nil && v == 0
}

// orderChannelOf 订单来源；redeemSource 为该订单B站兑换记录的来源（没有兑换时为空）。
func orderChannelOf(o *model.Order, redeemSource string) string {
	switch {
	case o.Source == model.OrderSourceGift:
		return OrderChannelGift
	case o.Source == model.OrderSourceGiftBatch:
		return OrderChannelGiftBatch
	case redeemSource == WorkshopSourceShop:
		return OrderChannelRedeemShop
	case redeemSource != "" || o.Source == "bili_workshop":
		return OrderChannelRedeemWorkshop
	case amountIsZero(o.TotalAmount):
		return OrderChannelFreeClaim
	default:
		return OrderChannelPurchase
	}
}

// AttachOps 给订单列表行补上运营信息（每类数据一次查询）。
func (s *OrderService) AttachOps(ctx context.Context, rows []OrderListRow) error {
	if len(rows) == 0 {
		return nil
	}
	db := s.db.WithContext(ctx)
	orderIDs := make([]uint, 0, len(rows))
	for _, r := range rows {
		orderIDs = append(orderIDs, r.ID)
	}

	var reds []model.BiliWorkshopRedemption
	if err := db.Where("order_id IN ?", orderIDs).Select("id, order_id, external_order_id, source, revoked_at").
		Find(&reds).Error; err != nil {
		return err
	}
	redByOrder := make(map[uint]*model.BiliWorkshopRedemption, len(reds))
	for i := range reds {
		redByOrder[reds[i].OrderID] = &reds[i]
	}

	var grants []struct {
		OrderID     uint
		RevokedAt   *time.Time
		SuspendedAt *time.Time
	}
	if err := db.Model(&model.ProductAppEntitlementGrant{}).Where("order_id IN ?", orderIDs).
		Select("order_id, revoked_at, suspended_at").Scan(&grants).Error; err != nil {
		return err
	}
	grantState := make(map[uint]string, len(grants))
	for _, g := range grants {
		st := "revoked"
		switch {
		case g.RevokedAt == nil && g.SuspendedAt == nil:
			st = "active"
		case g.SuspendedAt != nil:
			st = "suspended"
		}
		// 一单多笔入账时，有一笔有效就算有效，其次是暂停
		if prev := grantState[g.OrderID]; prev == "active" || (prev == "suspended" && st == "revoked") {
			continue
		}
		grantState[g.OrderID] = st
	}

	for i := range rows {
		r := &rows[i]
		redeemSource := ""
		if red := redByOrder[r.ID]; red != nil {
			redeemSource = red.Source
			if redeemSource == "" {
				redeemSource = WorkshopSourceWorkshop
			}
			r.RedeemExternalID = red.ExternalOrderID
			r.RedeemRevoked = red.RevokedAt != nil
		}
		r.Channel = orderChannelOf(&r.Order, redeemSource)
		r.AppGrant = grantState[r.ID]
	}
	return nil
}

// OrderOpsSummary 店铺订单的运营概况（不看列表筛选，只看可访问的店铺范围）。
type OrderOpsSummary struct {
	Total    int64 `json:"total"`
	Paid     int64 `json:"paid"`
	Virtual  int64 `json:"virtual"`
	Physical int64 `json:"physical"`
	// 来源：购买 / 免费领取 / B站兑换（其中小店）/ 赠送（含礼物派单）。
	Purchase   int64 `json:"purchase"`
	FreeClaim  int64 `json:"free_claim"`
	Redeemed   int64 `json:"redeemed"`
	RedeemShop int64 `json:"redeem_shop"`
	Gift       int64 `json:"gift"`
}

// OpsSummary 运营概况。只用 in 的店铺范围（MerchantID / MerchantIDs），其余筛选不影响概况。
func (s *OrderService) OpsSummary(ctx context.Context, in OrderListInput) (*OrderOpsSummary, error) {
	out := &OrderOpsSummary{}
	db := s.db.WithContext(ctx)
	inner := db.Table("orders AS o").Joins("LEFT JOIN products AS p ON p.id = o.product_id")
	if in.MerchantID > 0 {
		inner = inner.Where("o.merchant_id = ?", in.MerchantID)
	} else if in.RestrictMerchantIDs {
		if len(in.MerchantIDs) == 0 {
			return out, nil
		}
		inner = inner.Where("o.merchant_id IN ?", in.MerchantIDs)
	}
	inner = inner.Select(`COALESCE(p.product_type, '') AS product_type,
		` + paidOrderSQL + ` AS paid,
		` + orderGiftSQL + ` AS gift,
		` + orderRedeemSQL + ` AS redeem,
		COALESCE((SELECT rd.source FROM bili_workshop_redemptions rd WHERE rd.order_id = o.id LIMIT 1), '') AS redeem_source,
		` + orderZeroSQL + ` AS zero`)
	err := db.Table("(?) AS x", inner).Select(`COUNT(*) AS total,
		COUNT(*) FILTER (WHERE paid) AS paid,
		COUNT(*) FILTER (WHERE product_type = 'virtual') AS virtual,
		COUNT(*) FILTER (WHERE product_type = 'physical') AS physical,
		COUNT(*) FILTER (WHERE NOT gift AND NOT redeem AND NOT zero) AS purchase,
		COUNT(*) FILTER (WHERE NOT gift AND NOT redeem AND zero) AS free_claim,
		COUNT(*) FILTER (WHERE NOT gift AND redeem) AS redeemed,
		COUNT(*) FILTER (WHERE NOT gift AND redeem AND redeem_source = ?) AS redeem_shop,
		COUNT(*) FILTER (WHERE gift) AS gift`, WorkshopSourceShop).Scan(out).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// OrderOps 管理后台订单详情的运营信息。
type OrderOps struct {
	Channel    string                 `json:"channel"`
	Paid       bool                   `json:"paid"`
	Redemption *OrderRedemptionOps    `json:"redemption,omitempty"`
	Grants     []AdminRedemptionGrant `json:"grants"`
}

// OrderRedemptionOps 订单对应的B站工坊 / 小店兑换。
type OrderRedemptionOps struct {
	ExternalOrderID string     `json:"external_order_id"`
	Source          string     `json:"source"`
	AccountLabel    string     `json:"account_label"`
	ExternalLabel   string     `json:"external_label"`
	Qty             int        `json:"qty"`
	BiliName        string     `json:"bili_name,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	PurchasedAt     *time.Time `json:"purchased_at,omitempty"`
	RefundedAt      *time.Time `json:"refunded_at,omitempty"`
	Attempts        int64      `json:"attempts"`
	RefundCheckedAt *time.Time `json:"refund_checked_at,omitempty"`
	RevokedAt       *time.Time `json:"revoked_at,omitempty"`
	RevokeReason    string     `json:"revoke_reason,omitempty"`
}

// AdminOrderOps 单个订单的运营信息（调用方负责权限）。
func (s *OrderService) AdminOrderOps(ctx context.Context, order *model.Order) (*OrderOps, error) {
	db := s.db.WithContext(ctx)
	out := &OrderOps{Paid: orderPaid(order), Grants: []AdminRedemptionGrant{}}

	var reds []model.BiliWorkshopRedemption
	if err := db.Where("order_id = ?", order.ID).Limit(1).Find(&reds).Error; err != nil {
		return nil, err
	}
	redeemSource := ""
	if len(reds) > 0 {
		red := reds[0]
		redeemSource = red.Source
		if redeemSource == "" {
			redeemSource = WorkshopSourceWorkshop
		}
		ro := &OrderRedemptionOps{ExternalOrderID: red.ExternalOrderID, Source: redeemSource, ExternalLabel: red.ExternalLabel,
			Qty: red.Qty, BiliName: red.BuyerName, CreatedAt: red.CreatedAt, PurchasedAt: red.PurchasedAt, RefundCheckedAt: red.RefundCheckedAt,
			RevokedAt: red.RevokedAt, RevokeReason: red.RevokeReason, RefundedAt: red.RefundedAt}
		var labels []string
		db.Model(&model.BiliWorkshopAccount{}).Where("id = ?", red.AccountID).Limit(1).
			Pluck("COALESCE(NULLIF(label, ''), NULLIF(shop_name, ''), shop_id)", &labels)
		if len(labels) > 0 {
			ro.AccountLabel = labels[0]
		}
		db.Model(&model.WorkshopRedeemAttempt{}).
			Where("external_order_id = ? AND entry <> ?", red.ExternalOrderID, model.WorkshopRedeemEntryAdmin).Count(&ro.Attempts)
		out.Redemption = ro
	}
	out.Channel = orderChannelOf(order, redeemSource)

	if err := db.Model(&model.ProductAppEntitlementGrant{}).Where("order_id = ?", order.ID).Order("id").
		Select("permanent, seconds, effective_at, revoked_at, suspended_at").Scan(&out.Grants).Error; err != nil {
		return nil, err
	}

	return out, nil
}
