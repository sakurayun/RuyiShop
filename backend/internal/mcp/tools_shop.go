package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/pointshop/backend/internal/service"
)

func shopTools() []*Tool {
	shopHeader := func(c *Call, given ID) (http.Header, uint, error) {
		mid, err := c.merchant(given)
		if err != nil {
			return nil, 0, err
		}
		return http.Header{"X-Merchant-Id": {strconv.Itoa(int(mid))}}, mid, nil
	}
	return []*Tool{
		{
			Name:        "shop_get",
			Title:       "店铺信息",
			Description: `查看店铺资料：名称、编码（店铺页地址 /<code>）、介绍、Logo、联系方式、是否启用。`,
			Scope:       "mall:merchant:read", ReadOnly: true,
			Schema: obj(props(opt("merchant_id", idSchema("店铺 id")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					MerchantID ID `json:"merchant_id"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				h, _, err := shopHeader(c, a.MerchantID)
				if err != nil {
					return nil, err
				}
				var v map[string]any
				if err := c.getWithHeader("/admin/mall/shop", h, &v); err != nil {
					return nil, err
				}
				return v, nil
			},
		},
		{
			Name:  "shop_update",
			Title: "修改店铺资料",
			Description: `修改店铺名称、介绍、Logo（https 外链会自动转存）、联系方式（JSON 字符串）。只传要改的，其余保持不变。` +
				`店铺编码与启用状态不能在这里改。`,
			Scope: "mall:merchant:write", Idempotent: true, Destructive: true,
			Schema: obj(props(opt("merchant_id", idSchema("店铺 id")), opt("name", str("店铺名")), opt("description", str("店铺介绍")),
				opt("logo_url", str("Logo 图片地址")), opt("contact_info", str("联系方式（JSON 字符串）")))),
			Run: func(c *Call, args json.RawMessage) (any, error) {
				var a struct {
					MerchantID  ID      `json:"merchant_id"`
					Name        *string `json:"name"`
					Description *string `json:"description"`
					LogoURL     *string `json:"logo_url"`
					ContactInfo *string `json:"contact_info"`
				}
				if err := bind(args, &a); err != nil {
					return nil, err
				}
				h, _, err := shopHeader(c, a.MerchantID)
				if err != nil {
					return nil, err
				}
				var cur struct {
					Name        string `json:"name"`
					LogoURL     string `json:"logo_url"`
					Description string `json:"description"`
					ContactInfo string `json:"contact_info"`
					SortOrder   int    `json:"sort_order"`
				}
				if err := c.getWithHeader("/admin/mall/shop", h, &cur); err != nil {
					return nil, err
				}
				if a.Name != nil {
					cur.Name = *a.Name
				}
				if a.Description != nil {
					cur.Description = *a.Description
				}
				if a.ContactInfo != nil {
					cur.ContactInfo = *a.ContactInfo
				}
				if a.LogoURL != nil {
					if cur.LogoURL, err = c.rehost(*a.LogoURL); err != nil {
						return nil, err
					}
				}
				// 更新会覆盖 Logo / 介绍 / 排序：先读后合并全部带上；永远不发 is_enabled（店铺启停只归超管）。
				body := map[string]any{"name": cur.Name, "logo_url": cur.LogoURL, "description": cur.Description,
					"contact_info": cur.ContactInfo, "sort_order": cur.SortOrder}
				var v map[string]any
				if err := c.sendWithHeader(http.MethodPut, "/admin/mall/shop", body, &v, h); err != nil {
					return nil, err
				}
				return v, nil
			},
		},
		{
			Name:  "category_manage",
			Title: "管理商品分类（超管）",
			Description: `平台超管管理分类树。action：create（name、parent_id、code、sort_order、super_only）/ update（id + 要改的字段）/ ` +
				`set_enabled（id、enabled）/ set_super_only（id、super_only、include_children）/ reorder（parent_id、ids = 这一层全部子分类的新顺序）/ ` +
				`delete（id，还有子分类或商品时删不掉；需要 confirm: true）。先 category_list 看现状。`,
			Scope: service.ScopeCategoryManage, SuperOnly: true,
			Schema: obj(props(req("action", enum("操作", "create", "update", "set_enabled", "set_super_only", "reorder", "delete")),
				opt("id", idSchema("分类 id")), opt("parent_id", idSchema("父分类 id；0 = 顶层")), opt("name", str("名称")),
				opt("code", str("编码（英文，可空）")), opt("icon_url", str("图标地址")), opt("sort_order", integer("排序")),
				opt("enabled", boolean("启用")), opt("super_only", boolean("仅超管可选")),
				opt("include_children", boolean("super_only 同时作用于子分类")), opt("ids", array("新顺序", idSchema("分类 id"))),
				confirmProp)),
			Run: runCategoryManage,
		},
	}
}

func (c *Call) getWithHeader(path string, h http.Header, out any) error {
	data, err := c.do(http.MethodGet, path, nil, nil, "", h)
	if err != nil {
		return err
	}
	return decodeInto(data, out)
}

func runCategoryManage(c *Call, args json.RawMessage) (any, error) {
	var a struct {
		Action          string  `json:"action"`
		ID              ID      `json:"id"`
		ParentID        *ID     `json:"parent_id"`
		Name            *string `json:"name"`
		Code            *string `json:"code"`
		IconURL         *string `json:"icon_url"`
		SortOrder       *int    `json:"sort_order"`
		Enabled         *bool   `json:"enabled"`
		SuperOnly       *bool   `json:"super_only"`
		IncludeChildren bool    `json:"include_children"`
		IDs             []ID    `json:"ids"`
		Confirm         bool    `json:"confirm"`
	}
	if err := bind(args, &a); err != nil {
		return nil, err
	}
	needID := func() error {
		if a.ID == 0 {
			return errors.New("这个操作要传 id")
		}
		return nil
	}
	path := func() string { return fmt.Sprintf("/admin/mall/categories/%d", a.ID) }
	var v any
	switch a.Action {
	case "create", "update":
		body := map[string]any{}
		if a.Action == "update" {
			if err := needID(); err != nil {
				return nil, err
			}
			var rows []categoryRow
			if err := c.get("/admin/mall/categories", nil, &rows); err != nil {
				return nil, err
			}
			found := false
			for _, r := range rows {
				if r.ID == uint(a.ID) {
					found = true
					// 更新会覆盖图标和排序：带上原值
					body["name"], body["code"], body["sort_order"], body["icon_url"] = r.Name, r.Code, r.SortOrder, r.IconURL
					if r.ParentID != nil {
						body["parent_id"] = *r.ParentID
					}
				}
			}
			if !found {
				return nil, fmt.Errorf("没有分类 %d", a.ID)
			}
		}
		if a.Name != nil {
			body["name"] = strings.TrimSpace(*a.Name)
		}
		if a.Code != nil {
			body["code"] = strings.TrimSpace(*a.Code)
		}
		if a.IconURL != nil {
			body["icon_url"] = *a.IconURL
		}
		if a.SortOrder != nil {
			body["sort_order"] = *a.SortOrder
		}
		if a.ParentID != nil {
			body["parent_id"] = uint(*a.ParentID)
		}
		if a.SuperOnly != nil {
			body["super_only"] = *a.SuperOnly
		}
		if code, _ := body["code"].(string); a.Action == "create" && strings.TrimSpace(code) == "" {
			// 分类编码是内部用的（不出现在页面上）：没给就生成一个。
			body["code"] = "cat-" + strings.ReplaceAll(uuid.NewString()[:13], "-", "")
		}
		method, p := http.MethodPost, "/admin/mall/categories"
		if a.Action == "update" {
			method, p = http.MethodPut, path()
		}
		if err := c.send(method, p, body, &v); err != nil {
			return nil, err
		}
	case "set_enabled":
		if err := needID(); err != nil {
			return nil, err
		}
		if a.Enabled == nil {
			return nil, errors.New("要传 enabled")
		}
		if err := c.send(http.MethodPut, path()+"/status", map[string]any{"enabled": *a.Enabled}, &v); err != nil {
			return nil, err
		}
	case "set_super_only":
		if err := needID(); err != nil {
			return nil, err
		}
		if a.SuperOnly == nil {
			return nil, errors.New("要传 super_only")
		}
		if err := c.send(http.MethodPut, path()+"/super-only",
			map[string]any{"super_only": *a.SuperOnly, "include_children": a.IncludeChildren}, &v); err != nil {
			return nil, err
		}
	case "reorder":
		ids := make([]uint, 0, len(a.IDs))
		for _, id := range a.IDs {
			ids = append(ids, uint(id))
		}
		parent := uint(0)
		if a.ParentID != nil {
			parent = uint(*a.ParentID)
		}
		if err := c.send(http.MethodPost, "/admin/mall/categories/reorder", map[string]any{"parent_id": parent, "ids": ids}, &v); err != nil {
			return nil, err
		}
	case "delete":
		if err := needID(); err != nil {
			return nil, err
		}
		if !a.Confirm {
			return nil, errors.New("删除分类不能撤销：先征得用户同意，再带 confirm: true")
		}
		if err := c.send(http.MethodDelete, path(), nil, &v); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("不支持的 action：%s", a.Action)
	}
	return map[string]any{"action": a.Action, "result": v}, nil
}
