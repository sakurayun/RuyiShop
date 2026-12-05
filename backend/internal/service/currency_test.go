package service

import (
	"context"
	"os"
	"strconv"
	"sync"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// 这些测试需要一个可写的 Postgres 实例。
// 在环境变量 POSTGRES_TEST_DSN 设置时运行；否则跳过。
//
// 例：POSTGRES_TEST_DSN="host=localhost user=postgres password=postgres dbname=pointshop_test sslmode=disable"
//
// 跳过 SQLite：service.Apply 依赖 SELECT ... FOR UPDATE 与 ON CONFLICT DO NOTHING，
// SQLite 在并发场景表现不一致，会掩盖真实问题。

func newTestDB(t *testing.T) *gorm.DB {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// 干净环境：清掉本测试涉及的三张表数据
	if err := db.Migrator().DropTable(&model.CurrencyLedger{}, &model.CurrencyBalance{}, &model.Currency{}); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.AutoMigrate(&model.Currency{}, &model.CurrencyBalance{}, &model.CurrencyLedger{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_ledger_idempotent ` +
		`ON currency_ledgers (ref_type, ref_id, kind)`).Error; err != nil {
		t.Fatalf("idx: %v", err)
	}
	return db
}

func mkCurrency(t *testing.T, db *gorm.DB, code string, dp int) model.Currency {
	c := model.Currency{Code: code, Name: code, DecimalPlaces: dp, IsEnabled: true}
	if err := db.Create(&c).Error; err != nil {
		t.Fatalf("create currency: %v", err)
	}
	return c
}

// 充值 + 扣减；最终余额正确
func TestApply_RechargeAndSpend(t *testing.T) {
	db := newTestDB(t)
	svc := NewCurrency(db)
	cur := mkCurrency(t, db, "CNY", 2)

	ctx := context.Background()
	if _, err := svc.Apply(ctx, ApplyOpts{
		UserID: 1, CurrencyID: cur.ID, Kind: model.LedgerKindRecharge,
		Change: decimal.RequireFromString("100"), RefType: "topup", RefID: "tx1",
	}); err != nil {
		t.Fatalf("recharge: %v", err)
	}
	if _, err := svc.Apply(ctx, ApplyOpts{
		UserID: 1, CurrencyID: cur.ID, Kind: model.LedgerKindSpend,
		Change: decimal.RequireFromString("-30"), RefType: "order", RefID: "o1",
	}); err != nil {
		t.Fatalf("spend: %v", err)
	}
	var b model.CurrencyBalance
	db.Where("user_id=? AND currency_id=?", 1, cur.ID).First(&b)
	if b.Balance != "70" {
		t.Fatalf("balance = %s, want 70", b.Balance)
	}
}

// 余额不足时拒绝，错误返回 ErrInsufficientFunds
func TestApply_InsufficientFunds(t *testing.T) {
	db := newTestDB(t)
	svc := NewCurrency(db)
	cur := mkCurrency(t, db, "CNY", 2)
	ctx := context.Background()
	_, err := svc.Apply(ctx, ApplyOpts{
		UserID: 2, CurrencyID: cur.ID, Kind: model.LedgerKindSpend,
		Change: decimal.RequireFromString("-10"), RefType: "order", RefID: "x",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

// 幂等：相同 (ref_type, ref_id, kind) 调两次只动一次
func TestApply_Idempotent(t *testing.T) {
	db := newTestDB(t)
	svc := NewCurrency(db)
	cur := mkCurrency(t, db, "CNY", 2)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if _, err := svc.Apply(ctx, ApplyOpts{
			UserID: 3, CurrencyID: cur.ID, Kind: model.LedgerKindRecharge,
			Change: decimal.RequireFromString("50"), RefType: "topup", RefID: "dedup",
		}); err != nil {
			t.Fatalf("apply #%d: %v", i, err)
		}
	}
	var b model.CurrencyBalance
	db.Where("user_id=? AND currency_id=?", 3, cur.ID).First(&b)
	if b.Balance != "50" {
		t.Fatalf("balance = %s, want 50 (idempotent)", b.Balance)
	}
	var ledgerCount int64
	db.Model(&model.CurrencyLedger{}).Where("ref_type=? AND ref_id=?", "topup", "dedup").Count(&ledgerCount)
	if ledgerCount != 1 {
		t.Fatalf("ledger rows = %d, want 1", ledgerCount)
	}
}

// freeze → settle：balance 100 freeze 30 → balance 70 frozen 30；settle 30 → frozen 0
func TestApply_FreezeSettle(t *testing.T) {
	db := newTestDB(t)
	svc := NewCurrency(db)
	cur := mkCurrency(t, db, "CNY", 2)
	ctx := context.Background()

	must := func(opts ApplyOpts) {
		if _, err := svc.Apply(ctx, opts); err != nil {
			t.Fatalf("apply %s: %v", opts.Kind, err)
		}
	}
	must(ApplyOpts{UserID: 4, CurrencyID: cur.ID, Kind: model.LedgerKindRecharge,
		Change: decimal.RequireFromString("100"), RefType: "topup", RefID: "t"})
	must(ApplyOpts{UserID: 4, CurrencyID: cur.ID, Kind: model.LedgerKindFreeze,
		Change: decimal.RequireFromString("-30"), DeltaFroz: decimal.RequireFromString("30"),
		RefType: "order", RefID: "o-freeze"})

	var b model.CurrencyBalance
	db.Where("user_id=? AND currency_id=?", 4, cur.ID).First(&b)
	if b.Balance != "70" || b.Frozen != "30" {
		t.Fatalf("after freeze: balance=%s frozen=%s", b.Balance, b.Frozen)
	}

	must(ApplyOpts{UserID: 4, CurrencyID: cur.ID, Kind: model.LedgerKindSettle,
		Change: decimal.Zero, DeltaFroz: decimal.RequireFromString("-30"),
		RefType: "order", RefID: "o-settle"})

	db.Where("user_id=? AND currency_id=?", 4, cur.ID).First(&b)
	if b.Balance != "70" || b.Frozen != "0" {
		t.Fatalf("after settle: balance=%s frozen=%s", b.Balance, b.Frozen)
	}
}

// 并发扣减：100 个 goroutine 各扣 1，最终余额应为 0，不应出现负数
func TestApply_ConcurrentSpend(t *testing.T) {
	db := newTestDB(t)
	svc := NewCurrency(db)
	cur := mkCurrency(t, db, "CNY", 2)
	ctx := context.Background()

	if _, err := svc.Apply(ctx, ApplyOpts{
		UserID: 5, CurrencyID: cur.ID, Kind: model.LedgerKindRecharge,
		Change: decimal.RequireFromString("100"), RefType: "topup", RefID: "init",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = svc.Apply(ctx, ApplyOpts{
				UserID: 5, CurrencyID: cur.ID, Kind: model.LedgerKindSpend,
				Change:  decimal.RequireFromString("-1"),
				RefType: "order", RefID: "o" + strconv.Itoa(i),
			})
		}(i)
	}
	wg.Wait()

	var b model.CurrencyBalance
	db.Where("user_id=? AND currency_id=?", 5, cur.ID).First(&b)
	bal, _ := decimal.NewFromString(b.Balance)
	if bal.IsNegative() {
		t.Fatalf("balance went negative: %s", b.Balance)
	}
	if !bal.Equal(decimal.Zero) {
		t.Fatalf("balance = %s, want 0", b.Balance)
	}
	var n int64
	db.Model(&model.CurrencyLedger{}).Where("user_id=? AND kind=?", 5, model.LedgerKindSpend).Count(&n)
	if n != 100 {
		t.Fatalf("spend ledger rows = %d, want 100", n)
	}
}
