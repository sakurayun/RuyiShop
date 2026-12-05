package model

import "time"

// BiliWorkshopAccount 一个已登录的B站店铺。凭据仅供服务端调用。
//
// 账号仍归属商家（MerchantID），但一个商家可以挂多个B站店铺，
// 且一个商品可以绑定到**其它商家**名下的店铺——这是「多个商家代售同一商品」的基础。
// 归属只用于「谁能浏览这个账号的商品目录」，不再约束「哪个商品能用它兑换」。
type BiliWorkshopAccount struct {
	Base
	MerchantID uint   `gorm:"not null;uniqueIndex:uk_workshop_account_shop,priority:1;index" json:"merchant_id"`
	ShopID     string `gorm:"size:25;not null;uniqueIndex:uk_workshop_account_shop,priority:2" json:"shop_id"`
	BiliUID    string `gorm:"size:25" json:"bili_uid"`
	ShopName   string `gorm:"size:200" json:"shop_name"`
	// Label 超管给的备注名，用于在跨商家绑定时区分店铺。
	Label     string `gorm:"size:200" json:"label"`
	IsEnabled bool   `gorm:"not null;default:true;index" json:"is_enabled"`
	Cookie    string `gorm:"type:text" json:"-"`
	// 同一个店铺在两套后台里的编号不同：小店商家后台叫 merchantId（user/info 的 merchants），
	// 工坊叫 shopId（mall-up-b 商品列表的 data.shop.shopId）。ShopID 是登记时用的那个，这两列记下
	// 两边各自的编号：重新登录时据此认出是同一家店（不另建账号、绑定不失效），小店会话失效时据此重新选店。
	ShopMerchantID string `gorm:"size:25;not null;default:''" json:"shop_merchant_id"`
	MallShopID     string `gorm:"size:25;not null;default:''" json:"mall_shop_id"`
	// 最近一次体检：两套后台的接口是否可用（登录过期时提前看到，而不是等买家兑换失败）。
	CheckedAt  *time.Time `json:"checked_at,omitempty"`
	WorkshopOK bool       `gorm:"not null;default:false" json:"workshop_ok"`
	ShopOK     bool       `gorm:"not null;default:false" json:"shop_ok"`
	CheckNote  string     `gorm:"size:500;not null;default:''" json:"check_note"`
}

// BiliWorkshopQR 新扫码不覆盖当前账号，选择商家成功后才切换。
type BiliWorkshopQR struct {
	Base
	MerchantID uint      `gorm:"not null;uniqueIndex:uk_workshop_qr_user,priority:1" json:"-"`
	UserID     uint      `gorm:"not null;uniqueIndex:uk_workshop_qr_user,priority:2" json:"-"`
	Key        string    `gorm:"size:128" json:"-"`
	Cookie     string    `gorm:"type:text" json:"-"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// 绑定来源：同一个B站店铺有工坊与小店两套后台，商品目录与订单视图各有一套接口。
// 记录来源是为了在兑换时知道该先查哪个订单接口——两边的订单字段形态差别很大。
const (
	BiliWorkshopSourceWorkshop = "workshop" // 工坊 / UP主后台（mall.bilibili.com/mall-up-*）
	BiliWorkshopSourceShop     = "shop"     // 小店商家后台（shop.bilibili.com/mall-merchant-*）
)

// BiliWorkshopBinding 商城SKU ↔ 某个B站店铺里的一个外部规格。
//
// 多对一：一个商城SKU可以绑定**多个店铺**（多个商家代售同一商品），同一店铺内也可以绑多个外部规格
// （如小店的首发优惠款和常规款都对应商城的「月卡」）。反过来不行——唯一索引 uk_workshop_external
// 保证一个外部规格只对应一个商城SKU，兑换时才不会有歧义。它刻意不含 Source：同一个店铺下，
// 一个外部规格就是一件实物，无论从哪套后台浏览到它。
type BiliWorkshopBinding struct {
	Base
	// AccountID 供货的B站店铺账号。兑换时逐个账号查单，命中后按它过滤绑定。
	AccountID uint `gorm:"not null;index" json:"account_id"`
	// MerchantID / ShopID 是账号的反范式副本，仅供唯一索引与展示，不再用于归属判断。
	MerchantID uint   `gorm:"not null;uniqueIndex:uk_workshop_external,priority:1;index" json:"merchant_id"`
	ShopID     string `gorm:"size:25;not null;uniqueIndex:uk_workshop_external,priority:2" json:"shop_id"`
	ProductID  uint   `gorm:"not null;index" json:"product_id"`
	// SkuID 不单独建索引：(sku_id, account_id) 的普通联合索引在 database.go 里建。
	SkuID         uint   `gorm:"not null" json:"sku_id"`
	ItemID        string `gorm:"size:25;not null;uniqueIndex:uk_workshop_external,priority:3" json:"item_id"`
	ExternalSkuID string `gorm:"size:25;not null;uniqueIndex:uk_workshop_external,priority:4" json:"external_sku_id"`
	Label         string `gorm:"size:200" json:"label"`
	Source        string `gorm:"size:16;not null;default:workshop;index" json:"source"`
	// 绑定时从B站商品目录记下的展示信息（商品名、规格名、图、价格「分」），后台据此直观展示，
	// 不必每次都去B站查；旧绑定为空，前端回落到编号。
	ItemName  string `gorm:"size:200;not null;default:''" json:"item_name"`
	SpecLabel string `gorm:"size:200;not null;default:''" json:"spec_label"`
	Image     string `gorm:"size:500;not null;default:''" json:"image"`
	Price     int64  `gorm:"not null;default:0" json:"price"`
}

// BiliWorkshopRedemption 唯一订单号与商城订单同事务提交，失败不占用兑换机会。
type BiliWorkshopRedemption struct {
	Base
	ExternalOrderID string `gorm:"size:25;not null;uniqueIndex" json:"external_order_id"`
	MerchantID      uint   `gorm:"not null;index" json:"merchant_id"`
	BuyerUserID     uint   `gorm:"not null;index" json:"buyer_user_id"`
	ProductID       uint   `gorm:"not null" json:"product_id"`
	OrderID         uint   `gorm:"not null;uniqueIndex" json:"order_id"`
	// AccountID 本次兑换实际命中的B站店铺账号——逐店查单后记录来源。
	AccountID     uint   `gorm:"not null;index" json:"account_id"`
	ShopID        string `gorm:"size:25;not null" json:"shop_id"`
	ItemID        string `gorm:"size:25;not null" json:"item_id"`
	ExternalSkuID string `gorm:"size:25;not null" json:"external_sku_id"`
	// ExternalLabel 兑换的B站商品与规格（「商品名 · 规格」），取自命中的绑定，兑换记录直接展示。
	ExternalLabel string `gorm:"size:400;not null;default:''" json:"external_label"`
	Qty           int    `gorm:"not null" json:"qty"`
	// Source 本次兑换实际命中的订单接口来源，便于回溯是哪套后台给出的数据。
	Source string `gorm:"size:16;not null;default:workshop" json:"source"`
	// PurchasedAt B站实际付款时间；旧数据或上游未提供时为空，不以兑换时间代替。
	PurchasedAt *time.Time `json:"purchased_at,omitempty"`
	// RefundedAt 来自B站资金进度的实际退款完成时间，绝不以商城巡检/撤销时间代替。
	RefundedAt *time.Time `json:"refunded_at,omitempty"`
	// ExternalRefundID 最近一次核查的B站售后单号，便于追溯资金完成时间的来源。
	ExternalRefundID string `gorm:"size:25;not null;default:''" json:"external_refund_id,omitempty"`
	// B站买家：兑换时从工坊订单接口取 mid / 昵称（旧记录由退款巡检补齐），头像另查用户名片。
	// BuyerInfoAt 为最近一次查头像的时间，查不到时据此限频。
	BuyerMid    string     `gorm:"size:20;not null;default:'';index" json:"buyer_mid"`
	BuyerName   string     `gorm:"size:100;not null;default:''" json:"buyer_name"`
	BuyerFace   string     `gorm:"size:500;not null;default:''" json:"buyer_face"`
	BuyerInfoAt *time.Time `json:"buyer_info_at,omitempty"`
	// RefundCheckedAt 退款巡检最近一次查过这张B站订单的时间（见 service/bili_workshop_refund_watch.go）。
	RefundCheckedAt *time.Time `gorm:"index" json:"refund_checked_at,omitempty"`
	// RevokedAt 发现B站订单已退款、自动关闭商城订单并撤销授权的时间；为空表示仍有效。
	RevokedAt    *time.Time `gorm:"index" json:"revoked_at,omitempty"`
	RevokeReason string     `gorm:"size:200;not null;default:''" json:"revoke_reason,omitempty"`
}
