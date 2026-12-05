package service

import (
	"errors"
	"fmt"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 上架就绪度：商品离「能上架、买家能买到」还差什么。
//
// 后台商品页的「上架清单」、提交上架审核 / 超管上架 / 审核通过前的检查（assertListable）、
// MCP 的 listing_check 都用同一份结果，规则只在这里写一次。
//
//   blocker  必须补全才能上架。Forcible 的（可售 SKU、封面）超管可以「仍然上架」，
//            交付物（安装包、插件版本）任何人都不能跳过。
//   warning  不拦，但会影响买家体验（没有介绍、部分 SKU 买不了……）。
//   ok       已满足的项，清单里打勾展示。

const (
	ReadinessBlocker = "blocker"
	ReadinessWarning = "warning"
	ReadinessOK      = "ok"
)

// 清单项定位到后台商品页的哪个 tab（前端 mall-product-detail 的 tab 值）。
const (
	ReadinessSectionBasic    = "basic"
	ReadinessSectionSpecs    = "specs"
	ReadinessSectionDelivery = "delivery"
)

// SKU 不可售的原因代码（前端 / MCP 据此给出文案和修复方式）。
const (
	SkuReasonStatus = "status" // 不是「在售」
	SkuReasonStock  = "stock"  // 可用库存为 0
	SkuReasonPrice  = "price"  // 没有启用的价格（或币种已停用）
	SkuReasonSpec   = "spec"   // 规格不完整：必选轴没选、选到了停用的选项
)

// ReadinessItem 清单里的一项。
type ReadinessItem struct {
	Key   string `json:"key"`
	Level string `json:"level"`
	Title string `json:"title"`
	// Detail 补充说明（交付物检查的原始错误文案也放在这里）。
	Detail string `json:"detail,omitempty"`
	// Section / Anchor 前端「去处理」跳转：切到 tab，再滚到锚点。
	Section string `json:"section"`
	Anchor  string `json:"anchor,omitempty"`
	// Action 「去处理」按钮文案。
	Action string `json:"action,omitempty"`
	// Targets 相关的 SKU id（如：哪些 SKU 买不了）。
	Targets []uint `json:"targets,omitempty"`
	// Tools 能修好这一项的 MCP 工具（agent 据此决定下一步）。
	Tools []string `json:"tools,omitempty"`
	// Forcible 超管可以跳过这一项直接上架。
	Forcible bool `json:"forcible,omitempty"`

	err error // 交付物检查的原始错误：ListingBlockedError.Unwrap 带出，errors.Is 照常可用
}

// SkuVerdict 单个 SKU 能不能卖、为什么不能卖。
type SkuVerdict struct {
	SkuID    uint     `json:"sku_id"`
	Code     string   `json:"code"`
	Spec     string   `json:"spec,omitempty"`
	Sellable bool     `json:"sellable"`
	Reasons  []string `json:"reasons,omitempty"`
}

// ProductReadiness 一个商品的上架就绪度。
type ProductReadiness struct {
	ProductID uint   `json:"product_id"`
	Status    string `json:"status"`
	// Kind application / deck_plugin / virtual / physical。
	Kind string `json:"kind"`
	// CanSubmit 没有 blocker，可以提交上架（超管：直接上架）。
	CanSubmit bool `json:"can_submit"`
	// CanForce 只剩可跳过的 blocker：超管可以「仍然上架」。
	CanForce     bool            `json:"can_force"`
	Blockers     int             `json:"blockers"`
	Warnings     int             `json:"warnings"`
	SellableSkus int             `json:"sellable_skus"`
	TotalSkus    int             `json:"total_skus"`
	Skus         []SkuVerdict    `json:"skus"`
	Items        []ReadinessItem `json:"items"`
}

// ReadinessSummary 商品列表行上的简版。
type ReadinessSummary struct {
	Blockers  int  `json:"blockers"`
	Warnings  int  `json:"warnings"`
	CanSubmit bool `json:"can_submit"`
	// First 第一项 blocker 的标题（列表上直接告诉用户还差什么）。
	First string `json:"first,omitempty"`
}

// Summary 列表行用的简版。
func (r *ProductReadiness) Summary() ReadinessSummary {
	out := ReadinessSummary{Blockers: r.Blockers, Warnings: r.Warnings, CanSubmit: r.CanSubmit}
	for _, it := range r.Items {
		if it.Level == ReadinessBlocker {
			out.First = it.Title
			break
		}
	}
	return out
}

func (r *ProductReadiness) add(it ReadinessItem) {
	r.Items = append(r.Items, it)
	switch it.Level {
	case ReadinessBlocker:
		r.Blockers++
	case ReadinessWarning:
		r.Warnings++
	}
}

func (r *ProductReadiness) finish() {
	r.CanSubmit = r.Blockers == 0
	r.CanForce = r.Blockers > 0
	for _, it := range r.Items {
		if it.Level == ReadinessBlocker && !it.Forcible {
			r.CanForce = false
		}
	}
	// blocker 在前、warning 其次、ok 最后；同级保持加入顺序。
	rank := map[string]int{ReadinessBlocker: 0, ReadinessWarning: 1, ReadinessOK: 2}
	items := make([]ReadinessItem, 0, len(r.Items))
	for lvl := 0; lvl < 3; lvl++ {
		for _, it := range r.Items {
			if rank[it.Level] == lvl {
				items = append(items, it)
			}
		}
	}
	r.Items = items
}

// ListingBlockedError 上架检查没通过：带着完整清单，handler 回 422 + 清单，前端 / MCP 据此引导补全。
type ListingBlockedError struct {
	R *ProductReadiness
}

// Error 一句短中文（审核失败时直接显示）。
func (e *ListingBlockedError) Error() string {
	if e == nil || e.R == nil {
		return "商品还没有满足上架条件"
	}
	titles := make([]string, 0, 3)
	for _, it := range e.R.Items {
		if it.Level != ReadinessBlocker {
			continue
		}
		if len(titles) == 3 {
			break
		}
		t := it.Title
		if it.Detail != "" && it.err != nil {
			t = it.Detail
		}
		titles = append(titles, t)
	}
	return fmt.Sprintf("还有 %d 项需要补全才能上架：%s", e.R.Blockers, strings.Join(titles, "；"))
}

// Unwrap 带出交付物检查的原始错误（ErrAppNoInstaller、ErrDeckPluginNoRelease……），errors.Is 照常可用。
func (e *ListingBlockedError) Unwrap() []error {
	if e == nil || e.R == nil {
		return nil
	}
	var out []error
	for _, it := range e.R.Items {
		if it.Level == ReadinessBlocker && it.err != nil {
			out = append(out, it.err)
		}
	}
	return out
}

// IsListingBlocked 取出上架检查失败的清单。
func IsListingBlocked(err error) (*ProductReadiness, bool) {
	var be *ListingBlockedError
	if errors.As(err, &be) && be.R != nil {
		return be.R, true
	}
	return nil, false
}

// Readiness 一个商品的上架就绪度。
func (s *ProductService) Readiness(productID uint) (*ProductReadiness, error) {
	prod, err := s.Get(productID)
	if err != nil {
		return nil, err
	}
	out, err := s.ReadinessFor([]model.Product{*prod})
	if err != nil {
		return nil, err
	}
	return out[prod.ID], nil
}

// readinessKinds 一次请求里只算一次的分类集合（按 category_id 归类，不逐个回查商品）。
type readinessKinds struct {
	app, deck map[uint]struct{}
}

func loadReadinessKinds(db *gorm.DB) (*readinessKinds, error) {
	var k readinessKinds
	var err error
	if k.app, err = ApplicationCategoryIDSet(db); err != nil {
		return nil, err
	}
	if k.deck, err = DeckPluginCategoryIDSet(db); err != nil {
		return nil, err
	}
	return &k, nil
}

func (k *readinessKinds) of(p *model.Product) string {
	in := func(set map[uint]struct{}) bool {
		if p.CategoryID == nil {
			return false
		}
		_, ok := set[*p.CategoryID]
		return ok
	}
	switch {
	case in(k.deck):
		return "deck_plugin"
	case in(k.app):
		return "application"
	case p.ProductType == model.ProductTypeVirtual:
		return "virtual"
	default:
		return "physical"
	}
}

// ReadinessFor 批量计算（商品列表用）：SKU / 规格 / 价格 / B站绑定都是按整页一次查询。
func (s *ProductService) ReadinessFor(prods []model.Product) (map[uint]*ProductReadiness, error) {
	out := make(map[uint]*ProductReadiness, len(prods))
	if len(prods) == 0 {
		return out, nil
	}
	db := s.db
	ids := make([]uint, 0, len(prods))
	for _, p := range prods {
		ids = append(ids, p.ID)
	}
	kinds, err := loadReadinessKinds(db)
	if err != nil {
		return nil, err
	}

	var skus []model.Sku
	if err := db.Where("product_id IN ?", ids).Order("id asc").Find(&skus).Error; err != nil {
		return nil, err
	}
	skuIDs := make([]uint, 0, len(skus))
	for _, sk := range skus {
		skuIDs = append(skuIDs, sk.ID)
	}
	var axes []model.SpecAxis
	if err := db.Where("product_id IN ?", ids).Order("sort_order asc, id asc").Find(&axes).Error; err != nil {
		return nil, err
	}
	axisIDs := make([]uint, 0, len(axes))
	for _, a := range axes {
		axisIDs = append(axisIDs, a.ID)
	}
	optionEnabled := map[uint]bool{}
	optionLabel := map[uint]string{}
	if len(axisIDs) > 0 {
		var opts []model.SpecOption
		if err := db.Select("id", "axis_id", "label", "is_enabled").Where("axis_id IN ?", axisIDs).Find(&opts).Error; err != nil {
			return nil, err
		}
		for _, o := range opts {
			optionEnabled[o.ID] = o.IsEnabled
			optionLabel[o.ID] = o.Label
		}
	}
	skuOpts := map[uint]map[uint]*uint{} // sku → axis → option
	pricedSkus := map[uint]bool{}
	boundSkus := map[uint]bool{}
	if len(skuIDs) > 0 {
		var rows []model.SkuOption
		if err := db.Where("sku_id IN ?", skuIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			if skuOpts[r.SkuID] == nil {
				skuOpts[r.SkuID] = map[uint]*uint{}
			}
			skuOpts[r.SkuID][r.AxisID] = r.OptionID
		}
		var priced []uint
		if err := db.Table("sku_prices sp").Joins("JOIN currencies c ON c.id = sp.currency_id").
			Where("sp.sku_id IN ? AND sp.is_enabled = ? AND c.is_enabled = ?", skuIDs, true, true).
			Distinct("sp.sku_id").Pluck("sp.sku_id", &priced).Error; err != nil {
			return nil, err
		}
		for _, id := range priced {
			pricedSkus[id] = true
		}
		// 绑定了 B站工坊 / 小店 规格的 SKU 走兑换，不靠商城标价。
		var bound []uint
		if err := db.Model(&model.BiliWorkshopBinding{}).Where("sku_id IN ?", skuIDs).
			Distinct("sku_id").Pluck("sku_id", &bound).Error; err != nil {
			return nil, err
		}
		for _, id := range bound {
			boundSkus[id] = true
		}
	}

	skusOf := map[uint][]model.Sku{}
	for _, sk := range skus {
		skusOf[sk.ProductID] = append(skusOf[sk.ProductID], sk)
	}
	axesOf := map[uint][]model.SpecAxis{}
	for _, a := range axes {
		axesOf[a.ProductID] = append(axesOf[a.ProductID], a)
	}

	for i := range prods {
		p := &prods[i]
		r := &ProductReadiness{ProductID: p.ID, Status: p.Status, Kind: kinds.of(p), Skus: []SkuVerdict{}}
		s.readinessSkus(r, p, skusOf[p.ID], axesOf[p.ID], skuOpts, optionEnabled, optionLabel, pricedSkus, boundSkus)
		if err := s.readinessCover(r, p); err != nil {
			return nil, err
		}
		if err := s.readinessDelivery(r, p); err != nil {
			return nil, err
		}
		readinessContent(r, p)
		r.finish()
		out[p.ID] = r
	}
	return out, nil
}

func (s *ProductService) readinessSkus(r *ProductReadiness, p *model.Product, skus []model.Sku, axes []model.SpecAxis,
	skuOpts map[uint]map[uint]*uint, optionEnabled map[uint]bool, optionLabel map[uint]string,
	priced, bound map[uint]bool) {
	var enabledAxes []model.SpecAxis
	for _, a := range axes {
		if a.IsEnabled {
			enabledAxes = append(enabledAxes, a)
		}
	}
	activeBroken := []uint{}
	notSellable := []uint{}
	reasonCount := map[string]int{}
	for _, sk := range skus {
		v := SkuVerdict{SkuID: sk.ID, Code: sk.Code}
		labels := []string{}
		specOK := true
		for _, a := range enabledAxes {
			opt := skuOpts[sk.ID][a.ID]
			switch {
			case opt == nil:
				if a.IsRequired {
					specOK = false
				}
			case !optionEnabled[*opt]:
				specOK = false
			default:
				labels = append(labels, optionLabel[*opt])
			}
		}
		v.Spec = strings.Join(labels, " / ")
		if sk.Status != model.SkuStatusActive {
			v.Reasons = append(v.Reasons, SkuReasonStatus)
		}
		if sk.Available() <= 0 {
			v.Reasons = append(v.Reasons, SkuReasonStock)
		}
		if !priced[sk.ID] && !bound[sk.ID] {
			v.Reasons = append(v.Reasons, SkuReasonPrice)
		}
		if !specOK {
			v.Reasons = append(v.Reasons, SkuReasonSpec)
		}
		v.Sellable = len(v.Reasons) == 0
		if v.Sellable {
			r.SellableSkus++
		} else {
			notSellable = append(notSellable, sk.ID)
			for _, why := range v.Reasons {
				reasonCount[why]++
			}
			if sk.Status == model.SkuStatusActive {
				activeBroken = append(activeBroken, sk.ID)
			}
		}
		r.Skus = append(r.Skus, v)
	}
	r.TotalSkus = len(skus)

	tools := []string{"sku_generate", "sku_update_batch"}
	switch {
	case r.SellableSkus > 0:
		r.add(ReadinessItem{Key: "skus", Level: ReadinessOK, Title: fmt.Sprintf("%d 个 SKU 可以购买", r.SellableSkus),
			Section: ReadinessSectionSpecs, Anchor: "skus"})
	case len(skus) == 0:
		lvl, title := ReadinessBlocker, "还没有 SKU"
		detail := "买家要选一个 SKU 才能下单。只有一种规格时直接「创建默认 SKU」；有颜色、尺码等多种规格时先添加规格，再「生成 SKU」。"
		if p.GrantToAllRegistered {
			lvl, detail = ReadinessWarning, "已开启「默认发放给所有已注册用户」，没有 SKU 也能上架，但买家无法单独购买。"
		}
		r.add(ReadinessItem{Key: "skus", Level: lvl, Title: title, Detail: detail, Section: ReadinessSectionSpecs, Anchor: "skus",
			Action: "去创建 SKU", Tools: append([]string{"specs_define"}, tools...), Forcible: true})
	default:
		lvl := ReadinessBlocker
		detail := skuReasonDetail(len(skus), reasonCount)
		if p.GrantToAllRegistered {
			lvl = ReadinessWarning
		}
		r.add(ReadinessItem{Key: "skus", Level: lvl, Title: "没有可以购买的 SKU", Detail: detail,
			Section: ReadinessSectionSpecs, Anchor: "skus", Action: skuReasonAction(reasonCount), Targets: notSellable,
			Tools: tools, Forcible: true})
	}
	if r.SellableSkus > 0 && len(activeBroken) > 0 {
		r.add(ReadinessItem{Key: "skus_partial", Level: ReadinessWarning,
			Title:   fmt.Sprintf("%d 个在售的 SKU 买不了", len(activeBroken)),
			Detail:  "买家能看到这些规格，但缺价格、库存或规格不完整，下单会失败。补全或改为停售。",
			Section: ReadinessSectionSpecs, Anchor: "skus", Action: "去补全", Targets: activeBroken, Tools: tools})
	}
	if len(enabledAxes) == 0 && len(skus) > 1 {
		r.add(ReadinessItem{Key: "skus_no_axes", Level: ReadinessWarning,
			Title:   "没有规格却有多个 SKU",
			Detail:  "商品没有启用的规格时，买家只会看到第一个 SKU。请添加规格区分它们，或删除多余的 SKU。",
			Section: ReadinessSectionSpecs, Anchor: "specs", Action: "去设置规格", Tools: []string{"specs_define", "sku_delete"}})
	}
}

func skuReasonDetail(total int, reasons map[string]int) string {
	parts := []string{}
	if n := reasons[SkuReasonStatus]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d 个未设为在售", n))
	}
	if n := reasons[SkuReasonPrice]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d 个没有启用的价格", n))
	}
	if n := reasons[SkuReasonStock]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d 个库存为 0", n))
	}
	if n := reasons[SkuReasonSpec]; n > 0 {
		parts = append(parts, fmt.Sprintf("%d 个规格不完整", n))
	}
	return fmt.Sprintf("共 %d 个 SKU：%s。可售 = 在售 + 有启用的价格 + 有库存 + 规格完整。", total, strings.Join(parts, "，"))
}

func skuReasonAction(reasons map[string]int) string {
	switch {
	case reasons[SkuReasonPrice] > 0:
		return "去设置价格"
	case reasons[SkuReasonStock] > 0:
		return "去设置库存"
	case reasons[SkuReasonStatus] > 0:
		return "去开售"
	default:
		return "去补全规格"
	}
}

func (s *ProductService) readinessCover(r *ProductReadiness, p *model.Product) error {
	if strings.TrimSpace(p.CoverURL) != "" {
		r.add(ReadinessItem{Key: "cover", Level: ReadinessOK, Title: "已设置封面", Section: ReadinessSectionBasic, Anchor: "cover"})
		return nil
	}
	detail := "列表和商品页都靠封面吸引买家，上传一张清晰的商品图。"
	r.add(ReadinessItem{Key: "cover", Level: ReadinessBlocker, Title: "还没有封面", Detail: detail,
		Section: ReadinessSectionBasic, Anchor: "cover", Action: "去上传封面", Tools: []string{"image_upload", "product_media_set"},
		Forcible: true})
	return nil
}

// readinessDelivery 交付物：原有的四项上架检查，原样作为不可跳过的 blocker。
func (s *ProductService) readinessDelivery(r *ProductReadiness, p *model.Product) error {
	check := func(key, okTitle, title, anchor, action string, tools []string, problem error) {
		if problem == nil {
			r.add(ReadinessItem{Key: key, Level: ReadinessOK, Title: okTitle, Section: ReadinessSectionDelivery, Anchor: anchor})
			return
		}
		r.add(ReadinessItem{Key: key, Level: ReadinessBlocker, Title: title, Detail: problem.Error(),
			Section: ReadinessSectionDelivery, Anchor: anchor, Action: action, Tools: tools, err: problem})
	}
	// split 把检查本身的数据库错误和「没满足」分开：前者直接返回。
	split := func(err error, sentinels ...error) (error, error) {
		if err == nil {
			return nil, nil
		}
		for _, sentinel := range sentinels {
			if errors.Is(err, sentinel) {
				return err, nil
			}
		}
		return nil, err
	}
	switch r.Kind {
	case "deck_plugin":
		problem, err := split(deckReleaseProblem(s.db, p.ID), ErrDeckPluginNoRelease)
		if err != nil {
			return err
		}
		check("delivery_deck", "已上传插件版本", "还没有上传 Deck 插件版本", "deck", "去上传插件", nil, problem)
	case "application":
		if p.GrantToAllRegistered {
			break
		}
		problem, err := split(appInstallerProblem(s.db, p.ID), ErrAppNoInstaller)
		if err != nil {
			return err
		}
		check("delivery_app", "已发布带安装包的版本", "还没有发布安装包", "app", "去发布版本", nil, problem)
	}
	return nil
}

func readinessContent(r *ProductReadiness, p *model.Product) {
	if p.CategoryID == nil || *p.CategoryID == 0 {
		r.add(ReadinessItem{Key: "category", Level: ReadinessWarning, Title: "没有选择分类",
			Detail: "未分类的商品不会出现在分类导航里。", Section: ReadinessSectionBasic, Anchor: "category",
			Action: "去选择分类", Tools: []string{"category_list", "product_update"}})
	}
	if strings.TrimSpace(p.DetailMD) == "" && strings.TrimSpace(p.Brief) == "" {
		r.add(ReadinessItem{Key: "detail", Level: ReadinessWarning, Title: "还没有商品介绍",
			Detail: "写一段简介和详情图文，告诉买家买到的是什么、怎么使用。", Section: ReadinessSectionBasic, Anchor: "detail",
			Action: "去写介绍", Tools: []string{"product_update"}})
	} else if strings.TrimSpace(p.DetailMD) == "" {
		r.add(ReadinessItem{Key: "detail", Level: ReadinessWarning, Title: "还没有详情图文",
			Detail: "商品页只有一句简介，补充详情图文能提高转化。", Section: ReadinessSectionBasic, Anchor: "detail",
			Action: "去写详情", Tools: []string{"product_update"}})
	}
}
