package model

import "time"

// 用户订单维度的表单填写：每个订单一个 OrderFormSubmission（聚合统计），
// 名下若干 OrderFormEntry（每条对应一份在下单时刻冻结的 schema 实例）。

const (
	FormResponseStatusPending   = "pending"
	FormResponseStatusSubmitted = "submitted"
)

// OrderFormSubmission 订单的表单完成度聚合。
type OrderFormSubmission struct {
	Base
	OrderID           uint       `gorm:"not null;uniqueIndex" json:"order_id"`
	OrderCode         string     `gorm:"size:32;index" json:"order_code"`
	TotalRequired     int        `gorm:"not null;default:0" json:"total_required"`
	SubmittedRequired int        `gorm:"not null;default:0" json:"submitted_required"`
	TotalOptional     int        `gorm:"not null;default:0" json:"total_optional"`
	SubmittedOptional int        `gorm:"not null;default:0" json:"submitted_optional"`
	FilledAt          *time.Time `json:"filled_at,omitempty"`
}

// IsFilled 订单的所有必填表单是否已完成。
func (s *OrderFormSubmission) IsFilled() bool {
	return s.TotalRequired > 0 && s.SubmittedRequired >= s.TotalRequired ||
		s.TotalRequired == 0
}

// OrderFormEntry 订单内一份待填的表单实例。
//
//	schema_snapshot 在下单时刻冻结为 JSON：
//	{"title":...,"description":...,"is_required":bool,"fields":[{...}],"attachments":[{...}]}
type OrderFormEntry struct {
	Base
	OrderID        uint       `gorm:"not null;index" json:"order_id"`
	OrderItemID    uint       `gorm:"not null;index" json:"order_item_id"`
	SchemaID       uint       `gorm:"not null;index" json:"schema_id"`
	SubjectType    string     `gorm:"size:20;not null" json:"subject_type"`
	SubjectID      uint       `gorm:"not null" json:"subject_id"`
	SubjectLabel   string     `gorm:"size:200" json:"subject_label"` // 例如 "SKU red-L" / "增项选项-赠品-A"
	Title          string     `gorm:"size:120;not null" json:"title"`
	IsRequired     bool       `gorm:"not null;default:true" json:"is_required"`
	Status         string     `gorm:"size:20;not null;default:pending;index" json:"status"`
	SchemaSnapshot string     `gorm:"type:jsonb;not null;default:'{}'" json:"schema_snapshot"`
	Response       string     `gorm:"type:jsonb;default:'{}'" json:"response"`
	SubmittedAt    *time.Time `json:"submitted_at,omitempty"`
	SortOrder      int        `gorm:"default:0" json:"sort_order"`
}
