package handler

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
)

// D 组（授权生命周期）回归：完整建表 + seed 的临时库（newScopeEnv），测试结束删库。

func (e *scopeEnv) testCurrency() model.Currency {
	e.t.Helper()
	c := model.Currency{Code: "TST", Name: "测试币", DecimalPlaces: 2, IsEnabled: true}
	e.create(&c)
	return c
}

// pricedProduct 店铺下一件上架的虚拟商品，每个价格一个可售 SKU（库存 100）。
func (e *scopeEnv) pricedProduct(merchantID uint, code string, cur model.Currency, categoryID *uint, prices ...string) (model.Product, []model.Sku) {
	e.t.Helper()
	p := model.Product{MerchantID: merchantID, Code: code, Name: "商品 " + code, ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusListed, SpecSnapshot: "{}", CategoryID: categoryID}
	e.create(&p)
	skus := make([]model.Sku, 0, len(prices))
	for i, price := range prices {
		sk := model.Sku{ProductID: p.ID, Code: fmt.Sprintf("%s-%d", code, i), ComboHash: fmt.Sprintf("%s%d", code, i),
			Status: model.SkuStatusActive, ExtraMeta: "{}", StockTotal: 100}
		e.create(&sk)
		e.create(&model.SkuPrice{SkuID: sk.ID, CurrencyID: cur.ID, Price: price, IsEnabled: true})
		skus = append(skus, sk)
	}
	return p, skus
}

// paidOrder 买家已付款、已完成的订单（带一条订单明细）。
func (e *scopeEnv) paidOrder(buyer uint, p model.Product, sku model.Sku, status string) model.Order {
	e.t.Helper()
	e.seq++
	paid := time.Now().Add(-2 * time.Hour).Truncate(time.Microsecond)
	o := model.Order{Code: fmt.Sprintf("LCD%06d", e.seq), MerchantID: p.MerchantID, ProductID: p.ID, BuyerUserID: buyer,
		Status: status, Subtotal: "1", TotalAmount: "1", CurrencyCode: "TST", PlacedAt: paid, PaidAt: &paid}
	e.create(&o)
	e.create(&model.OrderItem{OrderID: o.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: p.Name, Qty: 1,
		UnitBasePrice: "1", UnitPriceFinal: "1", LineTotal: "1"})
	return o
}

// NV-32：关单（后台关闭 / 退款收回）清掉 paid_at 并留存原值；附件下载、订单资源等所有已购判定都不再放行；
// 旧数据里关闭但 paid_at 还在的订单同样不算已付款；订单改回有效后恢复原付款时间与权益。
func TestClosedOrderLosesPurchaseEverywhere(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("lc-close")
	cur := e.testCurrency()
	buyer := e.user("lc-buyer", "")
	p, skus := e.pricedProduct(shop.ID, "lc-close-p", cur, nil, "1")
	att := model.ProductAttachment{ProductID: p.ID, Name: "源文件.zip", URL: "/api/v1/files/x", RequiresPurchase: true}
	e.create(&att)
	o := e.paidOrder(buyer.ID, p, skus[0], model.OrderStatusCompleted)

	downloads := service.NewMallAttachmentDownload(e.db)
	orders := service.NewMallOrder(e.db, service.NewMallPricing(e.db), service.NewCurrency(e.db))
	ctx := context.Background()
	if d := downloads.Authorize(&att, buyer.ID); d != service.DownloadAllow {
		t.Fatalf("paid order download = %v", d)
	}
	if a, err := orders.ListOrderAssets(o.Code, buyer.ID); err != nil || !a.Paid {
		t.Fatalf("paid order assets = %+v %v", a, err)
	}

	if _, err := orders.AdminSetStatus(ctx, o.Code, model.OrderStatusClosed); err != nil {
		t.Fatal(err)
	}
	var closed model.Order
	e.db.First(&closed, o.ID)
	if closed.PaidAt != nil || closed.PaidAtBeforeClose == nil || !closed.PaidAtBeforeClose.Equal(*o.PaidAt) || service.OrderIsPaid(&closed) {
		t.Fatalf("closed order = paid %v before %v", closed.PaidAt, closed.PaidAtBeforeClose)
	}
	if d := downloads.Authorize(&att, buyer.ID); d != service.DownloadDenyNotPurchased {
		t.Fatalf("closed order download = %v", d)
	}
	if a, err := orders.ListOrderAssets(o.Code, buyer.ID); err != nil || a.Paid {
		t.Fatalf("closed order assets = %+v %v", a, err)
	}

	// 旧数据：关闭了但 paid_at 还留着。
	legacyBuyer := e.user("lc-legacy", "")
	legacy := e.paidOrder(legacyBuyer.ID, p, skus[0], model.OrderStatusClosed)
	if d := downloads.Authorize(&att, legacyBuyer.ID); d != service.DownloadDenyNotPurchased {
		t.Fatalf("legacy closed order with paid_at download = %v", d)
	}
	if a, err := orders.ListOrderAssets(legacy.Code, legacyBuyer.ID); err != nil || a.Paid {
		t.Fatalf("legacy closed order assets = %+v %v", a, err)
	}

	// 订单恢复有效：付款时间回到原值，下载恢复。
	if _, err := orders.AdminSetStatus(ctx, o.Code, model.OrderStatusCompleted); err != nil {
		t.Fatal(err)
	}
	var reopened model.Order
	e.db.First(&reopened, o.ID)
	if reopened.PaidAt == nil || !reopened.PaidAt.Equal(*o.PaidAt) {
		t.Fatalf("reopened paid_at = %v want %v", reopened.PaidAt, o.PaidAt)
	}
	if d := downloads.Authorize(&att, buyer.ID); d != service.DownloadAllow {
		t.Fatalf("reopened order download = %v", d)
	}
}

// NV-34：已发布礼品批次删掉应用商品后，收件人这件商品的 psapp_ 许可证与订单入账立即吊销；
// 删光后订单按统一关单处理（清 paid_at、收回全部授权）。
func TestGiftBatchRemovalRevokesAppAccess(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("lc-gift")
	cur := e.testCurrency()
	admin := e.user("lc-gift-admin", "")
	e.member(admin.ID, shop.ID, model.MerchantRoleAdmin)
	e.user("lc-gift-winner", "3001")

	var appCat model.ProductCategory
	if err := e.db.Where("code = ?", service.ReservedApplicationCategoryCode).First(&appCat).Error; err != nil {
		appCat = model.ProductCategory{Code: service.ReservedApplicationCategoryCode, Name: "应用程序", IsEnabled: true}
		e.create(&appCat)
	}
	appP, appSkus := e.pricedProduct(shop.ID, "lc-gift-app", cur, &appCat.ID, "0")
	_, vSkus := e.pricedProduct(shop.ID, "lc-gift-virtual", cur, nil, "0")

	svc := service.NewBatchOrder(e.db, nil)
	task, err := svc.CreateTask(admin.ID, service.CreateTaskInput{Name: "lc", MerchantID: shop.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ImportRecipients(task.ID, []service.RecipientInput{{BiliUID: "3001"}}, true, admin.ID); err != nil {
		t.Fatal(err)
	}
	d, err := svc.GetTask(task.ID)
	if err != nil || len(d.Recipients) != 1 {
		t.Fatalf("recipients = %+v %v", d, err)
	}
	rid := d.Recipients[0].ID
	if _, err := svc.AddItems(task.ID, service.AddItemsInput{RecipientIDs: []uint{rid},
		Items: []service.AddItemSku{{SkuCode: appSkus[0].Code, Qty: 1}, {SkuCode: vSkus[0].Code, Qty: 1}}}, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Publish(task.ID); err != nil {
		t.Fatal(err)
	}
	var rec model.BatchOrderRecipient
	if err := e.db.First(&rec, rid).Error; err != nil || rec.OrderID == 0 {
		t.Fatalf("recipient order: %+v %v", rec, err)
	}
	activeLicenses := func() int64 {
		var n int64
		e.db.Model(&model.ProductAppLicense{}).Where("order_id = ? AND product_id = ? AND revoked_at IS NULL", rec.OrderID, appP.ID).Count(&n)
		return n
	}
	activeGrants := func() int64 {
		var n int64
		e.db.Model(&model.ProductAppEntitlementGrant{}).Where("order_id = ? AND product_id = ? AND revoked_at IS NULL", rec.OrderID, appP.ID).Count(&n)
		return n
	}
	if activeLicenses() != 1 || activeGrants() != 1 {
		t.Fatalf("published gift must license the app: licenses=%d grants=%d", activeLicenses(), activeGrants())
	}

	itemOf := func(skuID uint) uint {
		var it model.BatchOrderItem
		if err := e.db.Where("task_id = ? AND sku_id = ?", task.ID, skuID).First(&it).Error; err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	// A：删掉应用项，虚拟项还在。
	if err := svc.RemoveItem(task.ID, itemOf(appSkus[0].ID)); err != nil {
		t.Fatal(err)
	}
	if activeLicenses() != 0 || activeGrants() != 0 {
		t.Fatalf("removed app item must revoke: licenses=%d grants=%d", activeLicenses(), activeGrants())
	}
	var order model.Order
	e.db.First(&order, rec.OrderID)
	if order.Status == model.OrderStatusClosed || !service.OrderIsPaid(&order) {
		t.Fatalf("order with remaining items must stay valid: %+v", order)
	}
	// B：再删掉最后一项：订单关闭、付款时间清空。
	if err := svc.RemoveItem(task.ID, itemOf(vSkus[0].ID)); err != nil {
		t.Fatal(err)
	}
	var emptied model.Order
	e.db.First(&emptied, rec.OrderID)
	if emptied.Status != model.OrderStatusClosed || emptied.PaidAt != nil || emptied.PaidAtBeforeClose == nil {
		t.Fatalf("emptied gift order = %+v", emptied)
	}
}

// NV-35：店铺被平台停用后，商品详情按不存在处理，试算无效，下单 / 购物车结算 / 免费领取 / 加购都拒绝；
// 重新启用后恢复。
func TestSuspendedShopStopsSelling(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("lc-suspend")
	cur := e.testCurrency()
	buyer := e.user("lc-suspend-buyer", "")
	e.create(&model.CurrencyBalance{UserID: buyer.ID, CurrencyID: cur.ID, Balance: "100", Frozen: "0"})
	p, skus := e.pricedProduct(shop.ID, "lc-suspend-p", cur, nil, "10", "0")
	paid, free := skus[0], skus[1]

	products := service.NewMallProduct(e.db)
	pricing := service.NewMallPricing(e.db)
	orders := service.NewMallOrder(e.db, pricing, service.NewCurrency(e.db))
	cart := service.NewCart(e.db, pricing)
	ctx := context.Background()
	if pv, err := pricing.Preview(service.PreviewInput{SkuCode: paid.Code, Qty: 1, CurrencyCode: cur.Code}); err != nil || !pv.Valid {
		t.Fatalf("preview before suspension = %+v %v", pv, err)
	}

	if err := service.NewMallMerchant(e.db).SetEnabled(shop.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := products.ResolvePublic(shop.Code, p.Code); !errors.Is(err, service.ErrProductNotFound) {
		t.Fatalf("resolve in suspended shop = %v", err)
	}
	if _, err := products.ResolvePublic("", p.Code); !errors.Is(err, service.ErrProductNotFound) {
		t.Fatalf("global resolve of suspended shop's product = %v", err)
	}
	if _, err := products.GetFull(shop.Code, p.Code); !errors.Is(err, service.ErrProductNotFound) {
		t.Fatalf("full detail of suspended shop = %v", err)
	}
	pv, err := pricing.Preview(service.PreviewInput{SkuCode: paid.Code, Qty: 1, CurrencyCode: cur.Code})
	if err != nil || pv.Valid {
		t.Fatalf("preview in suspended shop = %+v %v", pv, err)
	}
	if _, _, err := orders.Create(ctx, buyer.ID, service.CreateOrderInput{SkuCode: paid.Code, Qty: 1, CurrencyCode: cur.Code}); !errors.Is(err, service.ErrOrderInvalid) {
		t.Fatalf("create in suspended shop = %v", err)
	}
	if _, _, err := orders.CreateBatch(ctx, buyer.ID, service.BatchOrderInput{CurrencyCode: cur.Code,
		Items: []service.BatchOrderItem{{SkuCode: paid.Code, Qty: 1}}}); !errors.Is(err, service.ErrOrderInvalid) {
		t.Fatalf("batch in suspended shop = %v", err)
	}
	if _, err := orders.ClaimFree(ctx, buyer.ID, free.Code); err == nil {
		t.Fatal("free claim in suspended shop must fail")
	}
	if _, err := cart.Add(buyer.ID, service.AddCartInput{SkuCode: paid.Code, Qty: 1, CurrencyCode: cur.Code}); err == nil {
		t.Fatal("add to cart in suspended shop must fail")
	}
	var n, spends int64
	e.db.Model(&model.Order{}).Where("buyer_user_id = ?", buyer.ID).Count(&n)
	e.db.Model(&model.CurrencyLedger{}).Where("user_id = ? AND kind = ?", buyer.ID, model.LedgerKindSpend).Count(&spends)
	if n != 0 || spends != 0 {
		t.Fatalf("suspended shop created orders=%d spends=%d", n, spends)
	}

	if err := service.NewMallMerchant(e.db).SetEnabled(shop.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := orders.Create(ctx, buyer.ID, service.CreateOrderInput{SkuCode: paid.Code, Qty: 1, CurrencyCode: cur.Code}); err != nil {
		t.Fatalf("create after re-enabling = %v", err)
	}
}

// NV-36：评价必须关联调用者本人已完成、且包含该商品（与规格）的订单；别人不能占别人订单的评价位。
func TestReviewRequiresOwnCompletedOrder(t *testing.T) {
	e := newScopeEnv(t)
	shop := e.shop("lc-review")
	cur := e.testCurrency()
	a := e.user("lc-review-a", "")
	b := e.user("lc-review-b", "")
	p, pSkus := e.pricedProduct(shop.ID, "lc-review-p", cur, nil, "1")
	q, _ := e.pricedProduct(shop.ID, "lc-review-q", cur, nil, "1")
	oa := e.paidOrder(a.ID, p, pSkus[0], model.OrderStatusCompleted)
	running := e.paidOrder(a.ID, p, pSkus[0], model.OrderStatusInProgress)

	qa := service.NewMallQA(e.db)
	submit := func(productID, uid uint, orderID *uint, skuID *uint) error {
		_, err := qa.Submit(productID, uid, service.ReviewSubmitInput{OrderID: orderID, SkuID: skuID, Rating: 5, Content: "很好用的商品，推荐"})
		return err
	}
	ptr := func(v uint) *uint { return &v }
	cases := []struct {
		name    string
		product uint
		uid     uint
		order   *uint
		sku     *uint
	}{
		{"no order", p.ID, b.ID, nil, nil},
		{"someone else's order", p.ID, b.ID, ptr(oa.ID), ptr(pSkus[0].ID)},
		{"order without this product", q.ID, b.ID, ptr(oa.ID), ptr(pSkus[0].ID)},
		{"own order, other product", q.ID, a.ID, ptr(oa.ID), nil},
		{"own order not completed", p.ID, a.ID, ptr(running.ID), nil},
		{"sku not in order", p.ID, a.ID, ptr(oa.ID), ptr(pSkus[0].ID + 999)},
	}
	for _, c := range cases {
		if err := submit(c.product, c.uid, c.order, c.sku); !errors.Is(err, service.ErrReviewNeedsOrder) {
			t.Fatalf("%s: err = %v", c.name, err)
		}
	}
	var n int64
	e.db.Model(&model.ProductReview{}).Count(&n)
	if n != 0 {
		t.Fatalf("rejected reviews created %d rows", n)
	}
	// 买家本人：可以评（规格由订单推出），同一订单 / 规格只能评一次。
	if err := submit(p.ID, a.ID, ptr(oa.ID), nil); err != nil {
		t.Fatalf("buyer review: %v", err)
	}
	var row model.ProductReview
	e.db.Where("reviewer_user_id = ?", a.ID).First(&row)
	if row.SkuID == nil || *row.SkuID != pSkus[0].ID || row.OrderID == nil || *row.OrderID != oa.ID {
		t.Fatalf("review row = %+v", row)
	}
	if err := submit(p.ID, a.ID, ptr(oa.ID), ptr(pSkus[0].ID)); err == nil {
		t.Fatal("second review of the same order/sku must fail")
	}
}
