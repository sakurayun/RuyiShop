package service

import (
	"errors"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// 增项组 + 选项 CRUD。设计参见 §2.2.16 + §11.8。

var (
	ErrAddonNotFound       = errors.New("加购项不存在")
	ErrAddonOptionNotFound = errors.New("加购选项不存在")
	ErrInvalidSelectMode   = errors.New("select_mode 必须是 single 或 multi")
	ErrInvalidDeltaMode    = errors.New("price_delta_mode 必须是 fixed 或 multiplier")
	ErrInvalidRate         = errors.New("price_delta_rate 超出范围 [-0.9, 10.0]")
)

type AddonService struct{ db *gorm.DB }

func NewMallAddon(db *gorm.DB) *AddonService { return &AddonService{db: db} }

// === 组 ===

type AddonInput struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SelectMode  string `json:"select_mode"`
	IsRequired  *bool  `json:"is_required"`
	MinPick     *int   `json:"min_pick"`
	MaxPick     *int   `json:"max_pick"`
	SortOrder   int    `json:"sort_order"`
	IsEnabled   *bool  `json:"is_enabled"`
	// DisplayMode "text" / "color"；空保持现值
	DisplayMode string `json:"display_mode"`
}

func validSelectMode(m string) bool {
	return m == model.AddonSelectModeSingle || m == model.AddonSelectModeMulti
}

func (s *AddonService) ListByProduct(productID uint, onlyEnabled bool) ([]model.ProductAddon, error) {
	q := s.db.Where("product_id = ?", productID)
	if onlyEnabled {
		q = q.Where("is_enabled = ?", true)
	}
	var rows []model.ProductAddon
	err := q.Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

func (s *AddonService) Get(id uint) (*model.ProductAddon, error) {
	var row model.ProductAddon
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAddonNotFound
		}
		return nil, err
	}
	return &row, nil
}

// getScoped 校验增项组归属路由 :id 商品；不匹配返回 ErrAddonNotFound（隐藏存在性）。
// 修复 MallProductMerchantGuard 仅校验 :id、不校验 :addonId 导致的跨商品/跨租户越权。
func (s *AddonService) getScoped(productID, id uint) (*model.ProductAddon, error) {
	var row model.ProductAddon
	if err := s.db.Where("id = ? AND product_id = ?", id, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAddonNotFound
		}
		return nil, err
	}
	return &row, nil
}

// getOptionScoped 校验增项选项经 option→addon 链路归属路由 :id 商品。
func (s *AddonService) getOptionScoped(productID, optID uint) (*model.ProductAddonOption, error) {
	var o model.ProductAddonOption
	if err := s.db.First(&o, optID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAddonOptionNotFound
		}
		return nil, err
	}
	var a model.ProductAddon
	if err := s.db.Select("id, product_id").First(&a, o.AddonID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAddonOptionNotFound
		}
		return nil, err
	}
	if a.ProductID != productID {
		return nil, ErrAddonOptionNotFound
	}
	return &o, nil
}

// AddAddon 新建增项。编码为空时生成 addon1、addon2…
func (s *AddonService) AddAddon(productID uint, in AddonInput) (*model.ProductAddon, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("名称不能为空")
	}
	mode := in.SelectMode
	if mode == "" {
		mode = model.AddonSelectModeMulti
	}
	if !validSelectMode(mode) {
		return nil, ErrInvalidSelectMode
	}
	required := false
	if in.IsRequired != nil {
		required = *in.IsRequired
	}
	enabled := true
	if in.IsEnabled != nil {
		enabled = *in.IsEnabled
	}
	display := strings.TrimSpace(in.DisplayMode)
	if display != "color" {
		display = "text"
	}
	row := model.ProductAddon{
		ProductID: productID, Name: in.Name,
		Description: in.Description, SelectMode: mode, IsRequired: required,
		MinPick: in.MinPick, MaxPick: in.MaxPick, SortOrder: in.SortOrder,
		IsEnabled: enabled, DisplayMode: display,
	}
	gen := func() (string, error) {
		return nextSeqCode(s.db, &model.ProductAddon{}, "product_id", productID, "addon")
	}
	if err := createWithCode(strings.TrimSpace(in.Code), gen, func(code string) error {
		row.ID, row.Code = 0, code
		return s.db.Create(&row).Error
	}); err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *AddonService) UpdateAddon(productID, id uint, in AddonInput) (*model.ProductAddon, error) {
	row, err := s.getScoped(productID, id)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{
		"description": in.Description,
		"sort_order":  in.SortOrder,
	}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	if in.SelectMode != "" {
		if !validSelectMode(in.SelectMode) {
			return nil, ErrInvalidSelectMode
		}
		updates["select_mode"] = in.SelectMode
	}
	if in.IsRequired != nil {
		updates["is_required"] = *in.IsRequired
	}
	if in.IsEnabled != nil {
		updates["is_enabled"] = *in.IsEnabled
	}
	updates["min_pick"] = in.MinPick
	updates["max_pick"] = in.MaxPick
	if d := strings.TrimSpace(in.DisplayMode); d == "color" || d == "text" {
		updates["display_mode"] = d
	}
	if err := s.db.Model(row).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.getScoped(productID, id)
}

func (s *AddonService) DeleteAddon(productID, id uint) error {
	if _, err := s.getScoped(productID, id); err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		var optIDs []uint
		if err := tx.Model(&model.ProductAddonOption{}).Where("addon_id = ?", id).
			Pluck("id", &optIDs).Error; err != nil {
			return err
		}
		if len(optIDs) > 0 {
			if err := tx.Where("scope = ? AND addon_option_id IN ?",
				model.MediaScopeAddonOption, optIDs).
				Delete(&model.ProductMedia{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("addon_id = ?", id).Delete(&model.ProductAddonOption{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&model.ProductAddon{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrAddonNotFound
		}
		return nil
	})
}

// === 选项 ===

type AddonOptionInput struct {
	Code             string `json:"code"`
	Label            string `json:"label"`
	PriceDeltaMode   string `json:"price_delta_mode"`
	PriceDeltaAmount string `json:"price_delta_amount"` // JSON {"CNY":50,...}
	PriceDeltaRate   string `json:"price_delta_rate"`   // 仅 multiplier
	Stock            *int   `json:"stock"`
	ApplicableSkuIDs string `json:"applicable_sku_ids"` // JSON []uint
	IsEnabled        *bool  `json:"is_enabled"`
	SortOrder        int    `json:"sort_order"`
	// ColorHex 当所属 Addon DisplayMode='color' 时使用
	ColorHex string `json:"color_hex"`
	// ReplacesMedia nil 不动；非 nil 时按值设置（true=选中替换轮播/详情）
	ReplacesMedia *bool `json:"replaces_media"`
	// MediaURLs nil 不动；非 nil 整批替换 scope=addon_option 媒体
	MediaURLs *[]string `json:"media_urls"`
	// CoverURL nil 不动；非 nil（含空字符串）按值设置
	CoverURL *string `json:"cover_url"`
}

func validDeltaMode(m string) bool {
	return m == model.AddonDeltaFixed || m == model.AddonDeltaMultiplier
}

func validateRate(rate string) error {
	if rate == "" {
		return nil
	}
	r, err := decimal.NewFromString(rate)
	if err != nil {
		return ErrInvalidRate
	}
	min := decimal.NewFromFloat(-0.9)
	max := decimal.NewFromInt(10)
	if r.LessThan(min) || r.GreaterThan(max) {
		return ErrInvalidRate
	}
	return nil
}

// AddonOptionView 管理端列表视图：raw option + media_urls
type AddonOptionView struct {
	model.ProductAddonOption
	MediaURLs []string `json:"media_urls"`
}

// ListOptionsWithMedia 管理端使用：附加 scope=addon_option 媒体 URL。
// productID>0 时校验增项组归属该商品（管理端路由传入）；productID==0 表示公开列表场景已自行限定 product，跳过校验。
func (s *AddonService) ListOptionsWithMedia(productID, addonID uint, onlyEnabled bool) ([]AddonOptionView, error) {
	opts, err := s.ListOptions(productID, addonID, onlyEnabled)
	if err != nil {
		return nil, err
	}
	if len(opts) == 0 {
		return []AddonOptionView{}, nil
	}
	ids := make([]uint, 0, len(opts))
	for _, o := range opts {
		ids = append(ids, o.ID)
	}
	var rows []model.ProductMedia
	if err := s.db.Where("scope = ? AND addon_option_id IN ?",
		model.MediaScopeAddonOption, ids).
		Order("sort_order asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	byOpt := make(map[uint][]string, len(opts))
	for _, m := range rows {
		if m.AddonOptionID == nil {
			continue
		}
		byOpt[*m.AddonOptionID] = append(byOpt[*m.AddonOptionID], m.URL)
	}
	out := make([]AddonOptionView, 0, len(opts))
	for _, o := range opts {
		urls := byOpt[o.ID]
		if urls == nil {
			urls = []string{}
		}
		out = append(out, AddonOptionView{ProductAddonOption: o, MediaURLs: urls})
	}
	return out, nil
}

// ListOptions productID>0 时先校验增项组归属该商品（管理端嵌套路由防越权）；
// productID==0 用于内部/公开调用（product 已在上游限定），跳过校验。
func (s *AddonService) ListOptions(productID, addonID uint, onlyEnabled bool) ([]model.ProductAddonOption, error) {
	if productID > 0 {
		if _, err := s.getScoped(productID, addonID); err != nil {
			return nil, err
		}
	}
	q := s.db.Where("addon_id = ?", addonID)
	if onlyEnabled {
		q = q.Where("is_enabled = ?", true)
	}
	var rows []model.ProductAddonOption
	err := q.Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

func (s *AddonService) GetOption(id uint) (*model.ProductAddonOption, error) {
	var row model.ProductAddonOption
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAddonOptionNotFound
		}
		return nil, err
	}
	return &row, nil
}

// AddOption 新建增项选项。编码为空时生成 opt1、opt2…（增项内；购物车与订单按它引用选中的选项）。
func (s *AddonService) AddOption(productID, addonID uint, in AddonOptionInput) (*model.ProductAddonOption, error) {
	if strings.TrimSpace(in.Label) == "" {
		return nil, errors.New("标签不能为空")
	}
	if _, err := s.getScoped(productID, addonID); err != nil {
		return nil, err
	}
	if !validDeltaMode(in.PriceDeltaMode) {
		return nil, ErrInvalidDeltaMode
	}
	if in.PriceDeltaMode == model.AddonDeltaMultiplier {
		if err := validateRate(in.PriceDeltaRate); err != nil {
			return nil, err
		}
	}
	enabled := true
	if in.IsEnabled != nil {
		enabled = *in.IsEnabled
	}
	amount := in.PriceDeltaAmount
	if strings.TrimSpace(amount) == "" {
		amount = "{}"
	}
	skuIDs := in.ApplicableSkuIDs
	if strings.TrimSpace(skuIDs) == "" {
		skuIDs = "[]"
	}
	replaces := false
	if in.ReplacesMedia != nil {
		replaces = *in.ReplacesMedia
	}
	cover := ""
	if in.CoverURL != nil {
		cover = strings.TrimSpace(*in.CoverURL)
	}
	// 固定加价时不用倍率：空串写进 numeric 列会报 22P02，按 0 存。
	rate := strings.TrimSpace(in.PriceDeltaRate)
	if rate == "" {
		rate = "0"
	}
	row := model.ProductAddonOption{
		AddonID: addonID, Label: in.Label,
		PriceDeltaMode: in.PriceDeltaMode, PriceDeltaAmount: amount,
		PriceDeltaRate: rate, Stock: in.Stock,
		ApplicableSkuIDs: skuIDs, IsEnabled: enabled, SortOrder: in.SortOrder,
		ColorHex: strings.TrimSpace(in.ColorHex), ReplacesMedia: replaces,
		CoverURL: cover,
	}
	// 每次尝试一个新事务：生成的编码撞了唯一索引时事务已失效，换个编码整体重来。
	gen := func() (string, error) {
		return nextSeqCode(s.db, &model.ProductAddonOption{}, "addon_id", addonID, "opt")
	}
	err := createWithCode(strings.TrimSpace(in.Code), gen, func(code string) error {
		row.ID, row.Code = 0, code
		return s.db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			if in.MediaURLs != nil {
				productID, err := addonProductID(tx, addonID)
				if err != nil {
					return err
				}
				if err := replaceAddonOptionMedia(tx, productID, row.ID, *in.MediaURLs); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *AddonService) UpdateOption(productID, id uint, in AddonOptionInput) (*model.ProductAddonOption, error) {
	row, err := s.getOptionScoped(productID, id)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{
		"sort_order": in.SortOrder,
	}
	if strings.TrimSpace(in.Label) != "" {
		updates["label"] = in.Label
	}
	if in.PriceDeltaMode != "" {
		if !validDeltaMode(in.PriceDeltaMode) {
			return nil, ErrInvalidDeltaMode
		}
		updates["price_delta_mode"] = in.PriceDeltaMode
	}
	if strings.TrimSpace(in.PriceDeltaAmount) != "" {
		updates["price_delta_amount"] = in.PriceDeltaAmount
	}
	if in.PriceDeltaRate != "" {
		if err := validateRate(in.PriceDeltaRate); err != nil {
			return nil, err
		}
		updates["price_delta_rate"] = in.PriceDeltaRate
	}
	if in.IsEnabled != nil {
		updates["is_enabled"] = *in.IsEnabled
	}
	updates["stock"] = in.Stock
	if strings.TrimSpace(in.ApplicableSkuIDs) != "" {
		updates["applicable_sku_ids"] = in.ApplicableSkuIDs
	}
	updates["color_hex"] = strings.TrimSpace(in.ColorHex)
	if in.ReplacesMedia != nil {
		updates["replaces_media"] = *in.ReplacesMedia
	}
	if in.CoverURL != nil {
		updates["cover_url"] = strings.TrimSpace(*in.CoverURL)
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(row).Updates(updates).Error; err != nil {
			return err
		}
		if in.MediaURLs != nil {
			productID, err := addonProductID(tx, row.AddonID)
			if err != nil {
				return err
			}
			if err := replaceAddonOptionMedia(tx, productID, row.ID, *in.MediaURLs); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetOption(id)
}

// addonProductID 通过 addon_id 反查 product_id（用于 ProductMedia.product_id）
func addonProductID(tx *gorm.DB, addonID uint) (uint, error) {
	var addon model.ProductAddon
	if err := tx.Select("id, product_id").First(&addon, addonID).Error; err != nil {
		return 0, err
	}
	return addon.ProductID, nil
}

// replaceAddonOptionMedia 整批替换 scope=addon_option 媒体
func replaceAddonOptionMedia(tx *gorm.DB, productID, optionID uint, urls []string) error {
	if err := tx.Where("scope = ? AND addon_option_id = ?",
		model.MediaScopeAddonOption, optionID).Delete(&model.ProductMedia{}).Error; err != nil {
		return err
	}
	for i, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		oid := optionID
		row := model.ProductMedia{
			ProductID: productID, Kind: model.MediaKindGallery, URL: u,
			SortOrder: i, Scope: model.MediaScopeAddonOption, AddonOptionID: &oid,
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

// AddonOptionMediaURLs 返回某加价选项关联的 scope=addon_option 媒体 URL
func (s *AddonService) AddonOptionMediaURLs(optionID uint) ([]string, error) {
	var rows []model.ProductMedia
	if err := s.db.Where("scope = ? AND addon_option_id = ?",
		model.MediaScopeAddonOption, optionID).
		Order("sort_order asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	urls := make([]string, 0, len(rows))
	for _, r := range rows {
		urls = append(urls, r.URL)
	}
	return urls, nil
}

func (s *AddonService) DeleteOption(productID, id uint) error {
	if _, err := s.getOptionScoped(productID, id); err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("scope = ? AND addon_option_id = ?",
			model.MediaScopeAddonOption, id).Delete(&model.ProductMedia{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&model.ProductAddonOption{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrAddonOptionNotFound
		}
		return nil
	})
}
