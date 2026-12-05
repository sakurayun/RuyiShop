package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// 每人限购（Product.PerUserLimit）与免费领取（0 元规格一键下单）。
//
// 限购按同一商品所有规格合计的件数算：自己下的单、B站工坊 / 小店兑换到的单都算；赠送（单件赠送、批量派单）不算；
// 关闭的订单（取消、付款失败、撤销）不算。自助下单（单件 / 购物车）与加购时核对；工坊兑换不拦（买家已经在B站付过钱），
// 但兑换到的件数照样计入。下单在事务里先拿这个用户的事务级咨询锁再数，同一个人并发下单不会一起越过限购。

// purchaseLockClass pg_advisory_xact_lock 的第一个键：同一用户的限购下单 / 免费领取串行。
const purchaseLockClass = 7301

// PurchaseLimitError 超出每人限购。
type PurchaseLimitError struct {
	ProductName string
	Limit       int
	Bought      int // 已买到的件数
	InCart      int // 购物车里同一商品的件数（加购时才有）
}

func (e *PurchaseLimitError) Error() string {
	head := fmt.Sprintf("「%s」每人限购 %d 件", e.ProductName, e.Limit)
	switch {
	case e.Bought <= 0 && e.InCart <= 0:
		return head
	case e.InCart > 0:
		return fmt.Sprintf("%s，你已经买过 %d 件，购物车里还有 %d 件", head, e.Bought, e.InCart)
	case e.Bought >= e.Limit:
		return fmt.Sprintf("%s，你已经买过 %d 件，不能再买了", head, e.Bought)
	default:
		return fmt.Sprintf("%s，你已经买过 %d 件，最多还能买 %d 件", head, e.Bought, e.Limit-e.Bought)
	}
}

// lockBuyer 事务内按用户加锁，事务结束自动释放。
func lockBuyer(tx *gorm.DB, uid uint) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(?::int, ?::int)", purchaseLockClass, int32(uid)).Error
}

// excludedFromLimit 不计入限购的订单来源（赠送）。
var excludedFromLimit = []string{model.OrderSourceGift, model.OrderSourceGiftBatch}

// boughtQty 用户已经买到这件商品的件数（限购口径）。
func boughtQty(db *gorm.DB, uid, productID uint) (int, error) {
	var n int
	err := db.Raw(`
SELECT COALESCE(SUM(oi.qty), 0) FROM orders o
JOIN order_items oi ON oi.order_id = o.id
JOIN skus sk ON sk.id = oi.sku_id
WHERE o.buyer_user_id = ? AND sk.product_id = ? AND o.status <> ? AND COALESCE(o.source, '') NOT IN ?`,
		uid, productID, model.OrderStatusClosed, excludedFromLimit).Scan(&n).Error
	return n, err
}

// afterLimitCount 测试用：数完已买件数之后、建单之前停一下，让并发下单的竞争窗口真正重叠。
var afterLimitCount func()

// assertPurchaseLimit 再买 add 件会不会超出限购。下单时调用方要先在同一事务里 lockBuyer。
func assertPurchaseLimit(db *gorm.DB, uid uint, p *model.Product, add int) error {
	if p == nil || p.PerUserLimit <= 0 || uid == 0 {
		return nil
	}
	n, err := boughtQty(db, uid, p.ID)
	if err != nil {
		return err
	}
	if afterLimitCount != nil {
		afterLimitCount()
	}
	if n+add > p.PerUserLimit {
		return &PurchaseLimitError{ProductName: p.Name, Limit: p.PerUserLimit, Bought: n}
	}
	return nil
}

// assertCartLimit 加购 / 改数量：已买的、购物车里同一商品已有的（exceptItemID 那一行除外）加上这一行的数量不能超出限购。
// 只是提前提示，最终以下单时（加锁）的核对为准。
func assertCartLimit(db *gorm.DB, uid, productID, exceptItemID uint, rowQty int) error {
	var p model.Product
	if err := db.Select("id", "name", "per_user_limit").First(&p, productID).Error; err != nil {
		return err
	}
	if p.PerUserLimit <= 0 {
		return nil
	}
	n, err := boughtQty(db, uid, p.ID)
	if err != nil {
		return err
	}
	var inCart int
	if err := db.Model(&model.CartItem{}).Where("user_id = ? AND product_id = ? AND id <> ?", uid, p.ID, exceptItemID).
		Select("COALESCE(SUM(qty), 0)").Scan(&inCart).Error; err != nil {
		return err
	}
	if n+inCart+rowQty > p.PerUserLimit {
		return &PurchaseLimitError{ProductName: p.Name, Limit: p.PerUserLimit, Bought: n, InCart: inCart}
	}
	return nil
}

// PurchaseStatus 当前用户与一件商品：每人限购、已买件数、已经拥有的规格（商品页显示「已达限购」「已领取」）。
type PurchaseStatus struct {
	PerUserLimit int `json:"per_user_limit"`
	Bought       int `json:"bought"`
	// Remaining 还能买几件；不限购时为 null。
	Remaining *int `json:"remaining"`
	// OwnedSkuIDs 已付款、未关闭的订单里有的规格（含赠送）。
	OwnedSkuIDs []uint `json:"owned_sku_ids"`
}

func productPurchaseStatus(db *gorm.DB, uid uint, p *model.Product) (*PurchaseStatus, error) {
	out := &PurchaseStatus{PerUserLimit: p.PerUserLimit, OwnedSkuIDs: []uint{}}
	if uid == 0 {
		return out, nil
	}
	n, err := boughtQty(db, uid, p.ID)
	if err != nil {
		return nil, err
	}
	out.Bought = n
	if p.PerUserLimit > 0 {
		left := p.PerUserLimit - n
		if left < 0 {
			left = 0
		}
		out.Remaining = &left
	}
	err = db.Raw(`
SELECT DISTINCT oi.sku_id FROM orders o
JOIN order_items oi ON oi.order_id = o.id
JOIN skus sk ON sk.id = oi.sku_id
WHERE o.buyer_user_id = ? AND sk.product_id = ? AND o.status <> ? AND `+paidOrderSQL+`
ORDER BY oi.sku_id`, uid, p.ID, model.OrderStatusClosed).Scan(&out.OwnedSkuIDs).Error
	if err != nil {
		return nil, err
	}
	return out, nil
}

// MyPurchase 商品页：当前用户的限购与已有规格。
func (s *ProductService) MyPurchase(uid uint, merchantCode, productCode string) (*PurchaseStatus, error) {
	prod, err := s.ResolvePublic(merchantCode, productCode)
	if err != nil {
		return nil, err
	}
	return productPurchaseStatus(s.db, uid, prod)
}

// ---------- 免费领取 ----------

var (
	ErrFreeClaimSku      = errors.New("规格不存在")
	ErrFreeClaimNotFree  = errors.New("这个规格不是免费的，请到商城购买")
	ErrFreeClaimPhysical = errors.New("实体商品需要填写收货地址，请在网页商城下单")
)

// FreeClaimResult 免费领取的结果。
type FreeClaimResult struct {
	Order *model.Order `json:"order"`
	// Already 这个规格之前就有了（领过、买过或收到过赠送），Order 是那笔订单，没有新建订单。
	Already bool `json:"already"`
}

// alreadyOwned 免费领取时用户已经有这个规格（加锁后查到的那笔订单）。
type alreadyOwned struct{ order *model.Order }

func (e *alreadyOwned) Error() string { return "已经领取过了" }

// ownedSkuOrder 用户最近一笔已付款、未关闭且含这个规格的订单；没有时为 nil。
func ownedSkuOrder(db *gorm.DB, uid, skuID uint) (*model.Order, error) {
	var o model.Order
	err := db.Raw(`
SELECT o.* FROM orders o
WHERE o.buyer_user_id = ? AND o.status <> ? AND `+paidOrderSQL+`
  AND EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id AND oi.sku_id = ?)
ORDER BY o.id DESC LIMIT 1`, uid, model.OrderStatusClosed, skuID).Scan(&o).Error
	if err != nil || o.ID == 0 {
		return nil, err
	}
	return &o, nil
}

// freeCurrencyCode 规格标价为 0 的启用币种（优先人民币）；没有 0 元价时 ErrFreeClaimNotFree。
func freeCurrencyCode(db *gorm.DB, skuID uint) (string, error) {
	var rows []struct {
		Code  string
		Price string
	}
	err := db.Raw(`
SELECT c.code, sp.price FROM sku_prices sp
JOIN currencies c ON c.id = sp.currency_id
WHERE sp.sku_id = ? AND sp.is_enabled AND c.is_enabled
ORDER BY c.id`, skuID).Scan(&rows).Error
	if err != nil {
		return "", err
	}
	found := ""
	for _, r := range rows {
		d, err := decimal.NewFromString(r.Price)
		if err != nil || !d.IsZero() {
			continue
		}
		if strings.EqualFold(r.Code, "CNY") {
			return r.Code, nil
		}
		if found == "" {
			found = r.Code
		}
	}
	if found == "" {
		return "", ErrFreeClaimNotFree
	}
	return found, nil
}

// ClaimFree 免费领取：0 元规格一键下单（1 件，不扣余额，订单直接完成）。同一规格已经有了就返回那笔订单（Already），
// 不重复建单；受每人限购约束。
func (s *OrderService) ClaimFree(ctx context.Context, uid uint, skuCode string) (*FreeClaimResult, error) {
	if uid == 0 {
		return nil, errors.New("需要登录")
	}
	var sku model.Sku
	if err := s.db.Where("code = ?", strings.TrimSpace(skuCode)).First(&sku).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFreeClaimSku
		}
		return nil, err
	}
	var prod model.Product
	if err := s.db.First(&prod, sku.ProductID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFreeClaimSku
		}
		return nil, err
	}
	if prod.ProductType == model.ProductTypePhysical {
		return nil, ErrFreeClaimPhysical
	}
	cur, err := freeCurrencyCode(s.db, sku.ID)
	if err != nil {
		return nil, err
	}
	pv, err := s.pricing.Preview(PreviewInput{SkuCode: sku.Code, Qty: 1, CurrencyCode: cur})
	if err != nil {
		return nil, err
	}
	if !pv.Valid || pv.resolved == nil {
		if len(pv.Violations) > 0 {
			return nil, errors.New(pv.Violations[0].Message)
		}
		return nil, ErrOrderInvalid
	}
	if !pv.resolved.LineTotal.IsZero() {
		return nil, ErrFreeClaimNotFree
	}
	res := &FreeClaimResult{}
	order, _, err := s.createResolved(ctx, uid, CreateOrderInput{SkuCode: sku.Code, Qty: 1, CurrencyCode: cur, claimOnce: true}, pv, false)
	var dup *alreadyOwned
	switch {
	case errors.As(err, &dup):
		res.Order, res.Already = dup.order, true
	case err != nil:
		return nil, err
	default:
		res.Order = order
	}
	return res, nil
}
