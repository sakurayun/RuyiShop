package service

import (
	"strings"

	"github.com/pointshop/backend/internal/model"
)

// 同一个B站店铺有两套后台：工坊（mall.bilibili.com/mall-up-*）与小店商家后台
// （shop.bilibili.com/mall-merchant-*）。商品目录与订单视图各有一套接口，字段形态
// 差别很大（详见 bili_workshop_up_order.go 顶部）。绑定行记录它来自哪一套，
// 兑换时据此决定先查哪个订单接口。
//
// 两套后台指向同一个店铺，所以同一笔订单通常两边都能查到——来源只是「优先级」，
// 不是硬性约束；首选接口不可用时仍会回退另一套。

const (
	WorkshopSourceWorkshop = model.BiliWorkshopSourceWorkshop
	WorkshopSourceShop     = model.BiliWorkshopSourceShop
)

// 两套后台背后是同一个店铺、同一套商品ID/规格ID（兑换时两套订单接口的结果能匹配同一条
// 绑定，就是靠这一点）。小店来源浏览的是小店商家后台自己的商品列表（items/list，
// 列表项直接带全部规格），需要店铺已用小店商家账号登录。
const workshopShopCatalogNote = "浏览小店商家后台的商品列表（含每个规格的价格、粉丝价、库存与销量）。读不到时，可用该商品的任一订单号反查规格，或手动填写。"

// WorkshopSourceInfo 一个来源的能力描述，前端据此决定展示商品选择器还是手动填写。
type WorkshopSourceInfo struct {
	Source      string `json:"source"`
	Label       string `json:"label"`
	Catalog     bool   `json:"catalog"` // 是否支持浏览商品列表
	CatalogNote string `json:"catalog_note"`
	OrderAPI    string `json:"order_api"`
	Note        string `json:"note"`
}

// WorkshopSources 两套后台的能力清单。
func WorkshopSources() []WorkshopSourceInfo {
	return []WorkshopSourceInfo{
		{
			Source:   WorkshopSourceWorkshop,
			Label:    "工坊",
			Catalog:  true,
			OrderAPI: "mall-up-c/order/list",
			Note:     "可直接浏览商品与规格；订单不返回规格ID，兑换时会用规格文案反查。",
		},
		{
			Source:      WorkshopSourceShop,
			Label:       "小店",
			Catalog:     true,
			CatalogNote: workshopShopCatalogNote,
			OrderAPI:    "mall-merchant-order/merchant/order/list",
			Note:        "订单直接返回规格ID，兑换定位更准。",
		},
	}
}

// normalizeWorkshopSource 未知取值一律落回工坊——它是默认来源，也是存量绑定的取值。
func normalizeWorkshopSource(v string) string {
	if strings.TrimSpace(v) == WorkshopSourceShop {
		return WorkshopSourceShop
	}
	return WorkshopSourceWorkshop
}

func workshopSourceLabel(source string) string {
	if normalizeWorkshopSource(source) == WorkshopSourceShop {
		return "小店"
	}
	return "工坊"
}
