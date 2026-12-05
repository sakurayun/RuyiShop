package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SKU + SkuOption + SkuPrice + 笛卡尔积重建。
// 关键约束：
//   - (product_id, combo_hash) UNIQUE：同商品不允许两条 SKU 重复规格组合
//   - (sku_id, currency_id) UNIQUE：同 SKU 同币种只一条价
//   - 库存按 §11.2：stock_total / stock_reserved 两阶段；本文件仅提供"修改总量"接口

var (
	ErrSkuNotFound      = errors.New("SKU 不存在")
	ErrSkuCodeTaken     = errors.New("SKU 编码已被占用")
	ErrInvalidSkuStatus = errors.New("无效的 SKU 状态")
	ErrComboDuplicate   = errors.New("该商品下已存在相同规格组合的 SKU")
	ErrCurrencyMissing  = errors.New("批次中未找到对应币种")
	ErrInvalidPrice     = errors.New("无效的价格")
	// ErrAxisHasNoEnabledOption 必选规格轴下没有任何启用的选项，无法参与笛卡尔积
	ErrAxisHasNoEnabledOption = errors.New("规格轴没有可用选项")
)

type SkuService struct{ db *gorm.DB }

func NewMallSku(db *gorm.DB) *SkuService { return &SkuService{db: db} }

func (s *SkuService) SetOfflineTrade(productID, skuID uint, in SkuOfflineTradeInput) (*SkuView, error) {
	return NewOfflineTrade(s.db).SetSkuOffline(productID, skuID, in)
}

type SkuView struct {
	model.Sku
	Options []model.SkuOption `json:"options"`
	Prices  []model.SkuPrice  `json:"prices"`
	// MediaURLs 该 SKU 关联的轮播图（scope=sku，按 sort_order 排序）
	MediaURLs []string `json:"media_urls"`
	// SpecLabel 按规格轴顺序拼接的选项名，如「黑色 / L」；没有规格时为空（前端回退显示编码）。
	SpecLabel string `json:"spec_label"`
}

// === 查询 ===

func (s *SkuService) ListByProduct(productID uint) ([]SkuView, error) {
	var skus []model.Sku
	if err := s.db.Where("product_id = ?", productID).Order("id asc").Find(&skus).Error; err != nil {
		return nil, err
	}
	if len(skus) == 0 {
		return []SkuView{}, nil
	}
	ids := make([]uint, 0, len(skus))
	for _, sk := range skus {
		ids = append(ids, sk.ID)
	}
	var opts []model.SkuOption
	if err := s.db.Where("sku_id IN ?", ids).Find(&opts).Error; err != nil {
		return nil, err
	}
	var prices []model.SkuPrice
	if err := s.db.Where("sku_id IN ?", ids).Find(&prices).Error; err != nil {
		return nil, err
	}
	var mediaRows []model.ProductMedia
	if err := s.db.Where("scope = ? AND sku_id IN ?", model.MediaScopeSku, ids).
		Order("sort_order asc, id asc").Find(&mediaRows).Error; err != nil {
		return nil, err
	}
	mediaMap := make(map[uint][]string, len(mediaRows))
	for _, m := range mediaRows {
		if m.SkuID == nil {
			continue
		}
		mediaMap[*m.SkuID] = append(mediaMap[*m.SkuID], m.URL)
	}
	optMap := groupBySkuID(opts)
	priceMap := groupPriceBySkuID(prices)
	labels, err := s.specLabels(productID, optMap)
	if err != nil {
		return nil, err
	}
	out := make([]SkuView, 0, len(skus))
	for _, sk := range skus {
		o := optMap[sk.ID]
		if o == nil {
			o = []model.SkuOption{}
		}
		p := priceMap[sk.ID]
		if p == nil {
			p = []model.SkuPrice{}
		}
		urls := mediaMap[sk.ID]
		if urls == nil {
			urls = []string{}
		}
		out = append(out, SkuView{Sku: sk, Options: o, Prices: p, MediaURLs: urls, SpecLabel: labels[sk.ID]})
	}
	return out, nil
}

// specLabels 为每个 SKU 拼出可读的规格名（选项的 label，按轴的 sort_order 排序）。
func (s *SkuService) specLabels(productID uint, optMap map[uint][]model.SkuOption) (map[uint]string, error) {
	var axes []model.SpecAxis
	if err := s.db.Where("product_id = ?", productID).Order("sort_order asc, id asc").Find(&axes).Error; err != nil {
		return nil, err
	}
	out := map[uint]string{}
	if len(axes) == 0 {
		return out, nil
	}
	axisIDs := make([]uint, 0, len(axes))
	for _, a := range axes {
		axisIDs = append(axisIDs, a.ID)
	}
	var options []model.SpecOption
	if err := s.db.Select("id", "label").Where("axis_id IN ?", axisIDs).Find(&options).Error; err != nil {
		return nil, err
	}
	optLabel := make(map[uint]string, len(options))
	for _, o := range options {
		optLabel[o.ID] = strings.TrimSpace(o.Label)
	}
	for skuID, rows := range optMap {
		byAxis := make(map[uint]string, len(rows))
		for _, r := range rows {
			if r.OptionID != nil {
				byAxis[r.AxisID] = optLabel[*r.OptionID]
			}
		}
		parts := []string{}
		for _, a := range axes {
			if v := byAxis[a.ID]; v != "" {
				parts = append(parts, v)
			}
		}
		out[skuID] = strings.Join(parts, " / ")
	}
	return out, nil
}

func groupBySkuID(rows []model.SkuOption) map[uint][]model.SkuOption {
	m := make(map[uint][]model.SkuOption, len(rows))
	for _, r := range rows {
		m[r.SkuID] = append(m[r.SkuID], r)
	}
	return m
}

func groupPriceBySkuID(rows []model.SkuPrice) map[uint][]model.SkuPrice {
	m := make(map[uint][]model.SkuPrice, len(rows))
	for _, r := range rows {
		m[r.SkuID] = append(m[r.SkuID], r)
	}
	return m
}

// Get 读取单条 SKU。productID 为路由 :id 商品；校验 sku 归属该商品，
// 防止「自有商品 id + 他商品 skuId」的跨商品/跨租户越权（与 Bulk* 的 ProductID 校验一致）。
func (s *SkuService) Get(productID, id uint) (*SkuView, error) {
	var sk model.Sku
	if err := s.db.First(&sk, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSkuNotFound
		}
		return nil, err
	}
	if sk.ProductID != productID {
		return nil, ErrSkuNotFound
	}
	var opts []model.SkuOption
	s.db.Where("sku_id = ?", id).Find(&opts)
	var prices []model.SkuPrice
	s.db.Where("sku_id = ?", id).Find(&prices)
	urls, err := s.SkuMediaURLs(id)
	if err != nil {
		return nil, err
	}
	return &SkuView{Sku: sk, Options: opts, Prices: prices, MediaURLs: urls}, nil
}

// === Create / Update ===

type SkuInput struct {
	Code        string `json:"code"`
	Status      string `json:"status"`
	StockTotal  int    `json:"stock_total"`
	SafetyStock int    `json:"safety_stock"`
	WeightGram  int    `json:"weight_gram"`
	ExtraMeta   string `json:"extra_meta"`
	// CoverURL SKU 自定义封面（用户选中此 SKU 时优先替换商品封面/轮播首图）
	CoverURL string `json:"cover_url"`
	// MediaURLs SKU 维度的轮播图列表；非 nil 表示要替换；空切片表示清空 SKU 媒体
	MediaURLs []string              `json:"media_urls"`
	Options   []SkuOptionAssignment `json:"options"` // 每个 SpecAxis 选哪个 Option
}

type SkuOptionAssignment struct {
	AxisID   uint  `json:"axis_id"`
	OptionID *uint `json:"option_id"` // nil 当 axis is_required=false 时合法
}

// Create 单条 SKU。会算 combo_hash 并校验同商品下唯一。编码为空时由后端生成（p<商品ID>-随机）。
func (s *SkuService) Create(productID uint, in SkuInput) (*SkuView, error) {
	in.Code = strings.TrimSpace(in.Code)
	if in.Code == "" {
		code, err := newSkuCode(s.db, productID)
		if err != nil {
			return nil, err
		}
		in.Code = code
	}
	status := in.Status
	if status == "" {
		status = model.SkuStatusHidden
	}
	if !validSkuStatus(status) {
		return nil, ErrInvalidSkuStatus
	}
	hash := computeComboHash(in.Options)

	var view *SkuView
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// 唯一性
		var c int64
		if err := tx.Model(&model.Sku{}).Where("product_id = ? AND combo_hash = ?", productID, hash).
			Count(&c).Error; err != nil {
			return err
		}
		if c > 0 {
			return ErrComboDuplicate
		}
		extraMeta := in.ExtraMeta
		if strings.TrimSpace(extraMeta) == "" {
			extraMeta = "{}"
		}
		sk := model.Sku{
			ProductID: productID, Code: strings.TrimSpace(in.Code), ComboHash: hash,
			Status: status, StockTotal: in.StockTotal, SafetyStock: in.SafetyStock,
			WeightGram: in.WeightGram, ExtraMeta: extraMeta,
			CoverURL: strings.TrimSpace(in.CoverURL),
		}
		if err := tx.Create(&sk).Error; err != nil {
			if isUniqueViolation(err) {
				return ErrSkuCodeTaken
			}
			return err
		}
		for _, opt := range in.Options {
			row := model.SkuOption{SkuID: sk.ID, AxisID: opt.AxisID, OptionID: opt.OptionID}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		if in.MediaURLs != nil {
			if err := replaceSkuMedia(tx, productID, sk.ID, in.MediaURLs); err != nil {
				return err
			}
		}
		view = &SkuView{Sku: sk}
		view.Options = make([]model.SkuOption, 0, len(in.Options))
		for _, opt := range in.Options {
			view.Options = append(view.Options, model.SkuOption{SkuID: sk.ID, AxisID: opt.AxisID, OptionID: opt.OptionID})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return view, nil
}

// UpdateMeta 修改 SKU 描述性字段（不动 options/prices/stock_reserved）。
type SkuUpdateInput struct {
	Code        string  `json:"code"`
	Status      string  `json:"status"`
	StockTotal  *int    `json:"stock_total"`
	SafetyStock *int    `json:"safety_stock"`
	WeightGram  *int    `json:"weight_gram"`
	Memo        *string `json:"memo"`
	ExtraMeta   string  `json:"extra_meta"`
	// CoverURL nil 不动；非 nil（包括空字符串）按值设置
	CoverURL *string `json:"cover_url"`
	// MediaURLs nil 不动；非 nil 整批替换 scope=sku 媒体
	MediaURLs *[]string `json:"media_urls"`
}

func (s *SkuService) UpdateMeta(productID, id uint, in SkuUpdateInput) (*SkuView, error) {
	var sk model.Sku
	if err := s.db.First(&sk, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSkuNotFound
		}
		return nil, err
	}
	if sk.ProductID != productID {
		return nil, ErrSkuNotFound
	}
	updates := map[string]any{}
	if strings.TrimSpace(in.Code) != "" {
		updates["code"] = in.Code
	}
	if in.Status != "" {
		if !validSkuStatus(in.Status) {
			return nil, ErrInvalidSkuStatus
		}
		updates["status"] = in.Status
	}
	if in.StockTotal != nil {
		if *in.StockTotal < sk.StockReserved {
			return nil, fmt.Errorf("总库存 (%d) 不能低于已冻结库存 (%d)",
				*in.StockTotal, sk.StockReserved)
		}
		updates["stock_total"] = *in.StockTotal
	}
	if in.SafetyStock != nil {
		updates["safety_stock"] = *in.SafetyStock
	}
	if in.WeightGram != nil {
		updates["weight_gram"] = *in.WeightGram
	}
	if in.Memo != nil {
		updates["memo"] = *in.Memo
	}
	if strings.TrimSpace(in.ExtraMeta) != "" {
		updates["extra_meta"] = in.ExtraMeta
	}
	if in.CoverURL != nil {
		updates["cover_url"] = strings.TrimSpace(*in.CoverURL)
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&sk).Updates(updates).Error; err != nil {
			if isUniqueViolation(err) {
				return ErrSkuCodeTaken
			}
			return err
		}
		if in.MediaURLs != nil {
			if err := replaceSkuMedia(tx, sk.ProductID, sk.ID, *in.MediaURLs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Get(productID, id)
}

// replaceSkuMedia 整批替换 scope=sku 媒体（kind=gallery, sort_order 按入参顺序）
func replaceSkuMedia(tx *gorm.DB, productID, skuID uint, urls []string) error {
	if err := tx.Where("product_id = ? AND scope = ? AND sku_id = ?",
		productID, model.MediaScopeSku, skuID).Delete(&model.ProductMedia{}).Error; err != nil {
		return err
	}
	for i, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		sid := skuID
		row := model.ProductMedia{
			ProductID: productID, Kind: model.MediaKindGallery, URL: u,
			SortOrder: i, Scope: model.MediaScopeSku, SkuID: &sid,
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// SkuMediaURLs 返回某 SKU 关联的 scope=sku 媒体 URL（按 sort_order 升序）
func (s *SkuService) SkuMediaURLs(skuID uint) ([]string, error) {
	var rows []model.ProductMedia
	if err := s.db.Where("scope = ? AND sku_id = ?", model.MediaScopeSku, skuID).
		Order("sort_order asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	urls := make([]string, 0, len(rows))
	for _, r := range rows {
		urls = append(urls, r.URL)
	}
	return urls, nil
}

// SetStock 直接设置 stock_total（管理端调整库存上限）。
// 不允许低于 stock_reserved，避免账实失衡。
func (s *SkuService) SetStock(productID, id uint, total int) (*SkuView, error) {
	var sk model.Sku
	if err := s.db.First(&sk, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSkuNotFound
		}
		return nil, err
	}
	if sk.ProductID != productID {
		return nil, ErrSkuNotFound
	}
	if total < sk.StockReserved {
		return nil, fmt.Errorf("总库存 (%d) 不能低于已冻结库存 (%d)",
			total, sk.StockReserved)
	}
	if err := s.db.Model(&sk).Updates(map[string]any{
		"stock_total":   total,
		"stock_version": gorm.Expr("stock_version + 1"),
	}).Error; err != nil {
		return nil, err
	}
	return s.Get(productID, id)
}

func (s *SkuService) Delete(productID, id uint) error {
	var sk model.Sku
	if err := s.db.First(&sk, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSkuNotFound
		}
		return err
	}
	if sk.ProductID != productID {
		return ErrSkuNotFound
	}
	if sk.StockReserved > 0 {
		return errors.New("该规格存在冻结库存，无法删除")
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("sku_id = ?", id).Delete(&model.SkuOption{}).Error; err != nil {
			return err
		}
		if err := tx.Where("sku_id = ?", id).Delete(&model.SkuPrice{}).Error; err != nil {
			return err
		}
		if err := tx.Where("scope = ? AND sku_id = ?", model.MediaScopeSku, id).
			Delete(&model.ProductMedia{}).Error; err != nil {
			return err
		}
		// 指向已删规格的B站兑换绑定兑换不了，还占着唯一索引，不让这个B站规格再绑到别处。
		if err := tx.Where("sku_id = ?", id).Delete(&model.BiliWorkshopBinding{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.Sku{}, id).Error
	})
}

// === 价格批改 ===

type SkuPriceItem struct {
	CurrencyCode   string `json:"currency_code"`
	Price          string `json:"price"`
	CompareAtPrice string `json:"compare_at_price"`
	IsEnabled      *bool  `json:"is_enabled"`
}

type ReplacePricesInput struct {
	Prices []SkuPriceItem `json:"prices"`
}

// ReplacePrices 整批替换 SKU 多币种价：传入列表为最终全集；
// 列表外的 (sku, currency) 会被删除；列表内按 currency_code upsert。
func (s *SkuService) ReplacePrices(productID, skuID uint, in ReplacePricesInput) ([]model.SkuPrice, error) {
	if _, err := s.Get(productID, skuID); err != nil {
		return nil, err
	}
	// 取所有 currencies 索引
	var currencies []model.Currency
	if err := s.db.Find(&currencies).Error; err != nil {
		return nil, err
	}
	codeMap := make(map[string]model.Currency, len(currencies))
	for _, c := range currencies {
		codeMap[strings.ToUpper(c.Code)] = c
	}

	type want struct {
		row model.SkuPrice
	}
	wants := make(map[uint]want, len(in.Prices))
	for _, item := range in.Prices {
		cur, ok := codeMap[strings.ToUpper(item.CurrencyCode)]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrCurrencyMissing, item.CurrencyCode)
		}
		price, err := decimal.NewFromString(item.Price)
		if err != nil || price.IsNegative() {
			return nil, fmt.Errorf("%w: currency=%s price=%s", ErrInvalidPrice, item.CurrencyCode, item.Price)
		}
		compare := ""
		if strings.TrimSpace(item.CompareAtPrice) != "" {
			cp, err := decimal.NewFromString(item.CompareAtPrice)
			if err != nil || cp.IsNegative() {
				return nil, fmt.Errorf("%w: compare_at=%s", ErrInvalidPrice, item.CompareAtPrice)
			}
			compare = cp.String()
		}
		enabled := true
		if item.IsEnabled != nil {
			enabled = *item.IsEnabled
		}
		wants[cur.ID] = want{row: model.SkuPrice{
			SkuID: skuID, CurrencyID: cur.ID,
			Price: price.String(), CompareAtPrice: model.NullableNumeric(compare), IsEnabled: enabled,
		}}
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// 删除不在 want 中的旧价
		if len(wants) == 0 {
			return tx.Where("sku_id = ?", skuID).Delete(&model.SkuPrice{}).Error
		}
		keepIDs := make([]uint, 0, len(wants))
		for cid := range wants {
			keepIDs = append(keepIDs, cid)
		}
		if err := tx.Where("sku_id = ? AND currency_id NOT IN ?", skuID, keepIDs).
			Delete(&model.SkuPrice{}).Error; err != nil {
			return err
		}
		// upsert
		for _, w := range wants {
			row := w.row
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "sku_id"}, {Name: "currency_id"}},
				DoUpdates: clause.AssignmentColumns([]string{"price", "compare_at_price", "is_enabled"}),
			}).Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var prices []model.SkuPrice
	err = s.db.Where("sku_id = ?", skuID).Find(&prices).Error
	return prices, err
}

// === 批量操作 ===

// BulkResult 描述批量操作结果：成功的 SKU id 列表 + 失败明细。
// 调用方决定 HTTP 层是否 200/部分失败；service 层不会因为某条失败而回滚其他成功条目。
type BulkResult struct {
	Success []uint           `json:"success"`
	Failed  []BulkFailedItem `json:"failed"`
}

type BulkFailedItem struct {
	SkuID  uint   `json:"sku_id"`
	Reason string `json:"reason"`
}

// BulkSetStatus 批量切换 active/hidden。仅接受这两种状态；sold_out 由库存自然驱动。
// 校验所有 SKU 必须属于 productID，否则该条记 failed。
func (s *SkuService) BulkSetStatus(productID uint, skuIDs []uint, status string) (BulkResult, error) {
	res := BulkResult{Success: []uint{}, Failed: []BulkFailedItem{}}
	if len(skuIDs) == 0 {
		return res, errors.New("sku_ids 不能为空")
	}
	if status != model.SkuStatusActive && status != model.SkuStatusHidden {
		return res, ErrInvalidSkuStatus
	}
	for _, id := range skuIDs {
		var sk model.Sku
		if err := s.db.First(&sk, id).Error; err != nil {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: id, Reason: "SKU 不存在"})
			continue
		}
		if sk.ProductID != productID {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: id, Reason: "SKU 不属于该商品"})
			continue
		}
		if err := s.db.Model(&sk).Update("status", status).Error; err != nil {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: id, Reason: err.Error()})
			continue
		}
		res.Success = append(res.Success, id)
	}
	return res, nil
}

// BulkSetStock mode=set 时直接覆盖；mode=delta 时基于当前 stock_total 加减。
// 任一条结果 < stock_reserved 则该条失败，其它继续。
func (s *SkuService) BulkSetStock(productID uint, skuIDs []uint, mode string, value int) (BulkResult, error) {
	res := BulkResult{Success: []uint{}, Failed: []BulkFailedItem{}}
	if len(skuIDs) == 0 {
		return res, errors.New("sku_ids 不能为空")
	}
	if mode != "set" && mode != "delta" {
		return res, fmt.Errorf("无效的 mode: %s", mode)
	}
	for _, id := range skuIDs {
		err := s.db.Transaction(func(tx *gorm.DB) error {
			var sk model.Sku
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&sk, id).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrSkuNotFound
				}
				return err
			}
			if sk.ProductID != productID {
				return errors.New("SKU 不属于该商品")
			}
			newTotal := value
			if mode == "delta" {
				newTotal = sk.StockTotal + value
			}
			if newTotal < sk.StockReserved {
				return fmt.Errorf("总库存 (%d) 不能低于已冻结库存 (%d)", newTotal, sk.StockReserved)
			}
			if newTotal < 0 {
				return errors.New("总库存不能为负")
			}
			return tx.Model(&sk).Updates(map[string]any{
				"stock_total":   newTotal,
				"stock_version": gorm.Expr("stock_version + 1"),
			}).Error
		})
		if err != nil {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: id, Reason: err.Error()})
			continue
		}
		res.Success = append(res.Success, id)
	}
	return res, nil
}

// BulkSetPrices 按 currency_code 部分 upsert：传入的币种覆盖（INSERT 或 UPDATE），
// 未传入的币种保持各 SKU 原值。和单 SKU PriceForm 的整体替换语义不同。
func (s *SkuService) BulkSetPrices(productID uint, skuIDs []uint, items []SkuPriceItem) (BulkResult, error) {
	res := BulkResult{Success: []uint{}, Failed: []BulkFailedItem{}}
	if len(skuIDs) == 0 {
		return res, errors.New("sku_ids 不能为空")
	}
	if len(items) == 0 {
		return res, errors.New("currencies 不能为空")
	}
	// 预解析币种 + 价格
	var currencies []model.Currency
	if err := s.db.Find(&currencies).Error; err != nil {
		return res, err
	}
	codeMap := make(map[string]model.Currency, len(currencies))
	for _, c := range currencies {
		codeMap[strings.ToUpper(c.Code)] = c
	}
	type parsed struct {
		currencyID     uint
		price          string
		compareAtPrice string
		isEnabled      bool
	}
	prepared := make([]parsed, 0, len(items))
	for _, item := range items {
		cur, ok := codeMap[strings.ToUpper(item.CurrencyCode)]
		if !ok {
			return res, fmt.Errorf("%w: %s", ErrCurrencyMissing, item.CurrencyCode)
		}
		price, err := decimal.NewFromString(item.Price)
		if err != nil || price.IsNegative() {
			return res, fmt.Errorf("%w: currency=%s price=%s", ErrInvalidPrice, item.CurrencyCode, item.Price)
		}
		compare := ""
		if strings.TrimSpace(item.CompareAtPrice) != "" {
			cp, err := decimal.NewFromString(item.CompareAtPrice)
			if err != nil || cp.IsNegative() {
				return res, fmt.Errorf("%w: compare_at=%s", ErrInvalidPrice, item.CompareAtPrice)
			}
			compare = cp.String()
		}
		enabled := true
		if item.IsEnabled != nil {
			enabled = *item.IsEnabled
		}
		prepared = append(prepared, parsed{
			currencyID:     cur.ID,
			price:          price.String(),
			compareAtPrice: compare,
			isEnabled:      enabled,
		})
	}

	for _, id := range skuIDs {
		var sk model.Sku
		if err := s.db.First(&sk, id).Error; err != nil {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: id, Reason: "SKU 不存在"})
			continue
		}
		if sk.ProductID != productID {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: id, Reason: "SKU 不属于该商品"})
			continue
		}
		err := s.db.Transaction(func(tx *gorm.DB) error {
			for _, p := range prepared {
				row := model.SkuPrice{
					SkuID:          id,
					CurrencyID:     p.currencyID,
					Price:          p.price,
					CompareAtPrice: model.NullableNumeric(p.compareAtPrice),
					IsEnabled:      p.isEnabled,
				}
				if err := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "sku_id"}, {Name: "currency_id"}},
					DoUpdates: clause.AssignmentColumns([]string{"price", "compare_at_price", "is_enabled"}),
				}).Create(&row).Error; err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			res.Failed = append(res.Failed, BulkFailedItem{SkuID: id, Reason: err.Error()})
			continue
		}
		res.Success = append(res.Success, id)
	}
	return res, nil
}

// === 笛卡尔积重建 ===

// Rebuild 根据 product 现有 spec_axes（is_enabled=true）笛卡尔积 + 已存在 SKU 进行幂等补齐。
//
//  1. 取所有 enabled 轴 + enabled options
//  2. 必选轴：每条组合 = 各轴选一个 option；可选轴：再加一份 option_id=nil 的取值
//  3. 拼 combo_hash；如果该 hash 已存在 SKU → 跳过（不动现有 SKU 的字段、价格、库存、媒体）
//  4. 不存在则新建一条 hidden / stock=0 的 SKU
//  5. 价格模板：从现有 SKU 中挑一条作为价格"模板"，按 (currency_id, price, compare_at_price)
//     复制到新建 SKU；复制后的价格统一 IsEnabled=false，强制管理员"重新改价"后才会启用。
//     模板挑选规则：优先取启用价数量最多的；同数量取 ID 较大者（最近创建）；都没启用价时取总价数最多者；
//     全商品都没价 → 不复制（与旧行为一致）。
//     新建 SKU 的 Memo 标注"自动补齐：已复制 X 条价格模板（停用），请核对后启用"。
//
// 必选轴若没有任何启用选项 → 笛卡尔积无法生成任何组合，返回 ErrAxisHasNoEnabledOption（带轴名）；
// 可选轴若没有启用选项 → 跳过该轴（视为本批不参与），不会让整体 created=0/skipped=0 静默失败。
//
// 返回 (created, skipped, priced) 三个数量；priced = 自动复制了价格模板的新 SKU 数量。
func (s *SkuService) Rebuild(productID uint) (int, int, int, error) {
	res, err := s.RebuildWith(productID, RebuildOptions{})
	if err != nil {
		return 0, 0, 0, err
	}
	return res.Created, res.Skipped, res.Priced, nil
}

// SkuDefaults 「生成 SKU」时给新 SKU 的初始值：直接可售，不用再逐个改价、改库存、开售。
type SkuDefaults struct {
	// Status active（直接在售）或 hidden（先不卖）；空 = active。
	Status     string         `json:"status"`
	StockTotal int            `json:"stock_total"`
	Prices     []SkuPriceItem `json:"prices"`
}

// RebuildOptions 生成 SKU 的选项。
type RebuildOptions struct {
	// DryRun 只算会新建几个，不写库（前端对话框 / MCP 预览）。
	DryRun bool `json:"dry_run"`
	// Defaults 非空时新 SKU 用这些值（价格启用）；为空保持旧行为：停售、库存 0、复制停用的价格模板。
	Defaults *SkuDefaults `json:"defaults"`
}

// RebuildResult 生成结果。
type RebuildResult struct {
	Created    int    `json:"created"`
	Skipped    int    `json:"skipped"`
	Priced     int    `json:"priced"`
	CreatedIDs []uint `json:"created_ids"`
	// WouldCreate DryRun 时将新建的数量。
	WouldCreate int  `json:"would_create"`
	DryRun      bool `json:"dry_run,omitempty"`
}

// RebuildWith 同 Rebuild，可带默认值 / 只预览。商品没有任何启用的规格轴且还没有 SKU 时，建一个「默认 SKU」
// （空组合：只有一种规格的商品），不用再为了建 SKU 编一个假规格。
func (s *SkuService) RebuildWith(productID uint, opts RebuildOptions) (*RebuildResult, error) {
	res := &RebuildResult{CreatedIDs: []uint{}, DryRun: opts.DryRun}
	var defaults []model.SkuPrice
	status := model.SkuStatusHidden
	stock := 0
	if d := opts.Defaults; d != nil {
		status = d.Status
		if status == "" {
			status = model.SkuStatusActive
		}
		if status != model.SkuStatusActive && status != model.SkuStatusHidden {
			return nil, ErrInvalidSkuStatus
		}
		if d.StockTotal < 0 {
			return nil, skuInputError("库存不能为负")
		}
		stock = d.StockTotal
		parsed, err := s.parsePriceItems(d.Prices)
		if err != nil {
			return nil, err
		}
		defaults = parsed
	}

	var axes []model.SpecAxis
	if err := s.db.Where("product_id = ? AND is_enabled = ?", productID, true).
		Order("sort_order asc, id asc").Find(&axes).Error; err != nil {
		return nil, err
	}
	var existing []model.Sku
	if err := s.db.Where("product_id = ?", productID).Find(&existing).Error; err != nil {
		return nil, err
	}
	type assignment = SkuOptionAssignment
	var combos [][]assignment
	if len(axes) == 0 {
		if len(existing) > 0 {
			res.Skipped = len(existing)
			return res, nil
		}
		combos = [][]assignment{{}} // 默认 SKU
	} else {
		axisIDs := make([]uint, 0, len(axes))
		for _, a := range axes {
			axisIDs = append(axisIDs, a.ID)
		}
		var optRows []model.SpecOption
		if err := s.db.Where("axis_id IN ? AND is_enabled = ?", axisIDs, true).
			Order("axis_id asc, sort_order asc, id asc").Find(&optRows).Error; err != nil {
			return nil, err
		}
		byAxis := make(map[uint][]model.SpecOption, len(axes))
		for _, o := range optRows {
			byAxis[o.AxisID] = append(byAxis[o.AxisID], o)
		}
		// 笛卡尔积
		combos = [][]assignment{{}}
		for _, axis := range axes {
			options := byAxis[axis.ID]
			// 必选轴没有任何启用选项 → 整批无法生成 SKU，明确报错而不是静默清空 combos
			if len(options) == 0 && axis.IsRequired {
				return nil, fmt.Errorf("%w: %s(code=%s)", ErrAxisHasNoEnabledOption, axis.Name, axis.Code)
			}
			// 可选轴没有启用选项时，仅产生一份 option_id=nil 的取值（等价于"不选此轴"）
			var nextLevel [][]assignment
			for _, base := range combos {
				for _, opt := range options {
					oid := opt.ID
					cp := append(append([]assignment{}, base...), assignment{AxisID: axis.ID, OptionID: &oid})
					nextLevel = append(nextLevel, cp)
				}
				if !axis.IsRequired {
					cp := append(append([]assignment{}, base...), assignment{AxisID: axis.ID, OptionID: nil})
					nextLevel = append(nextLevel, cp)
				}
			}
			combos = nextLevel
		}
	}

	existSet := make(map[string]struct{}, len(existing))
	for _, sk := range existing {
		existSet[sk.ComboHash] = struct{}{}
	}
	if opts.DryRun {
		for _, combo := range combos {
			if _, ok := existSet[computeComboHash(combo)]; ok {
				res.Skipped++
			} else {
				res.WouldCreate++
			}
		}
		return res, nil
	}

	// 没给默认值：从现有 SKU 中选价格模板（启用价最多者优先），复制为停用价。
	var templatePrices []model.SkuPrice
	if opts.Defaults == nil {
		var err error
		if templatePrices, err = s.pickPriceTemplate(existing); err != nil {
			return nil, err
		}
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		for i, combo := range combos {
			h := computeComboHash(combo)
			if _, ok := existSet[h]; ok {
				res.Skipped++
				continue
			}
			code := fmt.Sprintf("p%d-auto-%s", productID, h[:8])
			// 防同事务里两条 SKU 撞上同 hash（理论上笛卡尔积不会，但代码加一道兜底）
			existSet[h] = struct{}{}
			sk := model.Sku{
				ProductID: productID, Code: code, ComboHash: h,
				Status: status, StockTotal: stock, ExtraMeta: "{}",
			}
			if len(templatePrices) > 0 {
				sk.Memo = fmt.Sprintf(
					"自动补齐：已复制 %d 条价格模板（停用），请核对币种/金额后启用。",
					len(templatePrices),
				)
			}
			if err := tx.Create(&sk).Error; err != nil {
				return fmt.Errorf("create sku #%d: %w", i, err)
			}
			for _, asn := range combo {
				row := model.SkuOption{SkuID: sk.ID, AxisID: asn.AxisID, OptionID: asn.OptionID}
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
			}
			prices := defaults
			if opts.Defaults == nil {
				// 复制价格模板：保留 currency_id / price / compare_at_price，统一 is_enabled=false
				// 让管理员"重新改价格"启用后再上架。
				prices = make([]model.SkuPrice, 0, len(templatePrices))
				for _, tp := range templatePrices {
					prices = append(prices, model.SkuPrice{CurrencyID: tp.CurrencyID, Price: tp.Price,
						CompareAtPrice: tp.CompareAtPrice, IsEnabled: false})
				}
			}
			for _, p := range prices {
				row := p
				row.ID, row.SkuID = 0, sk.ID
				enabled := row.IsEnabled // Create 会用库里的默认值（true）回填这个字段，先记下来
				if err := tx.Create(&row).Error; err != nil {
					return fmt.Errorf("copy price for sku #%d: %w", i, err)
				}
				// is_enabled 默认 true：停用的模板价要显式写 false。
				if !enabled {
					if err := tx.Model(&row).Update("is_enabled", false).Error; err != nil {
						return err
					}
				}
			}
			if len(prices) > 0 {
				res.Priced++
			}
			res.Created++
			res.CreatedIDs = append(res.CreatedIDs, sk.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// parsePriceItems 校验并解析一组按币种代码给的价格（模板行：SkuID 为 0）。
func (s *SkuService) parsePriceItems(items []SkuPriceItem) ([]model.SkuPrice, error) {
	if len(items) == 0 {
		return nil, nil
	}
	var currencies []model.Currency
	if err := s.db.Find(&currencies).Error; err != nil {
		return nil, err
	}
	codeMap := make(map[string]model.Currency, len(currencies))
	for _, c := range currencies {
		codeMap[strings.ToUpper(c.Code)] = c
	}
	out := make([]model.SkuPrice, 0, len(items))
	seen := map[uint]bool{}
	for _, item := range items {
		cur, ok := codeMap[strings.ToUpper(strings.TrimSpace(item.CurrencyCode))]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrCurrencyMissing, item.CurrencyCode)
		}
		if seen[cur.ID] {
			return nil, skuInputError(fmt.Sprintf("币种 %s 重复", item.CurrencyCode))
		}
		seen[cur.ID] = true
		price, err := decimal.NewFromString(strings.TrimSpace(item.Price))
		if err != nil || price.IsNegative() {
			return nil, fmt.Errorf("%w: currency=%s price=%s", ErrInvalidPrice, item.CurrencyCode, item.Price)
		}
		compare := ""
		if strings.TrimSpace(item.CompareAtPrice) != "" {
			cp, err := decimal.NewFromString(strings.TrimSpace(item.CompareAtPrice))
			if err != nil || cp.IsNegative() {
				return nil, fmt.Errorf("%w: compare_at=%s", ErrInvalidPrice, item.CompareAtPrice)
			}
			compare = cp.String()
		}
		enabled := true
		if item.IsEnabled != nil {
			enabled = *item.IsEnabled
		}
		out = append(out, model.SkuPrice{CurrencyID: cur.ID, Price: price.String(),
			CompareAtPrice: model.NullableNumeric(compare), IsEnabled: enabled})
	}
	return out, nil
}

// pickPriceTemplate 在 existing 中挑一条 SKU 的价格作为新 SKU 的复制模板。
// 排序：1) 启用价数量降序；2) 同数量时取总价数降序；3) 再同时取 ID 降序（最近创建优先）。
// 返回的切片可直接逐条创建（不含 ID/Base 等字段；调用方需自行设置 SkuID 与 IsEnabled）。
func (s *SkuService) pickPriceTemplate(existing []model.Sku) ([]model.SkuPrice, error) {
	if len(existing) == 0 {
		return nil, nil
	}
	ids := make([]uint, 0, len(existing))
	for _, sk := range existing {
		ids = append(ids, sk.ID)
	}
	var prices []model.SkuPrice
	if err := s.db.Where("sku_id IN ?", ids).Find(&prices).Error; err != nil {
		return nil, err
	}
	if len(prices) == 0 {
		return nil, nil
	}
	bySku := make(map[uint][]model.SkuPrice, len(existing))
	enabledCnt := make(map[uint]int, len(existing))
	for _, p := range prices {
		bySku[p.SkuID] = append(bySku[p.SkuID], p)
		if p.IsEnabled {
			enabledCnt[p.SkuID]++
		}
	}
	var bestID uint
	bestEnabled, bestTotal := -1, -1
	for _, sk := range existing {
		en := enabledCnt[sk.ID]
		tot := len(bySku[sk.ID])
		if en > bestEnabled ||
			(en == bestEnabled && tot > bestTotal) ||
			(en == bestEnabled && tot == bestTotal && sk.ID > bestID) {
			bestID = sk.ID
			bestEnabled = en
			bestTotal = tot
		}
	}
	if bestID == 0 || bestTotal <= 0 {
		return nil, nil
	}
	return bySku[bestID], nil
}

// === 工具 ===

func validSkuStatus(s string) bool {
	switch s {
	case model.SkuStatusActive, model.SkuStatusSoldOut, model.SkuStatusHidden:
		return true
	}
	return false
}

// computeComboHash 把 (axis_id, option_id) 对按 axis_id 升序排序后做 SHA-256，取全 hex（64 字节）。
// option_id 为 nil 时填 0；保证"任意轴可选不参与"也有稳定 hash。
func computeComboHash(opts []SkuOptionAssignment) string {
	cp := make([]SkuOptionAssignment, len(opts))
	copy(cp, opts)
	sort.SliceStable(cp, func(i, j int) bool { return cp[i].AxisID < cp[j].AxisID })
	parts := make([]string, 0, len(cp))
	for _, o := range cp {
		oid := uint(0)
		if o.OptionID != nil {
			oid = *o.OptionID
		}
		parts = append(parts, fmt.Sprintf("%d:%d", o.AxisID, oid))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}
