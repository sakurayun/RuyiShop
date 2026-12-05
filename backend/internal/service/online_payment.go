package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type OnlinePaymentService struct {
	db     *gorm.DB
	orders *OrderService
}

func NewOnlinePayment(db *gorm.DB, orders *OrderService) *OnlinePaymentService {
	return &OnlinePaymentService{db: db, orders: orders}
}

type OnlineCheckoutInput struct {
	ItemIDs   []uint `json:"item_ids"`
	GatewayID uint   `json:"gateway_id"`
	PayType   string `json:"pay_type"`
	AddressID uint   `json:"address_id"`
	RequestID string `json:"request_id"`
}

type OnlinePaymentView struct {
	model.OnlinePayment
	Allocations []model.PaymentAllocation `json:"allocations"`
	PayURL      string                    `json:"pay_url,omitempty"`
}

func (s *OnlinePaymentService) Create(ctx context.Context, uid uint, in OnlineCheckoutInput) (*OnlinePaymentView, error) {
	if err := s.assertAccess(ctx, uid); err != nil {
		return nil, err
	}
	ids := uniquePositiveIDs(in.ItemIDs)
	if uid == 0 || len(ids) == 0 || len(ids) > 200 || len(in.RequestID) < 8 || len(in.RequestID) > 80 {
		return nil, errors.New("请选择商品并提供有效的结算请求编号")
	}
	var payment model.OnlinePayment
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 同一买家的重复提交串行处理；提交成功但响应丢失时返回原支付单。
		if err := lockBuyer(tx, uid); err != nil {
			return err
		}
		err := tx.Where("buyer_user_id = ? AND request_id = ?", uid, in.RequestID).First(&payment).Error
		if err == nil {
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var cart []model.CartItem
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ? AND user_id = ?", ids, uid).Order("merchant_id ASC, id ASC").Find(&cart).Error; err != nil {
			return err
		}
		if len(cart) != len(ids) {
			return errors.New("购物车商品已变更，请刷新后重新结算")
		}
		groups := map[uint][]BatchOrderItem{}
		mids := []uint{}
		for _, item := range cart {
			if err := requireOnlineCNY(item.CurrencyCode); err != nil {
				return err
			}
			var sku model.Sku
			if err := tx.First(&sku, item.SkuID).Error; err != nil {
				return err
			}
			var product model.Product
			if err := tx.First(&product, sku.ProductID).Error; err != nil {
				return err
			}
			if product.MerchantID != item.MerchantID || sku.Code != item.SkuCode {
				return errors.New("商品归属已变更，请重新加入购物车")
			}
			if _, ok := groups[product.MerchantID]; !ok {
				mids = append(mids, product.MerchantID)
			}
			var addons []string
			if err := json.Unmarshal([]byte(item.AddonOptionCodes), &addons); err != nil {
				return err
			}
			groups[product.MerchantID] = append(groups[product.MerchantID], BatchOrderItem{SkuCode: sku.Code, Qty: item.Qty, AddonOptionCodes: addons})
		}
		// 与授权变更共用行锁；创建之后的撤权不影响已收款回调入账。
		var configs []model.MerchantPaymentConfig
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Where("merchant_id IN ?", mids).Order("merchant_id ASC").Find(&configs).Error; err != nil {
			return err
		}
		local := NewOnlinePayment(tx, s.orders)
		available, err := local.AvailableGateways(mids)
		if err != nil {
			return err
		}
		allowed := false
		for _, option := range available {
			if option.ID == in.GatewayID {
				allowed = true
			}
		}
		if !allowed {
			return ErrOnlineUnavailable
		}
		var gateway model.PaymentGateway
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&gateway, in.GatewayID).Error; err != nil {
			return err
		}
		if !gateway.IsEnabled || !containsPaymentType(gateway.PayTypes, in.PayType) {
			return errors.New("支付方式不可用")
		}
		code, err := newOrderCode()
		if err != nil {
			return err
		}
		payment = model.OnlinePayment{Code: "P" + code, BuyerUserID: uid, RequestID: in.RequestID, GatewayID: gateway.ID,
			GatewayName: gateway.Name, GatewayURL: gateway.BaseURL, GatewayPID: gateway.PID, GatewayKey: gateway.Key,
			SiteURL: gateway.SiteURL, PayType: in.PayType, Amount: "0.00", Status: "pending"}
		if err := tx.Create(&payment).Error; err != nil {
			return err
		}
		orders := *s.orders
		orders.db, orders.pricing, orders.currency = tx, NewMallPricing(tx), NewCurrency(tx)
		total := decimal.Zero
		sort.Slice(mids, func(i, j int) bool { return mids[i] < mids[j] })
		for _, mid := range mids {
			order, _, err := orders.CreateBatch(ctx, uid, BatchOrderInput{Items: groups[mid], CurrencyCode: "CNY", AddressID: in.AddressID, online: true})
			if err != nil {
				return err
			}
			amount, err := decimal.NewFromString(order.TotalAmount)
			if err != nil || amount.IsNegative() {
				return errors.New("订单金额无效")
			}
			total = total.Add(amount)
			allocation := model.PaymentAllocation{PaymentID: payment.ID, OrderID: order.ID, OrderCode: order.Code, MerchantID: mid, Amount: amount.StringFixed(2), Status: "pending"}
			if err := tx.Create(&allocation).Error; err != nil {
				return err
			}
			if err := paymentEvent(tx, allocation, "created", fmt.Sprintf("人民币线上订单已创建；支付单 %s；%s；本店应收 ¥%s，付款成功后记入应结算", payment.Code, gateway.Name, allocation.Amount)); err != nil {
				return err
			}
		}
		if !total.IsPositive() {
			return errors.New("零元订单请使用免费领取或余额结算")
		}
		payment.Amount = total.StringFixed(2)
		if err := tx.Model(&payment).Update("amount", payment.Amount).Error; err != nil {
			return err
		}
		// 购物车与订单同时提交，避免页面重试产生重复订单。
		return tx.Where("id IN ? AND user_id = ?", ids, uid).Delete(&model.CartItem{}).Error
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, uid, payment.Code)
}

func containsPaymentType(types, kind string) bool {
	for _, t := range strings.Split(types, ",") {
		if t == kind {
			return true
		}
	}
	return false
}

func paymentEvent(tx *gorm.DB, a model.PaymentAllocation, kind, message string) error {
	return tx.Create(&model.OrderPaymentEvent{OrderID: a.OrderID, PaymentID: a.PaymentID, Kind: kind, Message: message}).Error
}

func (s *OnlinePaymentService) Get(ctx context.Context, uid uint, code string) (*OnlinePaymentView, error) {
	if err := s.assertAccess(ctx, uid); err != nil {
		return nil, err
	}
	var p model.OnlinePayment
	if err := s.db.Where("code = ? AND buyer_user_id = ?", code, uid).First(&p).Error; err != nil {
		return nil, ErrOrderNotFound
	}
	out := &OnlinePaymentView{OnlinePayment: p, Allocations: []model.PaymentAllocation{}}
	if err := s.db.Where("payment_id = ?", p.ID).Order("id ASC").Find(&out.Allocations).Error; err != nil {
		return nil, err
	}
	if p.Status == "pending" {
		for _, allocation := range out.Allocations {
			if allocation.Status != "pending" {
				return out, nil
			}
		}
		mids := []uint{}
		for _, a := range out.Allocations {
			mids = append(mids, a.MerchantID)
		}
		options, err := s.AvailableGateways(mids)
		if err != nil {
			return nil, err
		}
		for _, option := range options {
			if option.ID == p.GatewayID && containsPaymentType(option.PayTypes, p.PayType) {
				out.PayURL = paymentSubmitURL(p)
			}
		}
	}
	return out, nil
}

func paymentSubmitURL(p model.OnlinePayment) string {
	v := url.Values{"pid": {p.GatewayPID}, "type": {p.PayType}, "out_trade_no": {p.Code}, "name": {"商城订单 " + p.Code}, "money": {p.Amount}, "sitename": {"商城"},
		"notify_url": {p.SiteURL + "/api/v1/payments/epay/notify"}, "return_url": {p.SiteURL + "/payments/" + p.Code}}
	v.Set("sign", epaySign(v, p.GatewayKey))
	v.Set("sign_type", "MD5")
	return p.GatewayURL + "/submit.php?" + v.Encode()
}
