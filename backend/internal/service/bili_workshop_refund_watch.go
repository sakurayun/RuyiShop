package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

// B站订单退款巡检。
//
// 兑换只在兑换那一刻检查「未退款」。买家先兑换、再去B站申请退款的话，商城订单和授权
// 会一直留着。这里定期回查仍在有效期内的兑换，一旦B站订单出现退款，就关闭对应的商城
// 订单——关单会走 syncAppLicenses 吊销应用授权与时长（见 OrderService.AdminSetStatus），
// 并在兑换记录上写明撤销时间与原因。
//
// 只在「明确查到退款」时撤销：接口报错、登录失效、字段缺失一律视为「查不清」，
// 下一轮再查，绝不因为查不到就撤销用户的授权。
//
// 误撤销（例如买家申请退款后又撤回）时，管理员把商城订单状态改回「已完成」即可恢复授权。

const (
	// workshopRefundWatchWindow 兑换后多久内持续巡检。B站售后通常在收货后十几天内，
	// 仲裁可能更久；再久的订单退款极少，停止巡检以免B站接口调用量无限增长。
	workshopRefundWatchWindow = 180 * 24 * time.Hour
	// workshopRefundRecheckEvery 同一笔兑换两次检查的最小间隔。
	workshopRefundRecheckEvery = 12 * time.Hour
	// workshopRefundBatch 每轮最多检查多少笔，余下的下一轮继续。
	workshopRefundBatch = 200
	// workshopRefundPace 两次B站请求之间的间隔，避免短时间内打太多请求被风控。
	workshopRefundPace = 500 * time.Millisecond
)

// workshopRefundVerdict 一次查询的结论。
type workshopRefundVerdict struct {
	Refunded bool
	// Known 为 false 表示这次没查清（字段缺失等），既不撤销也不算「已确认正常」。
	Known  bool
	Reason string
	// 顺带带回的B站买家（仅工坊订单接口有），用于补齐旧兑换记录。
	BuyerMid, BuyerName string
	PurchasedAt         *time.Time
	RefundID            string
}

// upOrderRefundVerdict 工坊订单接口：订单级或售后单任一退款状态非 0 即视为已退款。
// 仲裁单独不算——仲裁结果可能是驳回退款。
func upOrderRefundVerdict(o *workshopUpOrder) workshopRefundVerdict {
	if o.RefundStatus == nil && o.RefundDetail.RefundStatus == nil {
		return workshopRefundVerdict{}
	}
	top, detail := 0, 0
	if o.RefundStatus != nil {
		top = *o.RefundStatus
	}
	if o.RefundDetail.RefundStatus != nil {
		detail = *o.RefundDetail.RefundStatus
	}
	if top != 0 || detail != 0 {
		// 收回原因买家能在兑换记录里看到：只写结论，B站的状态码不写进去。
		return workshopRefundVerdict{Refunded: true, Known: true, Reason: "B站订单已退款"}
	}
	return workshopRefundVerdict{Known: true}
}

// shopOrderRefundVerdict 小店订单接口：只看兑换对应的那一行；同单其它商品退款不影响。
func shopOrderRefundVerdict(o *workshopOrder, itemID, skuID string) workshopRefundVerdict {
	for _, sku := range o.SKUs {
		if string(sku.ItemID) != itemID || string(sku.SkuID) != skuID {
			continue
		}
		if sku.RefundCode == nil {
			return workshopRefundVerdict{}
		}
		if *sku.RefundCode != 0 {
			status := strings.TrimSpace(sku.RefundStatus)
			return workshopRefundVerdict{Refunded: true, Known: true,
				Reason: fmt.Sprintf("B站订单已退款（小店 %s）", status)}
		}
		return workshopRefundVerdict{Known: true}
	}
	return workshopRefundVerdict{}
}

// refundVerdict 查询一笔兑换对应的B站订单退款状态。先查兑换时命中的那套接口，没查清再查另一套。
func (c *workshopClient) refundVerdict(ctx context.Context, cookie string, r *model.BiliWorkshopRedemption) (workshopRefundVerdict, error) {
	up := func() (workshopRefundVerdict, error) {
		o, err := c.upOrder(ctx, cookie, r.ExternalOrderID)
		if err != nil {
			return workshopRefundVerdict{}, err
		}
		v := upOrderRefundVerdict(o)
		v.BuyerMid, v.BuyerName = biliMid(o.Mid), strings.TrimSpace(o.NickName)
		v.PurchasedAt = workshopPurchaseTime(o.PayTime)
		v.RefundID = workshopRefundID(o.RefundDetail.RefundID)
		return v, nil
	}
	shop := func() (workshopRefundVerdict, error) {
		o, err := c.order(ctx, cookie, r.ExternalOrderID)
		if err != nil {
			return workshopRefundVerdict{}, err
		}
		v := shopOrderRefundVerdict(o, r.ItemID, r.ExternalSkuID)
		v.PurchasedAt = workshopPurchaseTime(o.PayTime)
		for _, sku := range o.SKUs {
			if string(sku.ItemID) == r.ItemID && string(sku.SkuID) == r.ExternalSkuID {
				v.RefundID = workshopRefundID(sku.RefundID)
				break
			}
		}
		return v, nil
	}
	first, second := up, shop
	if normalizeWorkshopSource(r.Source) == WorkshopSourceShop {
		first, second = shop, up
	}
	v, err := first()
	if err == nil && v.Known {
		return v, nil
	}
	v2, err2 := second()
	if err2 == nil && v2.Known {
		return v2, nil
	}
	if err == nil {
		err = err2
	}
	if err == nil {
		err = errors.New("B站订单未返回售后状态")
	}
	return workshopRefundVerdict{}, err
}

// WorkshopRefundSweepResult 一轮巡检的统计。
type WorkshopRefundSweepResult struct {
	Checked            int `json:"checked"`
	Revoked            int `json:"revoked"`
	Skipped            int `json:"skipped"` // 店铺未登录 / 查询失败，下一轮再查
	RefundTimesUpdated int `json:"refund_times_updated"`
}

// workshopRefundCandidates 仍需巡检的兑换：商城订单未关闭、在巡检窗口内、到了复查时间，
// 并且仍在有效期内——订单没有应用授权（实物等），或至少有一条未吊销、未到期的授权。
func (s *BiliWorkshopService) workshopRefundCandidates(ctx context.Context, now time.Time, limit int) ([]model.BiliWorkshopRedemption, error) {
	rows := []model.BiliWorkshopRedemption{}
	err := s.db.WithContext(ctx).Table("bili_workshop_redemptions r").
		Joins("JOIN orders o ON o.id = r.order_id").
		Where("r.revoked_at IS NULL AND o.status <> ?", model.OrderStatusClosed).
		Where("r.created_at > ?", now.Add(-workshopRefundWatchWindow)).
		Where("(r.refund_checked_at IS NULL OR r.refund_checked_at < ?)", now.Add(-workshopRefundRecheckEvery)).
		Where(`(NOT EXISTS (SELECT 1 FROM product_app_entitlement_grants g WHERE g.order_id = r.order_id)
			OR EXISTS (SELECT 1 FROM product_app_entitlement_grants g WHERE g.order_id = r.order_id
				AND g.revoked_at IS NULL
				AND (g.permanent OR g.effective_at + g.seconds * INTERVAL '1 second' > ?)))`, now).
		Select("r.*").
		Order("r.refund_checked_at ASC NULLS FIRST, r.id ASC").
		Limit(limit).
		Find(&rows).Error
	return rows, err
}

// SweepRefunds 跑一轮退款巡检。
func (s *BiliWorkshopService) SweepRefunds(ctx context.Context) (*WorkshopRefundSweepResult, error) {
	now := time.Now()
	rows, err := s.workshopRefundCandidates(ctx, now, workshopRefundBatch)
	if err != nil {
		return nil, err
	}
	res := &WorkshopRefundSweepResult{}
	accounts := map[uint]*model.BiliWorkshopAccount{}
	for i := range rows {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		r := &rows[i]
		acct, ok := accounts[r.AccountID]
		if !ok {
			acct, _ = s.AccountByID(r.AccountID)
			accounts[r.AccountID] = acct
		}
		if acct == nil || acct.ID == 0 || acct.Cookie == "" {
			// 店铺已删除或未登录：查不了，推迟到下一轮，不撤销。
			s.markRefundChecked(ctx, r.ID, now)
			res.Skipped++
			continue
		}
		if i > 0 {
			select {
			case <-ctx.Done():
				return res, ctx.Err()
			case <-time.After(workshopRefundPace):
			}
		}
		qctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		verdict, err := s.client.refundVerdict(qctx, acct.Cookie, r)
		cancel()
		if err != nil {
			logger.L.Warn("workshop refund check failed", "redemption", r.ID, "order", r.ExternalOrderID, "err", err)
			s.markRefundChecked(ctx, r.ID, now)
			res.Skipped++
			continue
		}
		res.Checked++
		s.recordBuyer(ctx, r, verdict.BuyerMid, verdict.BuyerName)
		// 旧兑换只补空值，退款巡检不能改写已经记录的实际购买时间。
		if r.PurchasedAt == nil && verdict.PurchasedAt != nil {
			if err := s.db.WithContext(ctx).Model(&model.BiliWorkshopRedemption{}).
				Where("id = ? AND purchased_at IS NULL", r.ID).Update("purchased_at", verdict.PurchasedAt).Error; err != nil {
				logger.L.Warn("workshop purchase time backfill failed", "redemption", r.ID, "err", err)
			}
		}
		if !verdict.Refunded {
			s.markRefundChecked(ctx, r.ID, now)
			continue
		}
		if err := s.revokeRedemption(ctx, r, verdict.Reason, now); err != nil {
			logger.L.Error("workshop refund revoke failed", "redemption", r.ID, "order", r.ExternalOrderID, "err", err)
			continue
		}
		res.Revoked++
		if s.recordRefundCompletion(ctx, r, acct.Cookie, verdict.RefundID) {
			res.RefundTimesUpdated++
		}
		logger.L.Info("workshop redemption revoked after refund", "redemption", r.ID, "order", r.ExternalOrderID, "mall_order", r.OrderID, "reason", verdict.Reason)
	}
	// 撤权订单不再进入上面的资格巡检，但资金可能之后才退完；单独补齐实际完成时间。
	updated, err := s.fillMissingRefundTimes(ctx, 50)
	res.RefundTimesUpdated += updated
	if err != nil {
		return res, err
	}
	// 兑换记录展示用的买家头像：每轮补一小批。
	s.fillMissingBuyerFaces(ctx, workshopBuyerFaceBatch)
	return res, nil
}

func (s *BiliWorkshopService) markRefundChecked(ctx context.Context, id uint, at time.Time) {
	_ = s.db.WithContext(ctx).Model(&model.BiliWorkshopRedemption{}).Where("id = ?", id).
		Update("refund_checked_at", at).Error
}

// revokeRedemption 关闭商城订单（吊销授权）并在兑换记录上留痕。
func (s *BiliWorkshopService) revokeRedemption(ctx context.Context, r *model.BiliWorkshopRedemption, reason string, now time.Time) error {
	var order model.Order
	if err := s.db.WithContext(ctx).Select("id", "code", "status").First(&order, r.OrderID).Error; err != nil {
		return err
	}
	if order.Status != model.OrderStatusClosed {
		if _, err := s.orders.AdminSetStatus(ctx, order.Code, model.OrderStatusClosed); err != nil {
			return err
		}
	}
	return s.db.WithContext(ctx).Model(&model.BiliWorkshopRedemption{}).Where("id = ?", r.ID).
		Updates(map[string]any{
			"refund_checked_at": now,
			"revoked_at":        now,
			"revoke_reason":     truncateRunes(reason, 200),
		}).Error
}

// StartRefundWatcher 后台定时巡检：启动 2 分钟后跑第一轮，之后每 interval 一轮。
// 每轮只处理到期该复查的兑换，所以 interval 可以比复查间隔短，积压会分几轮消化。
func (s *BiliWorkshopService) StartRefundWatcher(ctx context.Context, interval time.Duration) {
	go func() {
		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			res, err := s.SweepRefunds(ctx)
			switch {
			case err != nil && ctx.Err() == nil:
				logger.L.Error("workshop refund sweep", "err", err)
			case res != nil && (res.Revoked > 0 || res.Skipped > 0 || res.RefundTimesUpdated > 0):
				logger.L.Info("workshop refund sweep", "checked", res.Checked, "revoked", res.Revoked, "skipped", res.Skipped, "refund_times_updated", res.RefundTimesUpdated)
			}
			timer.Reset(interval)
		}
	}()
}
