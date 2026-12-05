package service

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// newListingReviewTest 独立 schema 里的商品 / 店铺 / 角色表。
func newListingReviewTest(t *testing.T) (*ProductService, *gorm.DB, uint, uint, uint) {
	t.Helper()
	db := newSchemaTestDB(t)
	if err := db.AutoMigrate(&model.ProductCategory{}, &model.Product{}, &model.Sku{}, &model.Merchant{}, &model.MerchantMember{},
		&model.User{}, &model.Role{}, &model.File{},
		&model.ProductListingReview{}, &model.OAuthClient{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uk_listing_review_pending ON product_listing_reviews (product_id) WHERE status = 'pending'`).Error; err != nil {
		t.Fatal(err)
	}
	mkUser := func(name string) uint {
		u := model.User{Username: name + uuid.NewString()[:6], Email: name + uuid.NewString()[:6] + "@t.local", Nickname: name}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	super, merchantUser := mkUser("超管"), mkUser("商家")
	role := model.Role{Code: model.RoleSuperAdmin, Name: "超级管理员"}
	if err := db.Create(&role).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", super, role.ID).Error; err != nil {
		t.Fatal(err)
	}
	m := model.Merchant{Code: "shop-" + uuid.NewString()[:6], Name: "测试店铺", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	db.Create(&model.MerchantMember{MerchantID: m.ID, UserID: merchantUser, Role: model.MerchantRoleOwner})
	p := model.Product{MerchantID: m.ID, Code: "p-" + uuid.NewString()[:6], Name: "测试商品", ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusDraft, SpecSnapshot: "{}"}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	// 满足上架清单（可售 SKU + 封面），审核流程的测试只关心状态流转。
	migrateReadinessTables(t, db)
	makeListable(t, db, p.ID)
	return NewMallProduct(db), db, super, merchantUser, p.ID
}

func productStatus(t *testing.T, db *gorm.DB, id uint) string {
	t.Helper()
	var p model.Product
	if err := db.First(&p, id).Error; err != nil {
		t.Fatal(err)
	}
	return p.Status
}

// 商家「上架」= 提交审核；审核中不能改状态，可以撤回；超管驳回（必须写原因）/ 通过；超管自己上架不需要审核。
func TestListingReviewFlow(t *testing.T) {
	s, db, super, merchant, pid := newListingReviewTest(t)

	res, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, "新品，麻烦审核")
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	if res.Status != model.ProductStatusPendingReview || res.Review == nil || res.Review.PrevStatus != model.ProductStatusDraft ||
		res.Review.Note != "新品，麻烦审核" || productStatus(t, db, pid) != model.ProductStatusPendingReview {
		t.Fatalf("submit result = %+v status=%s", res, productStatus(t, db, pid))
	}
	if _, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, ""); !errors.Is(err, ErrListingPending) {
		t.Fatalf("submitting twice err = %v", err)
	}
	if _, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusDelisted, ""); !errors.Is(err, ErrListingPending) {
		t.Fatalf("changing status while pending err = %v", err)
	}

	// 撤回：回到提交前的状态
	rv, err := s.WithdrawListing(merchant, pid)
	if err != nil || rv.Status != model.ListingReviewWithdrawn || rv.WithdrawnAt == nil {
		t.Fatalf("withdraw = %+v %v", rv, err)
	}
	if productStatus(t, db, pid) != model.ProductStatusDraft {
		t.Fatal("withdraw restores the previous status")
	}
	if _, err := s.WithdrawListing(merchant, pid); !errors.Is(err, ErrListingNotPending) {
		t.Fatalf("withdraw twice err = %v", err)
	}

	// 再提交 → 驳回（必须写原因）→ 回到草稿，商家能看到原因
	res, err = s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RejectListing(super, res.Review.ID, "  "); !errors.Is(err, ErrListingNoteRequired) {
		t.Fatalf("reject without reason err = %v", err)
	}
	rejected, err := s.RejectListing(super, res.Review.ID, "封面不清晰")
	if err != nil || rejected.Status != model.ListingReviewRejected || rejected.ReviewedBy == nil || *rejected.ReviewedBy != super {
		t.Fatalf("reject = %+v %v", rejected, err)
	}
	if productStatus(t, db, pid) != model.ProductStatusDraft {
		t.Fatal("reject restores the previous status")
	}
	latest, err := s.LatestListingReview(pid)
	if err != nil || latest == nil || latest.ReviewNote != "封面不清晰" {
		t.Fatalf("latest = %+v %v", latest, err)
	}
	if _, err := s.ApproveListing(super, res.Review.ID, ""); !errors.Is(err, ErrListingNotPending) {
		t.Fatalf("approving a decided review err = %v", err)
	}

	// 再提交 → 列表里能看到（待审核在前、带店铺与提交人）→ 通过 → 上架
	res, err = s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, "已更换封面")
	if err != nil {
		t.Fatal(err)
	}
	rows, total, err := s.ListListingReviews(ListingReviewQuery{Status: model.ListingReviewPending})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].MerchantName != "测试店铺" || rows[0].SubmitterName != "商家" ||
		rows[0].ProductStatus != model.ProductStatusPendingReview {
		t.Fatalf("pending list = %+v total=%d err=%v", rows, total, err)
	}
	if all, total, _ := s.ListListingReviews(ListingReviewQuery{Keyword: "测试店铺"}); total != 3 || all[0].Status != model.ListingReviewPending {
		t.Fatalf("all reviews, pending first: total=%d first=%+v", total, all)
	}
	approved, err := s.ApproveListing(super, res.Review.ID, "")
	if err != nil || approved.Status != model.ListingReviewApproved {
		t.Fatalf("approve = %+v %v", approved, err)
	}
	if productStatus(t, db, pid) != model.ProductStatusListed {
		t.Fatal("approve lists the product")
	}
	reviews, _ := s.LatestListingReviews([]uint{pid})
	if reviews[pid] == nil || reviews[pid].Status != model.ListingReviewApproved {
		t.Fatalf("latest reviews = %+v", reviews)
	}

	// 商家下架不需要审核；已上架时再点上架什么也不做
	if res, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, ""); err != nil || res.Status != model.ProductStatusListed {
		t.Fatalf("listing a listed product = %+v %v", res, err)
	}
	if res, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusDelisted, ""); err != nil || res.Status != model.ProductStatusDelisted {
		t.Fatalf("delist = %+v %v", res, err)
	}

	// 超管直接上架，不产生申请；超管上架审核中的商品 = 通过那条申请
	if res, err := s.SetStatusAs(context.Background(), super, pid, model.ProductStatusListed, ""); err != nil || res.Status != model.ProductStatusListed || res.Review != nil {
		t.Fatalf("super lists directly = %+v %v", res, err)
	}
	s.SetStatus(pid, model.ProductStatusDelisted)
	res, err = s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, "")
	if err != nil || res.Review.PrevStatus != model.ProductStatusDelisted {
		t.Fatalf("resubmit from delisted = %+v %v", res, err)
	}
	if _, err := s.SetStatusAs(context.Background(), super, pid, model.ProductStatusListed, ""); err != nil {
		t.Fatal(err)
	}
	var closed model.ProductListingReview
	db.First(&closed, res.Review.ID)
	if closed.Status != model.ListingReviewApproved || productStatus(t, db, pid) != model.ProductStatusListed {
		t.Fatalf("super listing closes the pending review: %+v", closed)
	}

	// 「待审核」不能被直接设成状态
	if _, err := s.SetStatusAs(context.Background(), super, pid, model.ProductStatusPendingReview, ""); !errors.Is(err, ErrInvalidStatus) {
		t.Fatalf("pending_review as a target err = %v", err)
	}
}

// 「新的商品上架申请」站内通知直接打开这一条申请（上架审核页 ?review=<申请ID>），而不是不存在的旧地址或笼统的列表。
func TestListingReviewNotifiesSupersWithReviewLink(t *testing.T) {
	s, db, super, merchant, pid := newListingReviewTest(t)
	if err := db.AutoMigrate(&model.Notification{}); err != nil {
		t.Fatal(err)
	}
	s.AttachNotifier(NewNotification(db))
	res, err := s.SetStatusAs(context.Background(), merchant, pid, model.ProductStatusListed, "")
	if err != nil {
		t.Fatal(err)
	}
	var n model.Notification
	if err := db.Where("user_id = ? AND category = ?", super, "mall_listing_review").Order("id DESC").First(&n).Error; err != nil {
		t.Fatalf("super got no notification: %v", err)
	}
	if want := fmt.Sprintf("/owner/mall/listing-review?review=%d", res.Review.ID); n.LinkURL != want {
		t.Fatalf("link = %q, want %q", n.LinkURL, want)
	}
}
