package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 后台「授权发放」走真实 SQL（JOIN / ILIKE / ON CONFLICT），需要 POSTGRES_TEST_DSN。

func newGrantAdminTestDB(t *testing.T) (*gorm.DB, *AppService) {
	t.Helper()
	db := newLicenseTestDB(t)
	protection, err := model.NewPhoneProtection(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Use(protection); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.ProductAppEntitlement{}, &model.ProductAppEntitlementGrant{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	for _, ddl := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_entitlement_user_product ON product_app_entitlements (user_id, product_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_grant_ref ON product_app_entitlement_grants (user_id, product_id, ref_type, ref_id)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("index: %v", err)
		}
	}
	return db, &AppService{db: db}
}

func mkGrantUser(t *testing.T, db *gorm.DB, name string) model.User {
	t.Helper()
	u := model.User{
		Username: fmt.Sprintf("%s_%d", name, time.Now().UnixNano()), Nickname: name,
		Email: fmt.Sprintf("%s_%d@test.local", name, time.Now().UnixNano()), PasswordHash: "x",
	}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

func uniqueCode(prefix string) string { return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano()) }

// 手动发放两次要叠加；返回的累计授权与 LicenseStatus 看到的一致。
func TestManualAppGrantStacksAndIsVisibleToLicense(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("grant-stack"))
	buyer := mkGrantUser(t, db, "buyer")
	admin := mkGrantUser(t, db, "admin")

	row, err := svc.ManualAppGrant(ctx, prod.ID, admin.ID, AppManualGrantInput{UserID: buyer.ID, Days: 30, Note: "月卡"})
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if !row.Active || row.Permanent || row.TotalSeconds != sec30d || row.GrantCount != 1 {
		t.Fatalf("第一次发放后 = %+v", row)
	}
	row, err = svc.ManualAppGrant(ctx, prod.ID, admin.ID, AppManualGrantInput{UserID: buyer.ID, Days: 1, Hours: 12})
	if err != nil {
		t.Fatalf("grant 2: %v", err)
	}
	want := sec30d + 36*3600
	if row.TotalSeconds != want || row.GrantCount != 2 {
		t.Fatalf("叠加后累计 = %d（%d 笔），want %d", row.TotalSeconds, row.GrantCount, want)
	}
	if got := row.ExpiresAt.Sub(*row.StartsAt); got != time.Duration(want)*time.Second {
		t.Fatalf("到期 - 开始 = %v, want %v", got, time.Duration(want)*time.Second)
	}

	view, err := svc.LicenseStatus(ctx, prod.Code, buyer.ID, "", "")
	if err != nil {
		t.Fatalf("license: %v", err)
	}
	if !view.Purchased || !view.Active || view.ExpiresAt == nil || !view.ExpiresAt.Equal(*row.ExpiresAt) {
		t.Fatalf("客户端看到的授权 = %+v, 后台 = %+v", view, row)
	}

	grants, err := svc.ListAppGrants(ctx, prod.ID, buyer.ID)
	if err != nil {
		t.Fatalf("list grants: %v", err)
	}
	if len(grants) != 2 || grants[0].RefType != model.AppGrantRefManual || grants[0].Operator == nil || grants[0].Operator.ID != admin.ID {
		t.Fatalf("流水 = %+v", grants)
	}
}

func TestManualAppGrantPermanent(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	prod := mkAppProduct(t, db, uniqueCode("grant-perm"))
	buyer := mkGrantUser(t, db, "buyer")
	row, err := svc.ManualAppGrant(context.Background(), prod.ID, 1, AppManualGrantInput{UserID: buyer.ID, Permanent: true})
	if err != nil {
		t.Fatalf("grant: %v", err)
	}
	if !row.Permanent || !row.Active || row.ExpiresAt != nil {
		t.Fatalf("永久发放 = %+v", row)
	}
}

func TestManualAppGrantValidation(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("grant-valid"))
	buyer := mkGrantUser(t, db, "buyer")
	long := make([]rune, 201)
	for i := range long {
		long[i] = '字'
	}
	cases := []struct {
		name string
		in   AppManualGrantInput
		want error
	}{
		{"零时长", AppManualGrantInput{UserID: buyer.ID}, ErrAppGrantDuration},
		{"负数", AppManualGrantInput{UserID: buyer.ID, Days: -1, Hours: 48}, ErrAppGrantDuration},
		{"超长", AppManualGrantInput{UserID: buyer.ID, Days: appManualGrantMaxDays + 1}, ErrAppGrantTooLong},
		{"天+小时超长", AppManualGrantInput{UserID: buyer.ID, Days: appManualGrantMaxDays, Hours: 1}, ErrAppGrantTooLong},
		{"备注过长", AppManualGrantInput{UserID: buyer.ID, Days: 1, Note: string(long)}, ErrAppGrantNoteTooLong},
		{"用户不存在", AppManualGrantInput{UserID: 999999999, Days: 1}, ErrAppGrantUserNotFound},
	}
	for _, c := range cases {
		if _, err := svc.ManualAppGrant(ctx, prod.ID, 1, c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
	var n int64
	db.Model(&model.ProductAppEntitlementGrant{}).Where("product_id = ?", prod.ID).Count(&n)
	if n != 0 {
		t.Fatalf("校验失败不应入账，实际 %d 笔", n)
	}
}

// 非应用程序分类的商品不能发放。
func TestManualAppGrantRejectsNonApplicationProduct(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	buyer := mkGrantUser(t, db, "buyer")
	other := model.Product{Code: uniqueCode("plain"), Name: "plain", ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed}
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.ManualAppGrant(context.Background(), other.ID, 1, AppManualGrantInput{UserID: buyer.ID, Days: 1}); !errors.Is(err, ErrAppGrantWrongProduct) {
		t.Fatalf("err = %v, want ErrAppGrantWrongProduct", err)
	}
}

// 收回：只收回 manual；C1——拿别的商品的 :id 收回返回 NotFound 且不动数据；不能重复收回。
func TestRevokeManualAppGrant(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("grant-revoke"))
	otherProd := mkAppProduct(t, db, uniqueCode("grant-revoke-other"))
	buyer := mkGrantUser(t, db, "buyer")

	if _, err := svc.ManualAppGrant(ctx, prod.ID, 1, AppManualGrantInput{UserID: buyer.ID, Days: 30}); err != nil {
		t.Fatalf("grant: %v", err)
	}
	if _, err := svc.ManualAppGrant(ctx, prod.ID, 1, AppManualGrantInput{UserID: buyer.ID, Days: 5}); err != nil {
		t.Fatalf("grant 2: %v", err)
	}
	grants, _ := svc.ListAppGrants(ctx, prod.ID, buyer.ID)
	target := grants[0] // 最近一笔（5 天）

	if _, err := svc.RevokeManualAppGrant(ctx, otherProd.ID, target.ID); !errors.Is(err, ErrAppGrantNotFound) {
		t.Fatalf("跨商品收回 err = %v, want ErrAppGrantNotFound", err)
	}
	row, err := svc.RevokeManualAppGrant(ctx, prod.ID, target.ID)
	if err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if row.TotalSeconds != sec30d || row.GrantCount != 1 || !row.Active {
		t.Fatalf("收回后累计 = %+v, want 只剩 30 天", row)
	}
	if _, err := svc.RevokeManualAppGrant(ctx, prod.ID, target.ID); !errors.Is(err, ErrAppGrantRevoked) {
		t.Fatalf("重复收回 err = %v, want ErrAppGrantRevoked", err)
	}

	order := model.ProductAppEntitlementGrant{
		UserID: buyer.ID, ProductID: prod.ID, RefType: model.AppGrantRefOrder, RefID: "order-1",
		Seconds: sec30d, EffectiveAt: time.Now(),
	}
	if err := db.Create(&order).Error; err != nil {
		t.Fatalf("create order grant: %v", err)
	}
	if _, err := svc.RevokeManualAppGrant(ctx, prod.ID, order.ID); !errors.Is(err, ErrAppGrantNotManual) {
		t.Fatalf("收回订单入账 err = %v, want ErrAppGrantNotManual", err)
	}
}

// 不带关键字只列有过入账的用户；带关键字在全部用户中搜索（含从未授权的），% 按字面匹配。
func TestListAppEntitlementsAndSearchUsers(t *testing.T) {
	db, svc := newGrantAdminTestDB(t)
	ctx := context.Background()
	prod := mkAppProduct(t, db, uniqueCode("grant-list"))
	alice := mkGrantUser(t, db, "alice")
	bob := mkGrantUser(t, db, "bob")
	idle := mkGrantUser(t, db, "idle")
	never := mkGrantUser(t, db, "nevergranted")
	phone := fmt.Sprintf("139%08d", time.Now().UnixNano()%100000000)
	if err := db.Model(&never).Update("phone", phone).Error; err != nil {
		t.Fatalf("set phone: %v", err)
	}
	// 只查过授权、没有入账的空行（客户端第一次登录会建出来）不应出现在默认列表里。
	if err := db.Create(&model.ProductAppEntitlement{UserID: idle.ID, ProductID: prod.ID, RecomputedAt: time.Now()}).Error; err != nil {
		t.Fatalf("create empty row: %v", err)
	}
	for _, u := range []model.User{alice, bob} {
		if _, err := svc.ManualAppGrant(ctx, prod.ID, 1, AppManualGrantInput{UserID: u.ID, Days: 7}); err != nil {
			t.Fatalf("grant: %v", err)
		}
	}

	items, total, err := svc.ListAppEntitlements(ctx, prod.ID, "", 1, 20)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if total != 2 || len(items) != 2 || items[0].User.ID != bob.ID {
		t.Fatalf("默认列表 total=%d items=%+v（应只有 alice/bob，最近变动的 bob 在前）", total, items)
	}
	items, total, _ = svc.ListAppEntitlements(ctx, prod.ID, "alice", 1, 20)
	if total != 1 || items[0].User.ID != alice.ID || items[0].GrantCount != 1 || !items[0].Active {
		t.Fatalf("按昵称过滤 = %+v", items)
	}
	items, total, _ = svc.ListAppEntitlements(ctx, prod.ID, fmt.Sprint(bob.ID), 1, 20)
	if total < 1 || items[0].User.ID != bob.ID {
		t.Fatalf("按 ID 过滤 = %+v", items)
	}
	if _, total, _ = svc.ListAppEntitlements(ctx, prod.ID, "%", 1, 20); total != 0 {
		t.Fatalf("%% 应按字面匹配，实际命中 %d", total)
	}

	// 搜索覆盖从未授权的用户：按昵称、ID、手机号都能找到，且标记为无授权。
	for _, kw := range []string{"nevergranted", fmt.Sprint(never.ID), phone} {
		items, total, err = svc.ListAppEntitlements(ctx, prod.ID, kw, 1, 20)
		if err != nil {
			t.Fatalf("search %q: %v", kw, err)
		}
		var hit *AppEntitlementAdminRow
		for i := range items {
			if items[i].User.ID == never.ID {
				hit = &items[i]
			}
		}
		if hit == nil || hit.GrantCount != 0 || hit.Active || hit.Permanent {
			t.Fatalf("搜索 %q 应列出未授权用户: total=%d items=%+v", kw, total, items)
		}
	}
	// 只有空授权行的用户，搜索时同样按「未授权」列出。
	items, _, _ = svc.ListAppEntitlements(ctx, prod.ID, "idle", 1, 20)
	if len(items) != 1 || items[0].User.ID != idle.ID || items[0].GrantCount != 0 {
		t.Fatalf("搜索空授权行用户 = %+v", items)
	}

	// 发放对象搜索：单字也能搜，手机号可精确匹配。
	users, err := svc.SearchAppGrantUsers(ctx, prod.ID, "a")
	if err != nil || len(users) == 0 {
		t.Fatalf("单字搜索: users=%v err=%v", users, err)
	}
	users, _ = svc.SearchAppGrantUsers(ctx, prod.ID, alice.Username)
	if len(users) != 1 || users[0].ID != alice.ID {
		t.Fatalf("按用户名搜索 = %+v", users)
	}
	users, _ = svc.SearchAppGrantUsers(ctx, prod.ID, phone)
	if len(users) != 1 || users[0].ID != never.ID {
		t.Fatalf("按手机号搜索 = %+v", users)
	}
	users, _ = svc.SearchAppGrantUsers(ctx, prod.ID, fmt.Sprint(idle.ID))
	found := false
	for _, u := range users {
		found = found || u.ID == idle.ID
	}
	if !found {
		t.Fatalf("按 ID 搜索应包含 idle: %+v", users)
	}
	if users, _ = svc.SearchAppGrantUsers(ctx, prod.ID, "  "); len(users) != 0 {
		t.Fatalf("空关键字不搜索: %+v", users)
	}

	// 给从未有过任何授权的用户发放：发放后出现在默认列表。
	row, err := svc.ManualAppGrant(ctx, prod.ID, 1, AppManualGrantInput{UserID: never.ID, Days: 3})
	if err != nil || !row.Active || row.GrantCount != 1 {
		t.Fatalf("给未授权用户发放: row=%+v err=%v", row, err)
	}
	if _, total, _ = svc.ListAppEntitlements(ctx, prod.ID, "", 1, 20); total != 3 {
		t.Fatalf("发放后默认列表应有 3 人，实际 %d", total)
	}
}
