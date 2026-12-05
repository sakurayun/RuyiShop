package mcp

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

func contextTools() []*Tool {
	return []*Tool{
		{
			Name:  "shop_overview",
			Title: "我的店铺概况（先调用我）",
			Description: `开始任何操作前先调用。返回：你是谁（是否平台超管）、你所属的店铺（merchant_id、名称、你的角色 owner/admin/staff、各状态商品数）、` +
				`这个令牌的权限、商城启用的币种（价格要用这里的 code）。只属于一个店铺时其他工具可以不传 merchant_id。`,
			ReadOnly: true,
			Run:      runShopOverview,
		},
		{
			Name:  "category_list",
			Title: "商品分类",
			Description: `列出商品分类（扁平列表，带完整路径 path）。kind 表示交付方式：application（应用程序）/ deck_plugin（Deck 插件）/ generic（普通商品）。` +
				`locked=true 的分类只有平台超管能选；enabled=false 的已停用。新建商品前用它选 category_id。`,
			Scope:    "mall:product:read",
			ReadOnly: true,
			Run:      runCategoryList,
		},
	}
}

type overviewShop struct {
	MerchantID uint           `json:"merchant_id"`
	Code       string         `json:"code"`
	Name       string         `json:"name"`
	Role       string         `json:"role"`
	Enabled    bool           `json:"enabled"`
	Products   map[string]int `json:"products"`
}

func runShopOverview(c *Call, _ json.RawMessage) (any, error) {
	db := c.s.db
	var user model.User
	if err := db.Select("id", "username", "nickname").First(&user, c.userID).Error; err != nil {
		return nil, err
	}
	type memberRow struct {
		MerchantID uint
		Role       string
		Code       string
		Name       string
		IsEnabled  bool
	}
	var rows []memberRow
	if err := db.Table("merchant_members mm").Joins("JOIN merchants m ON m.id = mm.merchant_id").
		Select("mm.merchant_id, mm.role, m.code, m.name, m.is_enabled").
		Where("mm.user_id = ?", c.userID).Order("m.id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	shops := make([]overviewShop, 0, len(rows))
	ids := []uint{}
	for _, r := range rows {
		shops = append(shops, overviewShop{MerchantID: r.MerchantID, Code: r.Code, Name: r.Name, Role: r.Role,
			Enabled: r.IsEnabled, Products: map[string]int{}})
		ids = append(ids, r.MerchantID)
	}
	if len(ids) > 0 {
		type cnt struct {
			MerchantID uint
			Status     string
			N          int
		}
		var counts []cnt
		if err := db.Model(&model.Product{}).Select("merchant_id, status, count(*) AS n").
			Where("merchant_id IN ?", ids).Group("merchant_id, status").Scan(&counts).Error; err != nil {
			return nil, err
		}
		for _, x := range counts {
			for i := range shops {
				if shops[i].MerchantID == x.MerchantID {
					shops[i].Products[x.Status] = x.N
				}
			}
		}
	}
	var currencies []model.Currency
	if err := db.Where("is_enabled = ?", true).Order("sort_order asc, id asc").Find(&currencies).Error; err != nil {
		return nil, err
	}
	curOut := make([]map[string]any, 0, len(currencies))
	for _, cur := range currencies {
		curOut = append(curOut, map[string]any{"code": cur.Code, "name": cur.Name, "symbol": cur.Symbol, "decimals": cur.DecimalPlaces})
	}
	scopes := make([]string, 0, len(c.scopes))
	for s := range c.scopes {
		scopes = append(scopes, s)
	}
	sort.Strings(scopes)
	out := map[string]any{
		"user":           map[string]any{"id": user.ID, "username": user.Username, "nickname": user.Nickname, "is_super_admin": c.isSuper()},
		"shops":          shops,
		"token_scopes":   scopes,
		"currencies":     curOut,
		"product_status": "draft 草稿 / pending_review 审核中 / listed 在售 / delisted 已下架",
	}
	switch {
	case len(shops) == 1:
		out["default_merchant_id"] = shops[0].MerchantID
		out["next_steps"] = []string{"product_list 看现有商品", "category_list 选分类后 product_create 新建商品"}
	case len(shops) == 0 && c.isSuper():
		out["next_steps"] = []string{"你是超管但不属于任何店铺：操作商品时要传 merchant_id（product_list 可以不传，列出全部）"}
	case len(shops) == 0:
		out["next_steps"] = []string{"你不是任何店铺的成员，大部分工具用不了；请联系店主把你加为店铺成员"}
	default:
		out["next_steps"] = []string{"你属于多个店铺：新建商品、查订单、店铺设置时传 merchant_id"}
	}
	return out, nil
}

type categoryRow struct {
	ID        uint   `json:"id"`
	ParentID  *uint  `json:"parent_id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	IconURL   string `json:"icon_url"`
	IsEnabled bool   `json:"is_enabled"`
	SuperOnly bool   `json:"super_only"`
	SortOrder int    `json:"sort_order"`
}

func runCategoryList(c *Call, _ json.RawMessage) (any, error) {
	var rows []categoryRow
	if err := c.get("/admin/mall/categories", nil, &rows); err != nil {
		return nil, err
	}
	byID := map[uint]categoryRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	super := c.isSuper()
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		chain := []categoryRow{}
		for cur, ok := r, true; ok; {
			chain = append(chain, cur)
			if cur.ParentID == nil {
				break
			}
			cur, ok = byID[*cur.ParentID]
		}
		names := make([]string, 0, len(chain))
		codes := make([]string, 0, len(chain))
		for i := len(chain) - 1; i >= 0; i-- {
			names = append(names, chain[i].Name)
			codes = append(codes, chain[i].Code)
		}
		out = append(out, map[string]any{
			"id": r.ID, "parent_id": r.ParentID, "name": r.Name, "path": strings.Join(names, " / "), "code": r.Code,
			"kind": categoryKind(codes), "enabled": r.IsEnabled, "locked": r.SuperOnly && !super, "super_only": r.SuperOnly,
		})
	}
	return map[string]any{"categories": out}, nil
}

// categoryKind 与后端 readiness 的 Kind 一致：Deck 插件分类、应用程序分类，其余是普通分类。
func categoryKind(codesRootFirst []string) string {
	for _, c := range codesRootFirst {
		if c == service.ReservedDeckPluginCategoryCode {
			return "deck_plugin"
		}
	}
	for _, c := range codesRootFirst {
		if c == service.ReservedApplicationCategoryCode {
			return "application"
		}
	}
	return "generic"
}
