package mcp

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func orderTools() []*Tool {
	return []*Tool{
		{
			Name:  "order_list",
			Title: "订单列表",
			Description: `查询订单。筛选：status（pending_ops / quoted / pending_pay / pending_form / in_progress / pending_accept / completed / closed）、` +
				`product_type（virtual / physical）、shipment_status（none 未发货 / pending / dispatched / in_transit / delivering / delivered / exception）、` +
				`channel（purchase 购买 / free_claim 免费领取 / redeem B站兑换 / gift 赠送）、q（订单号 / 买家用户名或昵称 / 商品名）。` +
				`返回订单摘要、各状态数量和运营概况。买家手机号已打码。`,
			Scope: "mall:order:read", ReadOnly: true, Untrusted: orderUntrusted,
			Schema: obj(props(
				opt("merchant_id", idSchema("店铺 id；不传 = 你能管理的全部店铺")),
				opt("status", str("订单状态")), opt("product_type", enum("商品类型", "virtual", "physical")),
				opt("shipment_status", str("物流状态")), opt("channel", enum("来源", "purchase", "free_claim", "redeem", "gift")),
				opt("q", str("订单号 / 买家 / 商品名关键词")), opt("page", integer("页码")), opt("size", integer("每页条数，最多 100")),
			)),
			Run: runOrderList,
		},
		{
			Name:  "order_get",
			Title: "订单详情",
			Description: `订单详情：商品与规格、金额、买家、收货信息、物流、B站兑换、应用授权等运营信息。手机号已打码；` +
				`收货地址只在发货需要时告诉用户。`,
			Scope: "mall:order:read", ReadOnly: true, Untrusted: orderUntrusted,
			Schema: obj(props(req("code", str("订单号")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					Code string `json:"code"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				var v any
				if err := c.get("/admin/mall/orders/"+url.PathEscape(strings.TrimSpace(a.Code)), nil, &v); err != nil {
					return nil, err
				}
				return maskPrivate(v), nil
			},
		},
		{
			Name:  "order_dispatch",
			Title: "订单发货",
			Description: `给实体商品订单填物流单号发货（会立即查询物流并通知买家）。要求订单在 in_progress / pending_accept、需要填写的表单已填完、` +
				`没有待处理的改地址申请。carrier_code 不知道可以不填（自动识别），carrier_name 写快递公司名。需要 confirm: true。`,
			Scope: "mall:order:write", Destructive: true,
			Schema: obj(props(req("code", str("订单号")), req("tracking_number", str("物流单号")),
				opt("carrier_name", str("快递公司，如 顺丰速运")), opt("carrier_code", str("快递公司代码（可空，自动识别）")),
				opt("note", str("备注")), confirmProp)),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					Code           string `json:"code"`
					TrackingNumber string `json:"tracking_number"`
					CarrierName    string `json:"carrier_name"`
					CarrierCode    string `json:"carrier_code"`
					Note           string `json:"note"`
					Confirm        bool   `json:"confirm"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				var v any
				if err := c.send(http.MethodPost, "/admin/mall/orders/"+url.PathEscape(strings.TrimSpace(a.Code))+"/dispatch",
					map[string]any{"tracking_number": a.TrackingNumber, "carrier_name": a.CarrierName, "carrier_code": a.CarrierCode,
						"note": a.Note}, &v); err != nil {
					return nil, err
				}
				return map[string]any{"dispatched": a.Code, "result": maskPrivate(v)}, nil
			},
		},
		{
			Name:  "order_set_status",
			Title: "修改订单状态",
			Description: `直接修改订单状态。注意：关闭未付款订单会释放库存；关闭订单会吊销应用授权；这里没有退款（退款请在网页后台处理）。` +
				`先向用户说明影响并得到同意。需要 confirm: true。`,
			Scope: "mall:order:write", Destructive: true,
			Schema: obj(props(req("code", str("订单号")),
				req("status", enum("新状态", "pending_ops", "quoted", "pending_pay", "pending_form", "in_progress", "pending_accept", "completed", "closed")),
				confirmProp)),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					Code    string `json:"code"`
					Status  string `json:"status"`
					Confirm bool   `json:"confirm"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				if err := c.send(http.MethodPut, "/admin/mall/orders/"+url.PathEscape(strings.TrimSpace(a.Code))+"/status",
					map[string]any{"status": a.Status}, nil); err != nil {
					return nil, err
				}
				return map[string]any{"code": a.Code, "status": a.Status}, nil
			},
		},
	}
}

func runOrderList(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		MerchantID     ID     `json:"merchant_id"`
		Status         string `json:"status"`
		ProductType    string `json:"product_type"`
		ShipmentStatus string `json:"shipment_status"`
		Channel        string `json:"channel"`
		Q              string `json:"q"`
		Page           int    `json:"page"`
		Size           int    `json:"size"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	q := url.Values{}
	set := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			q.Set(k, strings.TrimSpace(v))
		}
	}
	if a.MerchantID != 0 {
		q.Set("merchant_id", strconv.Itoa(int(a.MerchantID)))
	}
	set("status", a.Status)
	set("product_type", a.ProductType)
	set("shipment_status", a.ShipmentStatus)
	set("channel", a.Channel)
	set("q", a.Q)
	if a.Page > 0 {
		q.Set("page", strconv.Itoa(a.Page))
	}
	if a.Size > 0 {
		q.Set("size", strconv.Itoa(min(a.Size, 100)))
	}
	var res struct {
		Items        []map[string]any `json:"items"`
		Total        int64            `json:"total"`
		Page         int              `json:"page"`
		Size         int              `json:"size"`
		StatusCounts any              `json:"status_counts"`
		OpsSummary   any              `json:"ops_summary"`
	}
	if err := c.get("/admin/mall/orders", q, &res); err != nil {
		return nil, err
	}
	items := make([]map[string]any, 0, len(res.Items))
	for _, r := range res.Items {
		items = append(items, pick(r, "code", "status", "merchant_id", "product_type", "item_name", "item_spec", "item_qty",
			"total_amount", "currency_code", "pay_channel", "placed_at", "paid_at", "shipment_status", "carrier_name",
			"tracking_number", "ship_recipient", "ship_phone", "ship_region", "buyer_username", "buyer_nickname", "channel",
			"redeem_external_id", "note"))
	}
	return maskPrivate(map[string]any{"items": items, "total": res.Total, "page": res.Page, "size": res.Size,
		"status_counts": res.StatusCounts, "ops_summary": res.OpsSummary}), nil
}

var digitsRun = regexp.MustCompile(`\d{7,}`)

// maskPrivate 把手机号这类字段打码（字段名含 phone / mobile 的，以及其他字段里的长数字串不动）。
func maskPrivate(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			lk := strings.ToLower(k)
			if s, ok := val.(string); ok && (strings.Contains(lk, "phone") || strings.Contains(lk, "mobile")) {
				x[k] = maskDigits(s)
				continue
			}
			x[k] = maskPrivate(val)
		}
		return x
	case []any:
		for i := range x {
			x[i] = maskPrivate(x[i])
		}
		return x
	case []map[string]any:
		for i := range x {
			maskPrivate(x[i])
		}
		return x
	}
	return v
}

func maskDigits(s string) string {
	return digitsRun.ReplaceAllStringFunc(s, func(d string) string {
		if len(d) <= 7 {
			return d
		}
		return d[:3] + strings.Repeat("*", len(d)-7) + d[len(d)-4:]
	})
}

func biliTools() []*Tool {
	merchantPath := func(c *Call, given ID, rest string) (string, error) {
		mid, err := c.merchant(given)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("/admin/bili-workshop/merchants/%d%s", mid, rest), nil
	}
	return []*Tool{
		{
			Name:        "bili_status",
			Title:       "B站店铺连接状态",
			Description: `查看店铺绑定的B站工坊 / 小店账号是否已连接、可用。没连接时告诉用户去网页后台「从B站导入」扫码登录（工具不能代为登录）。仅店主。`,
			Scope:       "mall:workshop:import", ReadOnly: true,
			Schema: obj(props(opt("merchant_id", idSchema("店铺 id")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					MerchantID ID `json:"merchant_id"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				p, err := merchantPath(c, a.MerchantID, "")
				if err != nil {
					return nil, err
				}
				var v any
				if err := c.get(p, nil, &v); err != nil {
					return nil, err
				}
				return v, nil
			},
		},
		{
			Name:  "bili_items",
			Title: "B站商品列表",
			Description: `列出B站店铺里的商品（source：shop 小店 / workshop 工坊，默认 shop），q 按名称搜索。拿到 item_id 后用 bili_import_preview 预览。` +
				`这个工具会用店铺的B站登录去请求B站，不要频繁翻页。仅店主。`,
			Scope: "mall:workshop:import", ReadOnly: true,
			Schema: obj(props(opt("merchant_id", idSchema("店铺 id")), opt("source", enum("来源", "shop", "workshop")),
				opt("q", str("名称关键词")), opt("page", integer("页码")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					MerchantID ID     `json:"merchant_id"`
					Source     string `json:"source"`
					Q          string `json:"q"`
					Page       int    `json:"page"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				p, err := merchantPath(c, a.MerchantID, "/items")
				if err != nil {
					return nil, err
				}
				q := url.Values{"source": {orDefault(a.Source, "shop")}}
				if a.Q != "" {
					q.Set("q", a.Q)
				}
				if a.Page > 0 {
					q.Set("page", strconv.Itoa(a.Page))
				}
				var v any
				if err := c.get(p, q, &v); err != nil {
					return nil, err
				}
				return v, nil
			},
		},
		{
			Name:  "bili_import_preview",
			Title: "预览B站商品导入",
			Description: `预览把一个B站商品导入商城后的样子：规格、价格、库存、图片、简介，以及建议的商品编码是否已被占用（code_taken）、` +
				`哪些 SKU 已经绑定过（bound_sku_ids）。把结果给用户确认后再 bili_import。仅店主。`,
			Scope: "mall:workshop:import", ReadOnly: true,
			Schema: obj(props(opt("merchant_id", idSchema("店铺 id")), req("item_id", str("B站商品 id")),
				opt("source", enum("来源", "shop", "workshop")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					MerchantID ID     `json:"merchant_id"`
					ItemID     string `json:"item_id"`
					Source     string `json:"source"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				p, err := merchantPath(c, a.MerchantID, "/items/"+url.PathEscape(strings.TrimSpace(a.ItemID))+"/import-preview")
				if err != nil {
					return nil, err
				}
				var v any
				if err := c.get(p, url.Values{"source": {orDefault(a.Source, "shop")}}, &v); err != nil {
					return nil, err
				}
				return v, nil
			},
		},
		{
			Name:  "bili_import",
			Title: "从B站导入商品",
			Description: `把B站商品导入为商城草稿商品（规格、价格、库存、图片、简介一起同步）。price_source：origin 原价 / discount 折扣价；` +
				`price_rate：B站价（元）乘以这个倍率得到商城价（默认 1）；sku_status 默认 hidden（导入后先检查再开售）；auto_bind 自动把B站规格绑定到商城 SKU（兑换用）。` +
				`导入后用 listing_check 看还差什么。仅店主。需要 confirm: true。`,
			Scope: "mall:workshop:import", Destructive: true,
			Schema: obj(props(opt("merchant_id", idSchema("店铺 id")), req("item_id", str("B站商品 id")),
				opt("source", enum("来源", "shop", "workshop")), opt("name", str("商品名（默认用B站商品名）")),
				opt("category_id", idSchema("分类 id")), opt("product_type", enum("商品类型", "physical", "virtual")),
				opt("currency", str("币种代码，默认第一个启用的币种")), opt("price_source", enum("价格来源", "origin", "discount")),
				opt("price_rate", money("价格倍率，默认 1")), opt("sku_status", enum("导入后 SKU 状态", "hidden", "active")),
				opt("sync_stock", boolean("同步库存")), opt("sync_images", boolean("同步图片")), opt("sync_detail", boolean("同步详情")),
				opt("auto_bind", boolean("自动绑定B站规格")), confirmProp)),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					MerchantID  ID     `json:"merchant_id"`
					ItemID      string `json:"item_id"`
					Source      string `json:"source"`
					Name        string `json:"name"`
					CategoryID  ID     `json:"category_id"`
					ProductType string `json:"product_type"`
					Currency    string `json:"currency"`
					PriceSource string `json:"price_source"`
					PriceRate   Money  `json:"price_rate"`
					SkuStatus   string `json:"sku_status"`
					SyncStock   *bool  `json:"sync_stock"`
					SyncImages  *bool  `json:"sync_images"`
					SyncDetail  *bool  `json:"sync_detail"`
					AutoBind    *bool  `json:"auto_bind"`
					Confirm     bool   `json:"confirm"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				p, err := merchantPath(c, a.MerchantID, "/import")
				if err != nil {
					return nil, err
				}
				code := strings.TrimSpace(a.Currency)
				if code == "" {
					if code, err = c.defaultCurrency(); err != nil {
						return nil, err
					}
				}
				yes := func(b *bool) bool { return b == nil || *b }
				body := map[string]any{"item_id": strings.TrimSpace(a.ItemID), "source": orDefault(a.Source, "shop"), "name": a.Name,
					"product_type": orDefault(a.ProductType, "physical"), "currency_code": code,
					"price_source": orDefault(a.PriceSource, "origin"), "price_rate": orDefault(string(a.PriceRate), "1"),
					"sku_status": orDefault(a.SkuStatus, "hidden"), "sync_stock": yes(a.SyncStock), "sync_images": yes(a.SyncImages),
					"sync_detail": yes(a.SyncDetail), "auto_bind": yes(a.AutoBind)}
				if a.CategoryID != 0 {
					body["category_id"] = uint(a.CategoryID)
				}
				var res struct {
					ProductID uint     `json:"product_id"`
					Warnings  []string `json:"warnings"`
				}
				var raw json.RawMessage
				if err := c.send(http.MethodPost, p, body, &raw); err != nil {
					return nil, err
				}
				_ = json.Unmarshal(raw, &res)
				out, err := c.productOutcome(res.ProductID, []string{"已导入为草稿商品"})
				if err != nil {
					return nil, err
				}
				m := out.(map[string]any)
				m["import"] = json.RawMessage(raw)
				return m, nil
			},
		},
	}
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return strings.TrimSpace(s)
}
