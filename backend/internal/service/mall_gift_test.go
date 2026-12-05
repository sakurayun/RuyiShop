package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/model"
)

// newGiftTest 独立 schema 里建好订单、商品、应用授权相关的表。
func newGiftTest(t *testing.T) (*GiftService, *gorm.DB) {
	t.Helper()
	db := newSchemaTestDB(t)
	if err := db.AutoMigrate(&model.ProductCategory{}, &model.Product{}, &model.Sku{}, &model.SkuOption{}, &model.SpecAxis{},
		&model.SpecOption{}, &model.Order{}, &model.OrderItem{}, &model.OrderAddress{}, &model.UserAddress{}, &model.User{},
		&model.ProductAppLicense{}, &model.ProductAppEntitlement{}, &model.ProductAppEntitlementGrant{}, &model.ProductGift{},
		&model.ProductMedia{}); err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_entitlement_user_product ON product_app_entitlements (user_id, product_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_grant_ref ON product_app_entitlement_grants (user_id, product_id, ref_type, ref_id)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			t.Fatal(err)
		}
	}
	return NewGift(db), db
}

func mkGiftUser(t *testing.T, db *gorm.DB, nick string) model.User {
	t.Helper()
	name := "g" + uuid.NewString()[:8]
	u := model.User{Username: name, Email: name + "@t.local", Nickname: nick, PasswordHash: "x", Status: 1}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	return u
}

func mkGiftProduct(t *testing.T, db *gorm.DB, catCode, typ string) (model.Product, model.Sku) {
	t.Helper()
	var cat model.ProductCategory
	if err := db.Where("code = ?", catCode).First(&cat).Error; err != nil {
		cat = model.ProductCategory{Code: catCode, Name: catCode, IsEnabled: true}
		if err := db.Create(&cat).Error; err != nil {
			t.Fatal(err)
		}
	}
	code := "gp-" + uuid.NewString()[:8]
	p := model.Product{MerchantID: 1, Code: code, Name: "赠品" + code, CategoryID: &cat.ID, ProductType: typ,
		Status: model.ProductStatusListed, SpecSnapshot: "{}"}
	if err := db.Create(&p).Error; err != nil {
		t.Fatal(err)
	}
	sku := model.Sku{ProductID: p.ID, Code: code + "-a", ComboHash: "a", Status: model.SkuStatusActive}
	if err := db.Create(&sku).Error; err != nil {
		t.Fatal(err)
	}
	return p, sku
}

func orderOf(t *testing.T, db *gorm.DB, code string) model.Order {
	t.Helper()
	var o model.Order
	if err := db.Where("code = ?", code).First(&o).Error; err != nil {
		t.Fatal(err)
	}
	return o
}

// 应用程序：按时长赠送 → 生成赠送订单、授权按赠送时长生效；撤销 → 订单关闭、授权收回、不能改状态重新生效。
func TestGiftAppTimedAndRevoke(t *testing.T) {
	g, db := newGiftTest(t)
	ctx := context.Background()
	admin, user := mkGiftUser(t, db, "店长"), mkGiftUser(t, db, "粉丝")
	prod, sku := mkGiftProduct(t, db, ReservedApplicationCategoryCode, model.ProductTypeVirtual)
	apps := &AppService{db: db}

	if _, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: user.ID}); err == nil || !strings.Contains(err.Error(), "时长") {
		t.Fatalf("no duration and not permanent err = %v", err)
	}
	v, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: user.ID, SkuID: sku.ID, Days: 30, Note: "活动奖励"})
	if err != nil {
		t.Fatalf("gift: %v", err)
	}
	if v.Status != model.GiftStatusActive || v.Permanent || v.DurationSeconds != 30*86400 || v.ExpiresAt == nil ||
		v.Recipient.Nickname != "粉丝" || v.Granter == nil || v.Granter.ID != admin.ID || v.SkuCode != sku.Code {
		t.Fatalf("gift view = %+v", v)
	}
	o := orderOf(t, db, v.OrderCode)
	if o.Source != model.OrderSourceGift || o.BuyerUserID != user.ID || o.Status != model.OrderStatusCompleted || o.PaidAt == nil ||
		o.TotalAmount != "0.00" && o.TotalAmount != "0" || !strings.Contains(o.Note, "30 天") || !strings.Contains(o.Note, "活动奖励") {
		t.Fatalf("gift order = %+v", o)
	}
	var item model.OrderItem
	db.Where("order_id = ?", o.ID).First(&item)
	if item.PluginLicensePermanent || item.PluginValiditySeconds != 30*86400 {
		t.Fatalf("item license snapshot = %+v", item)
	}
	lic, err := apps.appLicenseForProduct(ctx, user.ID, prod)
	if err != nil {
		t.Fatal(err)
	}
	if !lic.Active || lic.Permanent || lic.ExpiresAt == nil || lic.ExpiresAt.Sub(time.Now()) < 29*24*time.Hour {
		t.Fatalf("app license after gift = %+v", lic)
	}
	if rows, _ := g.List(ctx, prod.ID); len(rows) != 1 {
		t.Fatalf("list = %d", len(rows))
	}

	// 撤销
	r, err := g.Revoke(ctx, admin.ID, prod.ID, v.ID, "发错人了")
	if err != nil || r.Status != model.GiftStatusRevoked || r.RevokeReason != "发错人了" || r.Revoker == nil {
		t.Fatalf("revoke = %+v %v", r, err)
	}
	o = orderOf(t, db, v.OrderCode)
	if o.Status != model.OrderStatusClosed || o.PaidAt != nil {
		t.Fatalf("revoked order = %+v", o)
	}
	if lic, _ := apps.appLicenseForProduct(ctx, user.ID, prod); lic.Active {
		t.Fatalf("license must be gone after revoke: %+v", lic)
	}
	if _, err := g.Revoke(ctx, admin.ID, prod.ID, v.ID, ""); !errors.Is(err, ErrGiftRevoked) {
		t.Fatalf("revoke twice err = %v", err)
	}
	if _, err := g.Revoke(ctx, admin.ID, prod.ID+999, v.ID, ""); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("revoking through another product err = %v", err)
	}
	orders := &OrderService{db: db}
	if _, err := orders.AdminSetStatus(ctx, v.OrderCode, model.OrderStatusCompleted); !errors.Is(err, ErrGiftOrderLocked) {
		t.Fatalf("reopening a revoked gift order err = %v", err)
	}

	// 永久赠送
	p2, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: user.ID, Permanent: true})
	if err != nil || !p2.Permanent || p2.ExpiresAt != nil {
		t.Fatalf("permanent gift = %+v %v", p2, err)
	}
	if lic, _ := apps.appLicenseForProduct(ctx, user.ID, prod); !lic.Active || !lic.Permanent {
		t.Fatalf("permanent license = %+v", lic)
	}

	// 到期：巡检按撤销处理
	timed, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: admin.ID, Hours: 2})
	if err != nil {
		t.Fatal(err)
	}
	db.Model(&model.ProductGift{}).Where("id = ?", timed.ID).UpdateColumn("expires_at", time.Now().Add(-time.Minute))
	n, err := g.ExpireDue(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expire due = %d %v", n, err)
	}
	if e, _ := g.ForOrder(ctx, timed.OrderID); e == nil || e.Status != model.GiftStatusExpired {
		t.Fatalf("expired gift = %+v", e)
	}
	if o := orderOf(t, db, timed.OrderCode); o.Status != model.OrderStatusClosed {
		t.Fatalf("expired order = %+v", o)
	}
	if n, _ := g.ExpireDue(ctx); n != 0 {
		t.Fatal("nothing else is due")
	}

	// 收件人搜索 / 无效收件人
	if users, _ := g.SearchRecipients(ctx, "粉"); len(users) != 1 || users[0].ID != user.ID {
		t.Fatalf("search = %+v", users)
	}
	if _, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: 999999, Permanent: true}); !errors.Is(err, ErrGiftNoRecipient) {
		t.Fatalf("unknown recipient err = %v", err)
	}
}

// 实体商品只能永久赠送，需要收件人有收货地址；订单进入处理中并带地址快照。
func TestGiftPhysical(t *testing.T) {
	g, db := newGiftTest(t)
	ctx := context.Background()
	admin, user := mkGiftUser(t, db, "店长"), mkGiftUser(t, db, "粉丝")
	prod, _ := mkGiftProduct(t, db, "goods", model.ProductTypePhysical)
	if _, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: user.ID, Days: 7}); !errors.Is(err, ErrGiftPhysicalTerm) {
		t.Fatalf("timed physical err = %v", err)
	}
	if _, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: user.ID, Permanent: true}); !errors.Is(err, ErrGiftNoAddress) {
		t.Fatalf("no address err = %v", err)
	}
	db.Create(&model.UserAddress{UserID: user.ID, RecipientName: "小樱", Phone: "13800000000", Province: "上海", City: "上海",
		Detail: "某路 1 号", IsDefault: true})
	v, err := g.Create(ctx, admin.ID, prod.ID, GiftInput{UserID: user.ID, Permanent: true})
	if err != nil {
		t.Fatal(err)
	}
	o := orderOf(t, db, v.OrderCode)
	var addr model.OrderAddress
	if o.Status != model.OrderStatusInProgress || db.Where("order_id = ?", o.ID).First(&addr).Error != nil || addr.RecipientName != "小樱" {
		t.Fatalf("physical gift order = %+v addr=%+v", o, addr)
	}
}
