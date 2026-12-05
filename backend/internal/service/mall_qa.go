package service

import (
	"errors"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// FAQ 服务（设计变更：从"用户提问商家回答" → "管理员预设问答"）。
//
//   ProductQA 表保留，但语义改为 FAQ：
//     - question_text + answer_text 都由管理员后台填写
//     - is_public 仍可控制是否对前台可见
//     - question_by_user_id / answer_by_user_id 仍写当前操作者，用于审计
//     - 主播侧仅"读"，无"提问"
//
// Review 部分不变：仍是用户提交。

var (
	ErrQANotFound     = errors.New("问答不存在")
	ErrReviewNotFound = errors.New("评价不存在")
	ErrInvalidRating  = errors.New("评分必须在 1~5 分之间")
	ErrReplyExists    = errors.New("该评价已回复")
)

type QAService struct{ db *gorm.DB }

func NewMallQA(db *gorm.DB) *QAService { return &QAService{db: db} }

// === FAQ ===

type FAQInput struct {
	QuestionText string `json:"question_text"`
	AnswerText   string `json:"answer_text"`
	IsPublic     *bool  `json:"is_public"`
	SortOrder    int    `json:"sort_order"`
}

type QAListInput struct {
	ProductID  uint
	OnlyPublic bool
	Page, Size int
}

func (s *QAService) List(in QAListInput) ([]model.ProductQA, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Model(&model.ProductQA{}).Where("product_id = ?", in.ProductID)
	if in.OnlyPublic {
		q = q.Where("is_public = ?", true)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.ProductQA
	err := q.Order("sort_order asc, id asc").
		Offset((in.Page - 1) * in.Size).Limit(in.Size).Find(&rows).Error
	return rows, total, err
}

// CreateFAQ 管理员后台预设一条 FAQ（问 + 答 一并写）
func (s *QAService) CreateFAQ(productID, byUserID uint, in FAQInput) (*model.ProductQA, error) {
	if strings.TrimSpace(in.QuestionText) == "" || strings.TrimSpace(in.AnswerText) == "" {
		return nil, errors.New("问题和回答内容不能为空")
	}
	now := time.Now()
	pub := true
	if in.IsPublic != nil {
		pub = *in.IsPublic
	}
	row := model.ProductQA{
		ProductID:        productID,
		QuestionByUserID: byUserID,
		QuestionText:     SanitizeHTML(in.QuestionText),
		QuestionAt:       now,
		AnswerByUserID:   byUserID,
		AnswerText:       SanitizeHTML(in.AnswerText),
		AnswerAt:         &now,
		IsPublic:         pub,
		SortOrder:        in.SortOrder,
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// UpdateFAQ 修改一条 FAQ。productID 为路由 :id 商品；按 product_id 约束防跨商品越权。
func (s *QAService) UpdateFAQ(productID, faqID, byUserID uint, in FAQInput) (*model.ProductQA, error) {
	var row model.ProductQA
	if err := s.db.Where("id = ? AND product_id = ?", faqID, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrQANotFound
		}
		return nil, err
	}
	updates := map[string]any{
		"sort_order": in.SortOrder,
	}
	if strings.TrimSpace(in.QuestionText) != "" {
		updates["question_text"] = SanitizeHTML(in.QuestionText)
	}
	if strings.TrimSpace(in.AnswerText) != "" {
		updates["answer_text"] = SanitizeHTML(in.AnswerText)
		now := time.Now()
		updates["answer_at"] = &now
		updates["answer_by_user_id"] = byUserID
	}
	if in.IsPublic != nil {
		updates["is_public"] = *in.IsPublic
	}
	if err := s.db.Model(&row).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := s.db.First(&row, faqID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *QAService) DeleteQA(productID, id uint) error {
	res := s.db.Where("product_id = ?", productID).Delete(&model.ProductQA{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrQANotFound
	}
	return nil
}

// === 评价 ===

type ReviewSubmitInput struct {
	SkuID       *uint  `json:"sku_id"`
	OrderID     *uint  `json:"order_id"`
	Rating      int    `json:"rating"`
	Content     string `json:"content"`
	Media       string `json:"media"` // JSON 字符串数组
	IsAnonymous bool   `json:"is_anonymous"`
}

type ReviewListInput struct {
	ProductID  uint
	SkuID      *uint
	Rating     *int
	Status     string // 默认 published
	Page, Size int
}

// PublicReviewView 评价对外的样子（公开列表、商家回复后的返回）。只带展示需要的字段：
// 不带订单 ID、回复人 ID；匿名评价连评价人 ID 也不带（NV-28）——店铺成员能在订单列表里看到买家，
// 带上就能把匿名评价对回具体的人。
type PublicReviewView struct {
	ID             uint       `json:"id"`
	ProductID      uint       `json:"product_id"`
	SkuID          *uint      `json:"sku_id,omitempty"`
	ReviewerUserID uint       `json:"reviewer_user_id,omitempty"`
	Rating         int        `json:"rating"`
	Content        string     `json:"content"`
	Media          string     `json:"media"`
	ReplyText      string     `json:"reply_text,omitempty"`
	ReplyAt        *time.Time `json:"reply_at,omitempty"`
	IsAnonymous    bool       `json:"is_anonymous"`
	ReviewStatus   string     `json:"review_status"`
	CreatedAt      time.Time  `json:"created_at"`
}

// PublicReview 把评价行转成对外视图。
func PublicReview(r model.ProductReview) PublicReviewView {
	v := PublicReviewView{
		ID: r.ID, ProductID: r.ProductID, SkuID: r.SkuID, ReviewerUserID: r.ReviewerUserID,
		Rating: r.Rating, Content: r.Content, Media: r.Media, ReplyText: r.ReplyText, ReplyAt: r.ReplyAt,
		IsAnonymous: r.IsAnonymous, ReviewStatus: r.ReviewStatus, CreatedAt: r.CreatedAt,
	}
	if r.IsAnonymous {
		v.ReviewerUserID = 0
	}
	return v
}

func (s *QAService) ListReviews(in ReviewListInput) ([]model.ProductReview, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Model(&model.ProductReview{}).
		Where("product_id = ? AND deleted_at IS NULL", in.ProductID)
	status := in.Status
	if status == "" {
		status = model.ReviewStatusPublished
	}
	q = q.Where("review_status = ?", status)
	if in.SkuID != nil {
		q = q.Where("sku_id = ?", *in.SkuID)
	}
	if in.Rating != nil {
		q = q.Where("rating = ?", *in.Rating)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.ProductReview
	err := q.Order("id DESC").
		Offset((in.Page - 1) * in.Size).Limit(in.Size).Find(&rows).Error
	return rows, total, err
}

// ErrReviewNeedsOrder 评价必须关联本人已完成、且包含这件商品（与所选规格）的订单。
var ErrReviewNeedsOrder = errors.New("只能评价自己已完成订单里的商品")

// Submit 写入评价。只有买过的人能评（NV-36）：order_id 必填，订单必须是调用者本人的、已完成，
// 且包含 URL 里的商品；sku_id 给了就必须是这笔订单里、属于该商品的规格，没给就取订单里该商品的第一个规格。
// 内容长度 / 速率限制 等约束按 §11.4：
//
//	rating ∈ [1,5]
//	len(content) ≥ 5
//	24h 内同用户 ≤ 10 条
func (s *QAService) Submit(productID, userID uint, in ReviewSubmitInput) (*model.ProductReview, error) {
	if userID == 0 {
		return nil, errors.New("用户不能为空")
	}
	if in.Rating < 1 || in.Rating > 5 {
		return nil, ErrInvalidRating
	}
	if len(strings.TrimSpace(in.Content)) < 5 {
		return nil, errors.New("内容过短")
	}
	// 关联的订单必须是自己的、已完成的，且包含这件商品（不能借别人的订单号评价，也不能用它试探订单是否存在）。
	if in.OrderID == nil || *in.OrderID == 0 {
		return nil, ErrReviewNeedsOrder
	}
	var skuIDs []uint
	q := s.db.Table("order_items oi").Select("oi.sku_id").
		Joins("JOIN orders o ON o.id = oi.order_id").
		Joins("JOIN skus sk ON sk.id = oi.sku_id").
		Where("o.id = ? AND o.buyer_user_id = ? AND o.status = ? AND sk.product_id = ?",
			*in.OrderID, userID, model.OrderStatusCompleted, productID)
	if in.SkuID != nil && *in.SkuID != 0 {
		q = q.Where("oi.sku_id = ?", *in.SkuID)
	}
	if err := q.Order("oi.id").Pluck("oi.sku_id", &skuIDs).Error; err != nil {
		return nil, err
	}
	if len(skuIDs) == 0 {
		return nil, ErrReviewNeedsOrder
	}
	sku := skuIDs[0]
	in.SkuID = &sku
	// 速率限制
	since := time.Now().Add(-24 * time.Hour)
	var c int64
	if err := s.db.Model(&model.ProductReview{}).
		Where("reviewer_user_id = ? AND created_at > ?", userID, since).
		Count(&c).Error; err != nil {
		return nil, err
	}
	if c >= 10 {
		return nil, errors.New("已达评价频率上限：每 24 小时最多 10 条")
	}
	media := in.Media
	if strings.TrimSpace(media) == "" {
		media = "[]"
	}
	row := model.ProductReview{
		ProductID:      productID,
		SkuID:          in.SkuID,
		OrderID:        in.OrderID,
		ReviewerUserID: userID,
		Rating:         in.Rating,
		Content:        SanitizeHTML(in.Content),
		Media:          media,
		IsAnonymous:    in.IsAnonymous,
		ReviewStatus:   model.ReviewStatusPublished,
	}
	if err := s.db.Create(&row).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, errors.New("该订单/规格已评价过")
		}
		return nil, err
	}
	return &row, nil
}

type ReviewReplyInput struct {
	ReplyText string `json:"reply_text"`
}

// Reply 商家回复评价。productID 为路由 :id 商品；按 product_id 约束防跨商品越权。
func (s *QAService) Reply(productID, reviewID, userID uint, in ReviewReplyInput) (*model.ProductReview, error) {
	if strings.TrimSpace(in.ReplyText) == "" {
		return nil, errors.New("回复内容不能为空")
	}
	var row model.ProductReview
	if err := s.db.Where("id = ? AND product_id = ?", reviewID, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrReviewNotFound
		}
		return nil, err
	}
	if row.ReplyByUserID != 0 {
		return nil, ErrReplyExists
	}
	now := time.Now()
	if err := s.db.Model(&row).Updates(map[string]any{
		"reply_by_user_id": userID,
		"reply_text":       SanitizeHTML(in.ReplyText),
		"reply_at":         now,
	}).Error; err != nil {
		return nil, err
	}
	if err := s.db.First(&row, reviewID).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// SetStatus 仅管理员调用（mall:review:moderate）。
func (s *QAService) SetStatus(reviewID uint, status string) error {
	switch status {
	case model.ReviewStatusPublished, model.ReviewStatusPending, model.ReviewStatusHidden:
	default:
		return errors.New("无效的评价状态")
	}
	res := s.db.Model(&model.ProductReview{}).Where("id = ?", reviewID).
		Update("review_status", status)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrReviewNotFound
	}
	return nil
}

// SoftDelete 评价软删（仅作者本人或 mall:review:moderate）。
func (s *QAService) SoftDelete(reviewID, byUser uint, isModerator bool) error {
	var row model.ProductReview
	if err := s.db.First(&row, reviewID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrReviewNotFound
		}
		return err
	}
	if !isModerator && row.ReviewerUserID != byUser {
		return errors.New("无权访问")
	}
	now := time.Now()
	return s.db.Model(&row).Update("deleted_at", &now).Error
}
