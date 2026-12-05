package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

func skuTools() []*Tool {
	return []*Tool{
		{
			Name:  "specs_define",
			Title: "设置规格与选项",
			Description: `按名称补齐规格（如「尺码」）和选项（「S」「M」「L」）：已有的保留，没有的新建，不会删除任何东西（删除用 spec_delete）。` +
				`改完后用 sku_generate 按新的组合生成 SKU。没有规格的商品不需要这个工具（直接 sku_generate 建默认 SKU）。` +
				`注意：已经有默认 SKU（没有规格）的商品再加规格，要先 sku_delete 掉默认 SKU，否则买家只会看到它。`,
			Scope: "mall:product:write", Idempotent: true,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				req("specs", array("规格", objOf("一个规格", req("name", str("规格名")),
					req("options", array("选项", str("选项名"))),
					opt("required", boolean("买家是否必须选（默认 true；只对新建的规格生效）"))))),
			)),
			Run: runSpecsDefine,
		},
		{
			Name:  "spec_delete",
			Title: "删除规格或选项",
			Description: `删除一个规格（axis）或规格下的一个选项（option）。已被 SKU 用到的删不掉（会返回冲突）：先 sku_delete 相关 SKU，` +
				`或者让它们停售。需要 confirm: true。`,
			Scope: "mall:product:write", Destructive: true,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				req("spec", str("规格名或规格 id")),
				opt("option", str("选项名或选项 id；不传 = 删除整个规格")),
				confirmProp,
			)),
			Run: runSpecDelete,
		},
		{
			Name:  "sku_generate",
			Title: "生成 SKU（补齐规格组合）",
			Description: `按规格的每种组合补上还没有的 SKU（已有的不动）；商品没有规格且还没有 SKU 时建一个「默认 SKU」。` +
				`可以一次给价格 / 库存 / 状态（默认 status=active 直接在售）。先 dry_run: true 看会新建几个。` +
				`没给价格的 SKU 买家买不了，之后用 sku_update_batch 补。`,
			Scope: "mall:product:write",
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				opt("dry_run", boolean("只看会新建几个，不写入")),
				opt("price", money("新 SKU 的价格，如 \"19.9\"")),
				opt("currency", str("币种代码，默认第一个启用的币种")),
				opt("stock", integer("新 SKU 的库存")),
				opt("status", enum("active 在售（默认）/ hidden 停售", "active", "hidden")),
			)),
			Run: runSkuGenerate,
		},
		{
			Name:  "sku_update_batch",
			Title: "批量改价格 / 库存 / 状态",
			Description: `逐行修改 SKU。每行用 sku 定位：SKU id、SKU 编码，或规格文字（如 "红 / L"，没有规格的商品用 "默认"）。` +
				`可改：price（按 currency 币种，只改这个币种，其他币种不动）、compare_at_price 划线价、price_enabled、stock（设为）或 stock_delta（加减）、` +
				`status（active 在售 / hidden 停售 / sold_out 售罄）、memo。apply_to_all 里的字段会作用到所有 SKU（行里的同名字段优先）。` +
				`改之前把新旧值列给用户确认。返回每行成功 / 失败（失败原因照实告诉用户）。`,
			Scope: "mall:product:write", Destructive: true,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				opt("currency", str("价格的币种代码，默认第一个启用的币种")),
				opt("rows", array("要改的 SKU", objOf("一行",
					req("sku", str("SKU id / 编码 / 规格文字")),
					opt("price", money("价格")),
					opt("compare_at_price", money("划线原价（空字符串 = 不显示）")),
					opt("price_enabled", boolean("价格是否启用（默认 true）")),
					opt("stock", integer("总库存设为")),
					opt("stock_delta", integer("总库存加减")),
					opt("status", enum("状态", "active", "hidden", "sold_out")),
					opt("memo", str("备注（只给后台看）"))))),
				opt("apply_to_all", objOf("作用到全部 SKU 的修改",
					opt("price", money("价格")),
					opt("stock", integer("总库存设为")),
					opt("stock_delta", integer("总库存加减")),
					opt("status", enum("状态", "active", "hidden", "sold_out")))),
			)),
			Run: runSkuUpdateBatch,
		},
		{
			Name:        "sku_delete",
			Title:       "删除 SKU",
			Description: `删除 SKU（sku：id / 编码 / 规格文字）。已有订单或被占用库存的 SKU 删不掉，改为 hidden 停售即可。需要 confirm: true。`,
			Scope:       "mall:product:write", Destructive: true,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				req("skus", array("要删除的 SKU", str("SKU id / 编码 / 规格文字"))),
				confirmProp,
			)),
			Run: runSkuDelete,
		},
	}
}

func norm(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// defineSpecs 按名称补齐规格和选项，返回新建的选项数。
func (c *Call) defineSpecs(pid uint, specs []specArg) (int, error) {
	axes, opts, err := c.axes(pid)
	if err != nil {
		return 0, err
	}
	created := 0
	for _, sp := range specs {
		name := strings.TrimSpace(sp.Name)
		if name == "" {
			return created, errors.New("规格名不能为空")
		}
		var axis *apiAxis
		for i := range axes {
			if norm(axes[i].Name) == norm(name) {
				axis = &axes[i]
			}
		}
		if axis == nil {
			required := true
			if sp.Required != nil {
				required = *sp.Required
			}
			var a apiAxis
			if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/spec-axes", pid),
				map[string]any{"name": name, "is_required": required, "display_mode": "text", "sort_order": len(axes) + 1}, &a); err != nil {
				return created, err
			}
			axes = append(axes, a)
			axis = &axes[len(axes)-1]
		} else if !axis.IsEnabled {
			if err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d/spec-axes/%d/enabled", pid, axis.ID),
				map[string]any{"enabled": true}, nil); err != nil {
				return created, err
			}
		}
		have := map[string]bool{}
		for _, o := range opts[axis.ID] {
			have[norm(o.Label)] = true
		}
		n := len(opts[axis.ID])
		for _, label := range sp.Options {
			label = strings.TrimSpace(label)
			if label == "" || have[norm(label)] {
				continue
			}
			n++
			var o apiOption
			if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/spec-axes/%d/options", pid, axis.ID),
				map[string]any{"label": label, "sort_order": n}, &o); err != nil {
				return created, err
			}
			opts[axis.ID] = append(opts[axis.ID], o)
			have[norm(label)] = true
			created++
		}
	}
	return created, nil
}

func runSpecsDefine(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID        `json:"product_id"`
		Specs     []specArg `json:"specs"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	created, err := c.defineSpecs(p.ID, a.Specs)
	if err != nil {
		return nil, err
	}
	axes, opts, err := c.axes(p.ID)
	if err != nil {
		return nil, err
	}
	var preview service.RebuildResult
	_ = c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/skus/rebuild", p.ID), map[string]any{"dry_run": true}, &preview)
	steps := []string{}
	if preview.WouldCreate > 0 {
		steps = append(steps, fmt.Sprintf("还有 %d 种组合没有 SKU：sku_generate（可以一起给价格和库存）", preview.WouldCreate))
	}
	return map[string]any{"created_options": created, "specs": specView(axes, opts), "missing_skus": preview.WouldCreate,
		"next_steps": steps}, nil
}

func findAxis(axes []apiAxis, ref string) *apiAxis {
	for i := range axes {
		if strconv.Itoa(int(axes[i].ID)) == strings.TrimSpace(ref) || norm(axes[i].Name) == norm(ref) {
			return &axes[i]
		}
	}
	return nil
}

func runSpecDelete(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID     `json:"product_id"`
		Spec      string `json:"spec"`
		Option    string `json:"option"`
		Confirm   bool   `json:"confirm"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	axes, opts, err := c.axes(p.ID)
	if err != nil {
		return nil, err
	}
	axis := findAxis(axes, a.Spec)
	if axis == nil {
		return nil, fmt.Errorf("找不到规格「%s」", a.Spec)
	}
	if strings.TrimSpace(a.Option) == "" {
		if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/spec-axes/%d", p.ID, axis.ID), nil, nil); err != nil {
			return nil, err
		}
		return map[string]any{"deleted_spec": axis.Name}, nil
	}
	for _, o := range opts[axis.ID] {
		if strconv.Itoa(int(o.ID)) == strings.TrimSpace(a.Option) || norm(o.Label) == norm(a.Option) {
			if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/spec-axes/%d/options/%d", p.ID, axis.ID, o.ID), nil, nil); err != nil {
				return nil, err
			}
			return map[string]any{"deleted_option": o.Label, "spec": axis.Name}, nil
		}
	}
	return nil, fmt.Errorf("规格「%s」下没有选项「%s」", axis.Name, a.Option)
}

// generateSkus 补齐 SKU；d 为空时新 SKU 先停售、库存 0、没有价格（之后补）。
func (c *Call) generateSkus(pid uint, d *skuDefaultsArg, dryRun bool) (*service.RebuildResult, error) {
	body := map[string]any{"dry_run": dryRun}
	defaults := map[string]any{"status": "hidden", "stock_total": 0}
	if d != nil {
		status := d.Status
		if status == "" {
			status = "active"
		}
		defaults["status"] = status
		if d.Stock != nil {
			defaults["stock_total"] = *d.Stock
		}
		if strings.TrimSpace(string(d.Price)) != "" {
			code := strings.TrimSpace(d.Currency)
			if code == "" {
				var err error
				if code, err = c.defaultCurrency(); err != nil {
					return nil, err
				}
			}
			defaults["prices"] = []map[string]any{{"currency_code": code, "price": strings.TrimSpace(string(d.Price))}}
		}
	}
	body["defaults"] = defaults
	var res service.RebuildResult
	if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/skus/rebuild", pid), body, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func runSkuGenerate(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID     `json:"product_id"`
		DryRun    bool   `json:"dry_run"`
		Price     Money  `json:"price"`
		Currency  string `json:"currency"`
		Stock     *int   `json:"stock"`
		Status    string `json:"status"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	res, err := c.generateSkus(p.ID, &skuDefaultsArg{Price: a.Price, Currency: a.Currency, Stock: a.Stock, Status: a.Status}, a.DryRun)
	if err != nil {
		return nil, err
	}
	if a.DryRun {
		return map[string]any{"would_create": res.WouldCreate, "existing": res.Skipped}, nil
	}
	return c.productOutcome(p.ID, []string{fmt.Sprintf("新建 %d 个 SKU（已有 %d 个保持不变）", res.Created, res.Skipped)})
}

var specSplit = regexp.MustCompile(`\s*[/／,，、|]\s*`)

// resolveSku 用 id、编码或规格文字找 SKU。
func resolveSku(list []apiSku, ref string) (*apiSku, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("sku 不能为空")
	}
	for i := range list {
		if strconv.Itoa(int(list[i].ID)) == ref || list[i].Code == ref {
			return &list[i], nil
		}
	}
	want := map[string]bool{}
	for _, part := range specSplit.Split(ref, -1) {
		if part != "" {
			want[norm(part)] = true
		}
	}
	var hits []*apiSku
	for i := range list {
		label := list[i].SpecLabel
		if label == "" {
			if want["默认"] || want["默认规格"] || want["default"] {
				hits = append(hits, &list[i])
			}
			continue
		}
		parts := specSplit.Split(label, -1)
		if len(parts) != len(want) {
			continue
		}
		ok := true
		for _, part := range parts {
			if !want[norm(part)] {
				ok = false
			}
		}
		if ok {
			hits = append(hits, &list[i])
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, fmt.Errorf("找不到 SKU「%s」（用 product_get 看 skus 里的 id / code / spec）", ref)
	default:
		return nil, fmt.Errorf("「%s」匹配到 %d 个 SKU，请改用 SKU id", ref, len(hits))
	}
}

type skuRowArg struct {
	Sku            string  `json:"sku"`
	Price          *Money  `json:"price"`
	CompareAtPrice *Money  `json:"compare_at_price"`
	PriceEnabled   *bool   `json:"price_enabled"`
	Stock          *int    `json:"stock"`
	StockDelta     *int    `json:"stock_delta"`
	Status         *string `json:"status"`
	Memo           *string `json:"memo"`
}

func runSkuUpdateBatch(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID  ID          `json:"product_id"`
		Currency   string      `json:"currency"`
		Rows       []skuRowArg `json:"rows"`
		ApplyToAll *skuRowArg  `json:"apply_to_all"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	list, err := c.skus(p.ID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("这个商品还没有 SKU：先 sku_generate")
	}
	code := strings.TrimSpace(a.Currency)
	if code == "" {
		if code, err = c.defaultCurrency(); err != nil {
			return nil, err
		}
	}
	var currency model.Currency
	if err := c.s.db.Where("UPPER(code) = UPPER(?)", code).First(&currency).Error; err != nil {
		return nil, fmt.Errorf("没有币种「%s」（看 shop_overview 的 currencies）", code)
	}
	// 合并：apply_to_all 打底，行里的同名字段覆盖。
	merged := map[uint]*skuRowArg{}
	order := []uint{}
	put := func(id uint, r skuRowArg) {
		cur, ok := merged[id]
		if !ok {
			cur = &skuRowArg{}
			merged[id] = cur
			order = append(order, id)
		}
		if r.Price != nil {
			cur.Price = r.Price
		}
		if r.CompareAtPrice != nil {
			cur.CompareAtPrice = r.CompareAtPrice
		}
		if r.PriceEnabled != nil {
			cur.PriceEnabled = r.PriceEnabled
		}
		if r.Stock != nil {
			cur.Stock, cur.StockDelta = r.Stock, nil
		}
		if r.StockDelta != nil && r.Stock == nil {
			cur.StockDelta, cur.Stock = r.StockDelta, nil
		}
		if r.Status != nil {
			cur.Status = r.Status
		}
		if r.Memo != nil {
			cur.Memo = r.Memo
		}
	}
	if a.ApplyToAll != nil {
		for _, s := range list {
			put(s.ID, *a.ApplyToAll)
		}
	}
	unresolved := []map[string]any{}
	for _, r := range a.Rows {
		s, err := resolveSku(list, r.Sku)
		if err != nil {
			unresolved = append(unresolved, map[string]any{"sku": r.Sku, "reason": err.Error()})
			continue
		}
		put(s.ID, r)
	}
	if len(order) == 0 {
		return map[string]any{"failed": unresolved}, errors.New("没有可以修改的 SKU")
	}
	byID := map[uint]apiSku{}
	for _, s := range list {
		byID[s.ID] = s
	}
	rows := make([]map[string]any, 0, len(order))
	for _, id := range order {
		r := merged[id]
		row := map[string]any{"sku_id": id}
		if r.Status != nil {
			row["status"] = *r.Status
		}
		if r.Stock != nil {
			row["stock_total"] = *r.Stock
		}
		if r.StockDelta != nil {
			row["stock_delta"] = *r.StockDelta
		}
		if r.Memo != nil {
			row["memo"] = *r.Memo
		}
		if r.Price != nil || r.CompareAtPrice != nil || r.PriceEnabled != nil {
			// 只改这个币种：从现有价格补齐没给的字段。
			price, compare, enabled := "", "", true
			for _, old := range byID[id].Prices {
				if old.CurrencyID == currency.ID {
					price, enabled = old.Price, old.IsEnabled
					if old.CompareAtPrice != nil {
						compare = *old.CompareAtPrice
					}
				}
			}
			if r.Price != nil {
				price, enabled = strings.TrimSpace(string(*r.Price)), true
			}
			if r.CompareAtPrice != nil {
				compare = strings.TrimSpace(string(*r.CompareAtPrice))
			}
			if r.PriceEnabled != nil {
				enabled = *r.PriceEnabled
			}
			if price == "" {
				unresolved = append(unresolved, map[string]any{"sku": byID[id].Code, "reason": "这个币种还没有价格：要给 price"})
				continue
			}
			row["prices"] = []map[string]any{{"currency_code": currency.Code, "price": price, "compare_at_price": compare,
				"is_enabled": enabled}}
		}
		rows = append(rows, row)
	}
	var res service.BulkResult
	if len(rows) > 0 {
		if err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d/skus/bulk", p.ID), map[string]any{"rows": rows}, &res); err != nil {
			return nil, err
		}
	}
	failed := unresolved
	for _, f := range res.Failed {
		failed = append(failed, map[string]any{"sku": byID[f.SkuID].Code, "spec": byID[f.SkuID].SpecLabel, "reason": f.Reason})
	}
	out, err := c.productOutcome(p.ID, []string{fmt.Sprintf("修改了 %d 个 SKU", len(res.Success))})
	if err != nil {
		return nil, err
	}
	m := out.(map[string]any)
	m["updated"] = len(res.Success)
	if len(failed) > 0 {
		m["failed"] = failed
	}
	return m, nil
}

func runSkuDelete(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID       `json:"product_id"`
		Skus      []string `json:"skus"`
		Confirm   bool     `json:"confirm"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	list, err := c.skus(p.ID)
	if err != nil {
		return nil, err
	}
	deleted, failed := []string{}, []map[string]any{}
	for _, ref := range a.Skus {
		s, err := resolveSku(list, ref)
		if err == nil {
			err = c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/skus/%d", p.ID, s.ID), nil, nil)
		}
		if err != nil {
			failed = append(failed, map[string]any{"sku": ref, "reason": err.Error()})
			continue
		}
		deleted = append(deleted, s.Code)
	}
	out, err := c.productOutcome(p.ID, []string{fmt.Sprintf("删除了 %d 个 SKU", len(deleted))})
	if err != nil {
		return nil, err
	}
	m := out.(map[string]any)
	m["deleted"] = deleted
	if len(failed) > 0 {
		m["failed"] = failed
	}
	return m, nil
}
