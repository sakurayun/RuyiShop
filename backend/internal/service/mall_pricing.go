package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// 定价计算（pure）。Preview 与 CreateOrder 共用，保证一致。
// 设计参见 §2.2.17 / §11.3。
//
// 计算顺序：
//   base       = SkuPrice(sku, currency).price
//   for each fixed option:    delta = round( amount[currency_code], dp )
//   for each multiplier opt:  delta = round( base × rate, dp )       // 单独 round
//   addon_sum  = Σ delta
//   unit_final = round( base + addon_sum, dp )                       // 再 round 一次
//   line_total = round( unit_final × qty, dp )

type PricingService struct{ db *gorm.DB }

func NewMallPricing(db *gorm.DB) *PricingService { return &PricingService{db: db} }

// ===== 输入 / 输出 =====

type PreviewInput struct {
	SkuCode          string   `json:"sku_code"`
	Qty              int      `json:"qty"`
	AddonOptionCodes []string `json:"addon_option_codes"`
	CurrencyCode     string   `json:"currency_code"`
}

type AddonBreakdown struct {
	AddonCode   string `json:"addon_code"`
	OptionCode  string `json:"option_code"`
	Mode        string `json:"mode"`
	DeltaAmount string `json:"delta_amount"`
	DeltaRate   string `json:"delta_rate,omitempty"`
}

type Violation struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ViolationMessage 给买家看的不能下单原因：第一条违规的说明（不带机器码）。
func ViolationMessage(previews ...*PreviewResult) string {
	for _, pv := range previews {
		if pv != nil && !pv.Valid && len(pv.Violations) > 0 && pv.Violations[0].Message != "" {
			return pv.Violations[0].Message
		}
	}
	return "暂时不能购买，请刷新后重试"
}

type PreviewResult struct {
	Valid           bool             `json:"valid"`
	CurrencyCode    string           `json:"currency_code"`
	DecimalPlaces   int              `json:"decimal_places"`
	UnitBasePrice   string           `json:"unit_base_price"`
	AddonBreakdown  []AddonBreakdown `json:"addon_breakdown"`
	UnitAddonAmount string           `json:"unit_addon_amount"`
	UnitPriceFinal  string           `json:"unit_price_final"`
	LineTotal       string           `json:"line_total"`
	Violations      []Violation      `json:"violations"`

	// 内部携带，CreateOrder 复用，避免再查一遍
	resolved *resolvedPreview `json:"-"`
}

// resolvedPreview Preview 已查清的实体，CreateOrder 直接拿去落库
type resolvedPreview struct {
	Product   model.Product
	Sku       model.Sku
	SkuOpts   []model.SkuOption
	Currency  model.Currency
	BasePrice decimal.Decimal
	Picks     []pickedOption // 选中的增项选项已通过校验
	UnitFinal decimal.Decimal
	UnitAddon decimal.Decimal
	LineTotal decimal.Decimal
}

type pickedOption struct {
	Addon       model.ProductAddon
	Option      model.ProductAddonOption
	DeltaAmount decimal.Decimal
}

// ===== 主入口 =====

func (s *PricingService) Preview(in PreviewInput) (*PreviewResult, error) {
	if in.Qty <= 0 {
		return nil, errors.New("数量必须大于 0")
	}
	res := &PreviewResult{
		CurrencyCode:   strings.ToUpper(strings.TrimSpace(in.CurrencyCode)),
		AddonBreakdown: []AddonBreakdown{},
		Violations:     []Violation{},
	}

	// 1) Currency
	cur, err := s.lookupCurrency(res.CurrencyCode)
	if err != nil {
		res.Violations = append(res.Violations, Violation{"currency_not_found", err.Error()})
		return res, nil
	}
	res.DecimalPlaces = cur.DecimalPlaces
	dp := int32(cur.DecimalPlaces)

	// 2) SKU
	sku, err := s.lookupSku(in.SkuCode)
	if err != nil {
		res.Violations = append(res.Violations, Violation{"sku_not_found", err.Error()})
		return res, nil
	}
	if sku.Status != model.SkuStatusActive && sku.Status != model.SkuStatusSoldOut {
		res.Violations = append(res.Violations, Violation{"sku_unavailable", "该规格暂不可购"})
		// 继续算价，方便前端显示原因
	}
	if sku.Available() < in.Qty {
		res.Violations = append(res.Violations, Violation{"stock_short",
			"库存不足"})
	}

	// 3) Product
	var prod model.Product
	if err := s.db.First(&prod, sku.ProductID).Error; err != nil {
		return nil, err
	}
	// 只有已上架的商品能买：草稿、审核中、已下架的商品拿到 SKU 编码也不能加购 / 下单。
	if prod.Status != model.ProductStatusListed {
		res.Violations = append(res.Violations, Violation{"product_unavailable", "商品未上架或已下架"})
	}
	// 店铺被平台停用：商品不再出售——加购、下单、购物车结算、免费领取都经过这里（NV-35）。
	if ok, err := merchantEnabled(s.db, prod.MerchantID); err != nil {
		return nil, err
	} else if !ok {
		res.Violations = append(res.Violations, Violation{"merchant_disabled", ErrMerchantSuspended.Error()})
	}
	// 仅在B站购买：付费规格只在B站卖，0 元规格仍可免费领取；没有B站绑定时开关不生效。
	biliOnly := false
	if prod.BiliOnly {
		var count int64
		if err := s.db.Model(&model.BiliWorkshopBinding{}).Where("product_id = ? AND item_id <> ''", prod.ID).Count(&count).Error; err != nil {
			return nil, err
		}
		biliOnly = count > 0
	}
	// 每人限购：试算不知道是谁，只拦一次就超过限购的数量；已买过多少在下单 / 加购时按用户核对。
	if prod.PerUserLimit > 0 && in.Qty > prod.PerUserLimit {
		res.Violations = append(res.Violations, Violation{"per_user_limit", fmt.Sprintf("每人限购 %d 件", prod.PerUserLimit)})
	}

	// 4) Base price in currency
	var price model.SkuPrice
	err = s.db.Where("sku_id = ? AND currency_id = ? AND is_enabled = ?", sku.ID, cur.ID, true).
		First(&price).Error
	var base decimal.Decimal
	if err != nil {
		res.Violations = append(res.Violations, Violation{"sku_not_priced_in_currency",
			"这个规格暂不支持用 " + cur.Code + " 购买"})
		// base = 0，继续算 addons fixed 部分
	} else {
		base, _ = decimal.NewFromString(price.Price)
	}
	res.UnitBasePrice = roundDP(base, dp).String()

	// 5) Addons
	picks, breakdown := s.applyAddons(in.AddonOptionCodes, sku.ID, sku.ProductID, cur, base, dp, &res.Violations)
	res.AddonBreakdown = breakdown

	addonSum := decimal.Zero
	for _, p := range picks {
		addonSum = addonSum.Add(p.DeltaAmount)
	}
	addonSum = roundDP(addonSum, dp)
	res.UnitAddonAmount = addonSum.String()

	// 6) Unit / Line
	unit := roundDP(base.Add(addonSum), dp)
	if unit.IsNegative() {
		unit = decimal.Zero
		res.Violations = append(res.Violations, Violation{"price_negative", "计算后的单价为负，已强制为 0"})
	}
	line := roundDP(unit.Mul(decimal.NewFromInt(int64(in.Qty))), dp)
	if biliOnly && line.IsPositive() {
		res.Violations = append(res.Violations, Violation{"bili_only", ErrBiliOnly.Error()})
	}
	res.UnitPriceFinal = unit.String()
	res.LineTotal = line.String()
	res.Valid = len(res.Violations) == 0

	if res.Valid {
		res.resolved = &resolvedPreview{
			Product: prod, Sku: *sku, Currency: *cur,
			BasePrice: base, Picks: picks,
			UnitFinal: unit, UnitAddon: addonSum, LineTotal: line,
		}
		// 加载 SkuOption 用于生成 spec_text
		var opts []model.SkuOption
		s.db.Where("sku_id = ?", sku.ID).Find(&opts)
		res.resolved.SkuOpts = opts
	}
	return res, nil
}

func (s *PricingService) lookupCurrency(code string) (*model.Currency, error) {
	if code == "" {
		return nil, errors.New("未指定币种")
	}
	// 大小写不敏感匹配：与 SkuService.ReplacePrices 中 strings.ToUpper 的索引方式一致，
	// 避免前端传 "points" 而 DB 存 "POINTS"（或反之）时匹配失败。
	var cur model.Currency
	err := s.db.Where("UPPER(code) = ? AND is_enabled = ?", strings.ToUpper(code), true).
		First(&cur).Error
	if err == nil {
		return &cur, nil
	}
	// 买家（含访客）也会走到这里：不区分「不存在」与「已停用」，也不提后台地址。
	return nil, fmt.Errorf("结算方式 %s 暂时不可用，请换一种", strings.ToUpper(strings.TrimSpace(code)))
}

func (s *PricingService) lookupSku(code string) (*model.Sku, error) {
	if code == "" {
		return nil, errors.New("SKU 编码不能为空")
	}
	var sk model.Sku
	if err := s.db.Where("code = ?", code).First(&sk).Error; err != nil {
		return nil, errors.New("SKU 不存在")
	}
	return &sk, nil
}

// applyAddons 解析选中的 option_codes，做 fixed/multiplier 计算 + 各种校验。
// 返回选中的 picked 列表与展示用的 breakdown；违例追加到 vios。
func (s *PricingService) applyAddons(
	codes []string, skuID, productID uint,
	cur *model.Currency, base decimal.Decimal, dp int32,
	vios *[]Violation,
) ([]pickedOption, []AddonBreakdown) {
	picks := make([]pickedOption, 0, len(codes))
	breakdown := make([]AddonBreakdown, 0, len(codes))

	if len(codes) == 0 {
		return picks, breakdown
	}

	// 一次性把该商品下的 option (含其 addon group) 查回
	var options []model.ProductAddonOption
	err := s.db.Joins("JOIN product_addons ON product_addons.id = product_addon_options.addon_id").
		Where("product_addons.product_id = ? AND product_addons.is_enabled = ? AND product_addon_options.is_enabled = ?",
			productID, true, true).
		Where("product_addon_options.code IN ?", codes).
		Find(&options).Error
	if err != nil {
		if logger.L != nil {
			logger.L.Warn("pricing: addon lookup failed", "product", productID, "err", err)
		}
		*vios = append(*vios, Violation{"addon_lookup_failed", "加购项暂时无法读取，请稍后再试"})
		return picks, breakdown
	}

	// 取所有 addon group 一并加载（用于 name / select_mode / min_pick / max_pick）
	addonIDs := make([]uint, 0, len(options))
	for _, o := range options {
		addonIDs = append(addonIDs, o.AddonID)
	}
	addonMap := make(map[uint]model.ProductAddon)
	if len(addonIDs) > 0 {
		var groups []model.ProductAddon
		if err := s.db.Where("id IN ?", addonIDs).Find(&groups).Error; err == nil {
			for _, g := range groups {
				addonMap[g.ID] = g
			}
		}
	}

	// 检查是否有未识别的 code
	got := make(map[string]struct{}, len(options))
	for _, o := range options {
		got[o.Code] = struct{}{}
	}
	for _, code := range codes {
		if _, ok := got[code]; !ok {
			*vios = append(*vios, Violation{"addon_option_not_found", "未知的加购选项：" + code})
		}
	}

	// 按 addon group 校验 select_mode / min/max_pick
	picksByGroup := make(map[uint]int)
	for _, o := range options {
		picksByGroup[o.AddonID]++
	}
	for gid, n := range picksByGroup {
		ag := addonMap[gid]
		if ag.SelectMode == model.AddonSelectModeSingle && n > 1 {
			*vios = append(*vios, Violation{"addon_single_overpicked",
				"加购「" + addonLabel(ag.Name, ag.Code) + "」只能选一项"})
		}
		if ag.MinPick != nil && n < *ag.MinPick {
			*vios = append(*vios, Violation{"addon_min_pick", fmt.Sprintf("加购「%s」至少要选 %d 项", addonLabel(ag.Name, ag.Code), *ag.MinPick)})
		}
		if ag.MaxPick != nil && n > *ag.MaxPick {
			*vios = append(*vios, Violation{"addon_max_pick", fmt.Sprintf("加购「%s」最多选 %d 项", addonLabel(ag.Name, ag.Code), *ag.MaxPick)})
		}
	}

	// 逐项算 delta
	for _, o := range options {
		ag := addonMap[o.AddonID]
		// 选项级 SKU 范围
		if !optionAppliesToSku(o.ApplicableSkuIDs, skuID) {
			*vios = append(*vios, Violation{"addon_not_applicable",
				"加购「" + addonLabel(o.Label, o.Code) + "」不适用于这个规格"})
			continue
		}
		var delta decimal.Decimal
		var rateLabel string

		switch o.PriceDeltaMode {
		case model.AddonDeltaFixed:
			amount, err := extractAmountForCurrency(o.PriceDeltaAmount, cur.Code)
			if err != nil {
				*vios = append(*vios, Violation{"addon_not_priced",
					"加购「" + addonLabel(o.Label, o.Code) + "」暂不支持用 " + cur.Code + " 购买"})
				continue
			}
			delta = roundDP(amount, dp)

		case model.AddonDeltaMultiplier:
			rate, _ := decimal.NewFromString(o.PriceDeltaRate)
			delta = roundDP(base.Mul(rate), dp)
			rateLabel = rate.String()

		default:
			*vios = append(*vios, Violation{"addon_invalid_mode",
				"未知的差价模式：" + o.PriceDeltaMode})
			continue
		}

		picks = append(picks, pickedOption{Addon: ag, Option: o, DeltaAmount: delta})
		breakdown = append(breakdown, AddonBreakdown{
			AddonCode: ag.Code, OptionCode: o.Code,
			Mode: o.PriceDeltaMode, DeltaAmount: delta.String(),
			DeltaRate: rateLabel,
		})
	}
	return picks, breakdown
}

// extractAmountForCurrency 从 PriceDeltaAmount JSON 中读 currency_code 对应金额。
func extractAmountForCurrency(jsonStr, code string) (decimal.Decimal, error) {
	if strings.TrimSpace(jsonStr) == "" {
		return decimal.Zero, errors.New("empty")
	}
	var m map[string]json.Number
	if err := json.Unmarshal([]byte(jsonStr), &m); err != nil {
		return decimal.Zero, err
	}
	if v, ok := m[code]; ok {
		return decimal.NewFromString(string(v))
	}
	if v, ok := m[strings.ToUpper(code)]; ok {
		return decimal.NewFromString(string(v))
	}
	return decimal.Zero, errors.New("price_delta_amount 未指定币种")
}

// optionAppliesToSku 解析 applicable_sku_ids JSON []uint，空数组 = 全部适用。
func optionAppliesToSku(jsonStr string, skuID uint) bool {
	if strings.TrimSpace(jsonStr) == "" || strings.TrimSpace(jsonStr) == "[]" {
		return true
	}
	var ids []uint
	if err := json.Unmarshal([]byte(jsonStr), &ids); err != nil {
		// 字段坏掉时保守放行，避免错误的 jsonb 把已上架商品全部 break
		return true
	}
	if len(ids) == 0 {
		return true
	}
	for _, id := range ids {
		if id == skuID {
			return true
		}
	}
	return false
}

// roundDP §11.3 要求 half-up。
// shopspring/decimal 的 Round 默认 half-away-from-zero —— 对正数等价 half-up，
// 对负数（极少发生：rate_sum < 0 且基价较小）也偏离零方向，与产品对账直觉一致。
func roundDP(d decimal.Decimal, dp int32) decimal.Decimal {
	return d.Round(dp)
}

// addonLabel 给买家看的加购项名称（没有名称时才退回编码）。
func addonLabel(name, code string) string {
	if n := strings.TrimSpace(name); n != "" {
		return n
	}
	return code
}
