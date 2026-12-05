package model

import "time"

// PR-2：商品内容区表。设计参见 §2.2.4 / §2.2.11~§2.2.15 + §11.4 / §11.6。

const (
	MediaKindCover   = "cover"
	MediaKindGallery = "gallery"
	MediaKindVideo   = "video"
)

const (
	DeliveryRoleMerchant = "merchant"
	DeliveryRoleAnchor   = "anchor"
	DeliveryRoleOps      = "ops"
)

const (
	ReviewStatusPublished = "published"
	ReviewStatusPending   = "pending"
	ReviewStatusHidden    = "hidden"
)

// MediaScope 媒体作用域：商品级 / SKU 级 / 加价选项级 / 规格选项级
const (
	MediaScopeProduct     = "product"
	MediaScopeSku         = "sku"
	MediaScopeAddonOption = "addon_option"
	MediaScopeSpecOption  = "spec_option"
)

// ProductMedia 商品媒体（封面/轮播/视频）。
// kind=cover 通常一条；gallery/video 不限。
//
// Scope 用于区分媒体的归属层级：
//   - product (默认): 商品级，所有 SKU/加价选项未触发替换时展示
//   - sku: 关联到具体 SKU（SkuID 非空），用户选中该 SKU 时替换
//   - addon_option: 关联到加价选项（AddonOptionID 非空），且 option.replaces_media=true 时替换
//   - spec_option: 关联到规格选项（SpecOptionID 非空），用于移动端按"颜色/尺寸"等轴选项渲染卡片封面 / 轮播
type ProductMedia struct {
	Base
	ProductID     uint   `gorm:"not null;index" json:"product_id"`
	Kind          string `gorm:"size:16;not null;index" json:"kind"`
	URL           string `gorm:"size:500;not null" json:"url"`
	SortOrder     int    `gorm:"default:0" json:"sort_order"`
	Scope         string `gorm:"size:16;not null;default:product;index" json:"scope"`
	SkuID         *uint  `gorm:"index" json:"sku_id,omitempty"`
	AddonOptionID *uint  `gorm:"index" json:"addon_option_id,omitempty"`
	SpecOptionID  *uint  `gorm:"index" json:"spec_option_id,omitempty"`
}

// ProductAttribute 参数表行（与规格轴互不相干，仅说明性）。
type ProductAttribute struct {
	Base
	ProductID uint   `gorm:"not null;index" json:"product_id"`
	Name      string `gorm:"size:120;not null" json:"name"`
	Value     string `gorm:"size:400" json:"value"`
	Group     string `gorm:"size:60;index" json:"group"`
	SortOrder int    `gorm:"default:0" json:"sort_order"`
}

// ProductDeliveryStep 交付流程节点（仅展示，不参与状态机）。
type ProductDeliveryStep struct {
	Base
	ProductID     uint   `gorm:"not null;uniqueIndex:uk_step_product_no,priority:1;index" json:"product_id"`
	StepNo        int    `gorm:"not null;uniqueIndex:uk_step_product_no,priority:2" json:"step_no"`
	Title         string `gorm:"size:120;not null" json:"title"`
	Description   string `gorm:"type:text" json:"description"`
	ExpectedHours *int   `json:"expected_hours,omitempty"`
	OwnerRole     string `gorm:"size:20" json:"owner_role"`
}

// 附件 scope：
//   - attachment：传统商品附件（沿用 mall-attachment scene，受 mime/ext 白名单约束）
//   - virtual_gift：虚拟礼物素材（mall-virtual-gift scene，不限格式；下载走打包+水印+加密通道）
const (
	AttachmentScopeAttachment  = "attachment"
	AttachmentScopeVirtualGift = "virtual_gift"
)

// ProductAttachment 附件下载。
//
//   - sku_id 非空 = SKU 专属；空 = 商品共享
//   - requires_purchase=true：需要登录且为 completed 订单的买家
//   - scope=virtual_gift：通过 giftbox 走异步打包 + 水印 + 一次性密钥加密 ZIP
//
// 实际下载走 mall_attachment.go handler 做"购买校验 + 302"。
type ProductAttachment struct {
	Base
	ProductID        uint   `gorm:"not null;index" json:"product_id"`
	SkuID            *uint  `gorm:"index" json:"sku_id,omitempty"`
	Name             string `gorm:"size:200;not null" json:"name"`
	URL              string `gorm:"size:500;not null" json:"url"`
	SizeBytes        int64  `gorm:"default:0" json:"size_bytes"`
	ContentType      string `gorm:"size:120" json:"content_type"`
	RequiresPurchase bool   `gorm:"not null;default:true" json:"requires_purchase"`
	SortOrder        int    `gorm:"default:0" json:"sort_order"`
	Scope            string `gorm:"size:16;not null;default:attachment;index" json:"scope"`
	// RelativePath 是上传时的目录树相对路径（不含文件名，结尾无 /）。
	// 空 = 根目录；写入加密 ZIP 时会拼成 "{relative_path}/{name}"。
	RelativePath string `gorm:"size:512;index" json:"relative_path"`
}

// AttachmentDownloadLog 附件下载审计（§11.6）。
type AttachmentDownloadLog struct {
	Base
	AttachmentID uint   `gorm:"not null;index" json:"attachment_id"`
	UserID       uint   `gorm:"not null;index" json:"user_id"`
	IP           string `gorm:"size:64" json:"ip"`
	UserAgent    string `gorm:"size:500" json:"user_agent"`
}

// ProductQA 商家/主播问答。
//
//	answered = answered_by_user_id != 0
//	is_public=false 表示商家草拟尚未发布
type ProductQA struct {
	Base
	ProductID        uint       `gorm:"not null;index" json:"product_id"`
	QuestionByUserID uint       `gorm:"not null;index" json:"question_by_user_id"`
	QuestionText     string     `gorm:"type:text;not null" json:"question_text"`
	QuestionAt       time.Time  `gorm:"not null" json:"question_at"`
	AnswerByUserID   uint       `gorm:"index" json:"answer_by_user_id,omitempty"`
	AnswerText       string     `gorm:"type:text" json:"answer_text,omitempty"`
	AnswerAt         *time.Time `json:"answer_at,omitempty"`
	IsPublic         bool       `gorm:"not null;default:true" json:"is_public"`
	SortOrder        int        `gorm:"default:0" json:"sort_order"`
}

// ProductReview 评价（§11.4）。
type ProductReview struct {
	Base
	ProductID      uint       `gorm:"not null;index" json:"product_id"`
	SkuID          *uint      `gorm:"index" json:"sku_id,omitempty"`
	OrderID        *uint      `gorm:"index" json:"order_id,omitempty"`
	ReviewerUserID uint       `gorm:"not null;index" json:"reviewer_user_id"`
	Rating         int        `gorm:"not null" json:"rating"`
	Content        string     `gorm:"type:text;not null" json:"content"`
	Media          string     `gorm:"type:jsonb;default:'[]'" json:"media"`
	ReplyByUserID  uint       `gorm:"index" json:"reply_by_user_id,omitempty"`
	ReplyText      string     `gorm:"type:text" json:"reply_text,omitempty"`
	ReplyAt        *time.Time `json:"reply_at,omitempty"`
	IsAnonymous    bool       `gorm:"default:false" json:"is_anonymous"`
	ReviewStatus   string     `gorm:"size:16;not null;default:published;index" json:"review_status"`
	DeletedAt      *time.Time `gorm:"index" json:"deleted_at,omitempty"`
}
