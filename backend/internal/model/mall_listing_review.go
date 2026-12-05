package model

import "time"

// 商品上架审核：所有店铺的商品上架前都要经过平台超管审核（超管自己上架不需要）。
// 商家点「提交上架审核」后商品进入 ProductStatusPendingReview（前台不可见、不可购买），
// 超管通过 → listed；驳回 → 回到提交前的状态并附上原因；审核前商家可以撤回申请（同样回到提交前的状态）。
const (
	ListingReviewPending   = "pending"
	ListingReviewApproved  = "approved"
	ListingReviewRejected  = "rejected"
	ListingReviewWithdrawn = "withdrawn"
)

// ProductListingReview 一次上架申请。同一商品同一时间最多一条 pending（部分唯一索引 uk_listing_review_pending）。
type ProductListingReview struct {
	Base
	ProductID   uint   `gorm:"not null;index" json:"product_id"`
	MerchantID  uint   `gorm:"not null;index" json:"merchant_id"`
	SubmittedBy uint   `gorm:"not null" json:"submitted_by"`
	PrevStatus  string `gorm:"size:20;not null" json:"prev_status"` // 提交前的商品状态（draft / delisted），驳回 / 撤回时恢复
	Status      string `gorm:"size:20;not null;index" json:"status"`
	// Note 商家提交时的说明；ReviewNote 超管审核意见（驳回时必填）。
	Note       string     `gorm:"size:500;not null;default:''" json:"note"`
	ReviewNote string     `gorm:"size:500;not null;default:''" json:"review_note"`
	ReviewedBy *uint      `json:"reviewed_by,omitempty"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
	// ReviewerLabel 历史记录里外部审批人的显示名（没有商城账号，ReviewedBy 为 0）；新审批不再写入。
	ReviewerLabel string `gorm:"size:64;not null;default:''" json:"reviewer_label,omitempty"`
	// WithdrawnAt 商家撤回申请的时间。
	WithdrawnAt *time.Time `json:"withdrawn_at,omitempty"`
}
