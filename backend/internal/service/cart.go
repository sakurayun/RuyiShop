package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// mulPriceByQty 把 numeric 字符串单价 × 整数 qty，结果保留 2 位（与 numeric(18,2) 列一致）。
// 仅用于"刷新行小计快照"的展示场景；真正的下单计价仍走 PricingService。
func mulPriceByQty(unit string, qty int) string {
	d, err := decimal.NewFromString(unit)
	if err != nil {
		return "0.00"
	}
	return d.Mul(decimal.NewFromInt(int64(qty))).Round(2).StringFixed(2)
}

type CartService struct {
	db      *gorm.DB
	pricing *PricingService
}

func NewCart(db *gorm.DB, pricing *PricingService) *CartService {
	if pricing == nil {
		pricing = NewMallPricing(db)
	}
	return &CartService{db: db, pricing: pricing}
}

// ===== 用户侧 =====

type AddCartInput struct {
	SkuCode          string   `json:"sku_code" binding:"required"`
	Qty              int      `json:"qty" binding:"required"`
	CurrencyCode     string   `json:"currency_code" binding:"required"`
	PayChannel       string   `json:"pay_channel"`
	AddonOptionCodes []string `json:"addon_option_codes"`
	// 展示用：商品名 / 封面 / 规格文本 / 增项 label —— 服务端会用 SkuCode 找回 product 校验，
	// 但 spec_text / addon_labels 直接采纳前端快照（仅用于展示，不影响计价）
	SkuSpecText string   `json:"sku_spec_text"`
	AddonLabels []string `json:"addon_labels"`
}

var ErrCartItemNotFound = errors.New("购物车条目不存在")

func (s *CartService) Add(uid uint, in AddCartInput) (*model.CartItem, error) {
	if in.Qty <= 0 {
		return nil, errors.New("数量必须大于 0")
	}
	pv, err := s.pricing.Preview(PreviewInput{
		SkuCode:          in.SkuCode,
		Qty:              in.Qty,
		AddonOptionCodes: in.AddonOptionCodes,
		CurrencyCode:     in.CurrencyCode,
	})
	if err != nil {
		return nil, err
	}
	if !pv.Valid {
		return nil, errors.New(ViolationMessage(pv))
	}

	channel, err := NormalizePayChannel(in.PayChannel)
	if err != nil {
		return nil, err
	}

	// 解析 sku → product → merchant
	var sku model.Sku
	if err := s.db.Where("code = ?", in.SkuCode).First(&sku).Error; err != nil {
		return nil, err
	}
	var prod model.Product
	if err := s.db.First(&prod, sku.ProductID).Error; err != nil {
		return nil, err
	}
	var cur model.Currency
	if err := s.db.Where("UPPER(code) = ?", strings.ToUpper(strings.TrimSpace(in.CurrencyCode))).
		First(&cur).Error; err != nil {
		return nil, err
	}
	if channel == model.PayChannelOffline {
		if _, err := AssertOfflineReady(s.db, sku, prod.MerchantID, cur.ID); err != nil {
			return nil, err
		}
	}
	if err := assertCartLimit(s.db, uid, prod.ID, 0, in.Qty); err != nil {
		return nil, err
	}

	addonCodes := normalizeAddonCodes(in.AddonOptionCodes)
	comboHash := hashAddonCombo(addonCodes)

	codesJSON, _ := json.Marshal(addonCodes)
	labelsJSON, _ := json.Marshal(in.AddonLabels)

	// upsert：唯一键命中则 qty 增加并刷新单价快照
	var existing model.CartItem
	err = s.db.Where("user_id = ? AND sku_id = ? AND currency_id = ? AND addon_combo_hash = ? AND pay_channel = ?",
		uid, sku.ID, cur.ID, comboHash, channel).First(&existing).Error
	switch {
	case err == nil:
		existing.Qty += in.Qty
		existing.UnitPriceSnapshot = pv.UnitPriceFinal
		// line_total 按累计 qty 重算
		existing.LineTotalSnapshot = mulPriceByQty(pv.UnitPriceFinal, existing.Qty)
		existing.AddonLabels = string(labelsJSON)
		if in.SkuSpecText != "" {
			existing.SkuSpecText = in.SkuSpecText
		}
		if err := s.db.Save(&existing).Error; err != nil {
			return nil, err
		}
		return &existing, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		item := &model.CartItem{
			UserID:            uid,
			MerchantID:        prod.MerchantID,
			ProductID:         prod.ID,
			ProductCode:       prod.Code,
			SkuID:             sku.ID,
			SkuCode:           sku.Code,
			ProductName:       prod.Name,
			ProductCover:      prod.CoverURL,
			SkuSpecText:       in.SkuSpecText,
			Qty:               in.Qty,
			CurrencyID:        cur.ID,
			CurrencyCode:      cur.Code,
			PayChannel:        channel,
			UnitPriceSnapshot: pv.UnitPriceFinal,
			LineTotalSnapshot: pv.LineTotal,
			AddonOptionCodes:  string(codesJSON),
			AddonLabels:       string(labelsJSON),
			AddonComboHash:    comboHash,
		}
		if err := s.db.Create(item).Error; err != nil {
			return nil, err
		}
		return item, nil
	default:
		return nil, err
	}
}

// CartItemView CartItem + 当前商品 product_type（用于前端展示是否需要发货）
// 以及该 SKU 当前可选的结算方式（余额币种 / 线下交易）。
type CartItemView struct {
	model.CartItem
	ProductType            string   `json:"product_type"`
	AvailableCurrencyCodes []string `json:"available_currency_codes"`
	OfflineEnabled         bool     `json:"offline_enabled"`
	OfflineCurrencyCode    string   `json:"offline_currency_code,omitempty"`
	CheckoutAllowed        bool     `json:"checkout_allowed"`
	CheckoutBlockedReason  string   `json:"checkout_blocked_reason,omitempty"`
}

// UpdateCartInput PUT /me/cart/items/:id。qty 与结算字段可只传需要改的部分。
type UpdateCartInput struct {
	Qty          *int   `json:"qty"`
	CurrencyCode string `json:"currency_code"`
	PayChannel   string `json:"pay_channel"`
}

func (s *CartService) List(uid uint) ([]CartItemView, error) {
	// 先按模型 Find，避免 JOIN + Scan 把嵌入结构体的 pay_channel 扫丢，
	// 导致前端把线下交易行当成钱包结算并扣余额。
	var rows []model.CartItem
	if err := s.db.Where("user_id = ?", uid).Order("updated_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]CartItemView, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uint, 0, len(rows))
	seen := make(map[uint]struct{}, len(rows))
	for _, r := range rows {
		if _, ok := seen[r.ProductID]; ok {
			continue
		}
		seen[r.ProductID] = struct{}{}
		ids = append(ids, r.ProductID)
	}
	var prods []model.Product
	if err := s.db.Select("id", "product_type").Where("id IN ?", ids).Find(&prods).Error; err != nil {
		return nil, err
	}
	typeByID := make(map[uint]string, len(prods))
	for _, p := range prods {
		typeByID[p.ID] = p.ProductType
	}
	// 同一店铺只检查一次；不把不同店铺的网关取交集，避免一家未配置影响其他店铺的选择。
	readyByMerchant := make(map[uint]bool)
	for _, r := range rows {
		if _, checked := readyByMerchant[r.MerchantID]; !checked {
			err := assertMerchantPaymentReady(s.db, r.MerchantID, false)
			if err != nil && !errors.Is(err, ErrMerchantPaymentUnavailable) && !errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, err
			}
			readyByMerchant[r.MerchantID] = err == nil
		}
	}
	for _, r := range rows {
		allowed := readyByMerchant[r.MerchantID]
		if !allowed {
			// 未配置支付的店铺仍可领取免费商品；使用当前含增项价格，不能信任旧的零元快照。
			var addons []string
			if err := json.Unmarshal([]byte(r.AddonOptionCodes), &addons); err == nil {
				pv, err := s.pricing.Preview(PreviewInput{SkuCode: r.SkuCode, Qty: r.Qty, CurrencyCode: r.CurrencyCode, AddonOptionCodes: addons})
				// 失效 SKU / 币种仍留在购物车中供删除，计价失败不能视作免费。
				if err == nil && pv.Valid && pv.resolved != nil {
					r.UnitPriceSnapshot, r.LineTotalSnapshot = pv.UnitPriceFinal, pv.LineTotal
					allowed = pv.resolved.LineTotal.IsZero()
				}
			}
		}
		out = append(out, CartItemView{
			CartItem:               r,
			ProductType:            typeByID[r.ProductID],
			AvailableCurrencyCodes: []string{},
			CheckoutAllowed:        allowed,
		})
		if !allowed {
			out[len(out)-1].CheckoutBlockedReason = ErrMerchantPaymentUnavailable.Error()
		}
	}
	if err := s.decoratePaymentOptions(out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *CartService) decoratePaymentOptions(views []CartItemView) error {
	if len(views) == 0 {
		return nil
	}
	skuIDs := make([]uint, 0, len(views))
	seen := make(map[uint]struct{}, len(views))
	for _, v := range views {
		if v.SkuID == 0 {
			continue
		}
		if _, ok := seen[v.SkuID]; ok {
			continue
		}
		seen[v.SkuID] = struct{}{}
		skuIDs = append(skuIDs, v.SkuID)
	}
	if len(skuIDs) == 0 {
		return nil
	}
	var skus []model.Sku
	if err := s.db.Where("id IN ?", skuIDs).Find(&skus).Error; err != nil {
		return err
	}
	skuByID := make(map[uint]model.Sku, len(skus))
	for _, sk := range skus {
		skuByID[sk.ID] = sk
	}
	var prices []model.SkuPrice
	if err := s.db.Where("sku_id IN ? AND is_enabled = ?", skuIDs, true).Find(&prices).Error; err != nil {
		return err
	}
	var currencies []model.Currency
	if err := s.db.Where("is_enabled = ?", true).Order("sort_order asc, id asc").Find(&currencies).Error; err != nil {
		return err
	}
	curCodeByID := make(map[uint]string, len(currencies))
	for _, c := range currencies {
		curCodeByID[c.ID] = c.Code
	}
	priced := make(map[uint]map[uint]struct{}, len(skuIDs))
	for _, p := range prices {
		m := priced[p.SkuID]
		if m == nil {
			m = map[uint]struct{}{}
			priced[p.SkuID] = m
		}
		m[p.CurrencyID] = struct{}{}
	}
	for i := range views {
		sk, ok := skuByID[views[i].SkuID]
		if !ok {
			continue
		}
		codes := make([]string, 0, len(currencies))
		for _, c := range currencies {
			if _, hit := priced[sk.ID][c.ID]; hit {
				codes = append(codes, c.Code)
			}
		}
		views[i].AvailableCurrencyCodes = codes
		enabled, _, code := publicOfflineOffer(sk, prices, curCodeByID)
		views[i].OfflineEnabled = enabled
		views[i].OfflineCurrencyCode = code
	}
	return nil
}

func (s *CartService) UpdateQty(uid, itemID uint, qty int) (*model.CartItem, error) {
	return s.Update(uid, itemID, UpdateCartInput{Qty: &qty})
}

func (s *CartService) Update(uid, itemID uint, in UpdateCartInput) (*model.CartItem, error) {
	if in.Qty == nil && strings.TrimSpace(in.CurrencyCode) == "" && strings.TrimSpace(in.PayChannel) == "" {
		return nil, errors.New("没有要更新的字段")
	}
	var item model.CartItem
	if err := s.db.Where("id = ? AND user_id = ?", itemID, uid).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCartItemNotFound
		}
		return nil, err
	}
	qty := item.Qty
	if in.Qty != nil {
		if *in.Qty <= 0 {
			return nil, errors.New("数量必须大于 0")
		}
		qty = *in.Qty
	}
	if qty > item.Qty {
		if err := assertCartLimit(s.db, uid, item.ProductID, item.ID, qty); err != nil {
			return nil, err
		}
	}

	payTouched := strings.TrimSpace(in.CurrencyCode) != "" || strings.TrimSpace(in.PayChannel) != ""
	if !payTouched {
		item.Qty = qty
		item.LineTotalSnapshot = mulPriceByQty(item.UnitPriceSnapshot, qty)
		if err := s.db.Save(&item).Error; err != nil {
			return nil, err
		}
		return &item, nil
	}

	channel := item.PayChannel
	if strings.TrimSpace(in.PayChannel) != "" {
		got, err := NormalizePayChannel(in.PayChannel)
		if err != nil {
			return nil, err
		}
		channel = got
	}
	currencyCode := item.CurrencyCode
	if strings.TrimSpace(in.CurrencyCode) != "" {
		currencyCode = in.CurrencyCode
	}

	if s.pricing == nil {
		return nil, errors.New("pricing required")
	}
	addonCodes := decodeJSONStrings(item.AddonOptionCodes)
	pv, err := s.pricing.Preview(PreviewInput{
		SkuCode:          item.SkuCode,
		Qty:              qty,
		AddonOptionCodes: addonCodes,
		CurrencyCode:     currencyCode,
	})
	if err != nil {
		return nil, err
	}
	if !pv.Valid {
		return nil, errors.New(ViolationMessage(pv))
	}

	var sku model.Sku
	if err := s.db.Where("id = ? AND code = ?", item.SkuID, item.SkuCode).First(&sku).Error; err != nil {
		return nil, err
	}
	var cur model.Currency
	if err := s.db.Where("UPPER(code) = ?", strings.ToUpper(strings.TrimSpace(currencyCode))).
		First(&cur).Error; err != nil {
		return nil, err
	}
	if channel == model.PayChannelOffline {
		if _, err := AssertOfflineReady(s.db, sku, item.MerchantID, cur.ID); err != nil {
			return nil, err
		}
	}

	var existing model.CartItem
	err = s.db.Where(
		"user_id = ? AND sku_id = ? AND currency_id = ? AND addon_combo_hash = ? AND pay_channel = ? AND id <> ?",
		uid, item.SkuID, cur.ID, item.AddonComboHash, channel, item.ID,
	).First(&existing).Error
	switch {
	case err == nil:
		existing.Qty += qty
		existing.UnitPriceSnapshot = pv.UnitPriceFinal
		existing.LineTotalSnapshot = mulPriceByQty(pv.UnitPriceFinal, existing.Qty)
		txErr := s.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Save(&existing).Error; err != nil {
				return err
			}
			res := tx.Where("id = ? AND user_id = ?", item.ID, uid).Delete(&model.CartItem{})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrCartItemNotFound
			}
			return nil
		})
		if txErr != nil {
			return nil, txErr
		}
		return &existing, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		item.Qty = qty
		item.CurrencyID = cur.ID
		item.CurrencyCode = cur.Code
		item.PayChannel = channel
		item.UnitPriceSnapshot = pv.UnitPriceFinal
		item.LineTotalSnapshot = mulPriceByQty(pv.UnitPriceFinal, qty)
		if err := s.db.Save(&item).Error; err != nil {
			return nil, err
		}
		return &item, nil
	default:
		return nil, err
	}
}

func uniquePositiveIDs(ids []uint) []uint {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[uint]struct{}, len(ids))
	out := make([]uint, 0, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// UpdateCartPaymentInput PUT /me/cart/payment：把多条本人购物车行切到同一结算方式。
type UpdateCartPaymentInput struct {
	ItemIDs      []uint `json:"item_ids"`
	CurrencyCode string `json:"currency_code"`
	PayChannel   string `json:"pay_channel"`
}

func (s *CartService) UpdatePayment(uid uint, in UpdateCartPaymentInput) error {
	ids := uniquePositiveIDs(in.ItemIDs)
	if len(ids) == 0 {
		return errors.New("请选择要更新的购物车商品")
	}
	if strings.TrimSpace(in.CurrencyCode) == "" {
		return errors.New("请选择结算货币")
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		inner := *s
		inner.db = tx
		var rows []model.CartItem
		if err := tx.Where("user_id = ? AND id IN ?", uid, ids).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != len(ids) {
			return ErrCartItemNotFound
		}
		for _, id := range ids {
			var n int64
			if err := tx.Model(&model.CartItem{}).
				Where("id = ? AND user_id = ?", id, uid).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				// 同 SKU 切到同一通道时可能被合并删掉，跳过即可。
				continue
			}
			if _, err := inner.Update(uid, id, UpdateCartInput{
				CurrencyCode: in.CurrencyCode,
				PayChannel:   in.PayChannel,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *CartService) Remove(uid, itemID uint) error {
	res := s.db.Where("id = ? AND user_id = ?", itemID, uid).Delete(&model.CartItem{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrCartItemNotFound
	}
	return nil
}

func (s *CartService) Clear(uid uint) error {
	return s.db.Where("user_id = ?", uid).Delete(&model.CartItem{}).Error
}

// ===== 管理员侧 =====

type AdminCartListInput struct {
	UserID     uint
	MerchantID uint
	Keyword    string // username/nickname/product_name 模糊
	Page, Size int
}

type AdminCartUserSummary struct {
	UserID    uint      `json:"user_id"`
	Username  string    `json:"username"`
	Nickname  string    `json:"nickname"`
	Email     string    `json:"email"`
	ItemCount int       `json:"item_count"`
	TotalQty  int       `json:"total_qty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *CartService) AdminListUsers(in AdminCartListInput) ([]AdminCartUserSummary, int64, error) {
	if in.Page <= 0 {
		in.Page = 1
	}
	if in.Size <= 0 || in.Size > 200 {
		in.Size = 20
	}

	// 子查询：每个 user 的聚合
	type row struct {
		UserID    uint
		ItemCount int
		TotalQty  int
		UpdatedAt time.Time
		Username  string
		Nickname  string
		Email     string
	}

	q := s.db.Table("cart_items AS c").
		Select(`c.user_id AS user_id,
		        COUNT(c.id) AS item_count,
		        COALESCE(SUM(c.qty),0) AS total_qty,
		        MAX(c.updated_at) AS updated_at,
		        u.username AS username,
		        u.nickname AS nickname,
		        u.email AS email`).
		Joins("JOIN users u ON u.id = c.user_id").
		Group("c.user_id, u.username, u.nickname, u.email")

	if in.UserID > 0 {
		q = q.Where("c.user_id = ?", in.UserID)
	}
	if in.MerchantID > 0 {
		q = q.Where("c.merchant_id = ?", in.MerchantID)
	}
	if kw := strings.TrimSpace(in.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("u.username ILIKE ? OR u.nickname ILIKE ? OR EXISTS(SELECT 1 FROM cart_items ci WHERE ci.user_id=c.user_id AND ci.product_name ILIKE ?)",
			like, like, like)
	}

	// total
	var total int64
	if err := s.db.Table("(?) AS sub", q).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []row
	if err := q.Order("MAX(c.updated_at) DESC").
		Limit(in.Size).Offset((in.Page - 1) * in.Size).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}

	out := make([]AdminCartUserSummary, len(rows))
	for i, r := range rows {
		out[i] = AdminCartUserSummary{
			UserID: r.UserID, Username: r.Username, Nickname: r.Nickname, Email: r.Email,
			ItemCount: r.ItemCount, TotalQty: r.TotalQty, UpdatedAt: r.UpdatedAt,
		}
	}
	return out, total, nil
}

func (s *CartService) AdminGetUserCart(targetUID uint) ([]model.CartItem, error) {
	var items []model.CartItem
	err := s.db.Where("user_id = ?", targetUID).Order("updated_at DESC").Find(&items).Error
	return items, err
}

func (s *CartService) AdminRemoveItem(itemID uint) error {
	res := s.db.Where("id = ?", itemID).Delete(&model.CartItem{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrCartItemNotFound
	}
	return nil
}

func normalizeAddonCodes(codes []string) []string {
	out := append([]string(nil), codes...)
	sort.Strings(out)
	return out
}

func hashAddonCombo(codes []string) string {
	sum := sha256.Sum256([]byte(strings.Join(codes, ",")))
	return hex.EncodeToString(sum[:])
}

func decodeJSONStrings(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}
