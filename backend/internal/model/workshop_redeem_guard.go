package model

import "time"

// 订单兑换的防刷：用户每次输入B站订单号兑换（全局快捷兑换 / 商品页兑换）都记一条 WorkshopRedeemAttempt；
// 计入的失败累加到 WorkshopRedeemGuard.Failures，连续 WorkshopRedeemMaxFailures 次即禁用该用户的兑换，
// 中途成功一次清零；禁用后只能由超管在「兑换统计」页解除。

// WorkshopRedeemMaxFailures 连续失败多少次禁用兑换。
const WorkshopRedeemMaxFailures = 5

// 兑换入口。admin = 超管的解除 / 禁用操作（同表留痕）。
const (
	WorkshopRedeemEntryGlobal  = "global"
	WorkshopRedeemEntryProduct = "product"
	WorkshopRedeemEntryAdmin   = "admin"
)

// 一次尝试的结果。
const (
	WorkshopRedeemResultSuccess = "success"
	// failed 计入连续失败次数（订单号无效 / 查无此单 / 已被他人兑换 / 不是这个商品的订单）。
	WorkshopRedeemResultFailed = "failed"
	// error 没有成功但不计入：B站接口故障或超时、店铺配置问题、订单已找到但暂不满足兑换条件等。
	WorkshopRedeemResultError = "error"
	// blocked 用户已被禁用，没有查询。
	WorkshopRedeemResultBlocked = "blocked"
	// need_address 实物商品：等用户选好收货地址再提交，不算失败。
	WorkshopRedeemResultNeedAddress = "need_address"
	// 超管操作：reset 解除禁用并清零，block 手动禁用。
	WorkshopRedeemResultReset = "reset"
	WorkshopRedeemResultBlock = "block"
)

// WorkshopRedeemAttempt 一次兑换输入或超管操作。只增不改，供「兑换统计」页审计。
type WorkshopRedeemAttempt struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
	UserID    uint      `gorm:"not null;index" json:"user_id"`
	// ExternalOrderID 用户输入的订单号（原样，最长 64 字符）。
	ExternalOrderID string `gorm:"size:64;not null;default:'';index" json:"external_order_id"`
	Entry           string `gorm:"size:16;not null;index" json:"entry"`
	// ProductID / ProductCode 商品页兑换的商品，或全局兑换命中的商品；未定位到商品时为空。
	ProductID   uint   `gorm:"not null;default:0" json:"product_id"`
	ProductCode string `gorm:"size:80;not null;default:''" json:"product_code"`
	Result      string `gorm:"size:16;not null;index" json:"result"`
	// Counted 这次失败计入了连续失败次数；Failures 为这次之后的连续失败次数。
	Counted  bool   `gorm:"not null;default:false" json:"counted"`
	Failures int    `gorm:"not null;default:0" json:"failures"`
	Message  string `gorm:"size:500;not null;default:''" json:"message"`
	// OrderID 兑换成功后的商城订单。
	OrderID uint `gorm:"not null;default:0" json:"order_id"`
	// ClientID 经 OAuth 调用时的客户端（桌面端），网页为空。
	ClientID   string `gorm:"size:100;not null;default:''" json:"client_id"`
	IP         string `gorm:"size:64;not null;default:''" json:"ip"`
	DurationMs int    `gorm:"not null;default:0" json:"duration_ms"`
	// OperatorID 超管操作的执行人（entry = admin）。
	OperatorID uint `gorm:"not null;default:0" json:"operator_id"`
}

// WorkshopRedeemGuard 用户的连续兑换失败计数与禁用状态。没有失败过的用户没有这一行。
type WorkshopRedeemGuard struct {
	UserID         uint       `gorm:"primaryKey;autoIncrement:false" json:"user_id"`
	Failures       int        `gorm:"not null;default:0" json:"failures"`
	FirstFailureAt *time.Time `json:"first_failure_at,omitempty"`
	LastFailureAt  *time.Time `json:"last_failure_at,omitempty"`
	Blocked        bool       `gorm:"not null;default:false;index" json:"blocked"`
	BlockedAt      *time.Time `json:"blocked_at,omitempty"`
	// ResetBy / ResetAt 超管最近一次解除或禁用的执行人与时间；Note 为其备注。
	ResetBy   uint       `gorm:"not null;default:0" json:"reset_by"`
	ResetAt   *time.Time `json:"reset_at,omitempty"`
	Note      string     `gorm:"size:500;not null;default:''" json:"note"`
	UpdatedAt time.Time  `json:"updated_at"`
}
