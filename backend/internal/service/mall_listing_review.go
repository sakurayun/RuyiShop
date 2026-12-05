package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 商品上架审核（见 model.ProductListingReview）：
//   商家：提交上架审核（先做与上架相同的检查：插件版本、安装包）→ 商品进入「审核中」；
//         审核前可以撤回申请（商品回到提交前的状态）；审核中的商品不能直接改状态。
//   超管：在「上架审核」里通过（再检查一遍后上架）或驳回（必须写原因，商品回到提交前的状态）；超管自己上架不需要审核。
//   结果通知店铺的全部成员；新申请通知全部超管。

var (
	ErrListingPending      = errors.New("这个商品的上架申请正在审核中，请等待审核结果或先撤回申请")
	ErrListingNotPending   = errors.New("没有待审核的上架申请")
	ErrListingAlreadyLive  = errors.New("商品已经上架")
	ErrListingNoteRequired = errors.New("驳回时请填写原因，商家会看到")
)

// AttachNotifier 上架审核的结果 / 新申请通知（router 装配时调用；nil = 不发通知）。
func (s *ProductService) AttachNotifier(n *NotificationService) { s.notify = n }

// assertListable 上架前的检查（直接上架、提交审核、审核通过都要过一遍），规则见 mall_product_readiness.go。
// force（只有超管能传 true）跳过可跳过的项（可售 SKU、封面）；交付物检查永远不能跳过。
// 返回的清单在 force 上架时用来记录跳过了哪些检查。
func (s *ProductService) assertListable(prod *model.Product, force bool) (*ProductReadiness, error) {
	r, err := s.Readiness(prod.ID)
	if err != nil {
		return nil, err
	}
	if r.Blockers == 0 || (force && r.CanForce) {
		return r, nil
	}
	return r, &ListingBlockedError{R: r}
}

// forcedNote 超管强制上架时跳过的检查（写进审核记录和日志，事后可查）。
func forcedNote(r *ProductReadiness) string {
	if r == nil || r.Blockers == 0 {
		return ""
	}
	titles := []string{}
	for _, it := range r.Items {
		if it.Level == ReadinessBlocker {
			titles = append(titles, it.Title)
		}
	}
	return "超管强制上架，跳过：" + strings.Join(titles, "、")
}

func logForcedListing(productID, actorUID uint, note string) {
	if note != "" && logger.L != nil {
		logger.L.Warn("forced listing", "product_id", productID, "actor", actorUID, "skipped", note)
	}
}

// SetStatusResult 改状态的结果：商家点「上架」实际提交了审核时 Review 非空、Status 为 pending_review。
type SetStatusResult struct {
	Status string                      `json:"status"`
	Review *model.ProductListingReview `json:"review,omitempty"`
}

// SetStatusAs 按操作人改商品状态：超管直接生效（审核中的申请视为通过）；其他人「上架」= 提交上架审核，
// 审核中的商品只能撤回申请。超管经 OAuth 应用 / 个人访问令牌操作时按普通店铺成员处理（NV-09）。
func (s *ProductService) SetStatusAs(ctx context.Context, actorUID, id uint, status, note string) (*SetStatusResult, error) {
	return s.SetStatusAsForce(ctx, actorUID, id, status, note, false)
}

// SetStatusAsForce 同 SetStatusAs；force 只对超管本人的「上架」生效：跳过可跳过的上架检查（可售 SKU、封面）。
func (s *ProductService) SetStatusAsForce(ctx context.Context, actorUID, id uint, status, note string, force bool) (*SetStatusResult, error) {
	super, err := IsSuperAdminDirect(ctx, s.db, actorUID)
	if err != nil {
		return nil, err
	}
	prod, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if !super {
		if prod.Status == model.ProductStatusPendingReview {
			return nil, ErrListingPending
		}
		if status == model.ProductStatusListed {
			if prod.Status == model.ProductStatusListed {
				return &SetStatusResult{Status: prod.Status}, nil
			}
			rv, err := s.RequestListing(actorUID, id, note)
			if err != nil {
				return nil, err
			}
			return &SetStatusResult{Status: model.ProductStatusPendingReview, Review: rv}, nil
		}
		if err := s.SetStatus(id, status); err != nil {
			return nil, err
		}
		return &SetStatusResult{Status: status}, nil
	}
	// 超管：直接改；待审核的申请随之结束（上架 = 通过，其他 = 撤回）。已上架的再点上架什么也不做。
	if status == model.ProductStatusListed && prod.Status == model.ProductStatusListed {
		return &SetStatusResult{Status: prod.Status}, nil
	}
	skipped, err := s.setStatus(id, status, force)
	if err != nil {
		return nil, err
	}
	logForcedListing(id, actorUID, skipped)
	if status == model.ProductStatusListed {
	}
	if prod.Status == model.ProductStatusPendingReview {
		now := time.Now()
		updates := map[string]any{"status": model.ListingReviewWithdrawn, "withdrawn_at": now}
		if status == model.ProductStatusListed {
			reviewNote := "超管直接上架"
			if skipped != "" {
				reviewNote += "；" + skipped
			}
			updates = map[string]any{"status": model.ListingReviewApproved, "reviewed_by": actorUID, "reviewed_at": now,
				"review_note": clip(reviewNote, 500)}
		}
		if err := s.db.Model(&model.ProductListingReview{}).Where("product_id = ? AND status = ?", id, model.ListingReviewPending).
			Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	return &SetStatusResult{Status: status}, nil
}

func cleanReviewNote(note string) (string, error) {
	n := strings.TrimSpace(note)
	if utf8.RuneCountInString(n) > 500 {
		return "", errors.New("说明最多 500 个字")
	}
	return n, nil
}

// RequestListing 商家提交上架审核。
func (s *ProductService) RequestListing(actorUID, id uint, note string) (*model.ProductListingReview, error) {
	note, err := cleanReviewNote(note)
	if err != nil {
		return nil, err
	}
	prod, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	switch prod.Status {
	case model.ProductStatusListed:
		return nil, ErrListingAlreadyLive
	case model.ProductStatusPendingReview:
		return nil, ErrListingPending
	}
	if _, err := s.assertListable(prod, false); err != nil {
		return nil, err
	}
	rv := &model.ProductListingReview{ProductID: id, MerchantID: prod.MerchantID, SubmittedBy: actorUID,
		PrevStatus: prod.Status, Status: model.ListingReviewPending, Note: note}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		// 只在状态没变时提交（并发提交 / 期间被改状态都会失败）。
		res := tx.Model(&model.Product{}).Where("id = ? AND status = ?", id, prod.Status).
			Update("status", model.ProductStatusPendingReview)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrListingPending
		}
		if err := tx.Create(rv).Error; err != nil {
			if isUniqueViolation(err) {
				return ErrListingPending
			}
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 链接直接打开这一条申请（上架审核页顶部显示它和通过 / 驳回按钮）。
	s.notifySupers("新的商品上架申请", fmt.Sprintf("商品「%s」提交了上架审核，请在「上架审核」中处理。", prod.Name),
		fmt.Sprintf("/owner/mall/listing-review?review=%d", rv.ID), "mall_listing_review")
	return rv, nil
}

// WithdrawListing 商家撤回待审核的上架申请：商品回到提交前的状态。
func (s *ProductService) WithdrawListing(_ uint, id uint) (*model.ProductListingReview, error) {
	var rv model.ProductListingReview
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("product_id = ? AND status = ?", id, model.ListingReviewPending).First(&rv).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrListingNotPending
			}
			return err
		}
		now := time.Now()
		if err := tx.Model(&rv).Updates(map[string]any{"status": model.ListingReviewWithdrawn, "withdrawn_at": now}).Error; err != nil {
			return err
		}
		rv.Status, rv.WithdrawnAt = model.ListingReviewWithdrawn, &now
		return tx.Model(&model.Product{}).Where("id = ? AND status = ?", id, model.ProductStatusPendingReview).
			Update("status", rv.PrevStatus).Error
	})
	if err != nil {
		return nil, err
	}
	return &rv, nil
}

// LatestListingReview 商品最近一次上架申请（没有返回 nil）：商家在商品页看审核状态和驳回原因。
func (s *ProductService) LatestListingReview(id uint) (*model.ProductListingReview, error) {
	var rv model.ProductListingReview
	err := s.db.Where("product_id = ?", id).Order("id DESC").First(&rv).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &rv, err
}

// LatestListingReviews 批量取最近一次申请（商品列表的状态徽标用）。
func (s *ProductService) LatestListingReviews(ids []uint) (map[uint]*model.ProductListingReview, error) {
	out := map[uint]*model.ProductListingReview{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []model.ProductListingReview
	if err := s.db.Raw(`SELECT DISTINCT ON (product_id) * FROM product_listing_reviews
		WHERE product_id IN ? ORDER BY product_id, id DESC`, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		out[rows[i].ProductID] = &rows[i]
	}
	return out, nil
}

// ---------- 超管 ----------

// ListingReviewRow 审核列表的一行：申请 + 商品 + 店铺。
type ListingReviewRow struct {
	model.ProductListingReview
	ProductCode   string `json:"product_code"`
	ProductName   string `json:"product_name"`
	ProductType   string `json:"product_type"`
	CoverURL      string `json:"cover_url"`
	ProductStatus string `json:"product_status"`
	MerchantCode  string `json:"merchant_code"`
	MerchantName  string `json:"merchant_name"`
	SubmitterName string `json:"submitter_name"`
	ReviewerName  string `json:"reviewer_name"`
}

type ListingReviewQuery struct {
	Status  string // 空 = 全部
	Keyword string // 商品名 / 编码 / 店铺名
	Page    int
	Size    int
}

// ListListingReviews 超管的审核列表（待审核在前，新的在前）。
func (s *ProductService) ListListingReviews(q ListingReviewQuery) ([]ListingReviewRow, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.Size < 1 || q.Size > 100 {
		q.Size = 20
	}
	base := s.db.Table("product_listing_reviews r").
		Joins("JOIN products p ON p.id = r.product_id").
		Joins("LEFT JOIN merchants m ON m.id = r.merchant_id")
	if q.Status != "" {
		base = base.Where("r.status = ?", q.Status)
	}
	if kw := strings.TrimSpace(q.Keyword); kw != "" {
		like := "%" + kw + "%"
		base = base.Where("(p.name ILIKE ? OR p.code ILIKE ? OR m.name ILIKE ?)", like, like, like)
	}
	var total int64
	if err := base.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []ListingReviewRow
	if err := base.Select(`r.*, p.code AS product_code, p.name AS product_name, p.product_type, p.cover_url,
			p.status AS product_status, COALESCE(m.code, '') AS merchant_code, COALESCE(m.name, '') AS merchant_name`).
		Order("CASE WHEN r.status = 'pending' THEN 0 ELSE 1 END, r.id DESC").
		Offset((q.Page - 1) * q.Size).Limit(q.Size).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	if err := s.decorateReviewRows(rows); err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// GetListingReview 一条申请（审核详情）。
func (s *ProductService) GetListingReview(id uint) (*ListingReviewRow, error) {
	var rows []ListingReviewRow
	if err := s.db.Table("product_listing_reviews r").
		Joins("JOIN products p ON p.id = r.product_id").
		Joins("LEFT JOIN merchants m ON m.id = r.merchant_id").
		Select(`r.*, p.code AS product_code, p.name AS product_name, p.product_type, p.cover_url,
			p.status AS product_status, COALESCE(m.code, '') AS merchant_code, COALESCE(m.name, '') AS merchant_name`).
		Where("r.id = ?", id).Scan(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if err := s.decorateReviewRows(rows); err != nil {
		return nil, err
	}
	return &rows[0], nil
}

func (s *ProductService) decorateReviewRows(rows []ListingReviewRow) error {
	if len(rows) == 0 {
		return nil
	}
	uids := []uint{}
	for _, r := range rows {
		uids = append(uids, r.SubmittedBy)
		if r.ReviewedBy != nil {
			uids = append(uids, *r.ReviewedBy)
		}
	}
	type userRow struct {
		ID       uint
		Nickname string
		Username string
	}
	var users []userRow
	if err := s.db.Model(&model.User{}).Select("id", "nickname", "username").Where("id IN ?", uids).Scan(&users).Error; err != nil {
		return err
	}
	names := map[uint]string{}
	for _, u := range users {
		names[u.ID] = u.Nickname
		if strings.TrimSpace(u.Nickname) == "" {
			names[u.ID] = u.Username
		}
	}
	for i := range rows {
		rows[i].SubmitterName = names[rows[i].SubmittedBy]
		if rows[i].ReviewedBy != nil {
			rows[i].ReviewerName = names[*rows[i].ReviewedBy]
		}
		if rows[i].ReviewerLabel != "" {
			rows[i].ReviewerName = rows[i].ReviewerLabel
		}
	}
	return nil
}

// ApproveListing 通过：再做一遍上架检查，商品上架。
func (s *ProductService) ApproveListing(reviewerUID, reviewID uint, note string) (*model.ProductListingReview, error) {
	return s.approveListing(reviewerUID, reviewID, note, false)
}

// ApproveListingForce 超管在后台审核时「仍然通过」：跳过可跳过的上架检查（可售 SKU、封面），交付物检查照旧。
func (s *ProductService) ApproveListingForce(reviewerUID, reviewID uint, note string) (*model.ProductListingReview, error) {
	return s.approveListing(reviewerUID, reviewID, note, true)
}

func (s *ProductService) approveListing(reviewerUID, reviewID uint, note string, force bool) (*model.ProductListingReview, error) {
	note, err := cleanReviewNote(note)
	if err != nil {
		return nil, err
	}
	var rv model.ProductListingReview
	var prod model.Product
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&rv, reviewID).Error; err != nil {
			return err
		}
		if rv.Status != model.ListingReviewPending {
			return ErrListingNotPending
		}
		if err := tx.First(&prod, rv.ProductID).Error; err != nil {
			return err
		}
		r, err := s.assertListable(&prod, force)
		if err != nil {
			return err
		}
		if force {
			if skipped := forcedNote(r); skipped != "" {
				logForcedListing(prod.ID, reviewerUID, skipped)
				if note == "" {
					note = skipped
				} else {
					note = clip(note+"；"+skipped, 500)
				}
			}
		}
		now := time.Now()
		if err := tx.Model(&rv).Updates(map[string]any{"status": model.ListingReviewApproved, "review_note": note,
			"reviewed_by": reviewerUID, "reviewed_at": now}).Error; err != nil {
			return err
		}
		rv.Status, rv.ReviewNote, rv.ReviewedBy, rv.ReviewedAt = model.ListingReviewApproved, note, &reviewerUID, &now
		return tx.Model(&model.Product{}).Where("id = ?", prod.ID).Update("status", model.ProductStatusListed).Error
	})
	if err != nil {
		return nil, err
	}
	// 提交时通常已经补过；期间封面被清空或当时补图失败时再补一次（图片记在提交人名下）。
	content := fmt.Sprintf("商品「%s」已通过上架审核，现在已上架。", prod.Name)
	if note != "" {
		content += "审核意见：" + note
	}
	s.notifyMerchant(prod.MerchantID, "上架审核已通过", content, fmt.Sprintf("/owner/mall/products/%d", prod.ID))
	return &rv, nil
}

// RejectListing 驳回（必须写原因）：商品回到提交前的状态。
func (s *ProductService) RejectListing(reviewerUID, reviewID uint, note string) (*model.ProductListingReview, error) {
	note, err := cleanReviewNote(note)
	if err != nil {
		return nil, err
	}
	if note == "" {
		return nil, ErrListingNoteRequired
	}
	var rv model.ProductListingReview
	var prod model.Product
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&rv, reviewID).Error; err != nil {
			return err
		}
		if rv.Status != model.ListingReviewPending {
			return ErrListingNotPending
		}
		if err := tx.First(&prod, rv.ProductID).Error; err != nil {
			return err
		}
		now := time.Now()
		if err := tx.Model(&rv).Updates(map[string]any{"status": model.ListingReviewRejected, "review_note": note,
			"reviewed_by": reviewerUID, "reviewed_at": now}).Error; err != nil {
			return err
		}
		rv.Status, rv.ReviewNote, rv.ReviewedBy, rv.ReviewedAt = model.ListingReviewRejected, note, &reviewerUID, &now
		return tx.Model(&model.Product{}).Where("id = ? AND status = ?", prod.ID, model.ProductStatusPendingReview).
			Update("status", rv.PrevStatus).Error
	})
	if err != nil {
		return nil, err
	}
	s.notifyMerchant(prod.MerchantID, "上架审核未通过",
		fmt.Sprintf("商品「%s」的上架申请被驳回：%s。修改后可以重新提交。", prod.Name, note), fmt.Sprintf("/owner/mall/products/%d", prod.ID))
	return &rv, nil
}

func (s *ProductService) notifyMerchant(merchantID uint, title, content, link string) {
	if s.notify == nil || merchantID == 0 {
		return
	}
	var ids []uint
	if err := s.db.Model(&model.MerchantMember{}).Where("merchant_id = ?", merchantID).Pluck("user_id", &ids).Error; err != nil || len(ids) == 0 {
		return
	}
	if _, err := s.notify.Send(NotificationSendInput{Target: RecipientTarget{UserIDs: ids}, Title: title, Content: content,
		LinkURL: link, Category: "mall_listing_review"}); err != nil {
		logger.L.Warn("listing review: notify merchant", "merchant", merchantID, "err", err)
	}
}

func (s *ProductService) notifySupers(title, content, link, category string) {
	if s.notify == nil {
		return
	}
	var role model.Role
	if err := s.db.Where("code = ?", model.RoleSuperAdmin).First(&role).Error; err != nil {
		return
	}
	if _, err := s.notify.Send(NotificationSendInput{Target: RecipientTarget{RoleIDs: []uint{role.ID}}, Title: title, Content: content,
		LinkURL: link, Category: category}); err != nil {
		logger.L.Warn("listing review: notify supers", "err", err)
	}
}
