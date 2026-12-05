package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

// apiProduct 后台商品接口返回的字段（只取工具需要的）。
type apiProduct struct {
	ID            uint                        `json:"id"`
	MerchantID    uint                        `json:"merchant_id"`
	Code          string                      `json:"code"`
	Name          string                      `json:"name"`
	Subtitle      string                      `json:"subtitle"`
	CategoryID    *uint                       `json:"category_id"`
	ProductType   string                      `json:"product_type"`
	CoverURL      string                      `json:"cover_url"`
	Brief         string                      `json:"brief"`
	DetailMD      string                      `json:"detail_md"`
	DeliveryNote  string                      `json:"delivery_note"`
	Status        string                      `json:"status"`
	IsHidden      bool                        `json:"is_hidden"`
	SortOrder     int                         `json:"sort_order"`
	PerUserLimit  int                         `json:"per_user_limit"`
	ListingReview *model.ProductListingReview `json:"listing_review"`
	Readiness     *service.ReadinessSummary   `json:"readiness"`
}

func (c *Call) product(id ID) (*apiProduct, error) {
	if id == 0 {
		return nil, errors.New("缺少 product_id（用 product_list 查）")
	}
	var p apiProduct
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d", id), nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (c *Call) readiness(id uint) (*service.ProductReadiness, error) {
	var r service.ProductReadiness
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/readiness", id), nil, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// compactReadiness 改动后附带的简版清单：还差什么、用什么工具修。
func compactReadiness(r *service.ProductReadiness) map[string]any {
	if r == nil {
		return nil
	}
	blockers := []map[string]any{}
	warnings := []string{}
	for _, it := range r.Items {
		switch it.Level {
		case service.ReadinessBlocker:
			b := map[string]any{"key": it.Key, "title": it.Title}
			if it.Detail != "" {
				b["detail"] = it.Detail
			}
			if len(it.Tools) > 0 {
				b["tools"] = it.Tools
			} else {
				b["tools"] = "只能在网页后台完成"
			}
			if len(it.Targets) > 0 {
				b["sku_ids"] = it.Targets
			}
			blockers = append(blockers, b)
		case service.ReadinessWarning:
			warnings = append(warnings, it.Title)
		}
	}
	return map[string]any{"can_submit": r.CanSubmit, "blockers": blockers, "warnings": warnings,
		"sellable_skus": r.SellableSkus, "total_skus": r.TotalSkus}
}

// nextSteps 由清单推出下一步建议。
func nextSteps(p *apiProduct, r *service.ProductReadiness) []string {
	if p == nil || r == nil {
		return nil
	}
	switch p.Status {
	case model.ProductStatusPendingReview:
		return []string{"已提交上架审核，等待平台审核；需要修改可以先 listing_withdraw 撤回"}
	case model.ProductStatusListed:
		if r.Blockers > 0 {
			return []string{"商品在售但目前买家买不了：按 readiness.blockers 修好（多半是 SKU 没货或没价）"}
		}
		return nil
	}
	out := []string{}
	for _, it := range r.Items {
		if it.Level != service.ReadinessBlocker {
			continue
		}
		if len(it.Tools) > 0 {
			out = append(out, fmt.Sprintf("%s → %s", it.Title, strings.Join(it.Tools, " / ")))
		} else {
			out = append(out, fmt.Sprintf("%s → 请用户在网页后台「交付」里完成", it.Title))
		}
	}
	if len(out) == 0 {
		out = append(out, "已满足上架条件：把商品信息列给用户确认后 listing_submit")
	}
	return out
}

func productBrief(p *apiProduct) map[string]any {
	out := map[string]any{"id": p.ID, "code": p.Code, "name": p.Name, "status": p.Status, "merchant_id": p.MerchantID,
		"product_type": p.ProductType, "category_id": p.CategoryID, "is_hidden": p.IsHidden,
		"admin_url": fmt.Sprintf("/owner/mall/products/%d", p.ID), "store_url": "/p/" + p.Code}
	if p.CoverURL != "" {
		out["cover_url"] = p.CoverURL
	}
	if rv := p.ListingReview; rv != nil && p.Status != model.ProductStatusListed {
		review := map[string]any{"status": rv.Status}
		if rv.ReviewNote != "" {
			review["review_note"] = rv.ReviewNote
		}
		out["listing_review"] = review
	}
	return out
}

func productTools() []*Tool {
	return []*Tool{
		{
			Name:  "product_list",
			Title: "商品列表",
			Description: `列出商品。可按 status（draft / pending_review / listed / delisted）、关键词 q（名称或编码）、merchant_id 筛选。` +
				`每行带 readiness（未上架商品离上架还差几项，first 是第一项缺的）。要看 SKU、价格、库存用 product_get。`,
			Scope: "mall:product:read", ReadOnly: true,
			Schema: obj(props(
				opt("merchant_id", idSchema("店铺 id；不传 = 你能管理的全部店铺")),
				opt("status", enum("商品状态", "draft", "pending_review", "listed", "delisted")),
				opt("q", str("名称或编码关键词")),
				opt("page", integer("页码，从 1 开始")),
				opt("size", integer("每页条数，默认 20，最多 100")),
			)),
			Run: runProductList,
		},
		{
			Name:  "product_get",
			Title: "商品详情",
			Description: `一个商品的完整信息。sections 可选：basic（基本信息，总是包含）、specs（规格与选项）、skus（每个 SKU 的规格、状态、库存、各币种价格、能否购买及原因）、` +
				`readiness（上架清单）、media（图集 / 视频）、addons（增项）、attributes（参数）、delivery（交付步骤）。默认 specs + skus + readiness。`,
			Scope: "mall:product:read", ReadOnly: true, Untrusted: productUntrusted,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				opt("sections", array("要返回的部分", enum("", "specs", "skus", "readiness", "media", "addons", "attributes", "delivery"))),
			)),
			Run: runProductGet,
		},
		{
			Name:  "product_create",
			Title: "新建商品（可一次带规格和价格）",
			Description: `新建一个草稿商品，并可以一步到位建好规格和 SKU：
- 只有一种规格：不传 specs，传 sku_defaults（价格、库存）→ 自动建一个默认 SKU。
- 有多种规格：specs = [{name:"尺码", options:["S","M","L"]}, …]，按组合生成 SKU，都用 sku_defaults 的价格库存，之后可用 sku_update_batch 单独改。
- cover_url 可以是任意 https 图片地址（会自动转存），也可以是 image_upload 返回的站内地址。
- detail_html：详情图文，简单 HTML（<p> <h3> <ul><li> <img src>）。
返回商品、已完成的步骤、上架清单 readiness 和 next_steps。中途失败会返回 product_id 和已完成的步骤，可以接着用别的工具继续，不要重复新建。`,
			Scope: "mall:product:write",
			Schema: obj(props(
				opt("merchant_id", idSchema("店铺 id；只属于一个店铺时可不传")),
				req("name", str("商品名")),
				opt("category_id", idSchema("分类 id（category_list）")),
				opt("product_type", enum("virtual 虚拟（默认；应用 / 插件必须是虚拟）/ physical 实体（要发货）", "virtual", "physical")),
				opt("subtitle", str("副标题，一句卖点")),
				opt("brief", str("简介，显示在列表和商品页顶部")),
				opt("detail_html", str("详情图文（简单 HTML）")),
				opt("cover_url", str("封面图地址（https 外链会自动转存）")),
				opt("per_user_limit", integer("每人限购件数，0 = 不限；免费商品建议 1")),
				opt("specs", array("规格（没有就不传）", objOf("一个规格", req("name", str("规格名，如 尺码")),
					req("options", array("选项", str("选项名，如 S"))), opt("required", boolean("买家是否必须选（默认 true）"))))),
				opt("sku_defaults", objOf("新 SKU 的默认值",
					opt("price", money("价格，如 \"19.9\"；免费填 \"0\"")),
					opt("currency", str("币种代码（shop_overview 的 currencies），默认第一个")),
					opt("stock", integer("库存（每个 SKU），虚拟商品可以设大一些")),
					opt("status", enum("active 直接在售（默认）/ hidden 先停售", "active", "hidden")))),
			)),
			Run: runProductCreate,
		},
		{
			Name:  "product_update",
			Title: "修改商品信息",
			Description: `修改商品的基本信息，只传要改的字段，其余保持不变（服务端先读后合并）。cover_url 可以是 https 外链（自动转存）。` +
				`category_id 传 0 = 清空分类。改价格库存用 sku_update_batch，改图集用 product_media_set。`,
			Scope: "mall:product:write", Idempotent: true, Destructive: true,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				opt("name", str("商品名")),
				opt("subtitle", str("副标题")),
				opt("category_id", idSchema("分类 id；0 = 清空")),
				opt("product_type", enum("商品类型", "virtual", "physical")),
				opt("brief", str("简介")),
				opt("detail_html", str("详情图文（简单 HTML，整体替换）")),
				opt("delivery_note", str("交付说明")),
				opt("cover_url", str("封面图地址")),
				opt("is_hidden", boolean("上架但不展示（不出现在列表 / 搜索 / 分类，有链接仍可购买）")),
				opt("per_user_limit", integer("每人限购件数，0 = 不限")),
			)),
			Run: runProductUpdate,
		},
		{
			Name:        "product_delete",
			Title:       "删除商品",
			Description: `删除商品（不能恢复）。已经有订单的商品建议用 product_delist 下架，而不是删除。需要 confirm: true。`,
			Scope:       "mall:product:write", Destructive: true,
			Schema: obj(props(req("product_id", idSchema("商品 id")), confirmProp)),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					ProductID ID   `json:"product_id"`
					Confirm   bool `json:"confirm"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d", a.ProductID), nil, nil); err != nil {
					return nil, err
				}
				return map[string]any{"deleted": a.ProductID}, nil
			},
		},
		{
			Name:  "image_upload",
			Title: "上传图片",
			Description: `把一张图片存进商城，返回站内地址（用于 cover_url、图集）。二选一：url（https 外链，服务端下载）或 data_base64（图片 base64，适合小图）。` +
				`本地大文件更适合用 curl 直接上传：curl -H "Authorization: Bearer <令牌>" -F scene=mall -F file=@a.png <商城地址>/api/v1/files（返回 data.url）。` +
				`支持 png / jpg / webp / gif，最大 8 MB。`,
			Scope: "mall:product:write",
			Schema: obj(props(
				opt("url", str("图片的 http(s) 地址")),
				opt("data_base64", str("图片内容的 base64（可带 data:image/png;base64, 前缀）")),
				opt("filename", str("文件名，如 cover.png")),
			)),
			Run: runImageUpload,
		},
		{
			Name:  "product_media_set",
			Title: "设置封面与图集",
			Description: `设置封面和商品页轮播图集（声明式：gallery 给出的就是最终的图集和顺序，没列出的旧图会被移除）。` +
				`地址可以是 https 外链（自动转存）或站内地址。videos 同理（站内视频地址或外链）。只想改封面就只传 cover_url。`,
			Scope: "mall:product:write", Idempotent: true, Destructive: true,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				opt("cover_url", str("封面图")),
				opt("gallery", array("轮播图集（按顺序）", str("图片地址"))),
				opt("videos", array("视频（按顺序）", str("视频地址"))),
			)),
			Run: runProductMediaSet,
		},
	}
}

func runProductList(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		MerchantID ID     `json:"merchant_id"`
		Status     string `json:"status"`
		Q          string `json:"q"`
		Page       int    `json:"page"`
		Size       int    `json:"size"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	q := url.Values{}
	if a.MerchantID != 0 {
		q.Set("merchant_id", strconv.Itoa(int(a.MerchantID)))
	}
	if a.Status != "" {
		q.Set("status", a.Status)
	}
	if a.Q != "" {
		q.Set("q", a.Q)
	}
	if a.Page > 0 {
		q.Set("page", strconv.Itoa(a.Page))
	}
	if a.Size > 0 {
		q.Set("size", strconv.Itoa(min(a.Size, 100)))
	}
	var res struct {
		Items []apiProduct `json:"items"`
		Total int64        `json:"total"`
		Page  int          `json:"page"`
		Size  int          `json:"size"`
	}
	if err := c.get("/admin/mall/products", q, &res); err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(res.Items))
	for i := range res.Items {
		p := &res.Items[i]
		row := productBrief(p)
		if p.Readiness != nil {
			row["readiness"] = p.Readiness
		}
		items = append(items, row)
	}
	return map[string]any{"items": items, "total": res.Total, "page": res.Page, "size": res.Size}, nil
}

type apiAxis struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	IsRequired  bool   `json:"is_required"`
	IsEnabled   bool   `json:"is_enabled"`
	DisplayMode string `json:"display_mode"`
	SortOrder   int    `json:"sort_order"`
	Description string `json:"description"`
}

type apiOption struct {
	ID        uint   `json:"id"`
	AxisID    uint   `json:"axis_id"`
	Label     string `json:"label"`
	IsEnabled bool   `json:"is_enabled"`
	SortOrder int    `json:"sort_order"`
}

type apiSku struct {
	ID            uint   `json:"id"`
	Code          string `json:"code"`
	Status        string `json:"status"`
	StockTotal    int    `json:"stock_total"`
	StockReserved int    `json:"stock_reserved"`
	Memo          string `json:"memo"`
	SpecLabel     string `json:"spec_label"`
	Options       []struct {
		AxisID   uint  `json:"axis_id"`
		OptionID *uint `json:"option_id"`
	} `json:"options"`
	Prices []struct {
		CurrencyID     uint    `json:"currency_id"`
		Price          string  `json:"price"`
		CompareAtPrice *string `json:"compare_at_price"`
		IsEnabled      bool    `json:"is_enabled"`
	} `json:"prices"`
}

func (c *Call) axes(pid uint) ([]apiAxis, map[uint][]apiOption, error) {
	var axes []apiAxis
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/spec-axes", pid), nil, &axes); err != nil {
		return nil, nil, err
	}
	opts := map[uint][]apiOption{}
	for _, a := range axes {
		var list []apiOption
		if err := c.get(fmt.Sprintf("/admin/mall/products/%d/spec-axes/%d/options", pid, a.ID), nil, &list); err != nil {
			return nil, nil, err
		}
		opts[a.ID] = list
	}
	return axes, opts, nil
}

func (c *Call) skus(pid uint) ([]apiSku, error) {
	var list []apiSku
	err := c.get(fmt.Sprintf("/admin/mall/products/%d/skus", pid), nil, &list)
	return list, err
}

// currencyCodes 币种 id → code（含停用的，价格可能挂在停用币种上）。
func (c *Call) currencyCodes() (map[uint]model.Currency, error) {
	var rows []model.Currency
	if err := c.s.db.Order("sort_order asc, id asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint]model.Currency, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

// defaultCurrency 第一个启用的币种（按排序）。
func (c *Call) defaultCurrency() (string, error) {
	var cur model.Currency
	if err := c.s.db.Where("is_enabled = ?", true).Order("sort_order asc, id asc").First(&cur).Error; err != nil {
		return "", errors.New("商城没有启用的币种")
	}
	return cur.Code, nil
}

func specView(axes []apiAxis, opts map[uint][]apiOption) []map[string]any {
	out := make([]map[string]any, 0, len(axes))
	for _, a := range axes {
		labels := []map[string]any{}
		for _, o := range opts[a.ID] {
			labels = append(labels, map[string]any{"id": o.ID, "label": o.Label, "enabled": o.IsEnabled})
		}
		out = append(out, map[string]any{"id": a.ID, "name": a.Name, "required": a.IsRequired, "enabled": a.IsEnabled,
			"display": a.DisplayMode, "options": labels})
	}
	return out
}

func skuView(list []apiSku, cur map[uint]model.Currency, verdicts map[uint]service.SkuVerdict) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, s := range list {
		prices := []map[string]any{}
		for _, p := range s.Prices {
			cc := cur[p.CurrencyID]
			row := map[string]any{"currency": cc.Code, "price": p.Price, "enabled": p.IsEnabled && cc.IsEnabled}
			if p.CompareAtPrice != nil && *p.CompareAtPrice != "" {
				row["compare_at_price"] = *p.CompareAtPrice
			}
			prices = append(prices, row)
		}
		spec := s.SpecLabel
		if spec == "" {
			spec = "默认规格"
		}
		row := map[string]any{"id": s.ID, "code": s.Code, "spec": spec, "status": s.Status, "stock": s.StockTotal,
			"available": s.StockTotal - s.StockReserved, "prices": prices}
		if s.Memo != "" {
			row["memo"] = s.Memo
		}
		if v, ok := verdicts[s.ID]; ok {
			row["sellable"] = v.Sellable
			if !v.Sellable {
				why := []string{}
				for _, r := range v.Reasons {
					why = append(why, skuReasonText[r])
				}
				row["unsellable_because"] = why
			}
		}
		out = append(out, row)
	}
	return out
}

var skuReasonText = map[string]string{
	service.SkuReasonStatus: "不是在售状态",
	service.SkuReasonStock:  "可用库存为 0",
	service.SkuReasonPrice:  "没有启用的价格",
	service.SkuReasonSpec:   "规格不完整",
}

func runProductGet(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID       `json:"product_id"`
		Sections  []string `json:"sections"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, s := range a.Sections {
		want[s] = true
	}
	if len(want) == 0 {
		want = map[string]bool{"specs": true, "skus": true, "readiness": true}
	}
	out := productBrief(p)
	out["subtitle"], out["brief"], out["detail_html"] = p.Subtitle, p.Brief, p.DetailMD
	out["per_user_limit"], out["delivery_note"] = p.PerUserLimit, p.DeliveryNote
	var r *service.ProductReadiness
	if want["readiness"] || want["skus"] {
		if r, err = c.readiness(p.ID); err != nil {
			return nil, err
		}
	}
	if want["specs"] {
		axes, opts, err := c.axes(p.ID)
		if err != nil {
			return nil, err
		}
		out["specs"] = specView(axes, opts)
	}
	if want["skus"] {
		list, err := c.skus(p.ID)
		if err != nil {
			return nil, err
		}
		cur, err := c.currencyCodes()
		if err != nil {
			return nil, err
		}
		verdicts := map[uint]service.SkuVerdict{}
		for _, v := range r.Skus {
			verdicts[v.SkuID] = v
		}
		out["skus"] = skuView(list, cur, verdicts)
	}
	if want["readiness"] {
		out["readiness"] = compactReadiness(r)
		out["next_steps"] = nextSteps(p, r)
	}
	if want["media"] {
		var media []map[string]any
		if err := c.get(fmt.Sprintf("/admin/mall/products/%d/media", p.ID), nil, &media); err != nil {
			return nil, err
		}
		out["media"] = media
	}
	if want["addons"] {
		groups, err := c.addonGroups(p.ID)
		if err != nil {
			return nil, err
		}
		out["addons"] = groups
	}
	if want["attributes"] {
		var attrs []map[string]any
		if err := c.get(fmt.Sprintf("/admin/mall/products/%d/attributes", p.ID), nil, &attrs); err != nil {
			return nil, err
		}
		out["attributes"] = attrs
	}
	if want["delivery"] {
		var steps []map[string]any
		if err := c.get(fmt.Sprintf("/admin/mall/products/%d/delivery-steps", p.ID), nil, &steps); err != nil {
			return nil, err
		}
		out["delivery_steps"] = steps
	}
	return out, nil
}

type specArg struct {
	Name     string   `json:"name"`
	Options  []string `json:"options"`
	Required *bool    `json:"required"`
}

type skuDefaultsArg struct {
	Price    Money  `json:"price"`
	Currency string `json:"currency"`
	Stock    *int   `json:"stock"`
	Status   string `json:"status"`
}

func runProductCreate(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		MerchantID   ID              `json:"merchant_id"`
		Name         string          `json:"name"`
		CategoryID   ID              `json:"category_id"`
		ProductType  string          `json:"product_type"`
		Subtitle     string          `json:"subtitle"`
		Brief        string          `json:"brief"`
		DetailHTML   string          `json:"detail_html"`
		CoverURL     string          `json:"cover_url"`
		PerUserLimit *int            `json:"per_user_limit"`
		Specs        []specArg       `json:"specs"`
		SkuDefaults  *skuDefaultsArg `json:"sku_defaults"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Name) == "" {
		return nil, errors.New("缺少商品名 name")
	}
	mid, err := c.merchant(a.MerchantID)
	if err != nil {
		return nil, err
	}
	if a.ProductType == "" {
		a.ProductType = model.ProductTypeVirtual
	}
	cover, err := c.rehost(a.CoverURL)
	if err != nil {
		return nil, err
	}
	in := map[string]any{"merchant_id": mid, "name": strings.TrimSpace(a.Name), "subtitle": a.Subtitle,
		"category_id": uint(a.CategoryID), "product_type": a.ProductType, "cover_url": cover, "brief": a.Brief,
		"detail_md": a.DetailHTML}
	if a.PerUserLimit != nil {
		in["per_user_limit"] = *a.PerUserLimit
	}
	var p apiProduct
	if err := c.send(http.MethodPost, "/admin/mall/products", in, &p); err != nil {
		return nil, err
	}
	done := []string{fmt.Sprintf("创建草稿商品 #%d", p.ID)}
	partial := func(step string, err error) (any, error) {
		return map[string]any{"product_id": p.ID, "completed_steps": done, "failed_step": step}, err
	}
	if len(a.Specs) > 0 {
		created, err := c.defineSpecs(p.ID, a.Specs)
		if err != nil {
			return partial("建立规格", err)
		}
		done = append(done, fmt.Sprintf("建立规格（新增 %d 个选项）", created))
	}
	if len(a.Specs) > 0 || a.SkuDefaults != nil {
		res, err := c.generateSkus(p.ID, a.SkuDefaults, false)
		if err != nil {
			return partial("生成 SKU", err)
		}
		done = append(done, fmt.Sprintf("生成 %d 个 SKU", res.Created))
	}
	return c.productOutcome(p.ID, done)
}

// productOutcome 改动后的统一返回：商品摘要 + 完成的步骤 + 上架清单 + 下一步。
func (c *Call) productOutcome(pid uint, done []string) (any, error) {
	p, err := c.product(ID(pid))
	if err != nil {
		return nil, err
	}
	r, err := c.readiness(pid)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"product": productBrief(p), "readiness": compactReadiness(r), "next_steps": nextSteps(p, r)}
	if len(done) > 0 {
		out["completed_steps"] = done
	}
	return out, nil
}

func runProductUpdate(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID    ID      `json:"product_id"`
		Name         *string `json:"name"`
		Subtitle     *string `json:"subtitle"`
		CategoryID   *ID     `json:"category_id"`
		ProductType  *string `json:"product_type"`
		Brief        *string `json:"brief"`
		DetailHTML   *string `json:"detail_html"`
		DeliveryNote *string `json:"delivery_note"`
		CoverURL     *string `json:"cover_url"`
		IsHidden     *bool   `json:"is_hidden"`
		PerUserLimit *int    `json:"per_user_limit"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	pick := func(v *string, cur string) string {
		if v != nil {
			return *v
		}
		return cur
	}
	cover := p.CoverURL
	if a.CoverURL != nil {
		if cover, err = c.rehost(*a.CoverURL); err != nil {
			return nil, err
		}
	}
	// 更新接口会把没传的副标题 / 封面 / 介绍 / 交付说明 / 排序清空：先读后合并，全部带上。
	in := map[string]any{"name": pick(a.Name, p.Name), "subtitle": pick(a.Subtitle, p.Subtitle),
		"product_type": pick(a.ProductType, p.ProductType), "cover_url": cover, "brief": pick(a.Brief, p.Brief),
		"detail_md": pick(a.DetailHTML, p.DetailMD), "delivery_note": pick(a.DeliveryNote, p.DeliveryNote),
		"sort_order": p.SortOrder}
	if a.CategoryID != nil {
		in["category_id"] = uint(*a.CategoryID)
	}
	if a.IsHidden != nil {
		in["is_hidden"] = *a.IsHidden
	}
	if a.PerUserLimit != nil {
		in["per_user_limit"] = *a.PerUserLimit
	}
	if err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d", p.ID), in, nil); err != nil {
		return nil, err
	}
	return c.productOutcome(p.ID, []string{"已更新商品信息"})
}

func runImageUpload(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		URL        string `json:"url"`
		DataBase64 string `json:"data_base64"`
		Filename   string `json:"filename"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	var data []byte
	name := strings.TrimSpace(a.Filename)
	switch {
	case a.DataBase64 != "":
		b, err := decodeImageBase64(a.DataBase64)
		if err != nil {
			return nil, err
		}
		data = b
	case a.URL != "":
		if isLocalFileURL(a.URL) {
			return map[string]any{"url": a.URL, "note": "已经是站内地址，不用再上传"}, nil
		}
		b, n, err := fetchImage(c.ctx(), a.URL)
		if err != nil {
			return nil, err
		}
		data = b
		if name == "" {
			name = n
		}
	default:
		return nil, errors.New("传 url 或 data_base64 其中一个")
	}
	if name == "" || !strings.Contains(name, ".") {
		name = "image" + extForImage(data)
	}
	u, err := c.upload(name, data)
	if err != nil {
		return nil, err
	}
	return map[string]any{"url": u, "next_steps": []string{"把这个地址用在 product_update 的 cover_url 或 product_media_set 的 gallery 里"}}, nil
}

type apiMedia struct {
	ID        uint   `json:"id"`
	Kind      string `json:"kind"`
	URL       string `json:"url"`
	Scope     string `json:"scope"`
	SortOrder int    `json:"sort_order"`
}

func runProductMediaSet(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID        `json:"product_id"`
		CoverURL  *string   `json:"cover_url"`
		Gallery   *[]string `json:"gallery"`
		Videos    *[]string `json:"videos"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	done := []string{}
	if a.CoverURL != nil {
		cover, err := c.rehost(*a.CoverURL)
		if err != nil {
			return nil, err
		}
		in := map[string]any{"name": p.Name, "subtitle": p.Subtitle, "product_type": p.ProductType, "cover_url": cover,
			"brief": p.Brief, "detail_md": p.DetailMD, "delivery_note": p.DeliveryNote, "sort_order": p.SortOrder}
		if err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d", p.ID), in, nil); err != nil {
			return nil, err
		}
		done = append(done, "已设置封面")
	}
	var media []apiMedia
	if a.Gallery != nil || a.Videos != nil {
		if err := c.get(fmt.Sprintf("/admin/mall/products/%d/media", p.ID), nil, &media); err != nil {
			return nil, err
		}
	}
	sync := func(kind string, want []string, rehost bool) error {
		urls := make([]string, 0, len(want))
		for _, u := range want {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			if rehost {
				var err error
				if u, err = c.rehost(u); err != nil {
					return err
				}
			}
			urls = append(urls, u)
		}
		existing := map[string]apiMedia{}
		for _, m := range media {
			if m.Kind != kind || (m.Scope != "" && m.Scope != model.MediaScopeProduct) {
				continue
			}
			keep := false
			for _, u := range urls {
				if u == m.URL {
					keep = true
				}
			}
			if !keep {
				if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/media/%d", p.ID, m.ID), nil, nil); err != nil {
					return err
				}
				continue
			}
			existing[m.URL] = m
		}
		for i, u := range urls {
			body := map[string]any{"kind": kind, "url": u, "sort_order": i + 1, "scope": model.MediaScopeProduct}
			if m, ok := existing[u]; ok {
				if m.SortOrder != i+1 {
					if err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d/media/%d", p.ID, m.ID), body, nil); err != nil {
						return err
					}
				}
				continue
			}
			if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/media", p.ID), body, nil); err != nil {
				return err
			}
		}
		done = append(done, fmt.Sprintf("%s：%d 个", map[string]string{"gallery": "图集", "video": "视频"}[kind], len(urls)))
		return nil
	}
	if a.Gallery != nil {
		if err := sync(model.MediaKindGallery, *a.Gallery, true); err != nil {
			return map[string]any{"completed_steps": done}, err
		}
	}
	if a.Videos != nil {
		if err := sync(model.MediaKindVideo, *a.Videos, false); err != nil {
			return map[string]any{"completed_steps": done}, err
		}
	}
	return c.productOutcome(p.ID, done)
}
