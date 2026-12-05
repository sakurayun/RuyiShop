package service

import (
	"context"
	"errors"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// merchantBindFixture 在 bindItemFixture 上加：员工 12、外人 13、一个超管，以及另一个商家的B站店铺账号，
// 并由「超管」把那家店的规格 400 跨店绑到本商品上。
func merchantBindFixture(t *testing.T) (s *BiliWorkshopService, p *model.Product, a, b *model.Sku, own uint, foreign model.BiliWorkshopBinding, superID uint) {
	t.Helper()
	s, p, a, b, own = bindItemFixture(t)
	mustWorkshopCreate(t, s.db, &model.MerchantMember{MerchantID: p.MerchantID, UserID: 12, Role: model.MerchantRoleStaff})
	// IsSuperAdmin 查 roles / user_roles（迁移 User 时 GORM 已建好 user_roles 及 roles）。
	role := model.Role{Code: model.RoleSuperAdmin, Name: "超级管理员"}
	mustWorkshopCreate(t, s.db, &role)
	super := model.User{Username: "super", PasswordHash: "x"}
	mustWorkshopCreate(t, s.db, &super)
	if err := s.db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", super.ID, role.ID).Error; err != nil {
		t.Fatal(err)
	}
	superID = super.ID

	other := model.Merchant{Code: "other", Name: "代售店", IsEnabled: true}
	mustWorkshopCreate(t, s.db, &other)
	acc := model.BiliWorkshopAccount{MerchantID: other.ID, BiliUID: "900", ShopID: "900", Cookie: "SESSDATA=other", IsEnabled: true}
	mustWorkshopCreate(t, s.db, &acc)
	foreign = model.BiliWorkshopBinding{AccountID: acc.ID, MerchantID: other.ID, ShopID: "900", ProductID: p.ID, SkuID: a.ID, ItemID: "300", ExternalSkuID: "400"}
	mustWorkshopCreate(t, s.db, &foreign)
	return s, p, a, b, own, foreign, superID
}

func TestWorkshopMerchantBindContext(t *testing.T) {
	s, p, _, _, own, _, superID := merchantBindFixture(t)
	ctx, err := s.MerchantBindContext(10, p.ID)
	if err != nil || !ctx.CanEdit || len(ctx.Accounts) != 1 || ctx.Accounts[0].ID != own {
		t.Fatalf("店主只应看到本店账号且可编辑: %+v %v", ctx, err)
	}
	if ctx, err := s.MerchantBindContext(11, p.ID); err != nil || !ctx.CanEdit {
		t.Fatalf("管理员可编辑: %+v %v", ctx, err)
	}
	if ctx, err := s.MerchantBindContext(12, p.ID); err != nil || ctx.CanEdit {
		t.Fatalf("员工只读: %+v %v", ctx, err)
	}
	if _, err := s.MerchantBindContext(13, p.ID); !errors.Is(err, ErrWorkshopBindNoAccess) {
		t.Fatalf("外人不能看: %v", err)
	}
	if ctx, err := s.MerchantBindContext(superID, p.ID); err != nil || !ctx.CanEdit || len(ctx.Accounts) != 1 {
		t.Fatalf("超管走商家接口也只列商品所在商家的账号: %+v %v", ctx, err)
	}
}

func TestWorkshopMerchantBindItemOwnShopOnly(t *testing.T) {
	s, p, a, b, own, foreign, _ := merchantBindFixture(t)
	bg := context.Background()
	in := WorkshopItemBindInput{AccountID: own, Source: "shop", ItemID: "300", Rows: []WorkshopItemBindRow{
		{ExternalSkuID: "400", SkuID: a.ID}, {ExternalSkuID: "401", SkuID: b.ID},
	}}
	if _, err := s.MerchantBindItem(bg, 12, p.ID, in); !errors.Is(err, ErrWorkshopBindForbidden) {
		t.Fatalf("员工不能绑定: %v", err)
	}
	if _, err := s.MerchantBindItem(bg, 13, p.ID, in); !errors.Is(err, ErrWorkshopBindNoAccess) {
		t.Fatalf("外人不能绑定: %v", err)
	}
	res, err := s.MerchantBindItem(bg, 11, p.ID, in)
	if err != nil || res.Bound != 2 {
		t.Fatalf("管理员用本店账号绑定: %+v %v", res, err)
	}

	// 用别的商家的店铺账号：拒绝，哪怕是本店店主。
	stolen := in
	stolen.AccountID = foreign.AccountID
	if _, err := s.MerchantBindItem(bg, 10, p.ID, stolen); !errors.Is(err, ErrWorkshopBindForeignShop) {
		t.Fatalf("不能用别家店铺账号: %v", err)
	}
	// 也不能借本店账号去绑别家的商品。
	otherProduct := model.Product{MerchantID: foreign.MerchantID, Code: "other-product", Name: "别家商品"}
	mustWorkshopCreate(t, s.db, &otherProduct)
	if _, err := s.MerchantBindItem(bg, 10, otherProduct.ID, in); !errors.Is(err, ErrWorkshopBindNoAccess) {
		t.Fatalf("不能绑别家商品: %v", err)
	}
	// 浏览商品目录 / 看规格 / 订单反查 / 体检都先过 MerchantBindAccount。
	if _, err := s.MerchantBindAccount(10, p.ID, foreign.AccountID); !errors.Is(err, ErrWorkshopBindForeignShop) {
		t.Fatalf("不能浏览别家店铺: %v", err)
	}
	if acc, err := s.MerchantBindAccount(11, p.ID, own); err != nil || acc.ID != own {
		t.Fatalf("管理员可浏览本店账号: %v", err)
	}

	// 超管配置的跨店绑定原样保留。
	var kept model.BiliWorkshopBinding
	if err := s.db.First(&kept, foreign.ID).Error; err != nil || kept.SkuID != a.ID {
		t.Fatalf("跨店绑定被动了: %+v %v", kept, err)
	}
}

func TestWorkshopMerchantBindingsEditableAndUnbind(t *testing.T) {
	s, p, a, b, own, foreign, _ := merchantBindFixture(t)
	bg := context.Background()
	if _, err := s.MerchantBindItem(bg, 10, p.ID, WorkshopItemBindInput{AccountID: own, Source: "shop", ItemID: "300", Rows: []WorkshopItemBindRow{
		{ExternalSkuID: "400", SkuID: a.ID}, {ExternalSkuID: "401", SkuID: b.ID},
	}}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.MerchantProductBindings(10, p.ID)
	if err != nil || len(rows) != 3 {
		t.Fatalf("应列出全部 3 条（含跨店）: %+v %v", rows, err)
	}
	var ownRow uint
	for _, r := range rows {
		if want := r.AccountID == own; r.Editable != want {
			t.Fatalf("editable 错: %+v", r)
		}
		if r.AccountID == own && ownRow == 0 {
			ownRow = r.ID
		}
	}
	staffRows, err := s.MerchantProductBindings(12, p.ID)
	if err != nil || len(staffRows) != 3 {
		t.Fatalf("员工可看: %v", err)
	}
	for _, r := range staffRows {
		if r.Editable {
			t.Fatalf("员工看到的不应可编辑: %+v", r)
		}
	}

	if err := s.MerchantUnbind(bg, 10, p.ID, foreign.ID); !errors.Is(err, ErrWorkshopBindForeignEntry) {
		t.Fatalf("不能解除超管的跨店绑定: %v", err)
	}
	if err := s.MerchantUnbind(bg, 12, p.ID, ownRow); !errors.Is(err, ErrWorkshopBindForbidden) {
		t.Fatalf("员工不能解除: %v", err)
	}
	if err := s.MerchantUnbind(bg, 11, p.ID, ownRow); err != nil {
		t.Fatalf("管理员解除本店绑定: %v", err)
	}
	countWorkshop(t, s.db, &model.BiliWorkshopBinding{}, 2)
	if !IsWorkshopBindDenied(ErrWorkshopBindForeignShop) || IsWorkshopBindDenied(errors.New("x")) {
		t.Fatal("IsWorkshopBindDenied")
	}
}
