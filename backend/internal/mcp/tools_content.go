package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

func contentTools() []*Tool {
	return []*Tool{
		{
			Name:  "addon_set",
			Title: "设置增项（加购选项）",
			Description: `按组名新建或修改一组增项（下单时可加购的选项，如「加急」「附赠贴纸」），并按选项名新建或修改其中的选项。` +
				`价格加价二选一：price_delta 固定加价（按 currency 币种，元）或 rate 按比例（0.2 = 加 20%）。` +
				`replace_options=true 时删除这组里没列出的选项。删除整组用 addon_delete。`,
			Scope: "mall:product:write", Idempotent: true, Destructive: true,
			Schema: obj(props(
				req("product_id", idSchema("商品 id")),
				req("name", str("增项组名")),
				opt("description", str("说明")),
				opt("select_mode", enum("single 单选 / multi 多选（默认）", "single", "multi")),
				opt("required", boolean("买家必须选（默认 false）")),
				opt("min_pick", integer("多选时至少选几个")),
				opt("max_pick", integer("多选时最多选几个")),
				opt("currency", str("固定加价的币种代码，默认第一个启用的币种")),
				opt("options", array("选项", objOf("一个选项",
					req("label", str("选项名")),
					opt("price_delta", money("固定加价（元）")),
					opt("rate", money("按比例加价，如 0.2")),
					opt("stock", integer("库存（不填 = 不限）")),
					opt("enabled", boolean("是否启用（默认 true）"))))),
				opt("replace_options", boolean("删除这组里没列出的选项")),
			)),
			Run: runAddonSet,
		},
		{
			Name:        "addon_delete",
			Title:       "删除增项",
			Description: `删除一整组增项（只传 name），或其中的一个选项（再传 option）。需要 confirm: true。`,
			Scope:       "mall:product:write", Destructive: true,
			Schema: obj(props(req("product_id", idSchema("商品 id")), req("name", str("增项组名或 id")),
				opt("option", str("选项名或 id")), confirmProp)),
			Run: runAddonDelete,
		},
		{
			Name:        "attributes_set",
			Title:       "设置商品参数",
			Description: `整体替换商品参数表（商品页的「参数」，如 材质：棉、尺寸：20cm）。传空数组 = 清空。`,
			Scope:       "mall:product:write", Idempotent: true, Destructive: true,
			Schema: obj(props(req("product_id", idSchema("商品 id")),
				req("attributes", array("参数（按顺序）", objOf("一项", req("name", str("参数名")), req("value", str("参数值")),
					opt("group", str("分组，可空"))))))),
			Run: runAttributesSet,
		},
		{
			Name:  "delivery_steps_set",
			Title: "设置交付步骤",
			Description: `整体替换交付步骤（买家在订单里看到的交付流程，如 1. 付款后 24 小时内联系 2. 3 天内交付初稿）。` +
				`适合定制类虚拟商品；应用程序不需要。传空数组 = 清空。`,
			Scope: "mall:product:write", Idempotent: true, Destructive: true,
			Schema: obj(props(req("product_id", idSchema("商品 id")),
				req("steps", array("步骤（按顺序）", objOf("一步", req("title", str("标题")), opt("description", str("说明")),
					opt("expected_hours", integer("预计耗时（小时）"))))))),
			Run: runDeliveryStepsSet,
		},
	}
}

type apiAddon struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SelectMode  string `json:"select_mode"`
	IsRequired  bool   `json:"is_required"`
	MinPick     *int   `json:"min_pick"`
	MaxPick     *int   `json:"max_pick"`
	SortOrder   int    `json:"sort_order"`
	IsEnabled   bool   `json:"is_enabled"`
	DisplayMode string `json:"display_mode"`
}

type apiAddonOption struct {
	ID               uint   `json:"id"`
	Label            string `json:"label"`
	PriceDeltaMode   string `json:"price_delta_mode"`
	PriceDeltaAmount string `json:"price_delta_amount"`
	PriceDeltaRate   string `json:"price_delta_rate"`
	Stock            *int   `json:"stock"`
	IsEnabled        bool   `json:"is_enabled"`
	SortOrder        int    `json:"sort_order"`
	ColorHex         string `json:"color_hex"`
	ReplacesMedia    bool   `json:"replaces_media"`
	CoverURL         string `json:"cover_url"`
}

func (c *Call) addonGroups(pid uint) ([]map[string]any, error) {
	var addons []apiAddon
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/addons", pid), nil, &addons); err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, a := range addons {
		var opts []apiAddonOption
		if err := c.get(fmt.Sprintf("/admin/mall/products/%d/addons/%d/options", pid, a.ID), nil, &opts); err != nil {
			return nil, err
		}
		list := []map[string]any{}
		for _, o := range opts {
			row := map[string]any{"id": o.ID, "label": o.Label, "mode": o.PriceDeltaMode, "enabled": o.IsEnabled}
			if o.PriceDeltaMode == "fixed" {
				row["price_delta"] = json.RawMessage(nonEmptyJSON(o.PriceDeltaAmount, "{}"))
			} else {
				row["rate"] = o.PriceDeltaRate
			}
			if o.Stock != nil {
				row["stock"] = *o.Stock
			}
			list = append(list, row)
		}
		out = append(out, map[string]any{"id": a.ID, "name": a.Name, "select_mode": a.SelectMode, "required": a.IsRequired,
			"min_pick": a.MinPick, "max_pick": a.MaxPick, "enabled": a.IsEnabled, "options": list})
	}
	return out, nil
}

func nonEmptyJSON(s, fallback string) string {
	if strings.TrimSpace(s) == "" || !json.Valid([]byte(s)) {
		return fallback
	}
	return s
}

func runAddonSet(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID   ID      `json:"product_id"`
		Name        string  `json:"name"`
		Description *string `json:"description"`
		SelectMode  string  `json:"select_mode"`
		Required    *bool   `json:"required"`
		MinPick     *int    `json:"min_pick"`
		MaxPick     *int    `json:"max_pick"`
		Currency    string  `json:"currency"`
		Options     []struct {
			Label      string `json:"label"`
			PriceDelta *Money `json:"price_delta"`
			Rate       *Money `json:"rate"`
			Stock      *int   `json:"stock"`
			Enabled    *bool  `json:"enabled"`
		} `json:"options"`
		ReplaceOptions bool `json:"replace_options"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		return nil, errors.New("缺少增项组名 name")
	}
	var addons []apiAddon
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/addons", p.ID), nil, &addons); err != nil {
		return nil, err
	}
	var group *apiAddon
	for i := range addons {
		if norm(addons[i].Name) == norm(name) {
			group = &addons[i]
		}
	}
	base := apiAddon{Name: name, SelectMode: "multi", DisplayMode: "text", SortOrder: len(addons) + 1}
	if group != nil {
		base = *group
	}
	if a.Description != nil {
		base.Description = *a.Description
	}
	if a.SelectMode != "" {
		base.SelectMode = a.SelectMode
	}
	if a.Required != nil {
		base.IsRequired = *a.Required
	}
	if a.MinPick != nil {
		base.MinPick = a.MinPick
	}
	if a.MaxPick != nil {
		base.MaxPick = a.MaxPick
	}
	// 更新会整体覆盖说明 / 排序 / 最少最多：全部带上。
	body := map[string]any{"name": base.Name, "description": base.Description, "select_mode": base.SelectMode,
		"is_required": base.IsRequired, "min_pick": base.MinPick, "max_pick": base.MaxPick, "sort_order": base.SortOrder,
		"display_mode": base.DisplayMode}
	done := []string{}
	if group == nil {
		var created apiAddon
		if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/addons", p.ID), body, &created); err != nil {
			return nil, err
		}
		group = &created
		done = append(done, "新建增项组「"+name+"」")
	} else {
		if err := c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d/addons/%d", p.ID, group.ID), body, nil); err != nil {
			return nil, err
		}
		done = append(done, "更新增项组「"+name+"」")
	}
	var opts []apiAddonOption
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/addons/%d/options", p.ID, group.ID), nil, &opts); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(a.Currency)
	if code == "" {
		if code, err = c.defaultCurrency(); err != nil {
			return nil, err
		}
	}
	listed := map[string]bool{}
	for i, o := range a.Options {
		label := strings.TrimSpace(o.Label)
		if label == "" {
			continue
		}
		listed[norm(label)] = true
		var cur *apiAddonOption
		for j := range opts {
			if norm(opts[j].Label) == norm(label) {
				cur = &opts[j]
			}
		}
		ob := map[string]any{"label": label, "sort_order": i + 1}
		if cur != nil {
			ob["sort_order"] = cur.SortOrder
			ob["stock"] = cur.Stock
			ob["color_hex"] = cur.ColorHex
		}
		switch {
		case o.Rate != nil:
			ob["price_delta_mode"], ob["price_delta_rate"] = "multiplier", strings.TrimSpace(string(*o.Rate))
		case o.PriceDelta != nil:
			amount, err := strconv.ParseFloat(strings.TrimSpace(string(*o.PriceDelta)), 64)
			if err != nil {
				return map[string]any{"completed_steps": done}, fmt.Errorf("选项「%s」的 price_delta 不是数字", label)
			}
			b, _ := json.Marshal(map[string]float64{strings.ToUpper(code): amount})
			ob["price_delta_mode"], ob["price_delta_amount"] = "fixed", string(b)
		case cur == nil:
			ob["price_delta_mode"], ob["price_delta_amount"] = "fixed", "{}"
		}
		if o.Stock != nil {
			ob["stock"] = *o.Stock
		}
		if o.Enabled != nil {
			ob["is_enabled"] = *o.Enabled
		}
		if cur == nil {
			err = c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/addons/%d/options", p.ID, group.ID), ob, nil)
		} else {
			err = c.send(http.MethodPut, fmt.Sprintf("/admin/mall/products/%d/addons/%d/options/%d", p.ID, group.ID, cur.ID), ob, nil)
		}
		if err != nil {
			return map[string]any{"completed_steps": done}, fmt.Errorf("选项「%s」：%w", label, err)
		}
		done = append(done, "选项「"+label+"」")
	}
	if a.ReplaceOptions {
		for _, o := range opts {
			if listed[norm(o.Label)] {
				continue
			}
			if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/addons/%d/options/%d", p.ID, group.ID, o.ID), nil, nil); err != nil {
				return map[string]any{"completed_steps": done}, err
			}
			done = append(done, "删除选项「"+o.Label+"」")
		}
	}
	groups, err := c.addonGroups(p.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"completed_steps": done, "addons": groups}, nil
}

func runAddonDelete(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID     `json:"product_id"`
		Name      string `json:"name"`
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
	var addons []apiAddon
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/addons", p.ID), nil, &addons); err != nil {
		return nil, err
	}
	for _, g := range addons {
		if strconv.Itoa(int(g.ID)) != strings.TrimSpace(a.Name) && norm(g.Name) != norm(a.Name) {
			continue
		}
		if strings.TrimSpace(a.Option) == "" {
			if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/addons/%d", p.ID, g.ID), nil, nil); err != nil {
				return nil, err
			}
			return map[string]any{"deleted_group": g.Name}, nil
		}
		var opts []apiAddonOption
		if err := c.get(fmt.Sprintf("/admin/mall/products/%d/addons/%d/options", p.ID, g.ID), nil, &opts); err != nil {
			return nil, err
		}
		for _, o := range opts {
			if strconv.Itoa(int(o.ID)) == strings.TrimSpace(a.Option) || norm(o.Label) == norm(a.Option) {
				if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/addons/%d/options/%d", p.ID, g.ID, o.ID), nil, nil); err != nil {
					return nil, err
				}
				return map[string]any{"deleted_option": o.Label, "group": g.Name}, nil
			}
		}
		return nil, fmt.Errorf("增项组「%s」里没有选项「%s」", g.Name, a.Option)
	}
	return nil, fmt.Errorf("找不到增项组「%s」", a.Name)
}

func runAttributesSet(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID  ID `json:"product_id"`
		Attributes []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
			Group string `json:"group"`
		} `json:"attributes"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	var old []struct {
		ID uint `json:"id"`
	}
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/attributes", p.ID), nil, &old); err != nil {
		return nil, err
	}
	for _, o := range old {
		if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/attributes/%d", p.ID, o.ID), nil, nil); err != nil {
			return nil, err
		}
	}
	for i, at := range a.Attributes {
		if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/attributes", p.ID),
			map[string]any{"name": at.Name, "value": at.Value, "group": at.Group, "sort_order": i + 1}, nil); err != nil {
			return map[string]any{"saved": i}, err
		}
	}
	return map[string]any{"attributes": len(a.Attributes)}, nil
}

func runDeliveryStepsSet(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		ProductID ID `json:"product_id"`
		Steps     []struct {
			Title         string `json:"title"`
			Description   string `json:"description"`
			ExpectedHours *int   `json:"expected_hours"`
		} `json:"steps"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	p, err := c.product(a.ProductID)
	if err != nil {
		return nil, err
	}
	var old []struct {
		ID uint `json:"id"`
	}
	if err := c.get(fmt.Sprintf("/admin/mall/products/%d/delivery-steps", p.ID), nil, &old); err != nil {
		return nil, err
	}
	for _, o := range old {
		if err := c.send(http.MethodDelete, fmt.Sprintf("/admin/mall/products/%d/delivery-steps/%d", p.ID, o.ID), nil, nil); err != nil {
			return nil, err
		}
	}
	for i, st := range a.Steps {
		if err := c.send(http.MethodPost, fmt.Sprintf("/admin/mall/products/%d/delivery-steps", p.ID),
			map[string]any{"step_no": i + 1, "title": st.Title, "description": st.Description, "expected_hours": st.ExpectedHours}, nil); err != nil {
			return map[string]any{"saved": i}, err
		}
	}
	return map[string]any{"steps": len(a.Steps)}, nil
}

// pick 只留下需要的字段（工具输出保持精简）。
func pick(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}
