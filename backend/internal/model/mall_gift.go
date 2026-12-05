package model

import "time"

// OrderSourceGift 店铺 / 超管把单个商品直接赠送给某个用户（ProductGift）生成的订单，写入 Order.Source。
const OrderSourceGift = "gift"

// ProductGift 一次商品赠送。每次赠送生成一笔零元订单（OrderID，Source=gift），收件人在「我的订单」里看到它，
// 并像买到的一样使用（应用授权 / 插件许可按赠送时长生效）。
// Permanent=false 时 ExpiresAt = 赠送时间 + DurationSeconds，到期由后台巡检按撤销处理（ExpiredAt）。
// 撤销（RevokedAt）：订单关闭、不再算已购买，收回应用授权。
type ProductGift struct {
	Base
	OrderID         uint       `gorm:"not null;uniqueIndex" json:"order_id"`
	OrderCode       string     `gorm:"size:32;not null;index" json:"order_code"`
	MerchantID      uint       `gorm:"not null;index" json:"merchant_id"`
	ProductID       uint       `gorm:"not null;index" json:"product_id"`
	SkuID           uint       `gorm:"not null" json:"sku_id"`
	UserID          uint       `gorm:"not null;index" json:"user_id"` // 收件人
	GrantedBy       uint       `gorm:"not null" json:"granted_by"`
	Permanent       bool       `gorm:"not null;default:false" json:"permanent"`
	DurationSeconds int64      `gorm:"not null;default:0" json:"duration_seconds"`
	ExpiresAt       *time.Time `gorm:"index" json:"expires_at,omitempty"`
	Note            string     `gorm:"size:500;not null;default:''" json:"note"`
	RevokedAt       *time.Time `gorm:"index" json:"revoked_at,omitempty"`
	RevokedBy       *uint      `json:"revoked_by,omitempty"`
	RevokeReason    string     `gorm:"size:500;not null;default:''" json:"revoke_reason"`
	// ExpiredAt 按时长赠送到期、由巡检自动收回的时间（同时也会写 RevokedAt）。
	ExpiredAt *time.Time `json:"expired_at,omitempty"`
}

// Gift statuses (computed, not stored).
const (
	GiftStatusActive  = "active"
	GiftStatusExpired = "expired"
	GiftStatusRevoked = "revoked"
)

// Status 当前状态：生效中 / 已到期 / 已撤销。
func (g *ProductGift) Status() string {
	switch {
	case g.ExpiredAt != nil:
		return GiftStatusExpired
	case g.RevokedAt != nil:
		return GiftStatusRevoked
	}
	return GiftStatusActive
}
