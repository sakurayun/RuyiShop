package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// NV-46：导出要拿到全部匹配的订单。ListEnriched 单页超过 200 会被重置成 20，
// 旧的导出一次请求 5000 条，实际只导出了最新的 20 条。
func TestForEachExportRowPagesThroughAllOrders(t *testing.T) {
	db := newOrderSummaryDB(t)
	merchant := model.Merchant{Code: "exp", Name: "导出店"}
	buyer := model.User{Username: "buyer-exp", PasswordHash: "x"}
	for _, row := range []any{&merchant, &buyer} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	product := model.Product{MerchantID: merchant.ID, Code: "pexp", Name: "导出商品"}
	if err := db.Create(&product).Error; err != nil {
		t.Fatal(err)
	}
	const n = orderExportPageSize*2 + 7
	orders := make([]model.Order, 0, n)
	for i := 0; i < n; i++ {
		orders = append(orders, model.Order{
			Code: fmt.Sprintf("EXP-%04d", i), MerchantID: merchant.ID, ProductID: product.ID, BuyerUserID: buyer.ID,
			CurrencyID: 1, CurrencyCode: "CNY", Subtotal: "1", TotalAmount: "1",
			Status: "in_progress", PlacedAt: time.Now(), Note: "=1+1",
		})
	}
	if err := db.CreateInBatches(&orders, 100).Error; err != nil {
		t.Fatal(err)
	}

	svc := &OrderService{db: db}
	seen := map[string]bool{}
	truncated, err := svc.ForEachExportRow(OrderListInput{MerchantID: merchant.ID}, func(r OrderListRow) error {
		if seen[r.Code] {
			t.Fatalf("order %s exported twice", r.Code)
		}
		seen[r.Code] = true
		return nil
	})
	if err != nil || truncated {
		t.Fatalf("ForEachExportRow err=%v truncated=%v", err, truncated)
	}
	if len(seen) != n {
		t.Fatalf("exported %d orders, want %d", len(seen), n)
	}
}
