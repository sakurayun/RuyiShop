package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 每人限购与免费领取的集成测试（需要 POSTGRES_TEST_DSN；每个测试一个临时 schema）。

type limitFixture struct {
	db       *gorm.DB
	orders   *OrderService
	cart     *CartService
	merchant model.Merchant
	cur      model.Currency
	group    model.ProductCategory // 商品分组（测试商品挂在这里）
}

func newLimitFixture(t *testing.T) *limitFixture {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	// 独立 schema：不动共享库里其他测试的表。
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	schema := fmt.Sprintf("limit_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if adminSQL, err := admin.DB(); err == nil {
			adminSQL.Close()
		}
	})
	tables := []any{
		&model.CurrencyLedger{}, &model.CurrencyBalance{}, &model.PointBatch{}, &model.PointBatchConsumption{},
		&model.OrderItemAddon{}, &model.OrderItem{}, &model.Order{}, &model.CartItem{},
		&model.SkuPrice{}, &model.SkuOption{}, &model.Sku{},
		&model.Product{}, &model.ProductCategory{}, &model.Merchant{}, &model.MerchantMember{}, &model.Currency{},
		&model.BiliWorkshopBinding{}, &model.BiliWorkshopRedemption{},
		&model.User{}, &model.Role{},
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	f := &limitFixture{db: db}
	f.merchant = model.Merchant{Code: "lim", Name: "限购店"}
	f.cur = model.Currency{Code: "CNY", Name: "人民币", DecimalPlaces: 2, IsEnabled: true}
	root := model.ProductCategory{Code: "lim-root", Name: "虚拟商品", IsEnabled: true}
	for _, row := range []any{&f.merchant, &f.cur, &root} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	f.group = model.ProductCategory{ParentID: &root.ID, Code: "lim-group", Name: "分组", IsEnabled: true}
	if err := db.Create(&f.group).Error; err != nil {
		t.Fatal(err)
	}
	pricing := NewMallPricing(db)
	enableTestMerchantPayment(t, db, f.merchant.ID)
	f.orders = NewMallOrder(db, pricing, NewCurrency(db))
	f.cart = NewCart(db, pricing)
	return f
}

// product 建一件上架的虚拟商品；prices 为各规格的人民币价（每个规格一个 SKU，库存 100）。
func (f *limitFixture) product(t *testing.T, code string, p model.Product, prices ...string) (*model.Product, []model.Sku) {
	t.Helper()
	p.MerchantID, p.Code, p.Name = f.merchant.ID, code, "商品 "+code
	if p.ProductType == "" {
		p.ProductType = model.ProductTypeVirtual
	}
	if p.CategoryID == nil {
		p.CategoryID = &f.group.ID
	}
	p.Status, p.SpecSnapshot = model.ProductStatusListed, "{}"
	if err := f.db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	skus := make([]model.Sku, 0, len(prices))
	for i, price := range prices {
		sk := model.Sku{ProductID: p.ID, Code: code + "-" + string(rune('a'+i)), ComboHash: code + string(rune('a'+i)),
			Status: model.SkuStatusActive, ExtraMeta: "{}", StockTotal: 100}
		if err := f.db.Create(&sk).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.db.Create(&model.SkuPrice{SkuID: sk.ID, CurrencyID: f.cur.ID, Price: price, IsEnabled: true}).Error; err != nil {
			t.Fatal(err)
		}
		skus = append(skus, sk)
	}
	return &p, skus
}

func (f *limitFixture) buyer(t *testing.T, name string, balance string) uint {
	t.Helper()
	u := model.User{Username: name, Email: name + "@example.com", PasswordHash: "x"}
	if err := f.db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.CurrencyBalance{UserID: u.ID, CurrencyID: f.cur.ID, Balance: balance, Frozen: "0"}).Error; err != nil {
		t.Fatal(err)
	}
	return u.ID
}

func TestPerUserLimit(t *testing.T) {
	f := newLimitFixture(t)
	ctx := context.Background()
	prod, skus := f.product(t, "lim-1", model.Product{PerUserLimit: 2}, "5", "8")
	buyer := f.buyer(t, "lim-buyer", "100")
	create := func(sku model.Sku, qty int) (*model.Order, error) {
		o, _, err := f.orders.Create(ctx, buyer, CreateOrderInput{SkuCode: sku.Code, Qty: qty, CurrencyCode: "CNY"})
		return o, err
	}

	// 一次就超过限购：试算直接不通过。
	if _, err := create(skus[0], 3); !errors.Is(err, ErrOrderInvalid) {
		t.Fatalf("一次买 3 件应被试算拦下: %v", err)
	}
	first, err := create(skus[0], 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := create(skus[1], 1); err != nil {
		t.Fatalf("另一个规格的第 2 件: %v", err)
	}
	// 两个规格合计已经 2 件：再买哪个规格都不行。
	var limitErr *PurchaseLimitError
	if _, err := create(skus[0], 1); !errors.As(err, &limitErr) || limitErr.Bought != 2 || limitErr.Limit != 2 {
		t.Fatalf("第 3 件应超出限购: %v", err)
	}
	if _, _, err := f.orders.CreateBatch(ctx, buyer, BatchOrderInput{Items: []BatchOrderItem{{SkuCode: skus[1].Code, Qty: 1}}, CurrencyCode: "CNY"}); !errors.As(err, &limitErr) {
		t.Fatalf("购物车下单同样受限购: %v", err)
	}
	if _, err := f.cart.Add(buyer, AddCartInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: "CNY"}); !errors.As(err, &limitErr) {
		t.Fatalf("加购同样受限购: %v", err)
	}
	st, err := productPurchaseStatus(f.db, buyer, prod)
	if err != nil || st.Bought != 2 || st.Remaining == nil || *st.Remaining != 0 || len(st.OwnedSkuIDs) != 2 {
		t.Fatalf("限购状态 = %+v %v", st, err)
	}

	// 关闭的订单不算：关掉一笔后又能买 1 件。
	if err := f.db.Model(&model.Order{}).Where("id = ?", first.ID).Update("status", model.OrderStatusClosed).Error; err != nil {
		t.Fatal(err)
	}
	// 赠送的不算。
	now := time.Now()
	gift := model.Order{Code: "GIFT-LIM", MerchantID: f.merchant.ID, ProductID: prod.ID, BuyerUserID: buyer, CurrencyID: f.cur.ID, CurrencyCode: "CNY",
		Subtotal: "0", TotalAmount: "0", Status: model.OrderStatusCompleted, Source: model.OrderSourceGift, PlacedAt: now, PaidAt: &now}
	f.db.Create(&gift)
	f.db.Create(&model.OrderItem{OrderID: gift.ID, SkuID: skus[0].ID, SkuCode: skus[0].Code, ProductName: prod.Name, Qty: 5,
		UnitBasePrice: "0", UnitPriceFinal: "0", LineTotal: "0"})
	if n, _ := boughtQty(f.db, buyer, prod.ID); n != 1 {
		t.Fatalf("关闭的与赠送的订单不计入限购: %d", n)
	}
	// 加购：购物车里的件数也算进去。
	if _, err := f.cart.Add(buyer, AddCartInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: "CNY"}); err != nil {
		t.Fatalf("还能加购 1 件: %v", err)
	}
	if _, err := f.cart.Add(buyer, AddCartInput{SkuCode: skus[1].Code, Qty: 1, CurrencyCode: "CNY"}); !errors.As(err, &limitErr) || limitErr.InCart != 1 {
		t.Fatalf("购物车里已有 1 件时不能再加: %v", err)
	}
	if _, err := create(skus[0], 1); err != nil {
		t.Fatalf("关闭一笔后能再买 1 件: %v", err)
	}

	// 不限购的商品照常。
	_, free := f.product(t, "lim-none", model.Product{}, "1")
	if _, err := create(free[0], 5); err != nil {
		t.Fatalf("不限购: %v", err)
	}
}

// 同一个人并发下单不会一起越过限购。
func TestPerUserLimitConcurrent(t *testing.T) {
	f := newLimitFixture(t)
	_, skus := f.product(t, "lim-c", model.Product{PerUserLimit: 1}, "0")
	buyer := f.buyer(t, "lim-c", "0")
	afterLimitCount = func() { time.Sleep(150 * time.Millisecond) }
	defer func() { afterLimitCount = nil }()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := f.orders.Create(context.Background(), buyer, CreateOrderInput{SkuCode: skus[0].Code, Qty: 1, CurrencyCode: "CNY"}); err == nil {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("限购 1 件，并发下单成功了 %d 笔", ok)
	}
}

// 免费领取：0 元规格一键下单、重复领取不建新单；收费规格不能领；受限购约束；实体商品不能一键领取。
func TestClaimFree(t *testing.T) {
	f := newLimitFixture(t)
	ctx := context.Background()
	prod, skus := f.product(t, "free-1", model.Product{}, "0", "6")
	buyer := f.buyer(t, "free-buyer", "100")

	res, err := f.orders.ClaimFree(ctx, buyer, skus[0].Code)
	if err != nil {
		t.Fatal(err)
	}
	o := res.Order
	if res.Already || o.Status != model.OrderStatusCompleted || o.PaidAt == nil || o.TotalAmount != "0" {
		t.Fatalf("免费领取 = %+v / %+v", res, o)
	}
	again, err := f.orders.ClaimFree(ctx, buyer, skus[0].Code)
	if err != nil || !again.Already || again.Order.Code != o.Code {
		t.Fatalf("重复领取应返回原订单: %+v %v", again, err)
	}
	var n int64
	f.db.Model(&model.Order{}).Where("buyer_user_id = ?", buyer).Count(&n)
	if n != 1 {
		t.Fatalf("重复领取不能建新单: %d", n)
	}
	st, _ := productPurchaseStatus(f.db, buyer, prod)
	if len(st.OwnedSkuIDs) != 1 || st.OwnedSkuIDs[0] != skus[0].ID || st.Remaining != nil {
		t.Fatalf("已有规格 = %+v", st)
	}
	// 收费规格不能免费领，正常下单可以。
	if _, err := f.orders.ClaimFree(ctx, buyer, skus[1].Code); !errors.Is(err, ErrFreeClaimNotFree) {
		t.Fatalf("收费规格: %v", err)
	}
	if paid, _, err := f.orders.Create(ctx, buyer, CreateOrderInput{SkuCode: skus[1].Code, Qty: 1, CurrencyCode: "CNY"}); err != nil || paid.PaidAt == nil {
		t.Fatalf("收费订单: %+v %v", paid, err)
	}

	// 限购同样约束免费领取（这里限购 1 件，领过一个规格后另一个免费规格也不能领了）。
	limited, ls := f.product(t, "free-lim", model.Product{PerUserLimit: 1}, "0", "0")
	if _, err := f.orders.ClaimFree(ctx, buyer, ls[0].Code); err != nil {
		t.Fatal(err)
	}
	var limitErr *PurchaseLimitError
	if _, err := f.orders.ClaimFree(ctx, buyer, ls[1].Code); !errors.As(err, &limitErr) {
		t.Fatalf("限购 1 件时第二个免费规格: %v", err)
	}
	_ = limited

	// 实体商品要地址，不能一键领取。
	_, phys := f.product(t, "free-phys", model.Product{ProductType: model.ProductTypePhysical}, "0")
	if _, err := f.orders.ClaimFree(ctx, buyer, phys[0].Code); !errors.Is(err, ErrFreeClaimPhysical) {
		t.Fatalf("实体商品: %v", err)
	}
}
