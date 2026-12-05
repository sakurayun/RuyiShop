package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

// B站商品接口的价格单位并不统一，全部在本文件归一到「分」再往上层传：
//   - items/info 的 data.price / data.skus[].price / discountPrice 是「分」整数
//   - items_list 的 itemsPriceVO.itemsPrice、shopItemsDetail.skus[].price 是「元」浮点
//   - items_list 的 itemsPriceVO.itemsDiscountPrice 仍是「分」
// 混用任何一处都会差100倍，改动这些字段前先确认上游单位。

// workshopFen 解析已经是「分」的整数金额。
func workshopFen(v json.Number) int64 {
	d, err := decimal.NewFromString(strings.TrimSpace(string(v)))
	if err != nil || d.IsNegative() {
		return 0
	}
	return d.Round(0).IntPart()
}

// workshopYuan 解析「元」浮点金额并转成「分」，用 decimal 避免 198.0*100 的浮点误差。
func workshopYuan(v json.Number) int64 {
	d, err := decimal.NewFromString(strings.TrimSpace(string(v)))
	if err != nil || d.IsNegative() {
		return 0
	}
	return d.Mul(decimal.NewFromInt(100)).Round(0).IntPart()
}

var workshopImageHost = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.(hdslb\.com|bilibili\.com)$`)

// workshopImage 归一化B站图片地址（上游多为 //i0.hdslb.com/... 的协议相对地址）。
// 非B站域一律丢弃：这些地址既会写进商品，也会被导入流程当作下载源，放开等于开一个 SSRF 入口。
func workshopImage(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	if u.Scheme != "https" || !workshopImageHost.MatchString(strings.ToLower(u.Hostname())) {
		return ""
	}
	return u.String()
}

func workshopImages(list []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range list {
		if v := workshopImage(raw); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// WorkshopItemSummary 工坊商品列表项，供店主挑选要绑定或导入的商品。
type WorkshopItemSummary struct {
	ItemID        string `json:"item_id"`
	Name          string `json:"name"`
	CateID        int    `json:"cate_id"`
	CateName      string `json:"cate_name"`
	Cover         string `json:"cover"`
	Price         int64  `json:"price"`          // 分
	DiscountPrice int64  `json:"discount_price"` // 分，0 表示无优惠价
	Stock         int    `json:"stock"`
	SkuCount      int    `json:"sku_count"`
	MultiSku      bool   `json:"multi_sku"`
	OnSale        bool   `json:"on_sale"`
	// 以下仅小店商品列表提供：列表接口一次带回全部规格，绑定时不必再查详情。
	StatusText string            `json:"status_text,omitempty"`
	Sales      int               `json:"sales,omitempty"`
	Skus       []WorkshopItemSKU `json:"skus,omitempty"`
}

// WorkshopItemPage 列表分页与各状态计数，前端据此渲染「在售/草稿/下架」标签。
type WorkshopItemPage struct {
	// ShopID 来自 data.shop.shopId；Cookie 粘贴登录时用它确认店铺，无需走小店选店流程。
	ShopID       string                `json:"shop_id"`
	Items        []WorkshopItemSummary `json:"items"`
	Total        int                   `json:"total"`
	Page         int                   `json:"page"`
	Size         int                   `json:"size"`
	OnSaleTotal  int                   `json:"on_sale_total"`
	DraftTotal   int                   `json:"draft_total"`
	OffSaleTotal int                   `json:"off_sale_total"`
	AllTotal     int                   `json:"all_total"`
}

// WorkshopItemSpec 单个规格轴取值，如「颜色 = 黑色」。
type WorkshopItemSpec struct {
	SpecID    string `json:"spec_id"`
	SpecName  string `json:"spec_name"`
	ValueID   string `json:"value_id"`
	ValueName string `json:"value_name"`
}

// WorkshopItemSKU 工坊商品的一个规格，绑定与导入都以它为单位。
type WorkshopItemSKU struct {
	ItemID        string             `json:"item_id"`
	SkuID         string             `json:"sku_id"`
	Label         string             `json:"label"` // 「颜色：黑色 / 尺码：L」，UI 直接展示
	Price         int64              `json:"price"`
	DiscountPrice int64              `json:"discount_price"`
	Stock         int                `json:"stock"`
	FrozenStock   int                `json:"frozen_stock"`
	SoldCount     int                `json:"sold_count"`
	Image         string             `json:"image"`
	OnSale        bool               `json:"on_sale"`
	Specs         []WorkshopItemSpec `json:"specs"`
}

// WorkshopItemComment 商品评价；上游字段名未文档化，按候选键尽力提取，缺失即留空。
type WorkshopItemComment struct {
	ID        string   `json:"id"`
	Nickname  string   `json:"nickname"`
	Avatar    string   `json:"avatar"`
	Content   string   `json:"content"`
	Images    []string `json:"images"`
	Score     int      `json:"score"`
	SkuLabel  string   `json:"sku_label"`
	CreatedAt string   `json:"created_at"`
}

// WorkshopItemDetail 工坊商品详情，字段与导入表单一一对应。
type WorkshopItemDetail struct {
	ItemID        string                `json:"item_id"`
	Name          string                `json:"name"`
	Description   string                `json:"description"`
	CateID        int                   `json:"cate_id"`
	CateName      string                `json:"cate_name"`
	Cover         string                `json:"cover"`
	MainImages    []string              `json:"main_images"`
	DetailImages  []string              `json:"detail_images"`
	Price         int64                 `json:"price"`
	DiscountPrice int64                 `json:"discount_price"`
	Stock         int                   `json:"stock"`
	SaleNum       string                `json:"sale_num"`
	FavCount      int                   `json:"fav_count"`
	Tags          []string              `json:"tags"`
	DeliveryNotes []string              `json:"delivery_notes"`
	ShopName      string                `json:"shop_name"`
	OnSale        bool                  `json:"on_sale"`
	CommentCount  int                   `json:"comment_count"`
	Comments      []WorkshopItemComment `json:"comments"`
	SKUs          []WorkshopItemSKU     `json:"skus"`
}

type workshopItemRow struct {
	ItemID    workshopID `json:"itemsId"`
	Name      string     `json:"name"`
	CateID    int        `json:"cateId"`
	CateName  string     `json:"cateName"`
	ImgList   []string   `json:"imgList"`
	Status    int        `json:"status"`
	SubStatus int        `json:"subStatus"`
	Stock     int        `json:"itemsStock"`
	MultiSku  bool       `json:"isMultiSku"`
	PriceVO   struct {
		Price    json.Number `json:"itemsPrice"`         // 元
		Discount json.Number `json:"itemsDiscountPrice"` // 分
	} `json:"itemsPriceVO"`
	SKUs []struct {
		SkuID workshopID `json:"skuId"`
	} `json:"skus"`
}

func parseWorkshopItems(raw []byte, page, size int) (*WorkshopItemPage, error) {
	var res struct {
		Code *int `json:"code"`
		Data struct {
			Info struct {
				Total int               `json:"total"`
				List  []workshopItemRow `json:"list"`
			} `json:"itemsPageInfo"`
			OnSaleTotal  int `json:"onSaleTotal"`
			DraftTotal   int `json:"draftTotal"`
			OffSaleTotal int `json:"offSaleTotal"`
			AllTotal     int `json:"allTotal"`
			Shop         struct {
				ShopID workshopID `json:"shopId"`
			} `json:"shop"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil {
		return nil, errors.New("B站工坊商品列表响应格式变化，请联系店主")
	}
	if *res.Code != 0 {
		return nil, errors.New("B站工坊登录已失效或商品接口不可用，请店主重新扫码")
	}
	out := &WorkshopItemPage{
		ShopID:       string(res.Data.Shop.ShopID),
		Items:        []WorkshopItemSummary{},
		Total:        res.Data.Info.Total,
		Page:         page,
		Size:         size,
		OnSaleTotal:  res.Data.OnSaleTotal,
		DraftTotal:   res.Data.DraftTotal,
		OffSaleTotal: res.Data.OffSaleTotal,
		AllTotal:     res.Data.AllTotal,
	}
	for _, row := range res.Data.Info.List {
		cover := ""
		if imgs := workshopImages(row.ImgList); len(imgs) > 0 {
			cover = imgs[0]
		}
		out.Items = append(out.Items, WorkshopItemSummary{
			ItemID:        string(row.ItemID),
			Name:          row.Name,
			CateID:        row.CateID,
			CateName:      row.CateName,
			Cover:         cover,
			Price:         workshopYuan(row.PriceVO.Price),
			DiscountPrice: workshopFen(row.PriceVO.Discount),
			Stock:         row.Stock,
			SkuCount:      len(row.SKUs),
			MultiSku:      row.MultiSku,
			// status=1 且 subStatus=11 才是正常在售，13 等为售罄/已结束。
			OnSale: row.Status == 1 && row.SubStatus == 11,
		})
	}
	return out, nil
}

type workshopDetailSKU struct {
	ItemID   workshopID  `json:"itemsId"`
	SkuID    workshopID  `json:"skuId"`
	Price    json.Number `json:"price"` // 分
	Stock    int         `json:"stock"`
	SkuImg   string      `json:"skuImg"`
	Discount struct {
		DiscountPrice json.Number `json:"discountPrice"` // 分
	} `json:"discountInfo"`
	Specs []struct {
		SpecID      json.Number `json:"specId"`
		SpecName    string      `json:"specName"`
		SpecValueID json.Number `json:"specValueId"`
		ValueName   string      `json:"specValueName"`
	} `json:"specs"`
	SaleStatus int `json:"skuSaleStatus"`
}

type workshopDetailBody struct {
	ItemID       workshopID  `json:"itemsId"`
	Name         string      `json:"name"`
	Status       int         `json:"status"`
	SubStatus    int         `json:"subStatus"`
	CateID       int         `json:"cateId"`
	MainImgList  []string    `json:"mainImgList"`
	DetailImages []string    `json:"detailImgList"`
	Price        json.Number `json:"price"` // 分
	DiscountVO   struct {
		DiscountPrice json.Number `json:"discountPrice"` // 分
	} `json:"itemsDiscountPriceVO"`
	SaleNum     string              `json:"saleNum"`
	Description string              `json:"description"`
	SKUs        []workshopDetailSKU `json:"skus"`
	ShopInfo    struct {
		Nick string `json:"shopUserNickName"`
	} `json:"shopInfo"`
	Tag struct {
		CateTagList     []string `json:"cateTagList"`
		SaleTagList     []string `json:"itemsSaleTagList"`
		DeliveryTagList []string `json:"deliveryTagList"`
		CustomTagList   []string `json:"customTagList"`
	} `json:"itemsTag"`
	ShopItemsDetail struct {
		ItemsStock int `json:"itemsStock"`
		SKUs       []struct {
			SkuID       workshopID `json:"skuId"`
			Stock       int        `json:"stock"`
			FrozenStock int        `json:"frozenStock"`
			OutStock    int        `json:"outStock"`
		} `json:"skus"`
	} `json:"shopItemsDetail"`
	Fav struct {
		FavCount int `json:"favCount"`
	} `json:"fav"`
	UGC struct {
		CommentCount int              `json:"commentCount"`
		List         []map[string]any `json:"list"`
	} `json:"itemsUgcVO"`
	DeliveryTime struct {
		List []string `json:"deliveryTimeList"`
	} `json:"deliveryTimeVO"`
}

// pickString 在若干候选键里取第一个非空字符串；上游评价字段名未文档化，只能按候选键探。
func pickString(row map[string]any, keys ...string) string {
	for _, k := range keys {
		switch v := row[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case json.Number:
			return v.String()
		case float64:
			return strconv.FormatInt(int64(v), 10)
		}
	}
	return ""
}

func pickInt(row map[string]any, keys ...string) int {
	for _, k := range keys {
		switch v := row[k].(type) {
		case float64:
			return int(v)
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return int(n)
			}
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
	}
	return 0
}

func pickImages(row map[string]any, keys ...string) []string {
	for _, k := range keys {
		list, ok := row[k].([]any)
		if !ok {
			continue
		}
		raw := []string{}
		for _, item := range list {
			switch v := item.(type) {
			case string:
				raw = append(raw, v)
			case map[string]any:
				raw = append(raw, pickString(v, "url", "img", "imgUrl", "picUrl"))
			}
		}
		if imgs := workshopImages(raw); len(imgs) > 0 {
			return imgs
		}
	}
	return []string{}
}

func parseWorkshopComments(rows []map[string]any) []WorkshopItemComment {
	out := []WorkshopItemComment{}
	for _, row := range rows {
		c := WorkshopItemComment{
			ID:        pickString(row, "id", "commentId", "ugcId", "replyId"),
			Nickname:  pickString(row, "nickname", "nickName", "userName", "uname", "userNickName"),
			Avatar:    workshopImage(pickString(row, "face", "avatar", "userFace", "headImg", "userAvatar")),
			Content:   pickString(row, "content", "comment", "commentContent", "text", "message"),
			Images:    pickImages(row, "imgList", "images", "picList", "imageList", "pictures"),
			Score:     pickInt(row, "score", "star", "starLevel", "rate", "grade"),
			SkuLabel:  pickString(row, "skuName", "specName", "skuSpec", "specs"),
			CreatedAt: pickString(row, "ctime", "createTime", "commentTime", "publishTime", "time"),
		}
		if c.Content == "" && len(c.Images) == 0 {
			continue
		}
		out = append(out, c)
	}
	return out
}

func appendTags(dst []string, src ...[]string) []string {
	seen := map[string]bool{}
	for _, v := range dst {
		seen[v] = true
	}
	for _, list := range src {
		for _, tag := range list {
			tag = strings.TrimSpace(tag)
			if tag != "" && !seen[tag] {
				seen[tag] = true
				dst = append(dst, tag)
			}
		}
	}
	return dst
}

func parseWorkshopItemDetail(raw []byte, wanted string) (*WorkshopItemDetail, error) {
	var res struct {
		Success bool               `json:"success"`
		Code    *int               `json:"code"`
		Data    workshopDetailBody `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil {
		return nil, errors.New("B站工坊商品详情响应格式变化，请联系店主")
	}
	if !res.Success || *res.Code != 0 || res.Data.ItemID == "" {
		return nil, errors.New("读取B站工坊商品详情失败，请确认商品属于当前店铺")
	}
	body := res.Data
	if string(body.ItemID) != wanted {
		return nil, errors.New("B站返回的商品与请求不一致")
	}
	// 店主视角的库存只在 shopItemsDetail 里，按 skuId 建索引后覆盖公开视图的库存。
	type ownerStock struct{ stock, frozen, sold int }
	owner := map[string]ownerStock{}
	for _, s := range body.ShopItemsDetail.SKUs {
		owner[string(s.SkuID)] = ownerStock{stock: s.Stock, frozen: s.FrozenStock, sold: s.OutStock}
	}
	detail := &WorkshopItemDetail{
		ItemID:        string(body.ItemID),
		Name:          body.Name,
		Description:   body.Description,
		CateID:        body.CateID,
		MainImages:    workshopImages(body.MainImgList),
		DetailImages:  workshopImages(body.DetailImages),
		Price:         workshopFen(body.Price),
		DiscountPrice: workshopFen(body.DiscountVO.DiscountPrice),
		Stock:         body.ShopItemsDetail.ItemsStock,
		SaleNum:       body.SaleNum,
		FavCount:      body.Fav.FavCount,
		ShopName:      body.ShopInfo.Nick,
		OnSale:        body.Status == 1 && body.SubStatus == 11,
		CommentCount:  body.UGC.CommentCount,
		Comments:      parseWorkshopComments(body.UGC.List),
		Tags:          []string{},
		DeliveryNotes: []string{},
		SKUs:          []WorkshopItemSKU{},
	}
	if len(detail.MainImages) > 0 {
		detail.Cover = detail.MainImages[0]
	}
	if len(body.Tag.CateTagList) > 0 {
		detail.CateName = body.Tag.CateTagList[0]
	}
	detail.Tags = appendTags(detail.Tags, body.Tag.CateTagList, body.Tag.CustomTagList, body.Tag.SaleTagList)
	detail.DeliveryNotes = appendTags(detail.DeliveryNotes, body.DeliveryTime.List, body.Tag.DeliveryTagList)
	for _, s := range body.SKUs {
		sku := WorkshopItemSKU{
			ItemID:        string(s.ItemID),
			SkuID:         string(s.SkuID),
			Price:         workshopFen(s.Price),
			DiscountPrice: workshopFen(s.Discount.DiscountPrice),
			Stock:         s.Stock,
			Image:         workshopImage(s.SkuImg),
			OnSale:        s.SaleStatus == 11,
			Specs:         []WorkshopItemSpec{},
		}
		if o, ok := owner[sku.SkuID]; ok {
			sku.Stock, sku.FrozenStock, sku.SoldCount = o.stock, o.frozen, o.sold
		}
		parts := []string{}
		for _, spec := range s.Specs {
			sp := WorkshopItemSpec{
				SpecID:    spec.SpecID.String(),
				SpecName:  strings.TrimSpace(spec.SpecName),
				ValueID:   spec.SpecValueID.String(),
				ValueName: strings.TrimSpace(spec.ValueName),
			}
			sku.Specs = append(sku.Specs, sp)
			if sp.ValueName != "" {
				parts = append(parts, sp.SpecName+"："+sp.ValueName)
			}
		}
		sku.Label = strings.Join(parts, " / ")
		if sku.Label == "" {
			sku.Label = "默认规格"
		}
		detail.SKUs = append(detail.SKUs, sku)
	}
	if len(detail.SKUs) == 0 {
		return nil, errors.New("该B站商品没有可用规格")
	}
	return detail, nil
}

// items 拉取工坊/小店后台商品列表。tab/subTab 由上游定义（1/1 = 在售）。
func (c *workshopClient) items(ctx context.Context, cookie string, tab, subTab, page, size int) (*WorkshopItemPage, error) {
	q := url.Values{}
	q.Set("tab", strconv.Itoa(tab))
	q.Set("subTab", strconv.Itoa(subTab))
	q.Set("pageNum", strconv.Itoa(page))
	q.Set("pageSize", strconv.Itoa(size))
	raw, _, err := c.request(ctx, c.cookieClient(cookie, c.mallURL), c.mallURL, "GET", c.mallURL+"/mall-up-b/items/items_list?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	return parseWorkshopItems(raw, page, size)
}

// workshopImageMaxBytes 与 mall 文件场景的 8MB 上限一致，超过直接放弃转存。
const workshopImageMaxBytes = 8 << 20

var workshopImageExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

// image 下载B站图片字节，供导入时转存到本地文件库。
// raw 必须先过 workshopImage 的域名白名单；这里再卡 content-type 与大小，
// 避免把任意响应体当成图片写进文件库。
func (c *workshopClient) image(ctx context.Context, raw string) (string, []byte, error) {
	endpoint := workshopImage(raw)
	if endpoint == "" {
		return "", nil, errors.New("不是有效的B站图片地址")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", c.mallURL+"/")
	cl := c.imageHTTP
	if cl == nil {
		cl = newWorkshopImageClient()
	}
	resp, err := cl.Do(req)
	if err != nil {
		return "", nil, errors.New("下载B站图片失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", nil, fmt.Errorf("下载B站图片失败（HTTP %d）", resp.StatusCode)
	}
	mime := strings.ToLower(strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0]))
	ext, ok := workshopImageExt[mime]
	if !ok {
		return "", nil, errors.New("B站图片格式不受支持：" + mime)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, workshopImageMaxBytes+1))
	if err != nil {
		return "", nil, err
	}
	if len(data) == 0 || int64(len(data)) > workshopImageMaxBytes {
		return "", nil, errors.New("B站图片为空或超过大小上限")
	}
	name := "bili"
	if u, err := url.Parse(endpoint); err == nil {
		if base := strings.TrimSuffix(path.Base(u.Path), path.Ext(u.Path)); base != "" && base != "." && base != "/" {
			name = base
		}
	}
	return name + ext, data, nil
}

// mallShopID 用工坊商品列表接口验证 Cookie 并取出店铺ID。
// 粘贴进来的 Cookie 常常只有 SESSDATA，没经过小店的选店流程，拿不到 merchantId。
func (c *workshopClient) mallShopID(ctx context.Context, cookie string) (string, error) {
	page, err := c.items(ctx, cookie, 1, 1, 1, 1)
	if err != nil {
		return "", err
	}
	if page.ShopID == "" {
		return "", errors.New("该 Cookie 下没有可用的B站工坊店铺")
	}
	return page.ShopID, nil
}

// itemDetail 拉取单个工坊商品的完整信息，含全部规格与店主库存。
func (c *workshopClient) itemDetail(ctx context.Context, cookie, itemID string) (*WorkshopItemDetail, error) {
	if !workshopIDPattern.MatchString(itemID) {
		return nil, errors.New("请输入有效的B站商品ID")
	}
	endpoint := fmt.Sprintf("%s/mall-up-search/items/info?itemsId=%s&itemsPreviewId=0", c.mallURL, url.QueryEscape(itemID))
	raw, _, err := c.request(ctx, c.cookieClient(cookie, c.mallURL), c.mallURL, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	return parseWorkshopItemDetail(raw, itemID)
}
