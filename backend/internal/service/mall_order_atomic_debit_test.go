package service

import (
	"context"
	"errors"
	"testing"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// NV-33：钱包扣款与写订单在同一个事务里。余额不足 → 整单回滚（没有订单、库存不占）；
// 请求在表单落库之后、扣款之前中断 → 要么扣款成功且订单有效，要么什么都没留下——
// 不会出现「已付款、未扣钱」的订单。
func TestOrderWalletDebitAtomicWithOrderCreate(t *testing.T) {
	useTempDatabase(t, "order_debit")
	f := newLimitFixture(t)
	if err := f.db.AutoMigrate(&model.FormSchema{}, &model.FormField{}, &model.OrderFormEntry{}, &model.OrderFormSubmission{}); err != nil {
		t.Fatal(err)
	}
	f.orders.AttachOrderForms(NewOrderForm(f.db, NewFormSchema(f.db)))
	_, skus := f.product(t, "debit-1", model.Product{}, "10")
	sku := skus[0]

	reserved := func() int {
		t.Helper()
		var row model.Sku
		if err := f.db.First(&row, sku.ID).Error; err != nil {
			t.Fatal(err)
		}
		return row.StockReserved
	}
	balance := func(uid uint) decimal.Decimal {
		t.Helper()
		var b model.CurrencyBalance
		if err := f.db.Where("user_id = ? AND currency_id = ?", uid, f.cur.ID).First(&b).Error; err != nil {
			t.Fatal(err)
		}
		return decimal.RequireFromString(b.Balance)
	}
	orders := func(uid uint) []model.Order {
		var rows []model.Order
		f.db.Where("buyer_user_id = ?", uid).Find(&rows)
		return rows
	}

	// 1) 余额不足：单件与购物车结算都整单回滚。
	poor := f.buyer(t, "debit-poor", "5")
	if _, _, err := f.orders.Create(context.Background(), poor, CreateOrderInput{SkuCode: sku.Code, Qty: 1, CurrencyCode: "CNY"}); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("create with low balance err = %v", err)
	}
	if _, _, err := f.orders.CreateBatch(context.Background(), poor, BatchOrderInput{CurrencyCode: "CNY",
		Items: []BatchOrderItem{{SkuCode: sku.Code, Qty: 1}}}); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("batch with low balance err = %v", err)
	}
	if rows := orders(poor); len(rows) != 0 {
		t.Fatalf("failed payment must not leave orders: %+v", rows)
	}
	if r := reserved(); r != 0 {
		t.Fatalf("stock_reserved = %d after failed payment", r)
	}

	// 2) 表单汇总落库后请求被取消（模拟客户端断开）。
	rich := f.buyer(t, "debit-rich", "100")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	armed := true
	if err := f.db.Callback().Create().After("gorm:create").Register("test:cancel_after_form_submission", func(d *gorm.DB) {
		if armed && d.Statement.Table == "order_form_submissions" {
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
	_, _, _ = f.orders.Create(ctx, rich, CreateOrderInput{SkuCode: sku.Code, Qty: 1, CurrencyCode: "CNY"})
	armed = false
	var spends int64
	f.db.Model(&model.CurrencyLedger{}).Where("user_id = ? AND kind = ?", rich, model.LedgerKindSpend).Count(&spends)
	paid := 0
	for _, o := range orders(rich) {
		if o.PaidAt != nil && o.Status != model.OrderStatusClosed {
			paid++
		}
	}
	switch {
	case paid == 1:
		if spends != 1 || !balance(rich).Equal(decimal.NewFromInt(90)) {
			t.Fatalf("paid-looking order without debit: spends=%d balance=%s", spends, balance(rich))
		}
	case paid == 0:
		if spends != 0 || !balance(rich).Equal(decimal.NewFromInt(100)) || reserved() != 0 {
			t.Fatalf("rolled back order must leave nothing: spends=%d balance=%s reserved=%d", spends, balance(rich), reserved())
		}
	default:
		t.Fatalf("unexpected paid orders: %d", paid)
	}

	// 3) 正常下单：扣款与订单都在。
	o, _, err := f.orders.Create(context.Background(), rich, CreateOrderInput{SkuCode: sku.Code, Qty: 1, CurrencyCode: "CNY"})
	if err != nil {
		t.Fatal(err)
	}
	var led model.CurrencyLedger
	if err := f.db.Where("ref_type = ? AND ref_id = ? AND kind = ?", "order", o.Code, model.LedgerKindSpend).First(&led).Error; err != nil {
		t.Fatalf("spend ledger for %s: %v", o.Code, err)
	}
}
