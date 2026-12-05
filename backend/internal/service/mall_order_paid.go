package service

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// S1：唯一的「订单算已付款」判定（NV-32）。附件下载、应用授权、VtubeDeck、礼包、
// 订单资源、限购 / 免费名额统计都用它——关闭的订单（扣款失败、后台关闭、B 站退款、礼品批次移除、赠送撤销）
// 一律不算已付款，不论 paid_at 是否还留着（旧数据关单时没清 paid_at；closeOrderTx 现在会清掉）。

// paidOrderStatuses 付款后的履约状态。
var paidOrderStatuses = []string{model.OrderStatusInProgress, model.OrderStatusPendingAccept, model.OrderStatusCompleted}

// paidOrderSQL 订单（表别名 o）算已付款：没有关闭，且有支付时间或处于付款后的状态。
const paidOrderSQL = "(o.status <> 'closed' AND (o.paid_at IS NOT NULL OR o.status IN ('in_progress','pending_accept','completed')))"

// paidOrderCond 同 paidOrderSQL，表别名由调用方指定（如 "orders"）。
func paidOrderCond(alias string) string {
	return fmt.Sprintf("(%[1]s.status <> 'closed' AND (%[1]s.paid_at IS NOT NULL OR %[1]s.status IN ('in_progress','pending_accept','completed')))", alias)
}

// OrderIsPaid Go 侧同一判定（已经把订单行读出来的地方用）。
func OrderIsPaid(o *model.Order) bool {
	if o == nil || o.Status == model.OrderStatusClosed {
		return false
	}
	if o.PaidAt != nil {
		return true
	}
	for _, st := range paidOrderStatuses {
		if o.Status == st {
			return true
		}
	}
	return false
}

// closeOrderTx 统一关单（NV-32）：status=closed、closed_at=now；清掉 paid_at（原值存进 paid_at_before_close，
// 供审计，订单重新有效时据此恢复）；未付款的订单释放预占库存；撤销本单发出的应用授权（psapp_ 许可证与
// 入账，随后重算期限）。
// 调用方：AdminSetStatus(closed)（含 B 站退款收回）、礼品批次关单、赠送撤销。order 会就地更新。
func closeOrderTx(tx *gorm.DB, order *model.Order) error {
	if order == nil || order.ID == 0 {
		return nil
	}
	now := time.Now()
	wasClosed := order.Status == model.OrderStatusClosed
	updates := map[string]any{"status": model.OrderStatusClosed, "paid_at": nil}
	if !wasClosed || order.ClosedAt == nil {
		updates["closed_at"] = now
	}
	if order.PaidAt != nil {
		updates["paid_at_before_close"] = *order.PaidAt
	}
	if err := tx.Model(&model.Order{}).Where("id = ?", order.ID).Updates(updates).Error; err != nil {
		return err
	}
	if !wasClosed && order.PaidAt == nil {
		if err := releaseReservedStockForOrder(tx, order.ID); err != nil {
			return err
		}
	}
	if order.PaidAt != nil {
		paid := *order.PaidAt
		order.PaidAtBeforeClose = &paid
	}
	order.Status, order.PaidAt = model.OrderStatusClosed, nil
	if !wasClosed || order.ClosedAt == nil {
		order.ClosedAt = &now
	}
	if !wasClosed {
		if err := recordOnlineOrderStatus(tx, order, "订单已关闭；未付款订单释放库存，已收款金额标记待核对（此操作不代表退款）"); err != nil {
			return err
		}
	}
	return revokeAppLicensesForOrder(tx, order.ID)
}

// revokeAppAccessForOrderExcept 收回订单发出的、商品不在 keep 里的应用授权：psapp_ 许可证与订单入账都记
// revoked_at，并重算受影响商品的期限（NV-34：礼品批次删掉某个应用商品后，收件人的授权立即失效）。
// keep 为空时等同 revokeAppLicensesForOrder。
func revokeAppAccessForOrderExcept(tx *gorm.DB, orderID uint, keep []uint) error {
	if orderID == 0 {
		return nil
	}
	if len(keep) == 0 {
		return revokeAppLicensesForOrder(tx, orderID)
	}
	now := time.Now()
	if err := tx.Model(&model.ProductAppLicense{}).
		Where("order_id = ? AND revoked_at IS NULL AND product_id NOT IN ?", orderID, keep).
		Update("revoked_at", &now).Error; err != nil {
		return err
	}
	type pair struct {
		UserID    uint
		ProductID uint
	}
	var pairs []pair
	if err := tx.Model(&model.ProductAppEntitlementGrant{}).Select("DISTINCT user_id, product_id").
		Where("order_id = ? AND revoked_at IS NULL AND product_id NOT IN ?", orderID, keep).
		Scan(&pairs).Error; err != nil {
		return err
	}
	if len(pairs) == 0 {
		return nil
	}
	if err := tx.Model(&model.ProductAppEntitlementGrant{}).
		Where("order_id = ? AND revoked_at IS NULL AND product_id NOT IN ?", orderID, keep).
		Update("revoked_at", &now).Error; err != nil {
		return err
	}
	for _, p := range pairs {
		if err := recomputeAppEntitlement(tx, p.UserID, p.ProductID); err != nil {
			return err
		}
	}
	return nil
}
