package service

import (
	"context"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 商家成员（任意角色）对开放的应用程序是合作创作者：免购买、无到期；商家停用或退出后按原授权计算。
func TestPartnerCreatorLicense(t *testing.T) {
	db := newLicenseTestDB(t)
	if err := db.AutoMigrate(&model.Merchant{}, &model.MerchantMember{}, &model.ProductAppEntitlement{}, &model.ProductAppEntitlementGrant{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// 与 database.Init 相同的累计授权唯一索引（空库上跑测试时也要有，upsert 依赖它们）
	for _, ddl := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_entitlement_user_product ON product_app_entitlements (user_id, product_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_grant_ref ON product_app_entitlement_grants (user_id, product_id, ref_type, ref_id)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatalf("index: %v", err)
		}
	}
	svc := NewMallApp(db, nil, nil)
	ctx := context.Background()
	stamp := time.Now().Format("150405.000000")
	prod := mkAppProduct(t, db, "test-partner-app-"+stamp)
	partnerCreatorApps[prod.Code] = true
	t.Cleanup(func() { delete(partnerCreatorApps, prod.Code) })

	userID := uint(700000000 + time.Now().UnixNano()%100000000) // unique per run: the test database is shared
	view, err := svc.OAuthAppLicense(ctx, userID, prod.Code, "")
	if err != nil {
		t.Fatalf("license: %v", err)
	}
	if view.Active || view.Identity != "" {
		t.Fatalf("非成员不应有授权: %+v", view)
	}

	merchant := model.Merchant{Code: "test-partner-" + stamp, Name: "测试商家", IsEnabled: true}
	if err := db.Create(&merchant).Error; err != nil {
		t.Fatalf("merchant: %v", err)
	}
	member := model.MerchantMember{MerchantID: merchant.ID, UserID: userID, Role: "staff"}
	if err := db.Create(&member).Error; err != nil {
		t.Fatalf("member: %v", err)
	}
	t.Cleanup(func() {
		db.Delete(&member)
		db.Delete(&merchant)
	})

	view, err = svc.OAuthAppLicense(ctx, userID, prod.Code, "")
	if err != nil {
		t.Fatalf("license: %v", err)
	}
	if !view.Active || !view.Permanent || view.ExpiresAt != nil || view.Identity != IdentityPartnerCreator || view.IdentityName != IdentityPartnerCreatorName {
		t.Fatalf("成员应是合作创作者: %+v", view)
	}
	if _, err := svc.entitledApp(ctx, prod.Code, userID, "", false); err != nil {
		t.Fatalf("合作创作者应能获取更新: %v", err)
	}

	id, err := svc.UserIdentity(ctx, userID)
	if err != nil {
		t.Fatalf("identity: %v", err)
	}
	if !id.PartnerCreator || len(id.Merchants) != 1 || id.Merchants[0].Role != "staff" || id.Identities[0] != IdentityPartnerCreator {
		t.Fatalf("%+v", id)
	}

	// 未开放的应用程序不受影响
	other := mkAppProduct(t, db, "test-other-app-"+stamp)
	if v, err := svc.OAuthAppLicense(ctx, userID, other.Code, ""); err != nil || v.Active || v.Identity != "" {
		t.Fatalf("其他应用不应开放: %+v %v", v, err)
	}

	// 商家停用 = 合作结束
	if err := db.Model(&merchant).Update("is_enabled", false).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	view, err = svc.OAuthAppLicense(ctx, userID, prod.Code, "")
	if err != nil {
		t.Fatalf("license: %v", err)
	}
	if view.Active || view.Identity != "" {
		t.Fatalf("商家停用后不应再有授权: %+v", view)
	}
	if id, _ := svc.UserIdentity(ctx, userID); id.PartnerCreator {
		t.Fatalf("商家停用后不应是合作创作者: %+v", id)
	}
}
