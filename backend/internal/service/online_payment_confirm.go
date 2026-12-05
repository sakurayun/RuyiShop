package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (s *OnlinePaymentService) Notify(ctx context.Context, values url.Values) error {
	var p model.OnlinePayment
	if err := s.db.Where("code = ?", values.Get("out_trade_no")).First(&p).Error; err != nil {
		return ErrOrderNotFound
	}
	if !epayVerify(values, p.GatewayKey) || values.Get("pid") != p.GatewayPID || values.Get("trade_status") != "TRADE_SUCCESS" || values.Get("type") != p.PayType {
		return errors.New("支付通知校验失败")
	}
	return s.confirm(ctx, p.ID, values.Get("money"), values.Get("trade_no"), "notify")
}

func (s *OnlinePaymentService) confirm(ctx context.Context, id uint, rawAmount, tradeNo, source string) error {
	amount, err := decimal.NewFromString(rawAmount)
	if err != nil || strings.TrimSpace(tradeNo) == "" || len(tradeNo) > 120 {
		return errors.New("支付金额或流水号无效")
	}
	var completed []model.Order
	requiredByOrder := map[uint]int{}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var p model.OnlinePayment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&p, id).Error; err != nil {
			return err
		}
		if !amount.Equal(decimal.RequireFromString(p.Amount)) {
			return errors.New("支付金额与订单总金额不一致")
		}
		if p.Status == "paid" || p.Status == "review" {
			if p.TradeNo != tradeNo {
				return errors.New("支付流水号不一致")
			}
			return nil
		}
		var allocations []model.PaymentAllocation
		if err := tx.Where("payment_id = ?", p.ID).Order("order_id ASC").Find(&allocations).Error; err != nil {
			return err
		}
		if len(allocations) == 0 {
			return errors.New("支付单缺少商家金额分配")
		}
		total := decimal.Zero
		orders := make([]model.Order, len(allocations))
		review := p.Status == "cancelled"
		for i, a := range allocations {
			total = total.Add(decimal.RequireFromString(a.Amount))
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&orders[i], a.OrderID).Error; err != nil {
				return err
			}
			if orders[i].Status == model.OrderStatusClosed {
				review = true
			}
			if orders[i].PayChannel != model.PayChannelOnline || !decimal.RequireFromString(orders[i].TotalAmount).Equal(decimal.RequireFromString(a.Amount)) {
				return errors.New("订单分配金额不一致")
			}
		}
		if !total.Equal(amount) {
			return errors.New("商家金额之和与实付不一致")
		}
		now := time.Now()
		status := "paid"
		if review {
			status = "review"
		}
		if err := tx.Model(&p).Updates(map[string]any{"status": status, "paid_at": now, "trade_no": tradeNo}).Error; err != nil {
			return err
		}
		for i, a := range allocations {
			allocationStatus := "payable"
			if review {
				allocationStatus = "review"
			}
			if err := tx.Model(&a).Update("status", allocationStatus).Error; err != nil {
				return err
			}
			message := fmt.Sprintf("易支付%s确认收款 ¥%s；流水 %s；本店应结算 ¥%s（实际打款另行处理）", source, p.Amount, tradeNo, a.Amount)
			if review {
				message += "；订单已关闭，需人工核对退款或交付，未重新发货/发授权"
			}
			if err := paymentEvent(tx, a, "payment_"+status, message); err != nil {
				return err
			}
			if review {
				if orders[i].Status == model.OrderStatusPendingPay {
					if err := closeOrderTx(tx, &orders[i]); err != nil {
						return err
					}
				}
				continue
			}
			order := &orders[i]
			if order.Status != model.OrderStatusPendingPay || order.PaidAt != nil {
				return errors.New("线上订单状态不允许确认付款")
			}
			var physical int64
			if err := tx.Table("order_items oi").Joins("JOIN skus s ON s.id = oi.sku_id").Joins("JOIN products p ON p.id = s.product_id").Where("oi.order_id = ? AND p.product_type = ?", order.ID, model.ProductTypePhysical).Count(&physical).Error; err != nil {
				return err
			}
			var required int64
			if err := tx.Model(&model.OrderFormEntry{}).Where("order_id = ? AND is_required = ? AND status = ?", order.ID, true, model.FormResponseStatusPending).Count(&required).Error; err != nil {
				return err
			}
			next := model.OrderStatusCompleted
			var closed *time.Time = &now
			if physical > 0 {
				next, closed = model.OrderStatusInProgress, nil
			}
			if required > 0 {
				next, closed = model.OrderStatusPendingForm, nil
				requiredByOrder[order.ID] = int(required)
			}
			if err := tx.Model(order).Updates(map[string]any{"status": next, "paid_at": now, "closed_at": closed}).Error; err != nil {
				return err
			}
			order.Status, order.PaidAt, order.ClosedAt = next, &now, closed
			if err := paymentEvent(tx, a, "fulfillment", "付款完成，订单进入 "+next); err != nil {
				return err
			}
			completed = append(completed, *order)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i := range completed {
		s.orders.syncAppLicenses(&completed[i])
		if completed[i].Status == model.OrderStatusPendingForm && s.orders.forms != nil {
			s.orders.forms.NotifyFormRequired(ctx, &completed[i], requiredByOrder[completed[i].ID])
		}
	}
	return nil
}

// Refresh 通过商户查单补偿丢失的异步通知；浏览器返回参数不参与付款判定。
func (s *OnlinePaymentService) Refresh(ctx context.Context, uid uint, code string) (*OnlinePaymentView, error) {
	p, err := s.Get(ctx, uid, code)
	if err != nil {
		return nil, err
	}
	if p.Status == "paid" || p.Status == "review" {
		return p, nil
	}
	params := url.Values{"act": {"order"}, "pid": {p.GatewayPID}, "key": {p.GatewayKey}, "out_trade_no": {p.Code}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.GatewayURL+"/api.php?"+params.Encode(), nil)
	if err != nil {
		return nil, errors.New("网关查单地址无效")
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("支付网关暂时无法查询，请稍后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("支付网关查询失败")
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	decoder.UseNumber()
	var result map[string]any
	if err := decoder.Decode(&result); err != nil {
		return nil, errors.New("支付网关返回格式无效")
	}
	if fmt.Sprint(result["code"]) != "1" {
		return nil, errors.New("网关尚未创建交易或查单失败，请稍后重试")
	}
	if fmt.Sprint(result["status"]) != "1" {
		return p, nil
	}
	if fmt.Sprint(result["pid"]) != p.GatewayPID || fmt.Sprint(result["out_trade_no"]) != p.Code || fmt.Sprint(result["type"]) != p.PayType {
		return nil, errors.New("查单信息与支付单不一致")
	}
	if err := s.confirm(ctx, p.ID, fmt.Sprint(result["money"]), fmt.Sprint(result["trade_no"]), "query"); err != nil {
		return nil, err
	}
	return s.Get(ctx, uid, code)
}

func (s *OnlinePaymentService) Cancel(ctx context.Context, uid uint, code string) error {
	if err := s.assertAccess(ctx, uid); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var p model.OnlinePayment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("code = ? AND buyer_user_id = ?", code, uid).First(&p).Error; err != nil {
			return ErrOrderNotFound
		}
		if p.Status == "cancelled" {
			return nil
		}
		if p.Status != "pending" {
			return errors.New("已收款支付单不能取消，请联系商家处理")
		}
		var rows []model.PaymentAllocation
		if err := tx.Where("payment_id = ?", p.ID).Order("order_id ASC").Find(&rows).Error; err != nil {
			return err
		}
		for _, a := range rows {
			var order model.Order
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, a.OrderID).Error; err != nil {
				return err
			}
			if err := closeOrderTx(tx, &order); err != nil {
				return err
			}
		}
		return tx.Model(&p).Update("status", "cancelled").Error
	})
}

type OrderOnlineRecord struct {
	PaymentCode   string                    `json:"payment_code"`
	PaymentStatus string                    `json:"payment_status"`
	GatewayName   string                    `json:"gateway_name"`
	TradeNo       string                    `json:"trade_no"`
	Allocation    model.PaymentAllocation   `json:"allocation"`
	Events        []model.OrderPaymentEvent `json:"events"`
}

func (s *OnlinePaymentService) OrderRecord(orderID uint) (*OrderOnlineRecord, error) {
	var a model.PaymentAllocation
	err := s.db.Where("order_id = ?", orderID).First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p model.OnlinePayment
	if err := s.db.First(&p, a.PaymentID).Error; err != nil {
		return nil, err
	}
	rows := []model.OrderPaymentEvent{}
	if err := s.db.Where("order_id = ?", orderID).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return &OrderOnlineRecord{PaymentCode: p.Code, PaymentStatus: p.Status, GatewayName: p.GatewayName, TradeNo: p.TradeNo, Allocation: a, Events: rows}, nil
}

func recordOnlineOrderStatus(tx *gorm.DB, order *model.Order, message string) error {
	if order.PayChannel != model.PayChannelOnline {
		return nil
	}
	var a model.PaymentAllocation
	if err := tx.Where("order_id = ?", order.ID).First(&a).Error; err != nil {
		return err
	}
	if order.Status == model.OrderStatusClosed {
		status := "cancelled"
		if a.Status == "payable" || a.Status == "review" {
			status = "review"
		}
		if err := tx.Model(&a).Update("status", status).Error; err != nil {
			return err
		}
	}
	return paymentEvent(tx, a, "order_status", message)
}

// setOnlineOrderStatus 线上款必须由网关确认；人工流程调整不能伪造已付款或重开释放过库存的订单。
func (s *OrderService) setOnlineOrderStatus(ctx context.Context, id uint, status string) (*model.Order, error) {
	var order model.Order
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, id).Error; err != nil {
			return err
		}
		if order.Status == status {
			return nil
		}
		if status == model.OrderStatusClosed {
			return closeOrderTx(tx, &order)
		}
		if order.Status == model.OrderStatusClosed || order.PaidAt == nil {
			return errors.New("线上订单必须等待网关确认付款；已关闭订单不能直接恢复，请核对收款记录")
		}
		if status != model.OrderStatusPendingForm && status != model.OrderStatusInProgress && status != model.OrderStatusPendingAccept && status != model.OrderStatusCompleted {
			return errors.New("已付款线上订单不能退回未付款流程")
		}
		previous := order.Status
		var closed *time.Time
		if status == model.OrderStatusCompleted {
			now := time.Now()
			closed = &now
		}
		if err := tx.Model(&order).Updates(map[string]any{"status": status, "closed_at": closed}).Error; err != nil {
			return err
		}
		return recordOnlineOrderStatus(tx, &order, "管理员调整流程："+previous+" → "+status)
	})
	if err != nil {
		return nil, err
	}
	s.syncAppLicenses(&order)
	return &order, nil
}
