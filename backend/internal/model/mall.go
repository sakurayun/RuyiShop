package model

import "time"

// 商城目录建模。设计文档：docs/plans/2026-04-21-mall-catalog.md §2 + §11。
//
// 命名约定：
//   - 表名走 GORM 复数 snake_case：merchants / merchant_members / products / spec_axes / spec_options / skus / sku_options / sku_prices
//   - JSONB 字段一律 string + `gorm:"type:jsonb"`，由 service/handler 按需 JSON 编解码
//   - 金额一律 numeric(18,2) 字符串，service 用 shopspring/decimal 运算

// === 商家成员角色 ===
const (
	MerchantRoleOwner = "owner"
	MerchantRoleAdmin = "admin"
	MerchantRoleStaff = "staff"
)

// === 商品状态 ===
const (
	ProductStatusDraft    = "draft"
	ProductStatusListed   = "listed"
	ProductStatusDelisted = "delisted"
	// ProductStatusPendingReview 已提交上架审核、等待超管处理（见 ProductListingReview）。前台按「未上架」处理。
	ProductStatusPendingReview = "pending_review"
)

// === 商品类型：虚拟（自动完成）/ 实体（需要发货） ===
const (
	ProductTypeVirtual  = "virtual"
	ProductTypePhysical = "physical"
)

// === SKU 状态 ===
const (
	SkuStatusActive  = "active"
	SkuStatusSoldOut = "sold_out"
	SkuStatusHidden  = "hidden"
)

// PublicSKUStatuses 前台可展示的 SKU 状态（上架 + 售罄）。hidden 不得出现在公开聚合里。
func PublicSKUStatuses() []string {
	return []string{SkuStatusActive, SkuStatusSoldOut}
}

// IsPublicSKUStatus 是否允许出现在买家侧商品详情 / 列表计价中。
func IsPublicSKUStatus(status string) bool {
	return status == SkuStatusActive || status == SkuStatusSoldOut
}

// Merchant 商家。
type Merchant struct {
	Base
	Code        string `gorm:"size:60;uniqueIndex;not null" json:"code"`
	Name        string `gorm:"size:120;not null" json:"name"`
	LogoURL     string `gorm:"size:500" json:"logo_url"`
	Description string `gorm:"type:text" json:"description"`
	ContactInfo string `gorm:"type:jsonb;default:'{}'" json:"contact_info"` // 电话/邮箱/IM 等杂项 JSON
	IsEnabled   bool   `gorm:"not null;default:true" json:"is_enabled"`
	// IsHidden 前台隐藏：与 IsEnabled 正交。店铺照常营业（成员仍是合作创作者，订单 / 兑换 / 授权不受影响），
	// 只是店铺和它的商品不出现在店铺列表、商城大厅、搜索、分类和店铺筛选里；店铺页和商品页有链接仍能打开。
	IsHidden  bool `gorm:"not null;default:false" json:"is_hidden"`
	SortOrder int  `gorm:"default:0" json:"sort_order"`
}

// MerchantMember 商家成员。与 RBAC 正交：RBAC 决定能不能进商品管理页，本表决定能管哪个商家。
type MerchantMember struct {
	Base
	MerchantID  uint   `gorm:"not null;uniqueIndex:uk_merchant_user,priority:1;index" json:"merchant_id"`
	UserID      uint   `gorm:"not null;uniqueIndex:uk_merchant_user,priority:2;index" json:"user_id"`
	Role        string `gorm:"size:16;not null;default:staff" json:"role"` // owner/admin/staff
	Permissions string `gorm:"type:jsonb;default:'[]'" json:"permissions"` // §13 预留：覆盖角色默认集合
}

// ProductCategory 商品分类。无限层级，邻接表（parent_id）存树。
//   - Code 用作稳定标识（前端 URL/筛选键），不可变更建议
//   - Name 显示用，可改
//   - IsEnabled = false 时前台不展示，但仍可在后台管理
//   - SuperOnly = true 时只有超管能把商品放进这个分类（只管它自己，不连带子分类）；
//     已经在里面的商品不受影响，店铺编辑商品时不改分类也照常保存
type ProductCategory struct {
	Base
	ParentID  *uint  `gorm:"index" json:"parent_id"` // null = 顶级
	Code      string `gorm:"size:60;uniqueIndex;not null" json:"code"`
	Name      string `gorm:"size:120;not null" json:"name"`
	IconURL   string `gorm:"size:500" json:"icon_url"`
	SortOrder int    `gorm:"default:0;index" json:"sort_order"`
	IsEnabled bool   `gorm:"not null;default:true" json:"is_enabled"`
	SuperOnly bool   `gorm:"not null;default:false" json:"super_only"`
}

// Product SPU。软删除不做；下架走 status=delisted。
type Product struct {
	Base
	MerchantID  uint   `gorm:"not null;uniqueIndex:uk_product_merchant_code,priority:1;index" json:"merchant_id"`
	Code        string `gorm:"size:80;not null;uniqueIndex:uk_product_merchant_code,priority:2" json:"code"`
	Name        string `gorm:"size:200;not null" json:"name"`
	Subtitle    string `gorm:"size:300" json:"subtitle"`
	CategoryID  *uint  `gorm:"index" json:"category_id"`                                    // 可空：未分类
	ProductType string `gorm:"size:16;not null;default:physical;index" json:"product_type"` // virtual / physical
	CoverURL    string `gorm:"size:500" json:"cover_url"`
	// CoverWidth / CoverHeight 由后端在写 CoverURL 时从 files 表回填，
	// 用于前端按 aspect-ratio 预留占位空间，避免封面加载触发的列高跳变。
	CoverWidth   int    `gorm:"not null;default:0" json:"cover_width"`
	CoverHeight  int    `gorm:"not null;default:0" json:"cover_height"`
	Brief        string `gorm:"size:500" json:"brief"`
	DetailMD     string `gorm:"type:text" json:"detail_md"`
	DeliveryNote string `gorm:"type:text" json:"delivery_note"`
	Status       string `gorm:"size:20;not null;default:draft;index" json:"status"`
	// IsHidden 上架但不展示：与 Status 正交。为 true 时商品不出现在列表/搜索/分类里，
	// 但仍然是 listed 状态 —— 拿到链接能打开，也能正常下单和走工坊兑换这类专用渠道。
	// 做成独立布尔而不是新增一个 status 取值，是为了不用去改全库所有 status='listed' 的判断，
	// 漏改任何一处都会让隐藏商品直接买不了。
	IsHidden        bool   `gorm:"not null;default:false;index" json:"is_hidden"`
	SortOrder       int    `gorm:"default:0" json:"sort_order"`
	CreatedByUserID uint   `gorm:"index" json:"created_by_user_id"`
	SpecSnapshot    string `gorm:"type:jsonb;default:'{}'" json:"spec_snapshot"` // §11.1 当前生产版本
	// OAuthMaxDevices 应用程序商品的授权设备上限。0 表示不限制。仅应用程序分类使用。
	// 必须显式指定列名：GORM 默认会映射成 o_auth_max_devices，而迁移与更新都用 oauth_max_devices，
	// 两列并存时读写会错位（曾导致上限读成 0 = 不限）。旧列 o_auth_max_devices 已废弃。
	OAuthMaxDevices int `gorm:"column:oauth_max_devices;not null;default:2" json:"oauth_max_devices"`
	// GrantToAllRegistered 开启后向所有注册用户自动发放 order_id=0 许可证；关闭不收回已发。
	GrantToAllRegistered bool `gorm:"not null;default:false" json:"grant_to_all_registered"`
	// PerUserLimit 每个用户最多能买的件数（同一商品所有规格合计；赠送不算），0 = 不限。
	PerUserLimit int `gorm:"not null;default:0" json:"per_user_limit"`
	// BiliOnly 仅在B站购买：商品绑定了B站工坊 / 小店商品时，付费规格不能在商城加购 / 下单，
	// 商品页只给B站购买二维码，买完用B站订单号兑换；0 元规格仍可免费领取。没有绑定时不生效。
	BiliOnly bool `gorm:"not null;default:false" json:"bili_only"`
	// WorkshopRedeemStartAt 工坊 / 小店订单的兑换开放时间；空值表示立即开放。
	WorkshopRedeemStartAt *time.Time `json:"workshop_redeem_start_at"`
}

// SpecAxis 规格轴。商品内 (product_id, code) 唯一。
type SpecAxis struct {
	Base
	ProductID uint   `gorm:"not null;uniqueIndex:uk_axis_product_code,priority:1;index" json:"product_id"`
	Code      string `gorm:"size:60;not null;uniqueIndex:uk_axis_product_code,priority:2" json:"code"`
	Name      string `gorm:"size:120;not null" json:"name"`
	// Description 规格轴的中长文说明（向用户展示）。可为空。
	Description string `gorm:"type:text" json:"description"`
	SortOrder   int    `gorm:"default:0" json:"sort_order"`
	IsRequired  bool   `gorm:"not null;default:true" json:"is_required"`
	IsEnabled   bool   `gorm:"not null;default:true" json:"is_enabled"` // §11.1：禁用替代删除
	// DisplayMode 控制此规格轴在前端的呈现：
	//   text(默认卡片) / color(无边框圆形色块) / duration(Deck 插件或应用程序许可证有效期)
	DisplayMode string `gorm:"size:16;not null;default:text" json:"display_mode"`
}

const (
	SpecDisplayText     = "text"
	SpecDisplayColor    = "color"
	SpecDisplayDuration = "duration"
)

// SpecOption 规格值。轴内 code 唯一。
type SpecOption struct {
	Base
	AxisID uint   `gorm:"not null;uniqueIndex:uk_option_axis_code,priority:1;index" json:"axis_id"`
	Code   string `gorm:"size:60;not null;uniqueIndex:uk_option_axis_code,priority:2" json:"code"`
	Label  string `gorm:"size:120;not null" json:"label"`
	// Description 规格值的简短说明（如"适合干性肌肤""18cm 短款"），向用户展示。可为空。
	Description string `gorm:"type:text" json:"description"`
	SwatchURL   string `gorm:"size:500" json:"swatch_url"`
	// ColorHex 当所属轴 DisplayMode='color' 时使用，形如 #RRGGBB / #RRGGBBAA
	ColorHex  string `gorm:"size:9" json:"color_hex"`
	SortOrder int    `gorm:"default:0" json:"sort_order"`
	IsEnabled bool   `gorm:"not null;default:true" json:"is_enabled"`
	// 仅 DisplayMode=duration 时有意义：永久有效，或天/时/分/秒叠加。
	ValidityPermanent bool `gorm:"not null;default:false" json:"validity_permanent"`
	ValidityDays      int  `gorm:"not null;default:0" json:"validity_days"`
	ValidityHours     int  `gorm:"not null;default:0" json:"validity_hours"`
	ValidityMinutes   int  `gorm:"not null;default:0" json:"validity_minutes"`
	ValiditySeconds   int  `gorm:"not null;default:0" json:"validity_seconds"`
}

// Sku 最小售卖单元。
//
//   - combo_hash：业务层计算的"已选 (axis_id, option_id) 集合"哈希；
//     与 product_id 复合唯一索引（迁移 SQL 建），防同商品出现重复规格组合
//   - stock_total / stock_reserved / stock_version：§11.2 两阶段库存
type Sku struct {
	Base
	ProductID     uint   `gorm:"not null;index" json:"product_id"`
	Code          string `gorm:"size:80;not null;uniqueIndex" json:"code"`
	ComboHash     string `gorm:"size:64;not null;index" json:"combo_hash"`
	Status        string `gorm:"size:16;not null;default:hidden" json:"status"`
	StockTotal    int    `gorm:"not null;default:0" json:"stock_total"`
	StockReserved int    `gorm:"not null;default:0" json:"stock_reserved"`
	StockVersion  int    `gorm:"not null;default:0" json:"stock_version"`
	SafetyStock   int    `gorm:"default:0" json:"safety_stock"`
	WeightGram    int    `gorm:"default:0" json:"weight_gram"`
	// Memo 仓管 / 运营自由备注，纯文本，不作为业务条件。
	Memo string `gorm:"type:text" json:"memo"`
	// CoverURL SKU 自定义封面（用户选中此 SKU 时优先替换商品封面/轮播首图）
	CoverURL  string `gorm:"size:500" json:"cover_url"`
	ExtraMeta string `gorm:"type:jsonb;default:'{}'" json:"extra_meta"`
	// 线下交易：需商家按 SKU 显式开启。绑定币种必须是该 SKU 一条启用价。
	// OfflinePhraseID 为空表示使用店铺默认短语。
	OfflineEnabled    bool  `gorm:"not null;default:false" json:"offline_enabled"`
	OfflineCurrencyID *uint `json:"offline_currency_id,omitempty"`
	OfflinePhraseID   *uint `json:"offline_phrase_id,omitempty"`
}

// Available 计算可售余量（不落表，避免三列不一致）。
func (s *Sku) Available() int { return s.StockTotal - s.StockReserved }

// SkuOption SKU↔规格选项关联。
//
//	(sku_id, axis_id) 唯一；option_id 可为 null（仅当该 axis is_required=false）。
type SkuOption struct {
	Base
	SkuID    uint  `gorm:"not null;uniqueIndex:uk_skuopt_sku_axis,priority:1;index" json:"sku_id"`
	AxisID   uint  `gorm:"not null;uniqueIndex:uk_skuopt_sku_axis,priority:2" json:"axis_id"`
	OptionID *uint `json:"option_id"` // null = 该轴不参与本 SKU
}

// SkuPrice SKU 在某币种下的挂价。(sku_id, currency_id) 唯一（迁移 SQL 建）。
type SkuPrice struct {
	Base
	SkuID          uint            `gorm:"not null;index" json:"sku_id"`
	CurrencyID     uint            `gorm:"not null;index" json:"currency_id"`
	Price          string          `gorm:"type:numeric(18,2);not null" json:"price"`
	CompareAtPrice NullableNumeric `gorm:"type:numeric(18,2)" json:"compare_at_price"`
	IsEnabled      bool            `gorm:"not null;default:true" json:"is_enabled"`
}
