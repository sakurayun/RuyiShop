package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// 小店商家后台（shop.bilibili.com/mall-merchant-*）的商品目录与会话处理。
//
// 商品列表：POST /mall-merchant-items/items/list，一次返回商品和它的全部规格（skuList / specList、
// 售价、粉丝价、库存、销量），只在小店上架的商品（工坊目录里查不到）也能直接浏览、绑定。
// 价格单位是「元」（25.0 / 198.0 / 0.01），统一转成「分」。
//
// 会话：小店接口除了 SESSDATA 还要求「已选店」——登录后在 user/shop/login 里选过商家（QR 登录流程
// 会做这一步，粘贴 Cookie、只选了工坊店铺的不会）。没选过店或选店会话过期时，接口回
// 83000005「登录状态异常」/ 83001002「用户未登录」。这时自动重新选一次店（user/info 读出商家、
// user/shop/login 选它）再重试，并把带上选店标识的新 Cookie 存回账号；SESSDATA 本身过期则只能重新登录。

// errShopSession 小店接口回「未登录 / 登录状态异常」：需要重新选店，或 SESSDATA 已失效需要重新登录。
var errShopSession = errors.New("B站小店登录状态失效，请店主重新扫码登录小店")

// shopSessionCodes 小店接口表示「会话不可用」的业务码。
var shopSessionCodes = map[int]bool{83000005: true, 83001002: true}

// shopEnvelope 小店接口的通用外壳。
type shopEnvelope struct {
	Success *bool           `json:"success"`
	Code    *int            `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// shopEnvelopeErr 外壳层面的错误：会话失效归为 errShopSession，其它带上B站的提示语。
func shopEnvelopeErr(env shopEnvelope, what string) error {
	if env.Code == nil {
		return fmt.Errorf("B站小店%s响应格式变化，请联系店主", what)
	}
	if shopSessionCodes[*env.Code] {
		return errShopSession
	}
	if *env.Code != 0 || (env.Success != nil && !*env.Success) {
		msg := strings.TrimSpace(env.Message)
		if msg == "" {
			msg = "接口不可用"
		}
		return fmt.Errorf("B站小店%s失败：%s（%d）", what, msg, *env.Code)
	}
	return nil
}

// shopSession 一次调用里使用的小店凭据。重新选店后 Cookie 会更新，OnRefresh 负责把新 Cookie 存回账号。
type shopSession struct {
	Cookie     string
	MerchantID string // 小店 merchantId；为空时从 user/info 里推断（只有一个商家时）
	ShopIDHint string // 账号登记的店铺编号，有多个商家时用来认出是哪一个
	OnRefresh  func(cookie, merchantID string)
	refreshed  bool
}

// reselect 重新选一次店。每个会话最多一次，避免在 SESSDATA 已失效时反复打接口。
func (c *workshopClient) reselect(ctx context.Context, sess *shopSession) error {
	if sess == nil || sess.refreshed {
		return errShopSession
	}
	sess.refreshed = true
	merchantID := sess.MerchantID
	if merchantID == "" {
		identity, err := c.identity(ctx, sess.Cookie)
		if err != nil {
			return errShopSession
		}
		switch {
		case len(identity.Shops) == 1:
			merchantID = string(identity.Shops[0].ID)
		default:
			for _, shop := range identity.Shops {
				if string(shop.ID) == sess.ShopIDHint {
					merchantID = string(shop.ID)
				}
			}
		}
		if merchantID == "" {
			return errShopSession
		}
	}
	cookie, err := c.selectShop(ctx, sess.Cookie, merchantID)
	if err != nil || cookie == "" {
		return errShopSession
	}
	sess.Cookie, sess.MerchantID = cookie, merchantID
	if sess.OnRefresh != nil {
		sess.OnRefresh(cookie, merchantID)
	}
	return nil
}

// shopCall 调一次小店接口并解析；会话失效时重新选店后重试一次。
func (c *workshopClient) shopCall(ctx context.Context, sess *shopSession, method, path string, body any, parse func(raw []byte) error) error {
	for attempt := 0; ; attempt++ {
		raw, _, err := c.request(ctx, c.cookieClient(sess.Cookie, c.shopURL), c.shopURL, method, c.shopURL+path, body)
		if err != nil {
			return err
		}
		err = parse(raw)
		if !errors.Is(err, errShopSession) || attempt > 0 {
			return err
		}
		if rerr := c.reselect(ctx, sess); rerr != nil {
			return err
		}
	}
}

// ---------- 商品目录 ----------

type shopItemSpecRow struct {
	KeyID     json.Number `json:"specKeyId"`
	KeyName   string      `json:"specKeyName"`
	ValueID   json.Number `json:"specValueId"`
	ValueName string      `json:"specValueName"`
}

type shopItemSkuRow struct {
	SkuID     workshopID        `json:"skuId"`
	Price     json.Number       `json:"price"`     // 元
	FansPrice json.Number       `json:"fansPrice"` // 元，null 表示没有粉丝价
	SkuImg    string            `json:"skuImg"`
	Stock     int               `json:"stock"`
	Sales     int               `json:"sales"`
	SpecList  []shopItemSpecRow `json:"specList"`
}

type shopItemRow struct {
	MerchantID json.Number      `json:"merchantId"`
	ItemID     workshopID       `json:"itemsId"`
	Name       string           `json:"name"`
	Img        string           `json:"img"`
	CateID     int              `json:"cateId"`
	CateName   string           `json:"cateName"`
	Status     int              `json:"status"`
	BanStatus  int              `json:"banStatus"`
	SkuList    []shopItemSkuRow `json:"skuList"`
}

// shopItemQuery 小店商品列表的筛选。Status=0 表示不限状态（不带 status 字段）。
type shopItemQuery struct {
	Page, Size int
	Name       string
	Status     int
	SkuIDs     []string
}

func (q shopItemQuery) body() map[string]any {
	ids := []int64{}
	for _, id := range q.SkuIDs {
		if n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64); err == nil && n > 0 {
			ids = append(ids, n)
		}
	}
	b := map[string]any{
		"pageSize": q.Size, "pageNum": q.Page, "recyclingStatus": 0, "saleTypeNotIn": []int{8, 11}, "scene": 1,
		"name": strings.TrimSpace(q.Name), "cateIdList": []int{}, "skuIdList": ids, "skuSnList": []string{},
		"brandIdList": []int{}, "skuShopCodeList": []string{}, "isCheckList": []int{}, "isFlash": 0,
		"useLatestVersionInfo": true,
	}
	if q.Status > 0 {
		b["status"] = q.Status
	}
	return b
}

// shopItemLabel 「开售首发：包月 / 颜色：黑」，与工坊规格文案同一格式。
func shopItemLabel(specs []shopItemSpecRow) string {
	parts := []string{}
	for _, s := range specs {
		key, value := strings.TrimSpace(s.KeyName), strings.TrimSpace(s.ValueName)
		switch {
		case key != "" && value != "":
			parts = append(parts, key+"："+value)
		case value != "":
			parts = append(parts, value)
		}
	}
	if len(parts) == 0 {
		return "默认规格"
	}
	return strings.Join(parts, " / ")
}

// shopItemStatusText 小店商品状态。只确认过 1 = 出售中，其它一律按「未在售」展示。
func shopItemStatusText(status, ban int) string {
	switch {
	case ban != 0:
		return "已封禁"
	case status == 1:
		return "出售中"
	default:
		return "未在售"
	}
}

func (row shopItemRow) summary() WorkshopItemSummary {
	cover := workshopImage(row.Img)
	onSale := row.Status == 1 && row.BanStatus == 0
	out := WorkshopItemSummary{
		ItemID: string(row.ItemID), Name: row.Name, CateID: row.CateID, CateName: row.CateName, Cover: cover,
		SkuCount: len(row.SkuList), MultiSku: len(row.SkuList) > 1, OnSale: onSale,
		StatusText: shopItemStatusText(row.Status, row.BanStatus), Skus: []WorkshopItemSKU{},
	}
	for i, s := range row.SkuList {
		price, fans := workshopYuan(s.Price), workshopYuan(s.FansPrice)
		if i == 0 || price < out.Price {
			out.Price = price
		}
		if fans > 0 && (out.DiscountPrice == 0 || fans < out.DiscountPrice) {
			out.DiscountPrice = fans
		}
		out.Stock += s.Stock
		out.Sales += s.Sales
		img := workshopImage(s.SkuImg)
		if img == "" {
			img = cover
		}
		specs := make([]WorkshopItemSpec, 0, len(s.SpecList))
		for _, sp := range s.SpecList {
			specs = append(specs, WorkshopItemSpec{SpecID: string(sp.KeyID), SpecName: sp.KeyName, ValueID: string(sp.ValueID), ValueName: sp.ValueName})
		}
		out.Skus = append(out.Skus, WorkshopItemSKU{
			ItemID: string(row.ItemID), SkuID: string(s.SkuID), Label: shopItemLabel(s.SpecList),
			Price: price, DiscountPrice: fans, Stock: s.Stock, SoldCount: s.Sales, Image: img, OnSale: onSale, Specs: specs,
		})
	}
	return out
}

// parseShopItems 解析 items/list；page / size 原样带回给前端分页。
func parseShopItems(raw []byte, page, size int) (*WorkshopItemPage, error) {
	var env shopEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, errors.New("B站小店商品列表响应格式变化，请联系店主")
	}
	if err := shopEnvelopeErr(env, "商品列表"); err != nil {
		return nil, err
	}
	var data struct {
		Total int           `json:"total"`
		List  []shopItemRow `json:"list"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		return nil, errors.New("B站小店商品列表响应格式变化，请联系店主")
	}
	out := &WorkshopItemPage{Items: []WorkshopItemSummary{}, Total: data.Total, Page: page, Size: size}
	for _, row := range data.List {
		if out.ShopID == "" {
			out.ShopID = strings.TrimSpace(string(row.MerchantID))
		}
		out.Items = append(out.Items, row.summary())
	}
	return out, nil
}

// shopItems 小店商品列表（含每个商品的全部规格）。
func (c *workshopClient) shopItems(ctx context.Context, sess *shopSession, q shopItemQuery) (*WorkshopItemPage, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Size < 1 || q.Size > 50 {
		q.Size = 20
	}
	var page *WorkshopItemPage
	err := c.shopCall(ctx, sess, "POST", "/mall-merchant-items/items/list", q.body(), func(raw []byte) error {
		var perr error
		page, perr = parseShopItems(raw, q.Page, q.Size)
		return perr
	})
	return page, err
}

// shopItemScanPages 按编号找商品时最多翻的页数（每页 50 个）。
const shopItemScanPages = 10

// shopItemDetail 按商品编号取一个小店商品的全部规格。列表接口没有按商品编号筛选的参数：
// 有已知规格编号（编辑已有绑定时）就按 skuIdList 精确查，否则逐页翻找；不限状态的查询失败时退回只查出售中。
func (c *workshopClient) shopItemDetail(ctx context.Context, sess *shopSession, itemID string, hintSkuIDs []string) (*WorkshopItemDetail, error) {
	if !workshopIDPattern.MatchString(itemID) {
		return nil, errors.New("请输入有效的B站商品ID")
	}
	find := func(page *WorkshopItemPage) *WorkshopItemSummary {
		for i := range page.Items {
			if page.Items[i].ItemID == itemID {
				return &page.Items[i]
			}
		}
		return nil
	}
	if len(hintSkuIDs) > 0 {
		page, err := c.shopItems(ctx, sess, shopItemQuery{Page: 1, Size: 50, SkuIDs: hintSkuIDs})
		if errors.Is(err, errShopSession) {
			return nil, err
		}
		if err == nil {
			if hit := find(page); hit != nil {
				return hit.detail(), nil
			}
		}
	}
	for _, status := range []int{0, 1} {
		var lastErr error
		for p := 1; p <= shopItemScanPages; p++ {
			page, err := c.shopItems(ctx, sess, shopItemQuery{Page: p, Size: 50, Status: status})
			if err != nil {
				lastErr = err
				break
			}
			if hit := find(page); hit != nil {
				return hit.detail(), nil
			}
			if p*50 >= page.Total || len(page.Items) == 0 {
				break
			}
		}
		if errors.Is(lastErr, errShopSession) {
			return nil, lastErr
		}
		if lastErr == nil {
			break // 不限状态的查询成功了但没找到：不必再只查出售中
		}
	}
	return nil, errors.New("小店商品列表里没有找到这个商品（可能已删除，或不在可浏览的商品类型里）")
}

// detail 把列表项转成规格对照用的商品详情。
func (it WorkshopItemSummary) detail() *WorkshopItemDetail {
	d := &WorkshopItemDetail{
		ItemID: it.ItemID, Name: it.Name, CateID: it.CateID, CateName: it.CateName, Cover: it.Cover,
		MainImages: []string{}, DetailImages: []string{}, Price: it.Price, DiscountPrice: it.DiscountPrice,
		Stock: it.Stock, OnSale: it.OnSale, Tags: []string{}, DeliveryNotes: []string{}, Comments: []WorkshopItemComment{},
		SKUs: it.Skus,
	}
	if it.Cover != "" {
		d.MainImages = append(d.MainImages, it.Cover)
	}
	if d.SKUs == nil {
		d.SKUs = []WorkshopItemSKU{}
	}
	return d
}

// ---------- 订单 ----------

// orderS 小店订单接口按订单号查单（会话失效时自动重新选店）。
func (c *workshopClient) orderS(ctx context.Context, sess *shopSession, id string) (*workshopOrder, error) {
	var row *workshopOrder
	err := c.shopCall(ctx, sess, "POST", "/mall-merchant-order/merchant/order/list",
		map[string]any{"orderId": id, "sort": "createTimeDesc", "pageIndex": 1, "pageSize": 10},
		func(raw []byte) error {
			var perr error
			row, perr = parseWorkshopOrder(raw, id)
			return perr
		})
	return row, err
}

// probeMerchantS 小店订单接口探活（会话失效时自动重新选店）。
func (c *workshopClient) probeMerchantS(ctx context.Context, sess *shopSession) error {
	return c.shopCall(ctx, sess, "POST", "/mall-merchant-order/merchant/order/list",
		map[string]any{"sort": "createTimeDesc", "pageIndex": 1, "pageSize": 1},
		func(raw []byte) error {
			var env shopEnvelope
			if json.Unmarshal(raw, &env) != nil {
				return errors.New("B站小店订单接口响应格式变化")
			}
			if err := shopEnvelopeErr(env, "订单接口"); err != nil {
				return err
			}
			var data struct {
				Rows json.RawMessage `json:"orderBasicVOList"`
			}
			if json.Unmarshal(env.Data, &data) != nil || len(data.Rows) == 0 || data.Rows[0] != '[' {
				return errors.New("B站小店订单接口不可用，请确认店铺权限")
			}
			return nil
		})
}

func (c *workshopClient) fetchShopOrderS(ctx context.Context, sess *shopSession, id string) (*workshopRedeemOrder, error) {
	row, err := c.orderS(ctx, sess, id)
	if err != nil {
		return nil, err
	}
	if err := eligibleWorkshopOrder(row); err != nil {
		return nil, workshopIneligibleError{err}
	}
	return row.normalize(), nil
}
