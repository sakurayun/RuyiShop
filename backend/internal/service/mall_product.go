package service

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/vtdplugin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// fileURLRE 匹配内部文件 URL 里的不可枚举 public_id token（32 位 base62）。
// 外链（http://... 直接 URL）匹配不上、维度回填会跳过，留作 0。
var fileURLRE = regexp.MustCompile(`/api/v1/files/([0-9A-Za-z]{32})`)

// resolveImageDims 从内部 file URL（token 形式）反查 files 表里的 Width/Height。
// 外链或查询失败均返回 0,0，由调用方按"未知"处理。
func resolveImageDims(db *gorm.DB, coverURL string) (int, int) {
	if coverURL == "" {
		return 0, 0
	}
	m := fileURLRE.FindStringSubmatch(coverURL)
	if len(m) != 2 {
		return 0, 0
	}
	var f model.File
	if err := db.Select("width", "height").Where("public_id = ?", m[1]).First(&f).Error; err != nil {
		return 0, 0
	}
	return f.Width, f.Height
}

// 商品 SPU 服务。

var (
	ErrProductNotFound        = errors.New("商品不存在")
	ErrProductCodeTaken       = errors.New("商品编码已被占用")
	ErrProductCodeAmbiguous   = errors.New("商品编码不唯一，请带店铺访问")
	ErrInvalidStatus          = errors.New("无效的状态")
	ErrSpecAxisInUse          = errors.New("规格轴正在被使用")
	ErrSpecAxisNotFound       = errors.New("规格轴不存在")
	ErrSpecOptionInUse        = errors.New("规格选项正在被使用")
	ErrSpecOptionNotFound     = errors.New("规格选项不存在")
	ErrSpecDurationPluginOnly = errors.New("仅 Deck 插件或应用程序商品可设置有效期规格轴")
	ErrSpecDurationAxisExists = errors.New("每个商品只能有一条有效期规格轴")
	ErrSpecValidityInvalid    = errors.New("有效期设置无效")
)

type ProductService struct {
	db     *gorm.DB
	deck   *DeckPluginService
	notify *NotificationService // 上架审核通知（mall_listing_review.go），可为 nil
}

// normalizeProductType 校验 product_type，无效值回落到 physical。
func normalizeProductType(s string) string {
	switch strings.TrimSpace(strings.ToLower(s)) {
	case model.ProductTypeVirtual:
		return model.ProductTypeVirtual
	default:
		return model.ProductTypePhysical
	}
}

func NewMallProduct(db *gorm.DB) *ProductService { return &ProductService{db: db} }

// AttachDeckPlugin 让商品读路径在封面为空时，从已上传的 Deck 插件包回填封面。
func (s *ProductService) AttachDeckPlugin(deck *DeckPluginService) {
	if s == nil {
		return
	}
	s.deck = deck
}

type ProductInput struct {
	MerchantID   uint   `json:"merchant_id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	Subtitle     string `json:"subtitle"`
	CategoryID   *uint  `json:"category_id"`  // nil 不动；显式传入 0 视为清空
	ProductType  string `json:"product_type"` // virtual / physical；空为 physical
	CoverURL     string `json:"cover_url"`
	Brief        string `json:"brief"`
	DetailMD     string `json:"detail_md"`
	DeliveryNote string `json:"delivery_note"`
	SortOrder    int    `json:"sort_order"`
	// IsHidden nil 表示不改动。用指针是因为 Update 有多个调用方，
	// 值类型会让没带这个字段的调用方把已设置的隐藏悄悄取消掉。
	IsHidden *bool `json:"is_hidden"`
	// PerUserLimit 每人限购件数（0 = 不限）；nil 表示不改动，理由同 IsHidden。
	PerUserLimit          *int       `json:"per_user_limit"`
	// BiliOnly 仅在B站购买；nil 表示不改动，理由同 IsHidden。
	BiliOnly *bool `json:"bili_only"`
	WorkshopRedeemStartAt *time.Time `json:"workshop_redeem_start_at"`
	// 显式标记允许清空时间；未传此字段的其它编辑入口不覆盖现有设置。
	SetWorkshopRedeemStartAt bool `json:"set_workshop_redeem_start_at"`
}

// MaxPerUserLimit 每人限购的上限（再大就等于不限）。
const MaxPerUserLimit = 9999

// ErrInvalidPerUserLimit 每人限购超出范围。
var ErrInvalidPerUserLimit = errors.New("每人限购请填 0（不限）到 9999 之间的整数")

func validPerUserLimit(v *int) error {
	if v != nil && (*v < 0 || *v > MaxPerUserLimit) {
		return ErrInvalidPerUserLimit
	}
	return nil
}

type ProductListInput struct {
	SortSeed            string // 同次浏览复用种子，刷新后更换。
	MerchantID          uint
	MerchantCode        string
	MerchantIDs         []uint
	RestrictMerchantIDs bool
	// OnlyEnabledMerchants 公共列表：只出已启用店铺的商品。
	OnlyEnabledMerchants bool
	// CategoryID 命中该分类及其全部后代；nil 表示不过滤分类。
	CategoryID *uint
	// CategoryCode 在 CategoryID 为空时按 product_categories.code 解析为根分类。
	CategoryCode string
	Status       string // 默认 "" 表示全部；listed/draft/delisted
	// BrowsableOnly 只出可浏览的商品（排除 is_hidden）；不按店铺查时也不出前台隐藏店铺（merchants.is_hidden）的商品，
	// 按店铺查（店铺页）照常列出。
	// 仅由面向买家的公开列表设置：List 同时服务后台商品管理，
	// 无条件过滤会让店主在自己的列表里看不到刚隐藏的商品。
	BrowsableOnly bool
	Keyword       string
	Page, Size    int
}

func (s *ProductService) List(in ProductListInput) ([]model.Product, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Model(&model.Product{})
	if in.MerchantID == 0 {
		if code := strings.TrimSpace(in.MerchantCode); code != "" {
			var m model.Merchant
			if err := s.db.Select("id").Where("code = ?", code).First(&m).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return []model.Product{}, 0, nil
				}
				return nil, 0, err
			}
			in.MerchantID = m.ID
		}
	}
	if in.OnlyEnabledMerchants {
		q = q.Where("products.merchant_id IN (SELECT id FROM merchants WHERE is_enabled = true)")
	}
	if in.MerchantID > 0 {
		q = q.Where("products.merchant_id = ?", in.MerchantID)
	} else if in.RestrictMerchantIDs {
		if len(in.MerchantIDs) == 0 {
			return []model.Product{}, 0, nil
		}
		q = q.Where("products.merchant_id IN ?", in.MerchantIDs)
	}
	if categoryCodeApplies(in) {
		var cat model.ProductCategory
		err := s.db.Select("id").Where("code = ?", strings.TrimSpace(in.CategoryCode)).First(&cat).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			return []model.Product{}, 0, nil
		case err != nil:
			return nil, 0, err
		default:
			id := cat.ID
			in.CategoryID = &id
		}
	}
	if in.CategoryID != nil && *in.CategoryID > 0 {
		ids, err := descendantCategoryIDs(s.db, *in.CategoryID)
		if err != nil {
			return nil, 0, err
		}
		q = q.Where("products.category_id IN ?", ids)
	}
	if in.Status != "" {
		q = q.Where("products.status = ?", in.Status)
	}
	if in.BrowsableOnly {
		q = q.Where("products.is_hidden = ?", false)
		if in.MerchantID == 0 {
			q = q.Where("products.merchant_id NOT IN (SELECT id FROM merchants WHERE is_hidden = true)")
		}
	}
	if kw := strings.TrimSpace(in.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("products.name ILIKE ? OR products.code ILIKE ? OR products.brief ILIKE ?", like, like, like)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.Product
	if in.SortSeed != "" {
		// 先随机排列再分页，同次浏览复用种子，避免翻页重复。
		q = q.Order(clause.OrderBy{Expression: clause.Expr{
			SQL: "md5(products.id::text || ?), products.id", Vars: []any{in.SortSeed},
		}})
	} else {
		q = q.Order("products.sort_order asc, products.id desc")
	}
	err := q.
		Offset((in.Page - 1) * in.Size).Limit(in.Size).Find(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	s.hydrateDeckCovers(rows)
	return rows, total, nil
}

// categoryCodeApplies：仅当未带有效 category_id 时才按 code 解析根分类，
// 再走 descendantCategoryIDs（含自身与子孙）。GET ?category_code=deck_plugin 依赖此路径。
func categoryCodeApplies(in ProductListInput) bool {
	return (in.CategoryID == nil || *in.CategoryID == 0) && strings.TrimSpace(in.CategoryCode) != ""
}

// ProductPublicView 商城公共列表的商品视图：在 Product 之外附带最低基础价格。
// MinPrice 为字符串形式（与 SkuPrice.Price 一致），仅在该商品存在可见 SKU 且
// 至少一条启用的 SkuPrice 时返回；否则相关字段为空。
// ListScoped 按当前管理员的商家成员关系约束后台商品列表。
func (s *ProductService) ListScoped(userID uint, in ProductListInput) ([]model.Product, int64, error) {
	scope, err := MerchantScopeForUser(s.db, userID, MerchantActionRead)
	if err != nil {
		return nil, 0, err
	}
	if !scope.Super {
		if in.MerchantID > 0 {
			ok, err := CanAccessMerchant(s.db, userID, in.MerchantID, MerchantActionRead)
			if err != nil {
				return nil, 0, err
			}
			if !ok {
				return []model.Product{}, 0, nil
			}
		} else {
			in.RestrictMerchantIDs = true
			in.MerchantIDs = scope.MerchantIDs
		}
	}
	return s.List(in)
}

type ProductPublicView struct {
	model.Product
	MerchantCode     string  `json:"merchant_code,omitempty"`
	MerchantName     string  `json:"merchant_name,omitempty"`
	MerchantLogoURL  string  `json:"merchant_logo_url,omitempty"`
	MinPrice         *string `json:"min_price,omitempty"`
	MinPriceCurrency string  `json:"min_price_currency,omitempty"`
	MinPriceSymbol   string  `json:"min_price_symbol,omitempty"`
	// AvailableStock 可售库存合计 = Σ(stock_total - stock_reserved) over 非 hidden SKU。
	AvailableStock int `json:"available_stock"`
	// CoverUrls 商品级封面/画廊图（scope=product，kind in (cover,gallery)），
	// 按 sort_order/id 升序，最多 5 张。供移动端 /shop 卡片做封面轮播。
	// 若无 product 级 media，则回退为 [CoverURL]；CoverURL 也为空则为空数组。
	CoverUrls []string `json:"cover_urls"`
	// OriginalPrice 划线原价：取 MinPrice 所在 SKU 的 compare_at_price。
	// 仅当数据库存有非空且严格大于 MinPrice 的值时返回；否则字段省略，前端不显示划线。
	// 与 MinPrice 同币种，因此 OriginalPriceCurrency 一般等于 MinPriceCurrency。
	OriginalPrice         *string `json:"original_price,omitempty"`
	OriginalPriceCurrency string  `json:"original_price_currency,omitempty"`
	// Specs 卡片附加信息，只在请求 with=specs 时返回（mall_product_card.go）。
	Specs []ProductCardSpec `json:"specs,omitempty"`
}

// ListPublicWithMinPrice 公共列表 + 每个商品的最低基础价格（跨可见 SKU、启用价目）。
func (s *ProductService) ListPublicWithMinPrice(in ProductListInput) ([]ProductPublicView, int64, error) {
	rows, total, err := s.List(in)
	if err != nil {
		return nil, 0, err
	}
	views := make([]ProductPublicView, len(rows))
	for i, r := range rows {
		views[i] = ProductPublicView{Product: r}
	}
	if len(rows) == 0 {
		return views, total, nil
	}
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	type priceRow struct {
		ProductID      uint   `gorm:"column:product_id"`
		CurrencyCode   string `gorm:"column:currency_code"`
		Symbol         string `gorm:"column:symbol"`
		Price          string `gorm:"column:price"`
		CompareAtPrice string `gorm:"column:compare_at_price"`
	}
	var prs []priceRow
	err = s.db.
		Table("sku_prices AS sp").
		Select("s.product_id AS product_id, c.code AS currency_code, c.symbol AS symbol, sp.price AS price, COALESCE(sp.compare_at_price::text, '') AS compare_at_price").
		Joins("JOIN skus s ON s.id = sp.sku_id").
		Joins("JOIN currencies c ON c.id = sp.currency_id").
		Where("sp.is_enabled = ?", true).
		Where("s.status IN ?", model.PublicSKUStatuses()).
		Where("s.product_id IN ?", ids).
		Scan(&prs).Error
	if err != nil {
		return nil, 0, err
	}
	type minRec struct {
		num       float64
		price     string
		code      string
		symbol    string
		compareAt string // compare_at_price (划线原价)，可能为空字符串（NULL）
	}
	mins := make(map[uint]*minRec, len(rows))
	for _, p := range prs {
		f, perr := strconv.ParseFloat(p.Price, 64)
		if perr != nil {
			continue
		}
		cur, ok := mins[p.ProductID]
		if !ok || f < cur.num {
			mins[p.ProductID] = &minRec{
				num:       f,
				price:     p.Price,
				code:      p.CurrencyCode,
				symbol:    p.Symbol,
				compareAt: p.CompareAtPrice,
			}
		}
	}
	for i, r := range rows {
		if mp, ok := mins[r.ID]; ok {
			price := mp.price
			views[i].MinPrice = &price
			views[i].MinPriceCurrency = mp.code
			views[i].MinPriceSymbol = mp.symbol
			// 划线原价：仅当 compare_at_price 非空且严格大于 min_price 时回写，
			// 否则字段保持 nil，JSON 通过 omitempty 省略，前端不显示划线。
			if mp.compareAt != "" {
				if cf, cerr := strconv.ParseFloat(mp.compareAt, 64); cerr == nil && cf > mp.num {
					orig := mp.compareAt
					views[i].OriginalPrice = &orig
					views[i].OriginalPriceCurrency = mp.code
				}
			}
		}
	}

	// 聚合可售库存：sum(stock_total - stock_reserved) over 非 hidden SKU
	type stockRow struct {
		ProductID uint `gorm:"column:product_id"`
		Available int  `gorm:"column:available"`
	}
	var stocks []stockRow
	err = s.db.
		Table("skus").
		Select("product_id, COALESCE(SUM(GREATEST(stock_total - stock_reserved, 0)), 0) AS available").
		Where("status IN ?", model.PublicSKUStatuses()).
		Where("product_id IN ?", ids).
		Group("product_id").
		Scan(&stocks).Error
	if err != nil {
		return nil, 0, err
	}
	stockByID := make(map[uint]int, len(stocks))
	for _, sr := range stocks {
		stockByID[sr.ProductID] = sr.Available
	}
	for i, r := range rows {
		views[i].AvailableStock = stockByID[r.ID]
	}

	// 商品级 media（cover / gallery），最多取每个商品前 5 张，供移动端卡片轮播使用。
	var medias []model.ProductMedia
	err = s.db.
		Where("product_id IN ?", ids).
		Where("kind IN ?", []string{model.MediaKindCover, model.MediaKindGallery}).
		Where("scope = ?", model.MediaScopeProduct).
		Order("product_id, sort_order asc, id asc").
		Find(&medias).Error
	if err != nil {
		return nil, 0, err
	}
	coversByID := make(map[uint][]string, len(rows))
	for _, m := range medias {
		if len(coversByID[m.ProductID]) < 5 {
			coversByID[m.ProductID] = append(coversByID[m.ProductID], m.URL)
		}
	}
	for i, r := range rows {
		if urls, ok := coversByID[r.ID]; ok && len(urls) > 0 {
			views[i].CoverUrls = urls
		} else if r.CoverURL != "" {
			views[i].CoverUrls = []string{r.CoverURL}
		} else {
			views[i].CoverUrls = []string{}
		}
	}
	s.attachMerchantMeta(views)
	return views, total, nil
}

func (s *ProductService) attachMerchantMeta(views []ProductPublicView) {
	if len(views) == 0 {
		return
	}
	seen := map[uint]struct{}{}
	ids := make([]uint, 0)
	for _, v := range views {
		if v.MerchantID == 0 {
			continue
		}
		if _, ok := seen[v.MerchantID]; ok {
			continue
		}
		seen[v.MerchantID] = struct{}{}
		ids = append(ids, v.MerchantID)
	}
	if len(ids) == 0 {
		return
	}
	var merchants []model.Merchant
	if err := s.db.Select("id", "code", "name", "logo_url").Where("id IN ?", ids).Find(&merchants).Error; err != nil {
		return
	}
	byID := make(map[uint]model.Merchant, len(merchants))
	for _, m := range merchants {
		byID[m.ID] = m
	}
	for i := range views {
		if m, ok := byID[views[i].MerchantID]; ok {
			views[i].MerchantCode = m.Code
			views[i].MerchantName = m.Name
			views[i].MerchantLogoURL = m.LogoURL
		}
	}
}

func (s *ProductService) Get(id uint) (*model.Product, error) {
	var row model.Product
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProductNotFound
		}
		return nil, err
	}
	s.hydrateDeckCover(&row)
	return &row, nil
}

func (s *ProductService) hydrateDeckCover(row *model.Product) {
	if row == nil || s == nil || s.deck == nil {
		return
	}
	needCover := strings.TrimSpace(row.CoverURL) == ""
	needCopy := vtdplugin.IsBlankCopy(row.Brief) || vtdplugin.IsBlankCopy(row.DetailMD)
	if !needCover && !needCopy {
		return
	}
	if needCover {
		s.deck.EnsureCover(context.Background(), row.ID)
	}
	if needCopy {
		s.deck.EnsureCopy(context.Background(), row.ID)
	}
	var extra model.Product
	if err := s.db.Select("cover_url", "cover_width", "cover_height", "brief", "detail_md").First(&extra, row.ID).Error; err != nil {
		return
	}
	if needCover {
		row.CoverURL = extra.CoverURL
		row.CoverWidth = extra.CoverWidth
		row.CoverHeight = extra.CoverHeight
	}
	if needCopy {
		row.Brief = extra.Brief
		row.DetailMD = extra.DetailMD
	}
}

func (s *ProductService) hydrateDeckCovers(rows []model.Product) {
	if s == nil || s.deck == nil || len(rows) == 0 {
		return
	}
	ids := make([]uint, 0, len(rows))
	idx := make(map[uint][]int, len(rows))
	seen := make(map[uint]struct{}, len(rows))
	for i := range rows {
		needCover := strings.TrimSpace(rows[i].CoverURL) == ""
		needCopy := vtdplugin.IsBlankCopy(rows[i].Brief) || vtdplugin.IsBlankCopy(rows[i].DetailMD)
		if !needCover && !needCopy {
			continue
		}
		id := rows[i].ID
		if _, ok := seen[id]; !ok {
			ids = append(ids, id)
			seen[id] = struct{}{}
		}
		idx[id] = append(idx[id], i)
	}
	if len(ids) == 0 {
		return
	}
	var pluginIDs []uint
	if err := s.db.Model(&model.ProductDeckPluginRelease{}).
		Distinct("product_id").
		Where("product_id IN ?", ids).
		Pluck("product_id", &pluginIDs).Error; err != nil || len(pluginIDs) == 0 {
		return
	}
	for _, pid := range pluginIDs {
		s.deck.EnsureCover(context.Background(), pid)
		s.deck.EnsureCopy(context.Background(), pid)
		var extra model.Product
		if err := s.db.Select("cover_url", "cover_width", "cover_height", "brief", "detail_md").First(&extra, pid).Error; err != nil {
			continue
		}
		for _, i := range idx[pid] {
			if strings.TrimSpace(rows[i].CoverURL) == "" {
				rows[i].CoverURL = extra.CoverURL
				rows[i].CoverWidth = extra.CoverWidth
				rows[i].CoverHeight = extra.CoverHeight
			}
			if vtdplugin.IsBlankCopy(rows[i].Brief) {
				rows[i].Brief = extra.Brief
			}
			if vtdplugin.IsBlankCopy(rows[i].DetailMD) {
				rows[i].DetailMD = extra.DetailMD
			}
		}
	}
}

// GetByCode 按全局 code 取商品。店内唯一后同一 code 可能多条：0→NotFound，>1→Ambiguous。
func (s *ProductService) GetByCode(code string) (*model.Product, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, ErrProductNotFound
	}
	var rows []model.Product
	if err := s.db.Where("code = ?", code).Limit(2).Find(&rows).Error; err != nil {
		return nil, err
	}
	switch len(rows) {
	case 0:
		return nil, ErrProductNotFound
	case 1:
		s.hydrateDeckCover(&rows[0])
		return &rows[0], nil
	default:
		return nil, ErrProductCodeAmbiguous
	}
}

func (s *ProductService) GetByMerchantIDAndCode(merchantID uint, code string) (*model.Product, error) {
	code = strings.TrimSpace(code)
	if merchantID == 0 || code == "" {
		return nil, ErrProductNotFound
	}
	var row model.Product
	err := s.db.Where("merchant_id = ? AND code = ?", merchantID, code).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProductNotFound
		}
		return nil, err
	}
	s.hydrateDeckCover(&row)
	return &row, nil
}

func (s *ProductService) GetByMerchantCode(merchantCode, productCode string) (*model.Product, error) {
	merchantCode = strings.TrimSpace(merchantCode)
	if merchantCode == "" {
		return nil, ErrProductNotFound
	}
	var m model.Merchant
	// 停用的店铺对外不存在（与店铺页一致，NV-35）。
	if err := s.db.Where("code = ? AND is_enabled = ?", merchantCode, true).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProductNotFound
		}
		return nil, err
	}
	return s.GetByMerchantIDAndCode(m.ID, productCode)
}

// ResolvePublic 公共解析：有店铺 code 则店内查找，否则走全局唯一兜底。
// 详情、聚合详情、B站二维码、限购状态、问答、评价、增项都经这里：所属店铺被停用时一律当作商品不存在（NV-35）。
func (s *ProductService) ResolvePublic(merchantCode, productCode string) (*model.Product, error) {
	var (
		p   *model.Product
		err error
	)
	if strings.TrimSpace(merchantCode) != "" {
		p, err = s.GetByMerchantCode(merchantCode, productCode)
	} else {
		p, err = s.GetByCode(productCode)
	}
	if err != nil {
		return nil, err
	}
	if ok, err := merchantEnabled(s.db, p.MerchantID); err != nil {
		return nil, err
	} else if !ok {
		return nil, ErrProductNotFound
	}
	return p, nil
}

// ErrMerchantSuspended 店铺被平台停用（暂停营业）。
var ErrMerchantSuspended = errors.New("店铺已暂停营业，暂时不能购买")

// merchantEnabled 店铺是否在营业（merchants.is_enabled）。店铺行不存在按停用处理。
func merchantEnabled(db *gorm.DB, merchantID uint) (bool, error) {
	if merchantID == 0 {
		return false, nil
	}
	var n int64
	err := db.Model(&model.Merchant{}).Where("id = ? AND is_enabled = ?", merchantID, true).Count(&n).Error
	return n > 0, err
}

// PublicProductVisible 对外能不能看到这件商品：已上架，且所属店铺在营业。
func (s *ProductService) PublicProductVisible(p *model.Product) (bool, error) {
	if p == nil || p.Status != model.ProductStatusListed {
		return false, nil
	}
	return merchantEnabled(s.db, p.MerchantID)
}

// CanAccessProduct 判断用户是否可访问商品所属商家。
func (s *ProductService) CanAccessProduct(userID uint, productID uint, action string) error {
	row, err := s.Get(productID)
	if err != nil {
		return err
	}
	ok, err := CanAccessMerchant(s.db, userID, row.MerchantID, action)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOrderForbidden
	}
	return nil
}

// Create 新建商品。编码为空时由后端生成（后台接口一律不收用户填的编码，见 auto_code.go）。
func (s *ProductService) Create(in ProductInput, createdBy uint) (*model.Product, error) {
	if strings.TrimSpace(in.Name) == "" || in.MerchantID == 0 {
		return nil, errors.New("merchant_id 和名称不能为空")
	}
	if err := validPerUserLimit(in.PerUserLimit); err != nil {
		return nil, err
	}
	pt := normalizeProductType(in.ProductType)
	var catID *uint
	if in.CategoryID != nil && *in.CategoryID > 0 {
		catID = in.CategoryID
	}
	cw, ch := resolveImageDims(s.db, in.CoverURL)
	row := model.Product{
		MerchantID:           in.MerchantID,
		Name:                 strings.TrimSpace(in.Name),
		Subtitle:             strings.TrimSpace(in.Subtitle),
		CategoryID:           catID,
		ProductType:          pt,
		CoverURL:             in.CoverURL,
		CoverWidth:           cw,
		CoverHeight:          ch,
		Brief:                strings.TrimSpace(in.Brief),
		DetailMD:             SanitizeHTML(in.DetailMD),
		DeliveryNote:         strings.TrimSpace(in.DeliveryNote),
		Status:               model.ProductStatusDraft,
		SortOrder:            in.SortOrder,
		CreatedByUserID:      createdBy,
		SpecSnapshot:         "{}",
		OAuthMaxDevices:      2,
		GrantToAllRegistered: false,
		IsHidden:             in.IsHidden != nil && *in.IsHidden,
	}
	if in.PerUserLimit != nil {
		row.PerUserLimit = *in.PerUserLimit
	}
	row.BiliOnly = in.BiliOnly != nil && *in.BiliOnly
	row.WorkshopRedeemStartAt = in.WorkshopRedeemStartAt

	err := createWithCode(strings.TrimSpace(in.Code), func() (string, error) { return newProductCode(s.db) }, func(code string) error {
		row.ID, row.Code = 0, code
		return s.db.Create(&row).Error
	})
	if err != nil {
		if isUniqueViolation(err) {
			return nil, ErrProductCodeTaken
		}
		return nil, err
	}
	return &row, nil
}

// CreateScoped 创建商品前校验管理员是否拥有目标商家的写权限。
func (s *ProductService) CreateScoped(ctx context.Context, in ProductInput, createdBy uint) (*model.Product, error) {
	ok, err := CanAccessMerchant(s.db, createdBy, in.MerchantID, MerchantActionWrite)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrOrderForbidden
	}
	if in.CategoryID != nil {
		if err := AssertCategoryAssignable(ctx, s.db, createdBy, *in.CategoryID); err != nil {
			return nil, err
		}
	}
	return s.Create(in, createdBy)
}

// UpdateScoped 店铺后台改商品：换到「仅超管可选」的分类只有超管可以；分类没变（含本来就在受限分类里）照常保存。
// 挂着官方 OAuth 客户端的商品改分类（含清空）只有超管可以：移出应用程序分类会让该客户端无法授权。
// 商家写权限由调用方先用 CanAccessProduct 校验。
func (s *ProductService) UpdateScoped(ctx context.Context, actorID, id uint, in ProductInput) (*model.Product, error) {
	if in.CategoryID != nil {
		row, err := s.Get(id)
		if err != nil {
			return nil, err
		}
		cur := uint(0)
		if row.CategoryID != nil {
			cur = *row.CategoryID
		}
		if cur != *in.CategoryID {
			if err := AssertFirstPartyProductChange(ctx, s.db, actorID, id); err != nil {
				return nil, err
			}
			if *in.CategoryID > 0 {
				if err := AssertCategoryAssignable(ctx, s.db, actorID, *in.CategoryID); err != nil {
					return nil, err
				}
			}
		}
	}
	return s.Update(id, in)
}

// DeleteScoped 店铺后台删商品：挂着官方 OAuth 客户端的商品只有超管能删（删除会停用客户端、撤销全部授权）。
// 商家写权限由调用方先用 CanAccessProduct 校验。
func (s *ProductService) DeleteScoped(ctx context.Context, actorID, id uint) error {
	if err := AssertFirstPartyProductChange(ctx, s.db, actorID, id); err != nil {
		return err
	}
	return s.Delete(id)
}

func (s *ProductService) Update(id uint, in ProductInput) (*model.Product, error) {
	if err := validPerUserLimit(in.PerUserLimit); err != nil {
		return nil, err
	}
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	updates["subtitle"] = strings.TrimSpace(in.Subtitle)
	if in.CategoryID != nil {
		if *in.CategoryID == 0 {
			updates["category_id"] = nil
		} else {
			updates["category_id"] = *in.CategoryID
		}
	}
	updates["cover_url"] = in.CoverURL
	// CoverURL 变化时同步回填宽高；外链/解析失败回落到 0,0（前端兜底走 aspect-video）。
	cw, ch := resolveImageDims(s.db, in.CoverURL)
	updates["cover_width"] = cw
	updates["cover_height"] = ch
	updates["brief"] = in.Brief
	updates["detail_md"] = SanitizeHTML(in.DetailMD)
	updates["delivery_note"] = in.DeliveryNote
	updates["sort_order"] = in.SortOrder
	if in.ProductType != "" {
		updates["product_type"] = normalizeProductType(in.ProductType)
	}
	if in.IsHidden != nil {
		updates["is_hidden"] = *in.IsHidden
	}
	if in.PerUserLimit != nil {
		updates["per_user_limit"] = *in.PerUserLimit
	}
	if in.BiliOnly != nil {
		updates["bili_only"] = *in.BiliOnly
	}
	if in.SetWorkshopRedeemStartAt || in.WorkshopRedeemStartAt != nil {
		updates["workshop_redeem_start_at"] = in.WorkshopRedeemStartAt
	}
	if err := s.db.Model(row).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.Get(id)
}

// SetStatus draft/listed/delisted 三态切换（不经审核：超管、种子数据与测试用；商家走 SetStatusAs → 上架审核）。
// listed 时打 spec_snapshot 占位（PR-2 真正写当时的规格树）。
func (s *ProductService) SetStatus(id uint, status string) error {
	_, err := s.setStatus(id, status, false)
	return err
}

// setStatus 同 SetStatus；force 跳过可跳过的上架检查，返回跳过了什么（没跳过为空）。
func (s *ProductService) setStatus(id uint, status string, force bool) (string, error) {
	switch status {
	case model.ProductStatusDraft, model.ProductStatusListed, model.ProductStatusDelisted:
	default:
		return "", ErrInvalidStatus
	}
	prod, err := s.Get(id)
	if err != nil {
		return "", err
	}
	skipped := ""
	if status == model.ProductStatusListed {
		r, err := s.assertListable(prod, force)
		if err != nil {
			return "", err
		}
		skipped = forcedNote(r)
	}
	return skipped, s.db.Model(&model.Product{}).Where("id = ?", id).Update("status", status).Error
}

// SetHidden 单独切换「上架但不展示」。与 SetStatus 分开：
// 隐藏与上下架是两个正交的动作，合在一起会逼着调用方每次都同时传两个值。
func (s *ProductService) SetHidden(id uint, hidden bool) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	return s.db.Model(&model.Product{}).Where("id = ?", id).Update("is_hidden", hidden).Error
}

func (s *ProductService) Delete(id uint) error {
	// PR-1：硬删；级联清空规格树/SKU 由调用方提前确认
	return s.db.Transaction(func(tx *gorm.DB) error {
		// 删 sku_options/sku_prices/skus
		var skuIDs []uint
		if err := tx.Model(&model.Sku{}).Where("product_id = ?", id).Pluck("id", &skuIDs).Error; err != nil {
			return err
		}
		if len(skuIDs) > 0 {
			if err := tx.Where("sku_id IN ?", skuIDs).Delete(&model.SkuOption{}).Error; err != nil {
				return err
			}
			if err := tx.Where("sku_id IN ?", skuIDs).Delete(&model.SkuPrice{}).Error; err != nil {
				return err
			}
			if err := tx.Where("product_id = ?", id).Delete(&model.Sku{}).Error; err != nil {
				return err
			}
		}
		// 删 spec_options/spec_axes
		var axisIDs []uint
		if err := tx.Model(&model.SpecAxis{}).Where("product_id = ?", id).Pluck("id", &axisIDs).Error; err != nil {
			return err
		}
		if len(axisIDs) > 0 {
			if err := tx.Where("axis_id IN ?", axisIDs).Delete(&model.SpecOption{}).Error; err != nil {
				return err
			}
			if err := tx.Where("product_id = ?", id).Delete(&model.SpecAxis{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("product_id = ?", id).Delete(&model.ProductDeckPluginRelease{}).Error; err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", id).Delete(&model.ProductAppAsset{}).Error; err != nil {
			return err
		}
		if err := deleteReleaseManifests(tx, "product_id = ?", id); err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", id).Delete(&model.ProductAppRelease{}).Error; err != nil {
			return err
		}
		if err := tx.Where("product_id = ?", id).Delete(&model.ProductAppLicense{}).Error; err != nil {
			return err
		}
		if err := disableOAuthForDeletedProduct(tx, id); err != nil {
			return err
		}
		// B站兑换绑定一起删：留着会占住 uk_workshop_external，重新导入同一个B站商品时自动绑定直接失败，
		// 而商品已经没了，后台也找不到这条绑定去解除。
		if err := tx.Where("product_id = ?", id).Delete(&model.BiliWorkshopBinding{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.Product{}, id).Error
	})
}

// === 规格轴 ===

type SpecAxisInput struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SortOrder   int    `json:"sort_order"`
	IsRequired  *bool  `json:"is_required"`
	// DisplayMode "text" / "color" / "duration"；空字符串保持现值不动
	DisplayMode string `json:"display_mode"`
}

// FullView 公共详情聚合视图。规避前端调用管理 API 取 axes/options 的权限问题。
type FullView struct {
	Product       model.Product               `json:"product"`
	Merchant      *MerchantPublicBrief        `json:"merchant,omitempty"`
	Axes          []SpecAxisWithOpts          `json:"axes"`
	Skus          []FullSkuView               `json:"skus"`
	Currencies    []model.Currency            `json:"currencies"`
	Media         []model.ProductMedia        `json:"media"`
	Attributes    []model.ProductAttribute    `json:"attributes"`
	DeliverySteps []model.ProductDeliveryStep `json:"delivery_steps"`
	// MediaBySku scope=sku 的媒体（按 sku_id 分桶，已排序）
	MediaBySku map[uint][]model.ProductMedia `json:"media_by_sku"`
	// MediaByAddonOption scope=addon_option 的媒体（按 addon_option_id 分桶）
	MediaByAddonOption map[uint][]model.ProductMedia `json:"media_by_addon_option"`
	// MediaBySpecOption scope=spec_option 的媒体（按 spec_option_id 分桶；移动端按"颜色/尺寸"轴选项渲染卡片）
	MediaBySpecOption map[uint][]model.ProductMedia `json:"media_by_spec_option"`
	PluginUpdates     []ProductPluginUpdate         `json:"plugin_updates,omitempty"`
	AppReleases       []PublicAppRelease            `json:"app_releases,omitempty"`
	// BiliBuy 已绑定的B站购买入口（商品页的B站购买二维码）；是否替代商城付款由 BiliOnly 决定。
	BiliBuy  []BiliBuyItem `json:"bili_buy,omitempty"`
	BiliOnly bool          `json:"bili_only"`
}

type SpecAxisWithOpts struct {
	model.SpecAxis
	Options []model.SpecOption `json:"options"`
}

type FullSkuView struct {
	model.Sku
	Options             []model.SkuOption `json:"options"`
	Prices              []FullSkuPrice    `json:"prices"`
	OfflineCurrencyCode string            `json:"offline_currency_code,omitempty"`
}

type FullSkuPrice struct {
	model.SkuPrice
	CurrencyCode string `json:"currency_code"`
}

// GetFullByCode 公共聚合（全局 code 唯一兜底）。
func (s *ProductService) GetFullByCode(code string) (*FullView, error) {
	return s.GetFull("", code)
}

// GetFull 公共聚合：listed 商品 + 启用规格树 + 非 hidden SKU + 启用价格 + 启用币种。
func (s *ProductService) GetFull(merchantCode, productCode string) (*FullView, error) {
	prod, err := s.ResolvePublic(merchantCode, productCode)
	if err != nil {
		return nil, err
	}
	if prod.Status != model.ProductStatusListed {
		return nil, ErrProductNotFound
	}
	out := &FullView{Product: *prod}
	out.Product.CreatedByUserID = 0 // 创建商品的店员账号不给访客看

	// 媒体（封面 + 轮播 + 视频）；按 scope 分桶
	var allMedia []model.ProductMedia
	if err := s.db.Where("product_id = ?", prod.ID).
		Order("sort_order asc, id asc").Find(&allMedia).Error; err != nil {
		return nil, err
	}
	productMedia := make([]model.ProductMedia, 0, len(allMedia))
	mediaBySku := make(map[uint][]model.ProductMedia)
	mediaByAddon := make(map[uint][]model.ProductMedia)
	mediaBySpec := make(map[uint][]model.ProductMedia)
	for _, m := range allMedia {
		switch m.Scope {
		case model.MediaScopeSku:
			if m.SkuID != nil {
				mediaBySku[*m.SkuID] = append(mediaBySku[*m.SkuID], m)
			}
		case model.MediaScopeAddonOption:
			if m.AddonOptionID != nil {
				mediaByAddon[*m.AddonOptionID] = append(mediaByAddon[*m.AddonOptionID], m)
			}
		case model.MediaScopeSpecOption:
			if m.SpecOptionID != nil {
				mediaBySpec[*m.SpecOptionID] = append(mediaBySpec[*m.SpecOptionID], m)
			}
		default: // 包含 "" 与 product
			productMedia = append(productMedia, m)
		}
	}
	out.Media = productMedia
	out.MediaBySku = mediaBySku
	out.MediaByAddonOption = mediaByAddon
	out.MediaBySpecOption = mediaBySpec

	// 轴 + 选项
	var axes []model.SpecAxis
	if err := s.db.Where("product_id = ? AND is_enabled = ?", prod.ID, true).
		Order("sort_order asc, id asc").Find(&axes).Error; err != nil {
		return nil, err
	}
	axisIDs := make([]uint, 0, len(axes))
	for _, a := range axes {
		axisIDs = append(axisIDs, a.ID)
	}
	var opts []model.SpecOption
	if len(axisIDs) > 0 {
		if err := s.db.Where("axis_id IN ? AND is_enabled = ?", axisIDs, true).
			Order("axis_id asc, sort_order asc, id asc").Find(&opts).Error; err != nil {
			return nil, err
		}
	}
	optsByAxis := make(map[uint][]model.SpecOption, len(axes))
	for _, o := range opts {
		optsByAxis[o.AxisID] = append(optsByAxis[o.AxisID], o)
	}
	for _, a := range axes {
		out.Axes = append(out.Axes, SpecAxisWithOpts{
			SpecAxis: a, Options: optsByAxis[a.ID],
		})
	}

	// SKU + options + prices（仅 active / sold_out；hidden 不得出现在买家聚合里）
	var skus []model.Sku
	if err := s.db.Where("product_id = ? AND status IN ?", prod.ID, model.PublicSKUStatuses()).
		Order("id asc").Find(&skus).Error; err != nil {
		return nil, err
	}
	publicSkuIDs := make(map[uint]struct{}, len(skus))
	usedOptionIDs := make(map[uint]struct{})
	if len(skus) > 0 {
		skuIDs := make([]uint, 0, len(skus))
		for _, sk := range skus {
			if !model.IsPublicSKUStatus(sk.Status) {
				continue
			}
			publicSkuIDs[sk.ID] = struct{}{}
			skuIDs = append(skuIDs, sk.ID)
		}
		var skuOpts []model.SkuOption
		if len(skuIDs) > 0 {
			if err := s.db.Where("sku_id IN ?", skuIDs).Find(&skuOpts).Error; err != nil {
				return nil, err
			}
		}
		optsBySku := make(map[uint][]model.SkuOption, len(skuIDs))
		for _, o := range skuOpts {
			optsBySku[o.SkuID] = append(optsBySku[o.SkuID], o)
			if o.OptionID != nil {
				usedOptionIDs[*o.OptionID] = struct{}{}
			}
		}

		var prices []model.SkuPrice
		if len(skuIDs) > 0 {
			if err := s.db.Where("sku_id IN ? AND is_enabled = ?", skuIDs, true).
				Find(&prices).Error; err != nil {
				return nil, err
			}
		}
		// currency_id → code
		var currencies []model.Currency
		if err := s.db.Where("is_enabled = ?", true).Order("sort_order asc, id asc").
			Find(&currencies).Error; err != nil {
			return nil, err
		}
		out.Currencies = currencies
		curCodeByID := make(map[uint]string, len(currencies))
		for _, c := range currencies {
			curCodeByID[c.ID] = c.Code
		}
		pricesBySku := make(map[uint][]FullSkuPrice, len(skuIDs))
		for _, p := range prices {
			pricesBySku[p.SkuID] = append(pricesBySku[p.SkuID], FullSkuPrice{
				SkuPrice: p, CurrencyCode: curCodeByID[p.CurrencyID],
			})
		}

		for _, sk := range skus {
			if _, ok := publicSkuIDs[sk.ID]; !ok {
				continue
			}
			opts := optsBySku[sk.ID]
			if opts == nil {
				opts = []model.SkuOption{}
			}
			prs := pricesBySku[sk.ID]
			if prs == nil {
				prs = []FullSkuPrice{}
			}
			pub := sk
			pub.OfflinePhraseID = nil
			pub.Memo = "" // 仓管 / 运营备注只给后台看（B站导入的商品里还记着B站商品号 / 规格号）
			enabled, cid, code := publicOfflineOffer(sk, prices, curCodeByID)
			if !enabled {
				pub.OfflineEnabled = false
				pub.OfflineCurrencyID = nil
			} else {
				pub.OfflineEnabled = true
				pub.OfflineCurrencyID = cid
			}
			out.Skus = append(out.Skus, FullSkuView{
				Sku: pub, Options: opts, Prices: prs,
				OfflineCurrencyCode: code,
			})
		}
	}
	pruneHiddenFromFullView(out, publicSkuIDs, usedOptionIDs)

	// 参数 / 交付流程（公共展示用）
	var attrs []model.ProductAttribute
	if err := s.db.Where("product_id = ?", prod.ID).
		Order("sort_order asc, id asc").Find(&attrs).Error; err != nil {
		return nil, err
	}
	out.Attributes = attrs

	var steps []model.ProductDeliveryStep
	if err := s.db.Where("product_id = ?", prod.ID).
		Order("step_no asc, id asc").Find(&steps).Error; err != nil {
		return nil, err
	}
	out.DeliverySteps = steps
	out.Merchant = loadMerchantPublicBrief(s.db, prod.MerchantID)
	out.PluginUpdates = ListProductPluginUpdates(s.db, prod.ID)
	out.AppReleases = ListPublicAppReleases(s.db, prod.ID)
	if out.BiliBuy, err = ProductBiliBuyItems(s.db, prod.ID); err != nil {
		return nil, err
	}
	out.BiliOnly = prod.BiliOnly && len(out.BiliBuy) > 0

	return out, nil
}

// pruneHiddenFromFullView 去掉 hidden SKU 的媒体，以及没有任何公开 SKU 引用的规格选项，
// 避免买家详情把已隐藏规格仍渲染成可点方案。
func pruneHiddenFromFullView(out *FullView, publicSkuIDs, usedOptionIDs map[uint]struct{}) {
	if out == nil {
		return
	}
	if publicSkuIDs == nil {
		publicSkuIDs = map[uint]struct{}{}
	}
	if usedOptionIDs == nil {
		usedOptionIDs = map[uint]struct{}{}
	}
	for id := range out.MediaBySku {
		if _, ok := publicSkuIDs[id]; !ok {
			delete(out.MediaBySku, id)
		}
	}
	for i := range out.Axes {
		opts := out.Axes[i].Options
		kept := make([]model.SpecOption, 0, len(opts))
		for _, o := range opts {
			if _, ok := usedOptionIDs[o.ID]; ok {
				kept = append(kept, o)
			}
		}
		out.Axes[i].Options = kept
	}
}

func (s *ProductService) ListAxes(productID uint) ([]model.SpecAxis, error) {
	var rows []model.SpecAxis
	err := s.db.Where("product_id = ?", productID).Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

// AddAxis 新建规格轴。编码为空时生成 spec1、spec2…
func (s *ProductService) AddAxis(productID uint, in SpecAxisInput) (*model.SpecAxis, error) {
	if strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("名称不能为空")
	}
	required := true
	if in.IsRequired != nil {
		required = *in.IsRequired
	}
	display := model.NormalizeSpecDisplayMode(in.DisplayMode)
	if err := s.assertDurationAxisAllowed(productID, 0, display); err != nil {
		return nil, err
	}
	if display == model.SpecDisplayDuration {
		required = true
	}
	row := model.SpecAxis{
		ProductID:   productID,
		Name:        in.Name,
		Description: in.Description,
		SortOrder:   in.SortOrder,
		IsRequired:  required,
		IsEnabled:   true,
		DisplayMode: display,
	}
	gen := func() (string, error) { return nextSeqCode(s.db, &model.SpecAxis{}, "product_id", productID, "spec") }
	if err := createWithCode(strings.TrimSpace(in.Code), gen, func(code string) error {
		row.ID, row.Code = 0, code
		return s.db.Create(&row).Error
	}); err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ProductService) assertDurationAxisAllowed(productID, exceptAxisID uint, display string) error {
	if display != model.SpecDisplayDuration {
		return nil
	}
	ok, err := productAllowsDurationAxis(s.db, productID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrSpecDurationPluginOnly
	}
	q := s.db.Model(&model.SpecAxis{}).
		Where("product_id = ? AND display_mode = ?", productID, model.SpecDisplayDuration)
	if exceptAxisID > 0 {
		q = q.Where("id <> ?", exceptAxisID)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return ErrSpecDurationAxisExists
	}
	return nil
}

func productAllowsDurationAxis(db *gorm.DB, productID uint) (bool, error) {
	ok, err := ProductInDeckPluginCategory(db, productID)
	if err != nil || ok {
		return ok, err
	}
	// 应用程序商品按有效期发授权。
	return ProductHasAppEntitlement(db, productID)
}

// assertAxisInProduct 校验规格轴归属路由 :id 商品；不匹配返回 ErrSpecAxisNotFound（隐藏存在性）。
// 修复 MallProductMerchantGuard 仅校验 :id、不校验 :axisId 导致的跨商品/跨租户越权。
func (s *ProductService) assertAxisInProduct(axisID, productID uint) error {
	var a model.SpecAxis
	if err := s.db.Select("id, product_id").First(&a, axisID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrSpecAxisNotFound
		}
		return err
	}
	if a.ProductID != productID {
		return ErrSpecAxisNotFound
	}
	return nil
}

// assertOptionInProduct 校验规格选项经 option→axis 链路归属路由 :id 商品。
func (s *ProductService) assertOptionInProduct(optID, productID uint) (*model.SpecOption, error) {
	var o model.SpecOption
	if err := s.db.First(&o, optID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSpecOptionNotFound
		}
		return nil, err
	}
	if err := s.assertAxisInProduct(o.AxisID, productID); err != nil {
		// 轴不归属该商品 → 选项亦不归属；统一报选项不存在。
		return nil, ErrSpecOptionNotFound
	}
	return &o, nil
}

func (s *ProductService) UpdateAxis(productID, axisID uint, in SpecAxisInput) (*model.SpecAxis, error) {
	var row model.SpecAxis
	if err := s.db.First(&row, axisID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSpecAxisNotFound
		}
		return nil, err
	}
	if row.ProductID != productID {
		return nil, ErrSpecAxisNotFound
	}
	updates := map[string]any{}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	updates["description"] = in.Description
	updates["sort_order"] = in.SortOrder
	if in.IsRequired != nil {
		updates["is_required"] = *in.IsRequired
	}
	if d := strings.TrimSpace(in.DisplayMode); d != "" {
		display := model.NormalizeSpecDisplayMode(d)
		if err := s.assertDurationAxisAllowed(productID, axisID, display); err != nil {
			return nil, err
		}
		updates["display_mode"] = display
		if display == model.SpecDisplayDuration {
			updates["is_required"] = true
		}
	}
	if err := s.db.Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.GetAxis(axisID)
}

func (s *ProductService) GetAxis(id uint) (*model.SpecAxis, error) {
	var row model.SpecAxis
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSpecAxisNotFound
		}
		return nil, err
	}
	return &row, nil
}

// SetAxisEnabled §11.1 软禁用替代删除
func (s *ProductService) SetAxisEnabled(productID, id uint, enabled bool) error {
	if err := s.assertAxisInProduct(id, productID); err != nil {
		return err
	}
	return s.db.Model(&model.SpecAxis{}).Where("id = ?", id).Update("is_enabled", enabled).Error
}

// DeleteAxis §11.1 渐进锁定：被任意 SkuOption 引用 → 409
func (s *ProductService) DeleteAxis(productID, id uint) error {
	axis, err := s.GetAxis(id)
	if err != nil {
		return err
	}
	if axis.ProductID != productID {
		return ErrSpecAxisNotFound
	}
	var c int64
	if err := s.db.Model(&model.SkuOption{}).Where("axis_id = ?", id).Count(&c).Error; err != nil {
		return err
	}
	if c > 0 {
		return ErrSpecAxisInUse
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("axis_id = ?", id).Delete(&model.SpecOption{}).Error; err != nil {
			return err
		}
		_ = axis
		return tx.Delete(&model.SpecAxis{}, id).Error
	})
}

// === 规格选项 ===

type SpecOptionInput struct {
	Code        string `json:"code"`
	Label       string `json:"label"`
	Description string `json:"description"`
	SwatchURL   string `json:"swatch_url"`
	// ColorHex 颜色色块色值（#RRGGBB / #RRGGBBAA），仅当所属轴 DisplayMode=color 时使用
	ColorHex  string `json:"color_hex"`
	SortOrder int    `json:"sort_order"`
	// 有效期（仅 duration 轴）：Permanent 为真时忽略天时分秒。
	ValidityPermanent *bool `json:"validity_permanent"`
	ValidityDays      int   `json:"validity_days"`
	ValidityHours     int   `json:"validity_hours"`
	ValidityMinutes   int   `json:"validity_minutes"`
	ValiditySeconds   int   `json:"validity_seconds"`
}

func (s *ProductService) ListOptions(productID, axisID uint) ([]model.SpecOption, error) {
	if err := s.assertAxisInProduct(axisID, productID); err != nil {
		return nil, err
	}
	var rows []model.SpecOption
	err := s.db.Where("axis_id = ?", axisID).Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

// AddOption 新建规格值。编码为空时生成 opt1、opt2…（轴内）。
func (s *ProductService) AddOption(productID, axisID uint, in SpecOptionInput) (*model.SpecOption, error) {
	if strings.TrimSpace(in.Label) == "" {
		return nil, errors.New("标签不能为空")
	}
	if err := s.assertAxisInProduct(axisID, productID); err != nil {
		return nil, err
	}
	axis, err := s.GetAxis(axisID)
	if err != nil {
		return nil, err
	}
	row := model.SpecOption{
		AxisID:      axisID,
		Label:       in.Label,
		Description: in.Description,
		SwatchURL:   in.SwatchURL,
		ColorHex:    strings.TrimSpace(in.ColorHex),
		SortOrder:   in.SortOrder,
		IsEnabled:   true,
	}
	if err := applySpecOptionValidity(axis, in, &row); err != nil {
		return nil, err
	}
	gen := func() (string, error) { return nextSeqCode(s.db, &model.SpecOption{}, "axis_id", axisID, "opt") }
	if err := createWithCode(strings.TrimSpace(in.Code), gen, func(code string) error {
		row.ID, row.Code = 0, code
		return s.db.Create(&row).Error
	}); err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *ProductService) UpdateOption(productID, optID uint, in SpecOptionInput) (*model.SpecOption, error) {
	row, err := s.assertOptionInProduct(optID, productID)
	if err != nil {
		return nil, err
	}
	axis, err := s.GetAxis(row.AxisID)
	if err != nil {
		return nil, err
	}
	if err := applySpecOptionValidity(axis, in, row); err != nil {
		return nil, err
	}
	updates := map[string]any{
		"description":        in.Description,
		"swatch_url":         in.SwatchURL,
		"color_hex":          strings.TrimSpace(in.ColorHex),
		"sort_order":         in.SortOrder,
		"validity_permanent": row.ValidityPermanent,
		"validity_days":      row.ValidityDays,
		"validity_hours":     row.ValidityHours,
		"validity_minutes":   row.ValidityMinutes,
		"validity_seconds":   row.ValiditySeconds,
	}
	if strings.TrimSpace(in.Label) != "" {
		updates["label"] = in.Label
	}
	if err := s.db.Model(row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := s.db.First(row, optID).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func applySpecOptionValidity(axis *model.SpecAxis, in SpecOptionInput, row *model.SpecOption) error {
	if axis == nil || row == nil {
		return ErrSpecValidityInvalid
	}
	if axis.DisplayMode != model.SpecDisplayDuration {
		row.ValidityPermanent = false
		row.ValidityDays = 0
		row.ValidityHours = 0
		row.ValidityMinutes = 0
		row.ValiditySeconds = 0
		return nil
	}
	permanent := row.ValidityPermanent
	if in.ValidityPermanent != nil {
		permanent = *in.ValidityPermanent
	} else if row.ID == 0 && in.ValidityDays == 0 && in.ValidityHours == 0 && in.ValidityMinutes == 0 && in.ValiditySeconds == 0 {
		permanent = true
	}
	if _, err := model.NormalizeSpecValidity(permanent, in.ValidityDays, in.ValidityHours, in.ValidityMinutes, in.ValiditySeconds); err != nil {
		return err
	}
	row.ValidityPermanent = permanent
	if permanent {
		row.ValidityDays = 0
		row.ValidityHours = 0
		row.ValidityMinutes = 0
		row.ValiditySeconds = 0
		return nil
	}
	row.ValidityDays = in.ValidityDays
	row.ValidityHours = in.ValidityHours
	row.ValidityMinutes = in.ValidityMinutes
	row.ValiditySeconds = in.ValiditySeconds
	return nil
}

func (s *ProductService) SetOptionEnabled(productID, id uint, enabled bool) error {
	if _, err := s.assertOptionInProduct(id, productID); err != nil {
		return err
	}
	return s.db.Model(&model.SpecOption{}).Where("id = ?", id).Update("is_enabled", enabled).Error
}

// DeleteOption §11.1：被 SkuOption 引用 → 409
func (s *ProductService) DeleteOption(productID, id uint) error {
	if _, err := s.assertOptionInProduct(id, productID); err != nil {
		return err
	}
	var c int64
	if err := s.db.Model(&model.SkuOption{}).Where("option_id = ?", id).Count(&c).Error; err != nil {
		return err
	}
	if c > 0 {
		return ErrSpecOptionInUse
	}
	return s.db.Delete(&model.SpecOption{}, id).Error
}
