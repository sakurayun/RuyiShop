package model

import "time"

// 应用程序商品的累计授权期限。
//
// 设计要点：期限不是增量累加出来的，而是对一张追加式流水表做纯函数 fold 后的物化结果。
// 幂等性由 (user_id, product_id, ref_type, ref_id) 唯一索引保证，写入一律
// ON CONFLICT DO NOTHING —— 绝不 DO UPDATE，那是期限无限膨胀的唯一入口。
//
// 这样即使发放函数被重复调用（BuyerBundle 每次打开订单详情都会调），
// 也只会产生一行流水；而且重算是 fold 不是自增，重复执行得到同一个值。
// 两层独立防护，不依赖调用点自觉。

// 入账来源。RefID 与来源配对唯一：订单用 order.Code，与 currency_ledgers 口径一致。
const (
	AppGrantRefOrder    = "order"     // 一笔已支付订单
	AppGrantRefGrantAll = "grant_all" // 面向全体注册用户的永久发放
	AppGrantRefManual   = "manual"    // 管理员补偿
	AppGrantRefLegacy   = "legacy"    // 没有 order_items 的历史订单，按永久处理
)

// ProductAppEntitlement 用户对某一应用程序商品的累计授权期限。
//
// 它是 ProductAppEntitlementGrant 的物化视图：任何写入都必须走整表重算，
// 绝不允许 expires_at += N 这种增量写法。缺行不代表无权益 —— 读路径会就地重放历史订单补上。
type ProductAppEntitlement struct {
	Base
	UserID    uint `gorm:"not null;index" json:"user_id"`
	ProductID uint `gorm:"not null;index" json:"product_id"`
	// Permanent=true → ExpiresAt 必须为 nil。
	// Permanent=false 且 ExpiresAt=nil → 「已购但无有效期」＝已过期，不是永久。
	// 这与下单快照里「空＝没设时长＝永久」的含义相反，判定一律走 AppEntitlementActive。
	Permanent bool       `gorm:"not null;default:false" json:"permanent"`
	StartsAt  *time.Time `json:"starts_at,omitempty"`
	ExpiresAt *time.Time `gorm:"index" json:"expires_at,omitempty"`
	// TotalSeconds 累计授予的秒数，仅供展示与对账；有效期以 ExpiresAt 为准。
	TotalSeconds int64     `gorm:"not null;default:0" json:"total_seconds"`
	GrantCount   int       `gorm:"not null;default:0" json:"grant_count"`
	RecomputedAt time.Time `json:"recomputed_at"`
}

// ProductAppEntitlementGrant 一笔授权时长入账。叠加的幂等基石。
type ProductAppEntitlementGrant struct {
	Base
	UserID    uint   `gorm:"not null;index" json:"user_id"`
	ProductID uint   `gorm:"not null;index" json:"product_id"`
	RefType   string `gorm:"size:16;not null" json:"ref_type"`
	RefID     string `gorm:"size:64;not null" json:"ref_id"`
	// OrderID 反范式，便于关单时按订单批量吊销。
	OrderID   uint  `gorm:"index" json:"order_id,omitempty"`
	Permanent bool  `gorm:"not null;default:false" json:"permanent"`
	Seconds   int64 `gorm:"not null;default:0" json:"seconds"`
	// EffectiveAt 入账基准时刻 = SpecLicenseStart(order.PaidAt, order.PlacedAt)。
	// 一旦落库就不再改：订单关闭后重开、礼物批量单重建订单项，都不得改写它，
	// 否则 close→reopen 会白送或克扣时间。
	EffectiveAt time.Time  `gorm:"not null;index" json:"effective_at"`
	RevokedAt   *time.Time `gorm:"index" json:"revoked_at,omitempty"`
	Note        string     `gorm:"size:255;not null;default:''" json:"note,omitempty"`
	OperatorID  uint       `json:"operator_id,omitempty"`
	// SuspendedAt 管理员在后台「授权发放」里撤销了这笔订单授权（可恢复）。
	// 与 RevokedAt 互相独立：RevokedAt 跟着订单关闭 / 重开自动变化（买家每次打开订单详情还会补发），
	// SuspendedAt 只由管理员撤销 / 恢复改动，订单重开、补发都不会清掉它。生效的入账 = 两者都为空。
	SuspendedAt *time.Time `gorm:"index" json:"suspended_at,omitempty"`
	SuspendedBy uint       `gorm:"not null;default:0" json:"suspended_by,omitempty"`
	SuspendNote string     `gorm:"size:255;not null;default:''" json:"suspend_note,omitempty"`
}

// AppEntitlementActive 累计授权是否仍有效。
//
// 与 SpecLicenseActive 的区别：非永久且 expiresAt 为 nil → 已过期，不是永久。
// 累计期限里「空」的含义和下单快照相反 —— 快照的空是「没设时长」，
// 累计的空是「所有来源都是零时长脏数据」，必须判死（与 PluginLicenseSnapshotActive 一致）。
func AppEntitlementActive(permanent bool, expiresAt *time.Time, now time.Time) bool {
	if permanent {
		return true
	}
	if expiresAt == nil {
		return false
	}
	return expiresAt.After(now)
}
