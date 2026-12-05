package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 后台「授权发放」撤销 / 恢复通过下单获得的授权，走真实 SQL，需要 POSTGRES_TEST_DSN。

// cleanupAppGrants 测试结束时删掉这些商品的入账与累计行：测试库是共享的，别的测试会 DROP products 让 ID 重新从小开始，
// 留下的入账会被新建的同 ID 商品「继承」，让断言「没有入账」的测试偶发失败。
func cleanupAppGrants(t *testing.T, db *gorm.DB, prods ...model.Product) {
	t.Helper()
	t.Cleanup(func() {
		for _, p := range prods {
			db.Where("product_id = ?", p.ID).Delete(&model.ProductAppEntitlementGrant{})
			db.Where("product_id = ?", p.ID).Delete(&model.ProductAppEntitlement{})
		}
	})
}

func paidOrderOf(t *testing.T, db *gorm.DB, prod model.Product, userID uint) model.Order {
	t.Helper()
	var o model.Order
	if err := db.Where("product_id = ? AND buyer_user_id = ?", prod.ID, userID).Order("id DESC").First(&o).Error; err != nil {
		t.Fatalf("order: %v", err)
	}
	return o
}

func orderGrantOf(t *testing.T, svc *AppService, prod model.Product, userID uint) AppGrantAdminRow {
	t.Helper()
	grants, err := svc.ListAppGrants(context.Background(), prod.ID, userID)
	if err != nil {
		t.Fatalf("grants: %v", err)
	}
	for _, g := range grants {
		if g.RefType == model.AppGrantRefOrder {
			return g
		}
	}
	t.Fatalf("no order grant in %+v", grants)
	return AppGrantAdminRow{}
}

func licenseActive(t *testing.T, svc *AppService, prod model.Product, userID uint) bool {
	t.Helper()
	v, err := svc.LicenseStatus(context.Background(), prod.Code, userID, "", "")
	if err != nil {
		t.Fatalf("license: %v", err)
	}
	return v.Active
}

// 撤销后客户端立刻看不到授权；买家打开订单详情、订单关闭再重开都不会把它带回来；
// 恢复后按原来的生效时间重新计入，到期时间与撤销前一致。
func TestSuspendAndRestoreOrderAppGrant(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("suspend"))
	cleanupAppGrants(t, db, prod)
	buyer := mkGrantUser(t, db, "buyer")
	admin := mkGrantUser(t, db, "admin")
	mkPaidOrder(t, db, prod, buyer.ID, 30*24*time.Hour)
	order := paidOrderOf(t, db, prod, buyer.ID)

	if !licenseActive(t, svc, prod, buyer.ID) {
		t.Fatal("下单后应有授权")
	}
	before, err := svc.appEntitlementAdminRow(ctx, prod.ID, AppGrantUser{ID: buyer.ID})
	if err != nil || before.ExpiresAt == nil {
		t.Fatalf("before: %+v %v", before, err)
	}
	g := orderGrantOf(t, svc, prod, buyer.ID)

	row, err := svc.SuspendOrderAppGrant(ctx, prod.ID, g.ID, admin.ID, AppGrantSuspendInput{Note: "  恶意退款  "})
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if row.Active || row.GrantCount != 0 || row.SuspendedCount != 1 {
		t.Fatalf("撤销后 = %+v", row)
	}
	if licenseActive(t, svc, prod, buyer.ID) {
		t.Fatal("撤销后客户端不应再有授权")
	}
	if _, err := svc.SuspendOrderAppGrant(ctx, prod.ID, g.ID, admin.ID, AppGrantSuspendInput{}); !errors.Is(err, ErrAppGrantSuspended) {
		t.Fatalf("重复撤销 err = %v", err)
	}

	// 流水里能看到撤销人和原因
	g = orderGrantOf(t, svc, prod, buyer.ID)
	if g.SuspendedAt == nil || g.SuspendNote != "恶意退款" || g.SuspendedBy == nil || g.SuspendedBy.ID != admin.ID || g.RevokedAt != nil {
		t.Fatalf("流水 = %+v", g)
	}
	// 全部授权都被撤销的用户仍留在列表里（可以找回来恢复）
	items, _, err := svc.ListAppEntitlements(ctx, prod.ID, "", 1, 20)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	found := false
	for _, it := range items {
		if it.User.ID == buyer.ID {
			found = it.SuspendedCount == 1 && it.GrantCount == 0
		}
	}
	if !found {
		t.Fatalf("列表里应当有被撤销的用户: %+v", items)
	}

	// 买家打开订单详情（惰性补发）不会解除撤销
	if err := grantAppEntitlementForOrder(db, &order, prod.ID); err != nil {
		t.Fatalf("lazy grant: %v", err)
	}
	if licenseActive(t, svc, prod, buyer.ID) {
		t.Fatal("惰性补发不应恢复被撤销的授权")
	}
	// 订单关闭再重开也不会
	if err := revokeAppGrantsForOrder(db, order.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	if err := grantAppEntitlementForOrder(db, &order, prod.ID); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if licenseActive(t, svc, prod, buyer.ID) {
		t.Fatal("订单重开不应恢复被撤销的授权")
	}

	row, err = svc.RestoreOrderAppGrant(ctx, prod.ID, g.ID)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !row.Active || row.GrantCount != 1 || row.SuspendedCount != 0 || row.ExpiresAt == nil || !row.ExpiresAt.Equal(*before.ExpiresAt) {
		t.Fatalf("恢复后 = %+v，撤销前 = %+v", row, before)
	}
	if !licenseActive(t, svc, prod, buyer.ID) {
		t.Fatal("恢复后客户端应重新有授权")
	}
	if _, err := svc.RestoreOrderAppGrant(ctx, prod.ID, g.ID); !errors.Is(err, ErrAppGrantNotSuspended) {
		t.Fatalf("重复恢复 err = %v", err)
	}
	g = orderGrantOf(t, svc, prod, buyer.ID)
	if g.SuspendedAt != nil || g.SuspendedBy != nil || g.SuspendNote != "" {
		t.Fatalf("恢复后流水 = %+v", g)
	}
}

// 订单已关闭时恢复：管理员的撤销解除了，但订单关闭的吊销还在，仍无授权；订单重开后才生效。
func TestRestoreOrderAppGrantWhileOrderClosed(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("suspend-closed"))
	cleanupAppGrants(t, db, prod)
	buyer := mkGrantUser(t, db, "buyer")
	mkPaidOrder(t, db, prod, buyer.ID, 7*24*time.Hour)
	order := paidOrderOf(t, db, prod, buyer.ID)
	licenseActive(t, svc, prod, buyer.ID) // 物化入账
	g := orderGrantOf(t, svc, prod, buyer.ID)

	if _, err := svc.SuspendOrderAppGrant(ctx, prod.ID, g.ID, 1, AppGrantSuspendInput{}); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if err := revokeAppGrantsForOrder(db, order.ID); err != nil {
		t.Fatalf("close: %v", err)
	}
	row, err := svc.RestoreOrderAppGrant(ctx, prod.ID, g.ID)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if row.Active || row.GrantCount != 0 {
		t.Fatalf("订单已关闭，恢复后仍不应生效: %+v", row)
	}
	if err := grantAppEntitlementForOrder(db, &order, prod.ID); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if !licenseActive(t, svc, prod, buyer.ID) {
		t.Fatal("订单重开后应生效")
	}
}

// 只有下单得到的授权能撤销；手动发放仍用「收回」；入账必须属于路由商品。
func TestSuspendOrderAppGrantOnlyForOrders(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("suspend-kind"))
	other := mkAppProduct(t, db, uniqueCode("suspend-other"))
	cleanupAppGrants(t, db, prod, other)
	buyer := mkGrantUser(t, db, "buyer")
	admin := mkGrantUser(t, db, "admin")

	if _, err := svc.ManualAppGrant(ctx, prod.ID, admin.ID, AppManualGrantInput{UserID: buyer.ID, Days: 3}); err != nil {
		t.Fatalf("manual: %v", err)
	}
	grants, err := svc.ListAppGrants(ctx, prod.ID, buyer.ID)
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants: %+v %v", grants, err)
	}
	if _, err := svc.SuspendOrderAppGrant(ctx, prod.ID, grants[0].ID, admin.ID, AppGrantSuspendInput{}); !errors.Is(err, ErrAppGrantNotOrder) {
		t.Fatalf("手动发放不能撤销: %v", err)
	}

	mkPaidOrder(t, db, prod, buyer.ID, 24*time.Hour)
	// 已有物化行时读授权不会重放历史订单：像付款时一样直接为订单入账。
	order := paidOrderOf(t, db, prod, buyer.ID)
	if err := grantAppEntitlementForOrder(db, &order, prod.ID); err != nil {
		t.Fatalf("order grant: %v", err)
	}
	g := orderGrantOf(t, svc, prod, buyer.ID)
	if _, err := svc.RevokeManualAppGrant(ctx, prod.ID, g.ID); !errors.Is(err, ErrAppGrantNotManual) {
		t.Fatalf("订单授权不能用「收回」: %v", err)
	}
	if _, err := svc.SuspendOrderAppGrant(ctx, other.ID, g.ID, admin.ID, AppGrantSuspendInput{}); !errors.Is(err, ErrAppGrantNotFound) {
		t.Fatalf("别的商品的入账: %v", err)
	}
	long := make([]rune, 201)
	for i := range long {
		long[i] = '字'
	}
	if _, err := svc.SuspendOrderAppGrant(ctx, prod.ID, g.ID, admin.ID, AppGrantSuspendInput{Note: string(long)}); !errors.Is(err, ErrAppGrantNoteTooLong) {
		t.Fatalf("原因过长: %v", err)
	}
	// 撤销订单授权后，手动发放的那笔照常生效
	row, err := svc.SuspendOrderAppGrant(ctx, prod.ID, g.ID, admin.ID, AppGrantSuspendInput{})
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}
	if !row.Active || row.GrantCount != 1 || row.TotalSeconds != 3*86400 || row.SuspendedCount != 1 {
		t.Fatalf("只剩手动发放的 3 天: %+v", row)
	}
}

// 订单详情页：被撤销的订单授权显示「已撤销」，恢复后回到有效。
func TestSuspendedOrderAppGrantInBuyerBundle(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	if err := db.AutoMigrate(&model.ProductAppAsset{}, &model.ProductAppRelease{}, &model.File{}, &model.FileScene{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("suspend-bundle"))
	cleanupAppGrants(t, db, prod)
	buyer := mkGrantUser(t, db, "buyer")
	mkPaidOrder(t, db, prod, buyer.ID, 30*24*time.Hour)
	order := paidOrderOf(t, db, prod, buyer.ID)

	bundle, err := svc.BuyerBundle(ctx, order.Code, buyer.ID, "https://shop.test")
	if err != nil {
		t.Fatalf("bundle: %v", err)
	}
	if len(bundle.Licenses) != 1 || !bundle.Licenses[0].Active || bundle.Licenses[0].Status != AppLicenseStatusActive {
		t.Fatalf("撤销前 = %+v", bundle.Licenses)
	}
	g := orderGrantOf(t, svc, prod, buyer.ID)
	if _, err := svc.SuspendOrderAppGrant(ctx, prod.ID, g.ID, 1, AppGrantSuspendInput{}); err != nil {
		t.Fatalf("suspend: %v", err)
	}
	bundle, err = svc.BuyerBundle(ctx, order.Code, buyer.ID, "https://shop.test")
	if err != nil {
		t.Fatalf("bundle: %v", err)
	}
	if len(bundle.Licenses) != 1 || bundle.Licenses[0].Active || bundle.Licenses[0].Status != AppLicenseStatusRevoked {
		t.Fatalf("撤销后 = %+v", bundle.Licenses)
	}
	if _, err := svc.RestoreOrderAppGrant(ctx, prod.ID, g.ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	bundle, err = svc.BuyerBundle(ctx, order.Code, buyer.ID, "https://shop.test")
	if err != nil {
		t.Fatalf("bundle: %v", err)
	}
	if len(bundle.Licenses) != 1 || !bundle.Licenses[0].Active || bundle.Licenses[0].Status != AppLicenseStatusActive {
		t.Fatalf("恢复后 = %+v", bundle.Licenses)
	}
}
