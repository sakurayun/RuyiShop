package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

func workshopRefundID(raw json.RawMessage) string {
	var id workshopID
	if json.Unmarshal(raw, &id) != nil {
		return ""
	}
	return string(id)
}

// parseWorkshopRefundCompletion 读取商家资金进度。资金状态 3 为成功、5 为无需退款，
// 与订单/售后状态码不同；只有最新进度中的资金全部处理完毕，才记录该事件的时间。
// 字段契约来自 B站商家端 assetDetail；没有可信完成时间时保留空值。
func parseWorkshopRefundCompletion(raw []byte, orderID string) (*time.Time, error) {
	var response struct {
		Code *int `json:"code"`
		Data *struct {
			OrderID workshopID `json:"orderId"`
			Process []struct {
				Time    json.RawMessage `json:"time"`
				Details []struct {
					Status *int `json:"refundStatus"`
				} `json:"refundMoneyDetailList"`
			} `json:"refundProcessList"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Code == nil || *response.Code != 0 || response.Data == nil {
		return nil, errors.New("B站退款资金进度不可用或响应格式变化")
	}
	if string(response.Data.OrderID) != orderID {
		return nil, errors.New("B站退款资金进度的订单号不匹配")
	}
	var latest *time.Time
	complete := false
	for _, event := range response.Data.Process {
		at := workshopPurchaseTime(event.Time)
		if at == nil {
			// 无法排序的事件可能是后续失败/处理中，不能退回较早的成功时间。
			return nil, nil
		}
		success, pending := false, false
		for _, detail := range event.Details {
			if detail.Status == nil || (*detail.Status != 3 && *detail.Status != 5) {
				pending = true
			} else if *detail.Status == 3 {
				success = true
			}
		}
		finished := success && !pending
		if latest == nil || at.After(*latest) {
			latest, complete = at, finished
		} else if at.Equal(*latest) {
			complete = complete && finished
		}
	}
	if !complete {
		return nil, nil
	}
	return latest, nil
}

func (c *workshopClient) refundCompletionTime(ctx context.Context, cookie, orderID, refundID string) (*time.Time, error) {
	if !workshopIDPattern.MatchString(refundID) {
		return nil, nil
	}
	raw, _, err := c.request(ctx, c.cookieClient(cookie, c.shopURL), c.shopURL, http.MethodPost,
		c.shopURL+"/mall-merchant-refund/refund/assetDetail", map[string]string{"afterSaleId": refundID})
	if err != nil {
		return nil, err
	}
	return parseWorkshopRefundCompletion(raw, orderID)
}

// recordRefundCompletion 只补齐真实资金完成时间；查询失败不影响原有的撤权处理。
func (s *BiliWorkshopService) recordRefundCompletion(ctx context.Context, r *model.BiliWorkshopRedemption, cookie, refundID string) bool {
	if r.RefundedAt != nil || !workshopIDPattern.MatchString(refundID) {
		return false
	}
	if err := s.db.WithContext(ctx).Model(&model.BiliWorkshopRedemption{}).Where("id = ?", r.ID).
		Update("external_refund_id", refundID).Error; err != nil {
		logger.L.Warn("workshop refund id save failed", "redemption", r.ID, "err", err)
		return false
	}
	qctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	at, err := s.client.refundCompletionTime(qctx, cookie, r.ExternalOrderID, refundID)
	if err != nil {
		logger.L.Warn("workshop refund completion check failed", "redemption", r.ID, "err", err)
		return false
	}
	if at == nil {
		return false
	}
	result := s.db.WithContext(ctx).Model(&model.BiliWorkshopRedemption{}).
		Where("id = ? AND refunded_at IS NULL", r.ID).Update("refunded_at", at)
	if result.Error != nil {
		logger.L.Warn("workshop refund completion save failed", "redemption", r.ID, "err", result.Error)
		return false
	}
	return result.RowsAffected > 0
}

// fillMissingRefundTimes 撤权后仍可能在等待退款到账；旧关单也限量、限频补查。
// 此流程只补时间，不再次关闭订单，也不改变管理员恢复的授权或撤权历史。
func (s *BiliWorkshopService) fillMissingRefundTimes(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	var rows []model.BiliWorkshopRedemption
	now := time.Now()
	err := s.db.WithContext(ctx).Where("revoked_at IS NOT NULL AND refunded_at IS NULL").
		Where("refund_checked_at IS NULL OR refund_checked_at < ?", now.Add(-workshopRefundRecheckEvery)).
		Order("refund_checked_at ASC NULLS FIRST, id ASC").Limit(limit).Find(&rows).Error
	if err != nil {
		return 0, err
	}
	updated := 0
	accounts := map[uint]*model.BiliWorkshopAccount{}
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return updated, err
		}
		if i > 0 {
			select {
			case <-ctx.Done():
				return updated, ctx.Err()
			case <-time.After(workshopRefundPace):
			}
		}
		r := &rows[i]
		s.markRefundChecked(ctx, r.ID, time.Now())
		acct, ok := accounts[r.AccountID]
		if !ok {
			acct, _ = s.AccountByID(r.AccountID)
			accounts[r.AccountID] = acct
		}
		if acct == nil || strings.TrimSpace(acct.Cookie) == "" {
			continue
		}
		// 重新读取当前售后单号，避免退款撤回重提后一直查询过期的售后单。
		qctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		verdict, err := s.client.refundVerdict(qctx, acct.Cookie, r)
		cancel()
		if err != nil {
			logger.L.Warn("workshop refund history check failed", "redemption", r.ID, "err", err)
			continue
		}
		if verdict.Refunded && s.recordRefundCompletion(ctx, r, acct.Cookie, verdict.RefundID) {
			updated++
		}
	}
	return updated, ctx.Err()
}
