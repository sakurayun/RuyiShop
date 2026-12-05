package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// 订单服务（即时扣款版）：
//
//   POST /mall/orders 一步到位：
//     1) 价格计算（pricing.Preview，已经做过校验/violations）
//     2) CurrencyService.Apply(spend) 扣余额；幂等键 (order, spend)
//     3) Order.status = completed
//
// 没有报价 / 冻结 / 履约 / 验收 / 退款流程。

var (
	ErrOrderNotFound     = errors.New("订单不存在")
	ErrOrderInvalid      = errors.New("下单失败：存在不通过项")
	ErrStockInsufficient = errors.New("库存不足")
	ErrOrderForbidden    = errors.New("无权访问")
)

type OrderService struct {
	db        *gorm.DB
	pricing   *PricingService
	currency  *CurrencyService
	forms     *OrderFormService // 可选；用于把 SKU/增项的表单展开为 OrderFormEntry
	addresses *UserAddressService
}

func NewMallOrder(db *gorm.DB, pricing *PricingService, currency *CurrencyService) *OrderService {
	return &OrderService{db: db, pricing: pricing, currency: currency}
}

// AttachOrderForms 注入 OrderFormService（避免循环依赖；router.BuildDeps 中调用）。
func (s *OrderService) AttachOrderForms(f *OrderFormService) {
	s.forms = f
}

// AttachAddresses 注入 UserAddressService，用于下单时校验/写入收货地址快照。
func (s *OrderService) AttachAddresses(a *UserAddressService) {
	s.addresses = a
}

// === 创建订单 ===

type CreateOrderInput struct {
	SkuCode          string   `json:"sku_code"`
	Qty              int      `json:"qty"`
	AddonOptionCodes []string `json:"addon_option_codes"`
	CurrencyCode     string   `json:"currency_code"`
	PayChannel       string   `json:"pay_channel"`
	Note             string   `json:"note"`
	AddressID        uint     `json:"address_id"` // 实体商品必填
	// claimOnce 免费领取：加锁后发现这个规格已经有了就不再建单（返回 *alreadyOwned）。
	claimOnce bool
}

// BatchOrderInput 购物车一次性下单：把多 SKU 合并到一个订单。
// 所有项必须使用同一币种（CurrencyCode）；如有实体商品需提供 AddressID。
type BatchOrderInput struct {
	Items        []BatchOrderItem `json:"items"`
	CurrencyCode string           `json:"currency_code"`
	PayChannel   string           `json:"pay_channel"`
	AddressID    uint             `json:"address_id"`
	Note         string           `json:"note"`
	// online 仅聚合支付服务内部设置，外部请求不能跳过付款建已支付订单。
	online bool
}

type BatchOrderItem struct {
	SkuCode          string   `json:"sku_code"`
	Qty              int      `json:"qty"`
	AddonOptionCodes []string `json:"addon_option_codes"`
}

// CreateBatch 一次性下多 SKU 单订单。每个 item 仍走 PricingService 校验，
// 共享 currency 与 address；订单 product_id 取首个 item 的 product；
// 状态规则：含实体 → in_progress；全虚拟 → completed；含必填表单 → pending_form。
func (s *OrderService) CreateBatch(ctx context.Context, buyerUserID uint, in BatchOrderInput) (*model.Order, []*PreviewResult, error) {
	if buyerUserID == 0 {
		return nil, nil, errors.New("需要登录")
	}
	if len(in.Items) == 0 {
		return nil, nil, errors.New("没有任何商品")
	}

	// 1. 逐项 preview（同步校验/计价）
	previews := make([]*PreviewResult, 0, len(in.Items))
	for _, it := range in.Items {
		pv, err := s.pricing.Preview(PreviewInput{
			SkuCode: it.SkuCode, Qty: it.Qty,
			AddonOptionCodes: it.AddonOptionCodes,
			CurrencyCode:     in.CurrencyCode,
		})
		if err != nil {
			return nil, previews, err
		}
		if !pv.Valid || pv.resolved == nil {
			return nil, append(previews, pv), ErrOrderInvalid
		}
		previews = append(previews, pv)
	}

	channel, err := NormalizePayChannel(in.PayChannel)
	if err != nil {
		return nil, previews, err
	}
	if in.online {
		channel = model.PayChannelOnline
	}

	merchantID := previews[0].resolved.Product.MerchantID
	for _, pv := range previews {
		if pv.resolved == nil || pv.resolved.Product.MerchantID != merchantID {
			return nil, previews, errors.New("不能跨店铺合并结算")
		}
	}

	// 免费订单不依赖商家支付服务；以含全部增项的服务端最终计价为准。
	totalDec := decimal.Zero
	for _, pv := range previews {
		totalDec = totalDec.Add(pv.resolved.LineTotal)
	}
	if !totalDec.IsZero() {
		if err := assertMerchantPaymentReady(s.db, merchantID, false); err != nil {
			return nil, previews, err
		}
	} else if !in.online {
		// 零元领取直接完成，避免生成无需付款却等待线下支付的订单。
		channel = model.PayChannelWallet
	}

	// 2. 汇总：第一项决定 currency / merchant / 主 product
	first := previews[0].resolved
	dp := int32(first.Currency.DecimalPlaces)

	// 是否含实体商品
	hasPhysical := false
	for _, pv := range previews {
		if pv.resolved.Product.ProductType == model.ProductTypePhysical {
			hasPhysical = true
			break
		}
	}

	itemPhrases := make([]string, len(previews))
	if channel == model.PayChannelOffline {
		for i, pv := range previews {
			phrase, aerr := AssertOfflineReady(s.db, pv.resolved.Sku, pv.resolved.Product.MerchantID, pv.resolved.Currency.ID)
			if aerr != nil {
				return nil, previews, aerr
			}
			itemPhrases[i] = phrase
		}
	}

	var addrSnapshot *model.UserAddress
	if hasPhysical {
		if in.AddressID == 0 {
			return nil, previews, errors.New("收货地址不能为空")
		}
		if s.addresses == nil {
			return nil, previews, errors.New("地址服务未配置")
		}
		ua, err := s.addresses.Get(buyerUserID, in.AddressID)
		if err != nil {
			return nil, previews, err
		}
		addrSnapshot = ua
	}

	// 累加金额
	subtotalDec := decimal.Zero
	addonDec := decimal.Zero
	for idx, pv := range previews {
		r := pv.resolved
		subtotalDec = subtotalDec.Add(r.BasePrice.Mul(decFromInt(in.Items[idx].Qty)).Round(dp))
		addonDec = addonDec.Add(r.UnitAddon.Mul(decFromInt(in.Items[idx].Qty)).Round(dp))
	}

	code, err := newOrderCode()
	if err != nil {
		return nil, previews, err
	}
	now := time.Now()

	isOffline := channel == model.PayChannelOffline || in.online
	initialStatus := model.OrderStatusCompleted
	var closedAt *time.Time = &now
	var paidAt *time.Time = &now
	if isOffline {
		initialStatus = model.OrderStatusPendingPay
		closedAt = nil
		paidAt = nil
	} else if hasPhysical {
		initialStatus = model.OrderStatusInProgress
		closedAt = nil
	}

	order := &model.Order{
		Code:                  code,
		MerchantID:            first.Product.MerchantID,
		ProductID:             first.Product.ID,
		BuyerUserID:           buyerUserID,
		CurrencyID:            first.Currency.ID,
		CurrencyCode:          first.Currency.Code,
		PayChannel:            channel,
		OfflinePhraseSnapshot: joinPhraseSnapshots(itemPhrases),
		Subtotal:              subtotalDec.String(),
		AddonAmount:           addonDec.String(),
		TotalAmount:           totalDec.String(),
		Status:                initialStatus,
		Note:                  in.Note,
		PlacedAt:              now,
		PaidAt:                paidAt,
		ClosedAt:              closedAt,
	}

	// 每人限购：同一商品的各行合计。
	limitQty := map[uint]int{}
	limitProducts := map[uint]*model.Product{}
	for idx, pv := range previews {
		if p := &pv.resolved.Product; p.PerUserLimit > 0 {
			limitQty[p.ID] += in.Items[idx].Qty
			limitProducts[p.ID] = p
		}
	}

	totalRequiredForms := 0
	// 写订单与扣款在同一个事务里（NV-33）：余额不足、请求中断都整体回滚，不会留下「看似已付款」的订单。
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if !totalDec.IsZero() {
			if err := assertMerchantPaymentReady(tx, merchantID, true); err != nil {
				return err
			}
		}
		if len(limitProducts) > 0 {
			if err := lockBuyer(tx, buyerUserID); err != nil {
				return err
			}
			for id, p := range limitProducts {
				if err := assertPurchaseLimit(tx, buyerUserID, p, limitQty[id]); err != nil {
					return err
				}
			}
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		if hasPhysical && addrSnapshot != nil {
			oa := &model.OrderAddress{
				OrderID:         order.ID,
				OrderCode:       order.Code,
				RecipientName:   addrSnapshot.RecipientName,
				Phone:           addrSnapshot.Phone,
				Province:        addrSnapshot.Province,
				City:            addrSnapshot.City,
				District:        addrSnapshot.District,
				Street:          addrSnapshot.Street,
				Detail:          addrSnapshot.Detail,
				SourceAddressID: addrSnapshot.ID,
			}
			if err := tx.Create(oa).Error; err != nil {
				return err
			}
		}

		for idx, pv := range previews {
			r := pv.resolved
			qty := in.Items[idx].Qty
			specText := BuildSpecText(s.db, r.SkuOpts)
			item := &model.OrderItem{
				OrderID:               order.ID,
				SkuID:                 r.Sku.ID,
				SkuCode:               r.Sku.Code,
				ProductName:           r.Product.Name,
				SkuSpecText:           specText,
				Qty:                   qty,
				UnitBasePrice:         r.BasePrice.Round(dp).String(),
				UnitAddonAmount:       r.UnitAddon.String(),
				UnitPriceFinal:        r.UnitFinal.String(),
				LineTotal:             r.LineTotal.String(),
				OfflinePhraseSnapshot: itemPhrases[idx],
			}
			if err := stampOrderItemPluginLicense(tx, item); err != nil {
				return err
			}
			if err := reserveSkuStock(tx, r.Sku.ID, qty); err != nil {
				return err
			}
			if err := tx.Create(item).Error; err != nil {
				return err
			}
			addonOptionIDs := make([]uint, 0, len(r.Picks))
			addonLabels := make(map[uint]string, len(r.Picks))
			for _, p := range r.Picks {
				rate := ""
				if p.Option.PriceDeltaMode == model.AddonDeltaMultiplier {
					rate = p.Option.PriceDeltaRate
				}
				row := &model.OrderItemAddon{
					OrderItemID:       item.ID,
					AddonID:           p.Addon.ID,
					AddonOptionID:     p.Option.ID,
					AddonName:         p.Addon.Name,
					OptionLabel:       p.Option.Label,
					DeltaMode:         p.Option.PriceDeltaMode,
					DeltaAmount:       p.DeltaAmount.String(),
					DeltaRateSnapshot: rate,
				}
				if err := tx.Create(row).Error; err != nil {
					return err
				}
				addonOptionIDs = append(addonOptionIDs, p.Option.ID)
				addonLabels[p.Option.ID] = fmt.Sprintf("%s · %s", p.Addon.Name, p.Option.Label)
			}
			// 展开交付表单
			if s.forms != nil {
				required, ferr := s.forms.Materialize(ctx, tx, MaterializeInput{
					OrderID:           order.ID,
					OrderCode:         order.Code,
					OrderItemID:       item.ID,
					Quantity:          item.Qty,
					SkuID:             r.Sku.ID,
					SkuLabel:          fmt.Sprintf("%s（%s）", r.Sku.Code, specText),
					AddonOptionIDs:    addonOptionIDs,
					AddonOptionLabels: addonLabels,
				})
				if ferr != nil {
					return ferr
				}
				totalRequiredForms += required
			}
		}

		if s.forms != nil {
			if _, ferr := s.forms.FinalizeSubmission(ctx, tx, order.ID, order.Code); ferr != nil {
				return ferr
			}
			if totalRequiredForms > 0 && !isOffline {
				updates := map[string]any{
					"status":    model.OrderStatusPendingForm,
					"closed_at": nil,
				}
				if err := tx.Model(&model.Order{}).Where("id = ?", order.ID).
					Updates(updates).Error; err != nil {
					return err
				}
				order.Status = model.OrderStatusPendingForm
				order.ClosedAt = nil
			}
		}
		// 一次性扣款（线下交易不扣钱包）：余额行 FOR UPDATE，失败整单回滚。
		if !isOffline && !totalDec.IsZero() {
			if _, err := s.currency.ApplyTx(tx, ApplyOpts{
				UserID:     buyerUserID,
				CurrencyID: first.Currency.ID,
				Kind:       model.LedgerKindSpend,
				Change:     totalDec.Neg(),
				RefType:    "order",
				RefID:      order.Code,
				Memo:       "购买订单 " + order.Code,
				Operator:   buyerUserID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, previews, err
	}

	if !in.online && totalRequiredForms > 0 && s.forms != nil {
		s.forms.NotifyFormRequired(ctx, order, totalRequiredForms)
	}
	if !in.online {
		s.syncAppLicenses(order)
	}
	return order, previews, nil
}

func (s *OrderService) Create(ctx context.Context, buyerUserID uint, in CreateOrderInput) (*model.Order, *PreviewResult, error) {
	if buyerUserID == 0 {
		return nil, nil, errors.New("需要登录")
	}
	pv, err := s.pricing.Preview(PreviewInput{
		SkuCode: in.SkuCode, Qty: in.Qty,
		AddonOptionCodes: in.AddonOptionCodes,
		CurrencyCode:     in.CurrencyCode,
	})
	if err != nil {
		return nil, nil, err
	}
	if !pv.Valid || pv.resolved == nil {
		return nil, pv, ErrOrderInvalid
	}
	return s.createResolved(ctx, buyerUserID, in, pv, false)
}

// createResolved 工坊订单复用库存、许可快照与表单，通知在外层事务提交后发送。
func (s *OrderService) createResolved(ctx context.Context, buyerUserID uint, in CreateOrderInput, pv *PreviewResult, workshop bool) (*model.Order, *PreviewResult, error) {
	r := pv.resolved

	channel, err := NormalizePayChannel(in.PayChannel)
	if err != nil {
		return nil, nil, err
	}
	itemPhrase := ""
	if channel == model.PayChannelOffline {
		itemPhrase, err = AssertOfflineReady(s.db, r.Sku, r.Product.MerchantID, r.Currency.ID)
		if err != nil {
			return nil, nil, err
		}
	}

	code, err := newOrderCode()
	if err != nil {
		return nil, nil, err
	}

	now := time.Now()
	specText := BuildSpecText(s.db, r.SkuOpts)
	dp := int32(r.Currency.DecimalPlaces)
	totalDec := r.LineTotal // 已经 round 过

	// 虚拟商品：下单即完成；实体商品：下单进入 in_progress（待发货）。
	// 但若有交付表单需要填写，则统一进入 pending_form，先让用户填表。
	isPhysical := r.Product.ProductType == model.ProductTypePhysical
	isOffline := channel == model.PayChannelOffline
	initialStatus := model.OrderStatusCompleted
	var closedAt *time.Time = &now
	var paidAt *time.Time = &now
	if isOffline {
		initialStatus = model.OrderStatusPendingPay
		closedAt = nil
		paidAt = nil
	} else if isPhysical {
		initialStatus = model.OrderStatusInProgress
		closedAt = nil
	}

	// 校验收货地址：实体商品必须给定 address_id；虚拟商品忽略。
	var addrSnapshot *model.UserAddress
	if isPhysical {
		if in.AddressID == 0 {
			return nil, nil, errors.New("收货地址不能为空")
		}
		if s.addresses == nil {
			return nil, nil, errors.New("地址服务未配置")
		}
		ua, err := s.addresses.Get(buyerUserID, in.AddressID)
		if err != nil {
			return nil, nil, err
		}
		addrSnapshot = ua
	}

	order := &model.Order{
		Code:                  code,
		MerchantID:            r.Product.MerchantID,
		ProductID:             r.Product.ID,
		BuyerUserID:           buyerUserID,
		CurrencyID:            r.Currency.ID,
		CurrencyCode:          r.Currency.Code,
		PayChannel:            channel,
		OfflinePhraseSnapshot: itemPhrase,
		Subtotal:              r.BasePrice.Mul(decFromInt(in.Qty)).Round(dp).String(),
		AddonAmount:           r.UnitAddon.Mul(decFromInt(in.Qty)).Round(dp).String(),
		TotalAmount:           totalDec.String(),
		Status:                initialStatus,
		Note:                  in.Note,
		PlacedAt:              now,
		PaidAt:                paidAt,
		ClosedAt:              closedAt,
	}

	if workshop {
		order.Source = "bili_workshop"
	}
	var formRequiredCount int
	// 写订单与扣款在同一个事务里（NV-33）：余额不足、请求中断都整体回滚，不会留下「看似已付款」的订单。
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 每人限购与免费领取去重：先按用户加锁再数，同一个人并发下单不会一起越过。工坊兑换不受限购约束。
		limited := !workshop && r.Product.PerUserLimit > 0
		if limited || in.claimOnce {
			if err := lockBuyer(tx, buyerUserID); err != nil {
				return err
			}
		}
		if in.claimOnce {
			prev, err := ownedSkuOrder(tx, buyerUserID, r.Sku.ID)
			if err != nil {
				return err
			}
			if prev != nil {
				return &alreadyOwned{order: prev}
			}
		}
		if limited {
			if err := assertPurchaseLimit(tx, buyerUserID, &r.Product, in.Qty); err != nil {
				return err
			}
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		if isPhysical && addrSnapshot != nil {
			oa := &model.OrderAddress{
				OrderID:         order.ID,
				OrderCode:       order.Code,
				RecipientName:   addrSnapshot.RecipientName,
				Phone:           addrSnapshot.Phone,
				Province:        addrSnapshot.Province,
				City:            addrSnapshot.City,
				District:        addrSnapshot.District,
				Street:          addrSnapshot.Street,
				Detail:          addrSnapshot.Detail,
				SourceAddressID: addrSnapshot.ID,
			}
			if err := tx.Create(oa).Error; err != nil {
				return err
			}
		}
		item := &model.OrderItem{
			OrderID:               order.ID,
			SkuID:                 r.Sku.ID,
			SkuCode:               r.Sku.Code,
			ProductName:           r.Product.Name,
			SkuSpecText:           specText,
			Qty:                   in.Qty,
			UnitBasePrice:         r.BasePrice.Round(dp).String(),
			UnitAddonAmount:       r.UnitAddon.String(),
			UnitPriceFinal:        r.UnitFinal.String(),
			LineTotal:             r.LineTotal.String(),
			OfflinePhraseSnapshot: itemPhrase,
		}
		if err := stampOrderItemPluginLicense(tx, item); err != nil {
			return err
		}
		// 工坊兑换直接核销总库存：兑换即成交，不存在待支付释放，
		// 占 stock_reserved 会让后台看到的 stock_total 永远不动。
		if workshop {
			if err := consumeSkuStock(tx, r.Sku.ID, in.Qty); err != nil {
				return err
			}
		} else if err := reserveSkuStock(tx, r.Sku.ID, in.Qty); err != nil {
			return err
		}
		if err := tx.Create(item).Error; err != nil {
			return err
		}
		addonOptionIDs := make([]uint, 0, len(r.Picks))
		addonLabels := make(map[uint]string, len(r.Picks))
		for _, p := range r.Picks {
			rate := ""
			if p.Option.PriceDeltaMode == model.AddonDeltaMultiplier {
				rate = p.Option.PriceDeltaRate
			}
			row := &model.OrderItemAddon{
				OrderItemID:       item.ID,
				AddonID:           p.Addon.ID,
				AddonOptionID:     p.Option.ID,
				AddonName:         p.Addon.Name,
				OptionLabel:       p.Option.Label,
				DeltaMode:         p.Option.PriceDeltaMode,
				DeltaAmount:       p.DeltaAmount.String(),
				DeltaRateSnapshot: rate,
			}
			if err := tx.Create(row).Error; err != nil {
				return err
			}
			addonOptionIDs = append(addonOptionIDs, p.Option.ID)
			addonLabels[p.Option.ID] = fmt.Sprintf("%s · %s", p.Addon.Name, p.Option.Label)
		}

		// 展开交付表单（仅当注入了 forms 服务）
		if s.forms != nil {
			required, ferr := s.forms.Materialize(ctx, tx, MaterializeInput{
				OrderID:           order.ID,
				OrderCode:         order.Code,
				OrderItemID:       item.ID,
				Quantity:          item.Qty,
				SkuID:             r.Sku.ID,
				SkuLabel:          fmt.Sprintf("%s（%s）", r.Sku.Code, specText),
				AddonOptionIDs:    addonOptionIDs,
				AddonOptionLabels: addonLabels,
			})
			if ferr != nil {
				return ferr
			}
			formRequiredCount = required
			if _, ferr := s.forms.FinalizeSubmission(ctx, tx, order.ID, order.Code); ferr != nil {
				return ferr
			}
			// 有未填必填表 → 推订单状态到 pending_form（覆盖前面计算的 initialStatus）
			if required > 0 && !isOffline {
				updates := map[string]any{
					"status":    model.OrderStatusPendingForm,
					"closed_at": nil,
				}
				if err := tx.Model(&model.Order{}).Where("id = ?", order.ID).
					Updates(updates).Error; err != nil {
					return err
				}
				order.Status = model.OrderStatusPendingForm
				order.ClosedAt = nil
			}
		}
		// 扣减余额（幂等键 = (order, spend)）：与订单同一事务，余额不足时整单回滚（不再先建单后补偿关单）。
		if !workshop && !isOffline && !totalDec.IsZero() {
			if _, err := s.currency.ApplyTx(tx, ApplyOpts{
				UserID:     buyerUserID,
				CurrencyID: r.Currency.ID,
				Kind:       model.LedgerKindSpend,
				Change:     totalDec.Neg(),
				RefType:    "order",
				RefID:      order.Code,
				Memo:       "购买订单 " + order.Code,
				Operator:   buyerUserID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, pv, err
	}

	// 通知用户去填表（best-effort）
	if !workshop && formRequiredCount > 0 && s.forms != nil {
		s.forms.NotifyFormRequired(ctx, order, formRequiredCount)
	}

	if !workshop && isPhysical && addrSnapshot != nil && s.addresses != nil {
		s.addresses.MarkUsed(addrSnapshot.ID)
	}

	if !workshop {
		s.syncAppLicenses(order)
	}
	return order, pv, nil
}

// === 列表 / 详情 ===

type OrderListInput struct {
	BuyerUserID         uint
	MerchantID          uint
	MerchantIDs         []uint
	RestrictMerchantIDs bool
	Status              string
	ProductType         string // virtual / physical / "" (all)
	ShipmentStatus      string // pending / dispatched / in_transit / delivering / delivered / exception / "none" / ""
	// 运营筛选（见 mall_order_ops.go）：Channel 来源 purchase / free_claim / redeem / gift。
	Channel string
	// Keyword 订单号 / 买家用户名或昵称 / 商品名（后台搜索、MCP order_list 的 q）。
	Keyword    string
	Page, Size int
}

// OrderListRow 列表附带 product_type + shipment 摘要 + 买家概要。
type OrderListRow struct {
	model.Order
	ProductType    string  `json:"product_type"`
	ShipmentStatus *string `json:"shipment_status,omitempty"`
	CarrierName    *string `json:"carrier_name,omitempty"`
	CarrierCode    *string `json:"carrier_code,omitempty"`
	TrackingNumber *string `json:"tracking_number,omitempty"`
	// 物流最新轨迹（来自 order_shipments.last_event_*）
	LastEventText *string    `json:"last_event_text,omitempty"`
	LastEventTime *time.Time `json:"last_event_time,omitempty"`
	// 是否已关联收货地址（OrderAddress 一对一）；前端用来提示"补录地址"。
	HasAddress bool `json:"has_address"`
	// 收货信息摘要：列表用，不含 source_address_id 等内部字段；
	// 详情页拿全字段走 GetByCode。HasAddress=false 时这几项为空。
	ShipRecipient string `json:"ship_recipient,omitempty"`
	ShipPhone     string `json:"ship_phone,omitempty"`
	ShipRegion    string `json:"ship_region,omitempty"` // 省市区合并字符串，详情才拆开
	ShipDetail    string `json:"ship_detail,omitempty"`
	// 买家概要：管理后台列表展示用
	BuyerUsername   string `json:"buyer_username,omitempty"`
	BuyerNickname   string `json:"buyer_nickname,omitempty"`
	BuyerAvatar     string `json:"buyer_avatar,omitempty"`
	BuyerBiliUID    string `json:"buyer_bili_uid,omitempty"`
	MerchantCode    string `json:"merchant_code,omitempty"`
	MerchantName    string `json:"merchant_name,omitempty"`
	MerchantLogoURL string `json:"merchant_logo_url,omitempty"`
	// 商品概要：列表直接看出买了什么。名称 / 规格取第一条订单项的下单快照，
	// 封面取订单主商品的当前封面；多条订单项（批量礼物订单）用 ItemLines 提示「等 N 件」。
	ItemName     string `json:"item_name,omitempty"`
	ItemSpec     string `json:"item_spec,omitempty"`
	ItemLines    int    `json:"item_lines"`
	ItemQty      int    `json:"item_qty"`
	ItemCoverURL string `json:"item_cover_url,omitempty"`
	// 运营信息（只有管理后台列表补，见 AttachOps）：订单来源、B站兑换单号、应用授权。
	Channel          string `json:"channel,omitempty"`
	RedeemExternalID string `json:"redeem_external_id,omitempty"`
	RedeemRevoked    bool   `json:"redeem_revoked,omitempty"`
	AppGrant         string `json:"app_grant,omitempty"` // active / suspended / revoked
}

// OrderBuyer 订单买家概要（管理后台订单详情展示用）。
type OrderBuyer struct {
	ID       uint   `json:"id"`
	Username string `json:"username,omitempty"`
	Nickname string `json:"nickname,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
	BiliUID  string `json:"bili_uid,omitempty"`
}

// BuyerSummary 订单买家概要；用户不存在时返回 nil。
func (s *OrderService) BuyerSummary(userID uint) (*OrderBuyer, error) {
	var b OrderBuyer
	err := s.db.Table("users").
		Select("id, username, nickname, avatar, bili_uid").
		Where("id = ?", userID).
		Limit(1).Scan(&b).Error
	if err != nil || b.ID == 0 {
		return nil, err
	}
	return &b, nil
}

// attachItemSummary 给列表行补上商品概要（一次查询取本页所有订单项）。
func (s *OrderService) attachItemSummary(rows []OrderListRow) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	var items []model.OrderItem
	if err := s.db.Select("id, order_id, product_name, sku_spec_text, qty").
		Where("order_id IN ?", ids).Order("id ASC").Find(&items).Error; err != nil {
		return err
	}
	byOrder := make(map[uint][]model.OrderItem, len(rows))
	for _, it := range items {
		byOrder[it.OrderID] = append(byOrder[it.OrderID], it)
	}
	for i := range rows {
		list := byOrder[rows[i].ID]
		if len(list) == 0 {
			continue
		}
		rows[i].ItemName = list[0].ProductName
		rows[i].ItemSpec = list[0].SkuSpecText
		rows[i].ItemLines = len(list)
		for _, it := range list {
			rows[i].ItemQty += it.Qty
		}
	}
	return nil
}

func (s *OrderService) List(in OrderListInput) ([]model.Order, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Model(&model.Order{})
	if in.BuyerUserID > 0 {
		q = q.Where("buyer_user_id = ?", in.BuyerUserID)
	}
	if in.MerchantID > 0 {
		q = q.Where("merchant_id = ?", in.MerchantID)
	} else if in.RestrictMerchantIDs {
		if len(in.MerchantIDs) == 0 {
			return []model.Order{}, 0, nil
		}
		q = q.Where("merchant_id IN ?", in.MerchantIDs)
	}
	if in.Status != "" {
		q = q.Where("status = ?", in.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.Order
	err := q.Order("id desc").
		Offset((in.Page - 1) * in.Size).Limit(in.Size).Find(&rows).Error
	return rows, total, err
}

// ListEnriched 在 Order 行上附带 product_type + shipment 摘要，并支持类型/物流状态过滤。
// ScopeListInput 把当前管理员的商家访问范围合并进订单列表过滤条件。
func (s *OrderService) ScopeListInput(userID uint, action string, in OrderListInput) (OrderListInput, error) {
	scope, err := MerchantScopeForUser(s.db, userID, action)
	if err != nil {
		return in, err
	}
	if scope.Super {
		return in, nil
	}
	if in.MerchantID > 0 {
		ok, err := CanAccessMerchant(s.db, userID, in.MerchantID, action)
		if err != nil {
			return in, err
		}
		if !ok {
			in.RestrictMerchantIDs = true
			in.MerchantIDs = nil
			in.MerchantID = 0
		}
		return in, nil
	}
	in.RestrictMerchantIDs = true
	in.MerchantIDs = scope.MerchantIDs
	return in, nil
}

// MerchantScope 返回订单后台调用方可复用的商家范围。
func (s *OrderService) MerchantScope(userID uint, action string) (MerchantScope, error) {
	return MerchantScopeForUser(s.db, userID, action)
}

// CanAccessOrderCode 校验用户是否能访问订单所属商家。
func (s *OrderService) CanAccessOrderCode(ctx context.Context, userID uint, code string, action string) error {
	var order model.Order
	if err := s.db.WithContext(ctx).Where("code = ?", code).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrOrderNotFound
		}
		return err
	}
	ok, err := CanAccessMerchant(s.db.WithContext(ctx), userID, order.MerchantID, action)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOrderForbidden
	}
	return nil
}

// CanAccessMerchantID 校验用户是否能访问指定商家。
func (s *OrderService) CanAccessMerchantID(ctx context.Context, userID uint, merchantID uint, action string) error {
	ok, err := CanAccessMerchant(s.db.WithContext(ctx), userID, merchantID, action)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOrderForbidden
	}
	return nil
}

func (s *OrderService) ListEnriched(in OrderListInput) ([]OrderListRow, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Table("orders AS o").
		Joins("LEFT JOIN products AS p ON p.id = o.product_id").
		Joins("LEFT JOIN order_shipments AS s ON s.order_id = o.id").
		Joins("LEFT JOIN order_addresses AS oa ON oa.order_id = o.id").
		Joins("LEFT JOIN users AS u ON u.id = o.buyer_user_id").
		Joins("LEFT JOIN merchants AS m ON m.id = o.merchant_id")

	q, ok, err := s.applyOrderListFilters(q, in, "s")
	if err != nil {
		return nil, 0, err
	}
	if !ok {
		return []OrderListRow{}, 0, nil
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []OrderListRow
	err = q.Select(`o.*,
		p.product_type AS product_type,
		s.status AS shipment_status,
		s.carrier_name AS carrier_name,
		s.carrier_code AS carrier_code,
		s.tracking_number AS tracking_number,
		s.last_event_text AS last_event_text,
		s.last_event_time AS last_event_time,
		(oa.id IS NOT NULL) AS has_address,
		oa.recipient_name AS ship_recipient,
		oa.phone          AS ship_phone,
		-- 省市区合并到一列省得前端再拼；district 可能为空，COALESCE 去 NULL。
		CONCAT_WS(' ', oa.province, oa.city, COALESCE(oa.district, '')) AS ship_region,
		oa.detail         AS ship_detail,
		u.username AS buyer_username,
		u.nickname AS buyer_nickname,
		u.avatar   AS buyer_avatar,
		u.bili_uid AS buyer_bili_uid,
		m.code AS merchant_code,
		m.name AS merchant_name,
		m.logo_url AS merchant_logo_url,
		p.cover_url AS item_cover_url`).
		Order("o.id DESC").
		Offset((in.Page - 1) * in.Size).Limit(in.Size).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	if err := s.attachItemSummary(rows); err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

const (
	// orderExportPageSize 导出逐页读取的页大小（ListEnriched 单页最多 200 条，超过会被重置成 20）。
	orderExportPageSize = 200
	// OrderExportMaxRows 一次导出的行数上限；逐页写出，不会一次性占满内存。
	OrderExportMaxRows = 100000
)

// ForEachExportRow 按列表筛选条件逐页取出全部订单（新 → 旧）依次交给 fn，最多 OrderExportMaxRows 条。
// 翻页期间有新订单进来时 offset 会整体后移，同一订单只交给 fn 一次。truncated 表示达到上限后停止。
func (s *OrderService) ForEachExportRow(in OrderListInput, fn func(OrderListRow) error) (truncated bool, err error) {
	in.Size = orderExportPageSize
	seen := make(map[uint]struct{})
	for page := 1; ; page++ {
		in.Page = page
		rows, _, err := s.ListEnriched(in)
		if err != nil {
			return false, err
		}
		for _, r := range rows {
			if _, dup := seen[r.ID]; dup {
				continue
			}
			if len(seen) >= OrderExportMaxRows {
				return true, nil
			}
			seen[r.ID] = struct{}{}
			if err := fn(r); err != nil {
				return false, err
			}
		}
		if len(rows) < orderExportPageSize {
			return false, nil
		}
	}
}

type OrderDetail struct {
	model.Order
	Items           []OrderItemDetail   `json:"items"`
	Address         *model.OrderAddress `json:"address,omitempty"`
	MerchantCode    string              `json:"merchant_code,omitempty"`
	MerchantName    string              `json:"merchant_name,omitempty"`
	MerchantLogoURL string              `json:"merchant_logo_url,omitempty"`
}

type OrderItemDetail struct {
	model.OrderItem
	Addons []model.OrderItemAddon `json:"addons"`
	// CoverURL 订单项封面：优先 SKU 自定义封面，回退商品封面。
	CoverURL string `json:"cover_url,omitempty"`
	// ProductType 该订单项所属商品的类型（virtual / physical）。
	// 一张订单可同时含两类商品（后台批量派发的礼物订单），
	// 前端据此分别渲染「虚拟礼物素材」与「实体物流」，不能只看订单级 product_type。
	ProductType string `json:"product_type,omitempty"`
}

func (s *OrderService) GetByCode(code string) (*OrderDetail, error) {
	var order model.Order
	err := s.db.Where("code = ?", code).First(&order).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	var items []model.OrderItem
	if err := s.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return nil, err
	}
	if len(items) == 0 {
		out := &OrderDetail{Order: order, Items: []OrderItemDetail{}}
		s.attachOrderMerchant(out)
		return out, nil
	}
	itemIDs := make([]uint, 0, len(items))
	for _, it := range items {
		itemIDs = append(itemIDs, it.ID)
	}
	var addons []model.OrderItemAddon
	if err := s.db.Where("order_item_id IN ?", itemIDs).Find(&addons).Error; err != nil {
		return nil, err
	}
	addonsByItem := make(map[uint][]model.OrderItemAddon, len(items))
	for _, a := range addons {
		addonsByItem[a.OrderItemID] = append(addonsByItem[a.OrderItemID], a)
	}

	// 每个订单项的封面与商品类型：封面优先 SKU 自定义封面、回退所属商品封面；
	// 商品类型供前端区分虚拟/实体（同一订单可跨多商品，如后台批量派发的礼物订单）。
	coverBySku := make(map[uint]string, len(items))
	typeBySku := make(map[uint]string, len(items))
	skuIDs := make([]uint, 0, len(items))
	for _, it := range items {
		if it.SkuID != 0 {
			skuIDs = append(skuIDs, it.SkuID)
		}
	}
	if len(skuIDs) > 0 {
		var skus []model.Sku
		if err := s.db.Where("id IN ?", skuIDs).Find(&skus).Error; err != nil {
			return nil, err
		}
		productIDs := make([]uint, 0, len(skus))
		for _, sk := range skus {
			productIDs = append(productIDs, sk.ProductID)
		}
		productCover := make(map[uint]string, len(productIDs))
		productType := make(map[uint]string, len(productIDs))
		if len(productIDs) > 0 {
			var products []model.Product
			if err := s.db.Select("id, cover_url, product_type").Where("id IN ?", productIDs).
				Find(&products).Error; err != nil {
				return nil, err
			}
			for _, p := range products {
				productCover[p.ID] = p.CoverURL
				productType[p.ID] = p.ProductType
			}
		}
		for _, sk := range skus {
			cover := sk.CoverURL
			if cover == "" {
				cover = productCover[sk.ProductID]
			}
			coverBySku[sk.ID] = cover
			typeBySku[sk.ID] = productType[sk.ProductID]
		}
	}

	out := OrderDetail{Order: order, Items: make([]OrderItemDetail, 0, len(items))}
	for _, it := range items {
		out.Items = append(out.Items, OrderItemDetail{
			OrderItem:   it,
			Addons:      addonsByItem[it.ID],
			CoverURL:    coverBySku[it.SkuID],
			ProductType: typeBySku[it.SkuID],
		})
	}
	var addr model.OrderAddress
	if err := s.db.Where("order_id = ?", order.ID).First(&addr).Error; err == nil {
		out.Address = &addr
	}
	s.attachOrderMerchant(&out)
	return &out, nil
}

func (s *OrderService) attachOrderMerchant(d *OrderDetail) {
	if d == nil {
		return
	}
	brief := loadMerchantPublicBrief(s.db, d.MerchantID)
	if brief == nil {
		return
	}
	d.MerchantCode = brief.Code
	d.MerchantName = brief.Name
	d.MerchantLogoURL = brief.LogoURL
}

// OrderAssetsResult 订单可下载素材列表（用户侧）。paid=false 时 items 必为空。
type OrderAssetsResult struct {
	Paid  bool             `json:"paid"`
	Items []OrderAssetItem `json:"items"`
}

// OrderAssetItem 仅向客户端暴露元数据；下载走鉴权代理路由，不外泄 url。
type OrderAssetItem struct {
	ID          uint   `json:"id"`
	ProductID   uint   `json:"product_id"`
	SkuID       *uint  `json:"sku_id,omitempty"`
	Name        string `json:"name"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type,omitempty"`
	SortOrder   int    `json:"sort_order"`
}

// ListOrderAssets 列出某订单买家可下载的虚拟礼物素材。
//
//   - 鉴权：order.buyer_user_id 必须等于 userID，否则 ErrOrderNotFound（不暴露存在性）。
//   - 已支付判定：paid_at 非空，或状态 ∈ {in_progress, pending_accept, completed}。
//     未支付订单 → 返回 Paid=false, Items=[]，前端展示"待支付后解锁"。
//   - 附件筛选：product_id 匹配 + (sku_id 为空 或 命中订单中的 SKU)。
func (s *OrderService) ListOrderAssets(code string, userID uint) (*OrderAssetsResult, error) {
	if userID == 0 {
		return nil, ErrOrderForbidden
	}
	var order model.Order
	if err := s.db.Where("code = ?", code).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	if order.BuyerUserID != userID {
		return nil, ErrOrderNotFound
	}

	paid := OrderIsPaid(&order) // S1：关闭的订单不再列出可下载的资源
	if !paid {
		return &OrderAssetsResult{Paid: false, Items: []OrderAssetItem{}}, nil
	}

	var items []model.OrderItem
	if err := s.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return nil, err
	}
	skuIDs := make([]uint, 0, len(items))
	for _, it := range items {
		skuIDs = append(skuIDs, it.SkuID)
	}

	// 收集订单涉及的全部商品 ID：礼物订单的订单项可跨多个商品（含虚拟与实体），
	// 不能只看 order.ProductID（那只是首个订单项的商品），否则其余商品的虚拟礼物素材会丢失。
	productIDs := CollectOrderProductIDs(s.db, order.ProductID, skuIDs)
	productIDs, err := ProductIDsOutsideDesktopClientCategories(s.db, productIDs)
	if err != nil {
		return nil, err
	}
	if len(productIDs) == 0 {
		return &OrderAssetsResult{Paid: true, Items: []OrderAssetItem{}}, nil
	}

	var atts []model.ProductAttachment
	q := s.db.Where("product_id IN ?", productIDs)
	if len(skuIDs) > 0 {
		q = q.Where("sku_id IS NULL OR sku_id IN ?", skuIDs)
	} else {
		q = q.Where("sku_id IS NULL")
	}
	if err := q.Order("sort_order asc, id asc").Find(&atts).Error; err != nil {
		return nil, err
	}

	out := make([]OrderAssetItem, 0, len(atts))
	for _, a := range atts {
		out = append(out, OrderAssetItem{
			ID: a.ID, ProductID: a.ProductID, SkuID: a.SkuID,
			Name: a.Name, SizeBytes: a.SizeBytes,
			ContentType: a.ContentType, SortOrder: a.SortOrder,
		})
	}
	return &OrderAssetsResult{Paid: true, Items: out}, nil
}

// === 物流 / 发货（Order ↔ Shipment 协作） ===

var (
	ErrOrderNotPhysical     = errors.New("该订单不是实物商品")
	ErrOrderNotDispatchable = errors.New("当前订单状态不允许发货")
)

// LoadOrderWithProduct 通过 code 取订单 + product，给上层判断 product_type。
func (s *OrderService) LoadOrderWithProduct(ctx context.Context, code string) (*model.Order, *model.Product, error) {
	var order model.Order
	if err := s.db.WithContext(ctx).Where("code = ?", code).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrOrderNotFound
		}
		return nil, nil, err
	}
	var product model.Product
	if err := s.db.WithContext(ctx).Where("id = ?", order.ProductID).First(&product).Error; err != nil {
		return nil, nil, err
	}
	return &order, &product, nil
}

// CanDispatch 校验订单是否可发货。
func (s *OrderService) CanDispatch(order *model.Order, product *model.Product) error {
	if product.ProductType != model.ProductTypePhysical {
		return ErrOrderNotPhysical
	}
	switch order.Status {
	case model.OrderStatusInProgress, model.OrderStatusPendingAccept:
		// fallthrough — additionally check forms
	case model.OrderStatusPendingForm:
		return ErrOrderFormUnfilled
	default:
		return ErrOrderNotDispatchable
	}
	// 必填表单未完成：拒绝发货（保险，避免管理员跳过 status 检查）
	if s.forms != nil {
		sub, err := s.forms.GetSummary(context.Background(), order.ID)
		if err == nil && sub != nil && sub.TotalRequired > 0 && sub.SubmittedRequired < sub.TotalRequired {
			return ErrOrderFormUnfilled
		}
	}
	return nil
}

// MarkOrderInProgress 在管理员录入物流后将订单状态推到 in_progress（如未到）。
func (s *OrderService) MarkOrderInProgress(ctx context.Context, orderID uint) error {
	return s.db.WithContext(ctx).Model(&model.Order{}).
		Where("id = ? AND status NOT IN ?", orderID,
			[]string{model.OrderStatusCompleted, model.OrderStatusClosed, model.OrderStatusInProgress}).
		Update("status", model.OrderStatusInProgress).Error
}

// CountByStatus 按 status 聚合订单数（受同一组 merchant/type/shipment 过滤约束）。
// 用于前端 Tabs 头部展示真实计数。返回 map：每个状态对应的 count，外加 "all" = 总计。
func (s *OrderService) CountByStatus(in OrderListInput) (map[string]int64, error) {
	q := s.db.Table("orders AS o").
		Joins("LEFT JOIN products AS p ON p.id = o.product_id").
		Joins("LEFT JOIN order_shipments AS sh ON sh.order_id = o.id")
	q, ok, err := s.applyOrderListFilters(q, in, "sh")
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]int64{"all": 0}, nil
	}

	type row struct {
		Status string
		Count  int64
	}
	var rows []row
	if err := q.Select("o.status AS status, COUNT(*) AS count").
		Group("o.status").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows)+1)
	var total int64
	for _, r := range rows {
		out[r.Status] = r.Count
		total += r.Count
	}
	out["all"] = total
	return out, nil
}

// AdminSetStatus 管理员强制改单状态（仅在已知合法迁移之间允许）。
// 完成 / 关闭 时一并写 closed_at；其它状态清空 closed_at。
func (s *OrderService) AdminSetStatus(ctx context.Context, code, status string) (*model.Order, error) {
	allowed := map[string]bool{
		model.OrderStatusPendingOps:    true,
		model.OrderStatusQuoted:        true,
		model.OrderStatusPendingPay:    true,
		model.OrderStatusPendingForm:   true,
		model.OrderStatusInProgress:    true,
		model.OrderStatusPendingAccept: true,
		model.OrderStatusCompleted:     true,
		model.OrderStatusClosed:        true,
	}
	if !allowed[status] {
		return nil, fmt.Errorf("无效的状态：%s", status)
	}
	var order model.Order
	if err := s.db.WithContext(ctx).Where("code = ?", code).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	// 已撤销 / 到期收回的赠送订单不能靠改状态重新生效（那会重新算作已购买、重新发授权）。
	if order.PayChannel == model.PayChannelOnline {
		return s.setOnlineOrderStatus(ctx, order.ID, status)
	}
	if err := GuardGiftOrderReopen(s.db.WithContext(ctx), &order, status); err != nil {
		return nil, err
	}
	var err error
	if status == model.OrderStatusClosed {
		// 关单统一走 closeOrderTx：清 paid_at、撤销应用授权，所有「已购买」判定随之失效（NV-32）。
		err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return closeOrderTx(tx, &order) })
	} else {
		alreadyClosed := order.Status == model.OrderStatusClosed
		updates := map[string]any{"status": status}
		now := time.Now()
		if status == model.OrderStatusCompleted {
			updates["closed_at"] = &now
		} else {
			updates["closed_at"] = nil
		}
		fulfillment := status == model.OrderStatusInProgress ||
			status == model.OrderStatusPendingAccept ||
			status == model.OrderStatusCompleted ||
			status == model.OrderStatusPendingForm
		if order.PaidAt == nil && fulfillment {
			// 关单前付过款的订单重新有效：恢复原来的付款时间；从没付过款的（如线下待付款）按现在算付款。
			if alreadyClosed && order.PaidAtBeforeClose != nil {
				updates["paid_at"] = *order.PaidAtBeforeClose
			} else {
				updates["paid_at"] = &now
			}
		}
		err = s.db.WithContext(ctx).Model(&order).Updates(updates).Error
	}
	if err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Where("code = ?", code).First(&order).Error; err != nil {
		return nil, err
	}
	s.syncAppLicenses(&order)
	return &order, nil
}

// === 工具 ===

// syncAppLicensesRetries 订单入账（应用程序的授权）失败后在后台重试的次数与间隔（逐次加倍）。
var (
	syncAppLicensesRetries = 3
	syncAppLicensesBackoff = 2 * time.Second
)

// syncAppLicenses 按订单状态签发 / 吊销应用授权（幂等）。当场失败不影响订单本身：记日志并在后台重试几次；
// 都失败时记错误日志——买家打开订单详情（BuyerBundle）、授权查询时还会从历史订单补算。
func (s *OrderService) syncAppLicenses(order *model.Order) {
	if order == nil || order.ID == 0 {
		return
	}
	snap := *order
	op, run := "grant", func() error { return ensureAppLicensesForPaidOrder(s.db, &snap) }
	if snap.Status == model.OrderStatusClosed {
		op, run = "revoke", func() error { return revokeAppLicensesForOrder(s.db, snap.ID) }
	}
	err := run()
	if err == nil {
		return
	}
	if logger.L != nil {
		logger.L.Warn("mall order: sync app licenses failed, retrying", "order", snap.ID, "code", snap.Code,
			"buyer", snap.BuyerUserID, "status", snap.Status, "op", op, "err", err)
	}
	go func() {
		wait := syncAppLicensesBackoff
		for attempt := 1; attempt <= syncAppLicensesRetries; attempt++ {
			time.Sleep(wait)
			wait *= 2
			if err = run(); err == nil {
				if logger.L != nil {
					logger.L.Info("mall order: sync app licenses recovered", "order", snap.ID, "code", snap.Code, "op", op,
						"attempt", attempt)
				}
				return
			}
		}
		if logger.L != nil {
			logger.L.Error("mall order: sync app licenses gave up", "order", snap.ID, "code", snap.Code,
				"buyer", snap.BuyerUserID, "status", snap.Status, "op", op, "attempts", syncAppLicensesRetries+1, "err", err)
		}
	}()
}

func newOrderCode() (string, error) {
	var randPart [4]byte
	if _, err := rand.Read(randPart[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("O%s%s", time.Now().UTC().Format("20060102150405"), strings.ToUpper(hex.EncodeToString(randPart[:]))), nil
}

// BuildSpecText 把 SKU 已选规格转成可读文本，例如 "颜色：黑色，尺寸：M"。
// 若无法查到 axis/option 名称（脏数据/被删除），降级为 "axis#X:option#Y" 占位。
func BuildSpecText(db *gorm.DB, opts []model.SkuOption) string {
	if len(opts) == 0 {
		return ""
	}
	axisIDs := make([]uint, 0, len(opts))
	optionIDs := make([]uint, 0, len(opts))
	for _, o := range opts {
		axisIDs = append(axisIDs, o.AxisID)
		if o.OptionID != nil {
			optionIDs = append(optionIDs, *o.OptionID)
		}
	}
	axisName := map[uint]string{}
	if len(axisIDs) > 0 {
		var axes []model.SpecAxis
		_ = db.Where("id IN ?", axisIDs).Find(&axes).Error
		for _, a := range axes {
			axisName[a.ID] = a.Name
		}
	}
	optionLabel := map[uint]string{}
	if len(optionIDs) > 0 {
		var options []model.SpecOption
		_ = db.Where("id IN ?", optionIDs).Find(&options).Error
		for _, op := range options {
			optionLabel[op.ID] = op.Label
		}
	}
	parts := make([]string, 0, len(opts))
	for _, o := range opts {
		name := axisName[o.AxisID]
		if name == "" {
			name = fmt.Sprintf("axis#%d", o.AxisID)
		}
		var label string
		if o.OptionID == nil {
			label = "未选"
		} else {
			label = optionLabel[*o.OptionID]
			if label == "" {
				label = fmt.Sprintf("option#%d", *o.OptionID)
			}
		}
		parts = append(parts, fmt.Sprintf("%s：%s", name, label))
	}
	return strings.Join(parts, "，")
}

func decFromInt(n int) decimal.Decimal { return decimal.NewFromInt(int64(n)) }

// CollectOrderProductIDs 汇总一张订单实际涉及的全部商品 ID。
//
// 订单主表只有一个 product_id（首个订单项的商品），但礼物订单的订单项可以跨多个
// 商品（虚拟 + 实体混合）。这里用各订单项的 SKU 反查其所属商品，连同 fallbackProductID
// 一起去重返回，供查询订单可下载素材 / 加密打包等场景使用。
func CollectOrderProductIDs(db *gorm.DB, fallbackProductID uint, skuIDs []uint) []uint {
	set := make(map[uint]struct{})
	if fallbackProductID != 0 {
		set[fallbackProductID] = struct{}{}
	}
	if len(skuIDs) > 0 {
		var skus []model.Sku
		if err := db.Select("id, product_id").Where("id IN ?", skuIDs).Find(&skus).Error; err == nil {
			for _, sk := range skus {
				if sk.ProductID != 0 {
					set[sk.ProductID] = struct{}{}
				}
			}
		}
	}
	out := make([]uint, 0, len(set))
	for pid := range set {
		out = append(out, pid)
	}
	return out
}

// releaseReservedStockForOrder 按订单项释放 SKU 预占库存。
func releaseReservedStockForOrder(tx *gorm.DB, orderID uint) error {
	var items []model.OrderItem
	if err := tx.Where("order_id = ?", orderID).Find(&items).Error; err != nil {
		return err
	}
	for _, item := range items {
		if item.Qty <= 0 {
			continue
		}
		if err := tx.Model(&model.Sku{}).
			Where("id = ?", item.SkuID).
			Updates(map[string]any{
				"stock_reserved": gorm.Expr("GREATEST(stock_reserved - ?, 0)", item.Qty),
				"stock_version":  gorm.Expr("stock_version + 1"),
			}).Error; err != nil {
			return err
		}
	}
	return nil
}

// consumeSkuStock 工坊兑换专用：直接扣减 stock_total 且不占 stock_reserved。
//
//	条件仍是 stock_total - stock_reserved >= qty，避免吃掉普通订单已经占住的量。
//	工坊兑换没有释放路径（关单释放只对未支付订单生效），
//	所以这里核销即终态，不需要配套的归还逻辑。
func consumeSkuStock(tx *gorm.DB, skuID uint, qty int) error {
	if qty <= 0 {
		return nil
	}
	res := tx.Model(&model.Sku{}).
		Where("id = ? AND stock_total - stock_reserved >= ?", skuID, qty).
		Updates(map[string]any{
			"stock_total":   gorm.Expr("stock_total - ?", qty),
			"stock_version": gorm.Expr("stock_version + 1"),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrStockInsufficient
	}
	return nil
}

// reserveSkuStock 在事务内乐观扣减 SKU 库存：stock_reserved += qty，仅当
//
//	stock_total - stock_reserved >= qty 时成功；并发场景下失败返回 ErrStockInsufficient。
//	stock_version 自增用于审计与防 ABA。
func reserveSkuStock(tx *gorm.DB, skuID uint, qty int) error {
	if qty <= 0 {
		return nil
	}
	res := tx.Model(&model.Sku{}).
		Where("id = ? AND stock_total - stock_reserved >= ?", skuID, qty).
		Updates(map[string]any{
			"stock_reserved": gorm.Expr("stock_reserved + ?", qty),
			"stock_version":  gorm.Expr("stock_version + 1"),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrStockInsufficient
	}
	return nil
}
