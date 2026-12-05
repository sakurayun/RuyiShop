package service

import (
	"context"
	"errors"
	"testing"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

func mkTestCategory(t *testing.T, db *gorm.DB, parent *uint, code string, superOnly bool) uint {
	t.Helper()
	c := model.ProductCategory{ParentID: parent, Code: code, Name: code, IsEnabled: true, SuperOnly: superOnly}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func productCategoryOf(t *testing.T, db *gorm.DB, id uint) uint {
	t.Helper()
	var p model.Product
	if err := db.First(&p, id).Error; err != nil {
		t.Fatal(err)
	}
	if p.CategoryID == nil {
		return 0
	}
	return *p.CategoryID
}

// 「仅超管可选」：店铺成员新建商品 / 换分类 / B站导入都不能选；超管不受限；
// 已经在受限分类里的商品，店铺不改分类照常保存，也可以移出去。
func TestCategorySuperOnly(t *testing.T) {
	s, db, super, merchantUser, pid := newListingReviewTest(t)
	cats := NewMallCategory(db)
	var prod model.Product
	if err := db.First(&prod, pid).Error; err != nil {
		t.Fatal(err)
	}

	open := mkTestCategory(t, db, nil, "open", false)
	locked := mkTestCategory(t, db, nil, "locked", false)
	child := mkTestCategory(t, db, &locked, "locked-child", false)

	// 只锁自己，子分类不跟着锁
	if n, err := cats.SetSuperOnly(locked, true, false); err != nil || n != 1 {
		t.Fatalf("lock self: n=%d err=%v", n, err)
	}
	var c model.ProductCategory
	db.First(&c, child)
	if c.SuperOnly {
		t.Fatal("child must stay selectable when only the parent is locked")
	}

	in := func(code string, cat uint) ProductInput {
		return ProductInput{MerchantID: prod.MerchantID, Code: code, Name: code, CategoryID: &cat}
	}
	if _, err := s.CreateScoped(context.Background(), in("m-locked", locked), merchantUser); !errors.Is(err, ErrCategorySuperOnly) {
		t.Fatalf("merchant create in locked: err=%v", err)
	}
	if _, err := s.CreateScoped(context.Background(), in("m-child", child), merchantUser); err != nil {
		t.Fatalf("merchant create in child of locked: %v", err)
	}
	if _, err := s.CreateScoped(context.Background(), in("m-open", open), merchantUser); err != nil {
		t.Fatalf("merchant create in open: %v", err)
	}
	if _, err := s.CreateScoped(context.Background(), in("s-locked", locked), super); err != nil {
		t.Fatalf("super create in locked: %v", err)
	}
	if _, err := s.CreateScoped(context.Background(), in("m-missing", 999999), merchantUser); !errors.Is(err, ErrCategoryNotFound) {
		t.Fatalf("missing category: err=%v", err)
	}

	// 整支锁上：子分类也锁
	if n, err := cats.SetSuperOnly(locked, true, true); err != nil || n != 1 {
		t.Fatalf("lock subtree: n=%d err=%v", n, err)
	}
	if _, err := s.CreateScoped(context.Background(), in("m-child2", child), merchantUser); !errors.Is(err, ErrCategorySuperOnly) {
		t.Fatalf("merchant create in locked child: err=%v", err)
	}

	// 换分类：店铺不能换进受限分类，超管可以
	upd := func(cat uint) ProductInput { return ProductInput{Name: prod.Name, CategoryID: &cat} }
	if _, err := s.UpdateScoped(context.Background(), merchantUser, pid, upd(locked)); !errors.Is(err, ErrCategorySuperOnly) {
		t.Fatalf("merchant move into locked: err=%v", err)
	}
	if got := productCategoryOf(t, db, pid); got != 0 {
		t.Fatalf("category changed despite refusal: %d", got)
	}
	if _, err := s.UpdateScoped(context.Background(), super, pid, upd(locked)); err != nil {
		t.Fatalf("super move into locked: %v", err)
	}
	// 已在受限分类里：店铺不改分类照常保存
	if _, err := s.UpdateScoped(context.Background(), merchantUser, pid, upd(locked)); err != nil {
		t.Fatalf("merchant save without changing category: %v", err)
	}
	// 也可以移出去（0 = 不分类）
	if _, err := s.UpdateScoped(context.Background(), merchantUser, pid, upd(0)); err != nil || productCategoryOf(t, db, pid) != 0 {
		t.Fatalf("merchant move out: err=%v cat=%d", err, productCategoryOf(t, db, pid))
	}

	// 解锁整支
	if n, err := cats.SetSuperOnly(locked, false, true); err != nil || n != 2 {
		t.Fatalf("unlock subtree: n=%d err=%v", n, err)
	}
	if err := AssertCategoryAssignable(context.Background(), db, merchantUser, locked); err != nil {
		t.Fatalf("unlocked: %v", err)
	}

	// 后台列表：超管看到商品数，店铺成员看不到
	rows, err := cats.ListForAdmin(super)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[uint]int64{}
	for _, r := range rows {
		if r.ProductCount == nil {
			t.Fatalf("super row %d has no product_count", r.ID)
		}
		counts[r.ID] = *r.ProductCount
	}
	if counts[open] != 1 || counts[locked] != 1 || counts[child] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	rows, err = cats.ListForAdmin(merchantUser)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ProductCount != nil {
			t.Fatalf("merchant sees product_count on %d", r.ID)
		}
	}
}

func TestCategoryReorder(t *testing.T) {
	_, db, _, _, _ := newListingReviewTest(t)
	cats := NewMallCategory(db)
	a := mkTestCategory(t, db, nil, "a", false)
	b := mkTestCategory(t, db, nil, "b", false)
	c := mkTestCategory(t, db, nil, "c", false)
	x := mkTestCategory(t, db, &a, "a-x", false)
	y := mkTestCategory(t, db, &a, "a-y", false)

	if err := cats.Reorder(nil, []uint{c, a, b}); err != nil {
		t.Fatal(err)
	}
	rows, _ := cats.ListAll()
	var top []uint
	for _, r := range rows {
		if r.ParentID == nil {
			top = append(top, r.ID)
		}
	}
	if len(top) != 3 || top[0] != c || top[1] != a || top[2] != b {
		t.Fatalf("top order = %v", top)
	}

	if err := cats.Reorder(&a, []uint{y, x}); err != nil {
		t.Fatal(err)
	}
	// 不完整 / 混了别的父级 / 重复：都当作数据过期拒绝
	for _, ids := range [][]uint{{a, b}, {c, a, x}, {a, a, b}, {y}} {
		parent := (*uint)(nil)
		if ids[0] == y {
			parent = &a
		}
		if err := cats.Reorder(parent, ids); !errors.Is(err, ErrCategoryReorderStale) {
			t.Fatalf("reorder %v: err=%v", ids, err)
		}
	}
	var gotX, gotY model.ProductCategory
	db.First(&gotX, x)
	db.First(&gotY, y)
	if gotY.SortOrder >= gotX.SortOrder {
		t.Fatalf("child order: y=%d x=%d", gotY.SortOrder, gotX.SortOrder)
	}
}
