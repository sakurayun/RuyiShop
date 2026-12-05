package service

import (
	"errors"
	"net/url"

	qrcode "github.com/skip2/go-qrcode"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// B站购买：商品绑定了B站工坊 / 小店商品时，商品页展示B站购买二维码，买完用B站订单号兑换。
// 商品开了「仅在B站购买」（Product.BiliOnly）时付费规格不能在商城加购 / 下单（mall_pricing.go）；
// 没开时二维码只是多一个购买入口，商城计价不变。

// ErrBiliOnly 这类商品不能在商城加购 / 下单。
var ErrBiliOnly = errors.New("这个商品请到B站购买：在商品页用B站 App 扫码，买完用B站订单号兑换")

// BiliBuyItem 商品绑定的一个B站商品。
type BiliBuyItem struct {
	Source string `json:"source"` // workshop 工坊 | shop 小店
	ItemID string `json:"item_id"`
	Name   string `json:"name"`
	// URL B站购买页（手机 / B站 App 打开），二维码就是它。
	URL string `json:"url"`
}

// BiliBuyURL B站商品购买页：小店商品是会员购通用详情页（isMerchant=1），工坊商品是工坊详情页。
// 2026-10-05 用线上绑定的商品在手机浏览器里验证过，两种都能打开并显示「立即购买」。
func BiliBuyURL(source, itemID string) string {
	id := url.QueryEscape(itemID)
	if normalizeWorkshopSource(source) == WorkshopSourceShop {
		return "https://mall.bilibili.com/neul-next/detailuniversal/detail.html?page=detailuniversal_detail&noTitleBar=1&isMerchant=1&itemsId=" + id
	}
	return "https://mall.bilibili.com/neul-next/index.html?page=mall-up_itemDetail&noTitleBar=1&itemsId=" + id
}

// ProductBiliBuyItems 商品绑定的B站商品（同一个B站商品只列一次，按绑定先后）。
// 依据已保存绑定展示，不受B站商品未在售或本地规格隐藏 / 售罄影响；实际能否购买由B站页面决定。
func ProductBiliBuyItems(db *gorm.DB, productID uint) ([]BiliBuyItem, error) {
	var rows []model.BiliWorkshopBinding
	if err := db.Where("product_id = ? AND item_id <> ''", productID).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	return biliBuyFromBindings(rows), nil
}

// biliBuyFromBindings 一个商品的绑定 → B站购买链接（同一个B站商品的多个规格只算一次）。
func biliBuyFromBindings(rows []model.BiliWorkshopBinding) []BiliBuyItem {
	out := []BiliBuyItem{}
	seen := map[string]bool{}
	for _, b := range rows {
		src := normalizeWorkshopSource(b.Source)
		if key := src + ":" + b.ItemID; !seen[key] {
			seen[key] = true
			out = append(out, BiliBuyItem{Source: src, ItemID: b.ItemID, Name: b.ItemName, URL: BiliBuyURL(src, b.ItemID)})
		}
	}
	return out
}

// BiliBuyQR 商品页的B站购买二维码（PNG）。itemID 空 = 第一个绑定的B站商品；没有绑定时 ErrProductNotFound。
func (s *ProductService) BiliBuyQR(merchantCode, productCode, itemID string) ([]byte, error) {
	prod, err := s.ResolvePublic(merchantCode, productCode)
	if err != nil {
		return nil, err
	}
	if prod.Status != model.ProductStatusListed {
		return nil, ErrProductNotFound
	}
	items, err := ProductBiliBuyItems(s.db, prod.ID)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if itemID == "" || it.ItemID == itemID {
			return qrcode.Encode(it.URL, qrcode.Medium, 360)
		}
	}
	return nil, ErrProductNotFound
}
