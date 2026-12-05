package mcp

import (
	"embed"
	"fmt"
	"sort"
	"strings"
)

//go:embed guide/*.md
var guideFS embed.FS

func guide(name string) string {
	b, err := guideFS.ReadFile("guide/" + name + ".md")
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// instructions initialize 返回的服务端说明（工作流总纲 + 安全规则）。base 是商城地址，替换 {BASE}。
func instructions(base string) string {
	return strings.ReplaceAll(guide("instructions"), "{BASE}", base)
}

// ---------- resources ----------

type resourceDef struct {
	URI, Name, Title, Description, File string
}

var resources = []resourceDef{
	{"vup-shop://guide/listing-rules", "listing-rules", "上架规则", "上架清单的每一项是什么、怎么修、哪些能被超管跳过。", "listing-rules"},
	{"vup-shop://guide/sku-model", "sku-model", "规格与 SKU", "规格、SKU、状态、价格与库存的含义和常用操作。", "sku-model"},
	{"vup-shop://guide/product-kinds", "product-kinds", "商品种类", "应用程序 / Deck 插件 / 虚拟 / 实体商品的交付方式和上架要求。", "product-kinds"},
	{"vup-shop://guide/orders", "orders", "订单与发货", "订单状态、筛选、发货的规则和建议做法。", "orders"},
}

func resourceList() []map[string]any {
	out := make([]map[string]any, 0, len(resources))
	for _, r := range resources {
		out = append(out, map[string]any{"uri": r.URI, "name": r.Name, "title": r.Title, "description": r.Description,
			"mimeType": "text/markdown"})
	}
	return out
}

func readResource(uri string) (map[string]any, error) {
	for _, r := range resources {
		if r.URI == uri {
			return map[string]any{"contents": []map[string]any{{"uri": r.URI, "mimeType": "text/markdown", "text": guide(r.File)}}}, nil
		}
	}
	return nil, fmt.Errorf("resource not found: %s", uri)
}

// ---------- prompts ----------

type promptArg struct {
	Name, Description string
	Required          bool
}

type promptDef struct {
	Name, Title, Description string
	Args                     []promptArg
	Render                   func(a map[string]string) string
}

func arg(a map[string]string, k, fallback string) string {
	if v := strings.TrimSpace(a[k]); v != "" {
		return v
	}
	return fallback
}

var prompts = []promptDef{
	{
		Name: "create_product", Title: "新建商品并提交上架",
		Description: "从一句话描述开始，建好商品、规格、价格库存、交付，检查清单后提交上架。",
		Args: []promptArg{
			{"description", "要卖什么：名称、种类、规格、价格、库存、图片等，想到什么写什么", true},
			{"merchant_id", "店铺 id（只属于一个店铺时不用填）", false},
		},
		Render: func(a map[string]string) string {
			shop := ""
			if m := arg(a, "merchant_id", ""); m != "" {
				shop = "店铺 merchant_id = " + m + "。\n"
			}
			return shop + "请帮我在商城里新建并上架这个商品：\n\n" + arg(a, "description", "（用户还没描述，先问清楚）") + `

按这个顺序做，每一步都看工具返回的 readiness 和 next_steps：
1. shop_overview（确认店铺、币种）和 category_list（选分类；带锁的分类只有超管能选）。
2. 信息不全时先问我：名称、分类、价格（哪个币种）、库存、有没有规格、封面图。不要自己编价格。
3. product_create：一次带上 specs 和 sku_defaults；只有一种规格就不传 specs。
4. 不同规格价格不同时，用 sku_update_batch 逐个设置。
5. 按商品种类完成交付（应用程序的安装包、Deck 插件包、商品附件告诉我去网页后台上传）。
6. listing_check，把每个 blocker 修好；warning 里的介绍、分类也尽量补上。
7. 把最终的商品信息、SKU 价格库存列给我确认，我同意后再 listing_submit。`
		},
	},
	{
		Name: "fix_listing", Title: "补全上架条件",
		Description: "检查一个商品的上架清单，逐项修好，直到可以提交上架。",
		Args:        []promptArg{{"product", "商品 id、编码或名称", true}},
		Render: func(a map[string]string) string {
			return "商品「" + arg(a, "product", "") + `」上架不成功，请帮我补全：
1. 找到商品（不是 id 时用 product_list 的 q 搜），然后 listing_check。
2. 对每个 blocker：读 detail，用它给出的 tools 修；需要我提供的信息（价格、图片……）先问我。
3. 只能在网页后台做的（发布安装包、上传插件），告诉我具体去哪一页做什么。
4. 修完再 listing_check，确认 can_submit 为 true，经我同意后 listing_submit。
5. 如果之前被驳回过，先看 product_get 里 listing_review.review_note 的驳回原因，一并处理。`
		},
	},
	{
		Name: "bulk_price_update", Title: "批量调价 / 调库存",
		Description: "按规则批量修改一个或多个商品的价格或库存，先预览再执行。",
		Args: []promptArg{
			{"rule", "调整规则，如「全部 SKU 打 8 折」「库存都加 100」「L 码改成 59」", true},
			{"products", "涉及的商品（id / 名称），不填 = 问我", false},
		},
		Render: func(a map[string]string) string {
			return "请按这个规则调整：" + arg(a, "rule", "") + "\n商品：" + arg(a, "products", "（先问我是哪些商品）") + `

1. 用 product_get（sections: ["skus"]）拿到每个 SKU 当前的价格和库存。
2. 先算出新值，用表格列给我：商品 / 规格 / 原价 → 新价 / 原库存 → 新库存。金额四舍五入到分。
3. 我确认后再用 sku_update_batch 执行（只传要改的字段；价格只改对应币种）。
4. 执行后汇报成功和失败的行（失败原因照实说）。`
		},
	},
	{
		Name: "import_from_bilibili", Title: "从B站导入商品",
		Description: "从已绑定的B站工坊 / 小店挑商品导入商城（仅店主）。",
		Args:        []promptArg{{"keyword", "要找的商品关键词，不填就列出最近的商品", false}},
		Render: func(a map[string]string) string {
			return "请从我的B站店铺导入商品" + map[bool]string{true: "：" + arg(a, "keyword", ""), false: "。"}[arg(a, "keyword", "") != ""] + `

1. bili_status 看B站账号是否已连接（没连接就告诉我去网页后台扫码）。
2. bili_items 搜索 / 列出商品，让我选要导入哪个。
3. bili_import_preview 预览：价格、规格、库存、图片，以及编码是否已被占用。
4. 和我确认分类、价格倍率、SKU 是否直接在售、是否同步图片和详情，再 bili_import（带 confirm）。
5. 导入后的商品是草稿：listing_check 看还差什么，补全后经我同意再 listing_submit。`
		},
	},
	{
		Name: "ship_orders", Title: "处理待发货订单",
		Description: "找出待发货的实体订单，按我给的物流单号逐个发货。",
		Args:        []promptArg{{"merchant_id", "店铺 id（只属于一个店铺时不用填）", false}},
		Render: func(a map[string]string) string {
			shop := ""
			if m := arg(a, "merchant_id", ""); m != "" {
				shop = "（merchant_id = " + m + "）"
			}
			return "帮我处理待发货订单" + shop + `：
1. order_list：product_type=physical、shipment_status=none、status=in_progress。
2. 把订单号、商品与规格、收件人（已打码）、下单时间列给我，问我每个订单的物流单号和快递公司。
3. 我给了单号并确认后，逐个 order_dispatch（confirm: true）；失败的说明原因（如还有表单没填、地址变更待处理）。
4. 最后汇总：已发货几单、失败几单。`
		},
	},
}

func promptList() []map[string]any {
	out := make([]map[string]any, 0, len(prompts))
	for _, p := range prompts {
		args := make([]map[string]any, 0, len(p.Args))
		for _, a := range p.Args {
			args = append(args, map[string]any{"name": a.Name, "description": a.Description, "required": a.Required})
		}
		out = append(out, map[string]any{"name": p.Name, "title": p.Title, "description": p.Description, "arguments": args})
	}
	return out
}

func getPrompt(name string, args map[string]string) (map[string]any, error) {
	for _, p := range prompts {
		if p.Name != name {
			continue
		}
		for _, a := range p.Args {
			if a.Required && strings.TrimSpace(args[a.Name]) == "" {
				return nil, fmt.Errorf("prompt %s needs argument %q", name, a.Name)
			}
		}
		return map[string]any{
			"description": p.Description,
			"messages":    []map[string]any{{"role": "user", "content": map[string]any{"type": "text", "text": p.Render(args)}}},
		}, nil
	}
	return nil, fmt.Errorf("unknown prompt: %s", name)
}

// PromptNames 目录接口用。
func PromptNames() []string {
	out := make([]string, 0, len(prompts))
	for _, p := range prompts {
		out = append(out, p.Name)
	}
	sort.Strings(out)
	return out
}
