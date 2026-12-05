package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// 使用 JSON 输入验证新字段在保存、重读和兑换三个环节都生效。
func TestWorkshopScheduledRedemption(t *testing.T) {
	f := newRedeemAnyFixture(t)
	ctx := context.Background()
	future := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	var in ProductInput
	if err := json.Unmarshal([]byte(`{"name":"定时商品","set_workshop_redeem_start_at":true,"workshop_redeem_start_at":"`+future.Format(time.RFC3339)+`"}`), &in); err != nil {
		t.Fatal(err)
	}
	if _, err := NewMallProduct(f.svc.db).Update(f.prodA.ID, in); err != nil {
		t.Fatal(err)
	}
	available, err := f.svc.Availability(f.prodA.Code)
	if err != nil || !available.Enabled || available.StartAt == nil || !available.StartAt.Equal(future) || available.ServerTime.IsZero() {
		t.Fatalf("兑换状态应保留入口并提供服务端时间: %+v %v", available, err)
	}
	// 其它编辑入口没传时间字段时不应把已设好的时间清空。
	updated, err := NewMallProduct(f.svc.db).Update(f.prodA.ID, ProductInput{Name: "只改名称"})
	if err != nil || updated.WorkshopRedeemStartAt == nil || !updated.WorkshopRedeemStartAt.Equal(future) {
		t.Fatalf("未传时间应保留: %+v %v", updated, err)
	}
	for _, entry := range []string{"product", "global"} {
		t.Run(entry, func(t *testing.T) {
			var err error
			if entry == "product" {
				_, err = f.svc.RedeemGuarded(ctx, 20, f.prodA.Code, WorkshopRedeemInput{OrderID: "222"}, WorkshopRedeemMeta{})
				if f.calls("222") != 0 {
					t.Fatal("商品页提前拦截不应查单")
				}
			} else {
				_, err = f.svc.RedeemAnyGuarded(ctx, 20, WorkshopRedeemAnyInput{OrderID: "222"}, WorkshopRedeemMeta{})
			}
			if err == nil || err.Error() != "尚未到兑换时间" {
				t.Fatalf("提前兑换应被拦截，实际 %v", err)
			}
			countWorkshop(t, f.svc.db, &model.Order{}, 0)
			st, err := f.svc.RedeemStatus(20)
			if err != nil || st.Failures != 0 {
				t.Fatalf("提前兑换不应计入失败: %+v %v", st, err)
			}
		})
	}
	// 另一件商品不受该商品的时间限制。
	if _, err := f.svc.RedeemAnyGuarded(ctx, 20, WorkshopRedeemAnyInput{OrderID: "111"}, WorkshopRedeemMeta{}); err != nil {
		t.Fatal(err)
	}
	// 清空时间后，同一个订单仍然可以兑换。
	if err := json.Unmarshal([]byte(`{"name":"定时商品","set_workshop_redeem_start_at":true,"workshop_redeem_start_at":null}`), &in); err != nil {
		t.Fatal(err)
	}
	if _, err := NewMallProduct(f.svc.db).Update(f.prodA.ID, in); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.RedeemAnyGuarded(ctx, 20, WorkshopRedeemAnyInput{OrderID: "222"}, WorkshopRedeemMeta{}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkshopStartBoundary(t *testing.T) {
	start, err := time.Parse(time.RFC3339, "2026-10-14T20:00:00+08:00")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		start   *time.Time
		now     time.Time
		blocked bool
	}{
		{"未设置", nil, start, false},
		{"开始前", &start, start.Add(-time.Nanosecond), true},
		{"恰好开始", &start, start.UTC(), false},
		{"开始后", &start, start.Add(time.Nanosecond), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := workshopStartError(tc.start, tc.now)
			if errors.Is(err, ErrWorkshopNotStarted) != tc.blocked {
				t.Fatalf("边界判定: %v", err)
			}
			if tc.blocked {
				var nc workshopNoCountError
				if !errors.As(err, &nc) {
					t.Fatal("提前兑换不能计入失败")
				}
			}
		})
	}
}

func TestWorkshopScheduleRecheckedBeforeClaim(t *testing.T) {
	s, p, _, _ := workshopFixture(t)
	var account model.BiliWorkshopAccount
	if err := s.db.First(&account).Error; err != nil {
		t.Fatal(err)
	}
	// p 是查单前读到的旧快照；查单完成时数据库中的开始时间已被商家推迟。
	if err := s.db.Model(p).Update("workshop_redeem_start_at", time.Now().Add(time.Hour)).Error; err != nil {
		t.Fatal(err)
	}
	p.WorkshopRedeemStartAt = nil
	remote := &workshopRedeemOrder{SKUs: []workshopRedeemSKU{{ItemID: "300", SkuID: "400", Qty: 1}}}
	if _, err := s.claim(context.Background(), 20, *p, account, remote, WorkshopRedeemInput{OrderID: "222"}); !errors.Is(err, ErrWorkshopNotStarted) {
		t.Fatalf("事务应重查新时间: %v", err)
	}
	countWorkshop(t, s.db, &model.Order{}, 0)
	countWorkshop(t, s.db, &model.BiliWorkshopRedemption{}, 0)
}
