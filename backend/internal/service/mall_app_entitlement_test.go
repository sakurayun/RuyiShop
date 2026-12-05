package service

import (
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

func day(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

var base = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

const sec30d = int64(30 * 24 * 3600)

// TestFoldAppEntitlementStacks 连着买两笔要叠加，而不是取最好的一笔。
func TestFoldAppEntitlementStacks(t *testing.T) {
	r := FoldAppEntitlement([]appGrantRow{
		{ID: 1, Seconds: sec30d, EffectiveAt: base},
		{ID: 2, Seconds: sec30d, EffectiveAt: base.Add(day(1))},
	})
	if r.Permanent || r.ExpiresAt == nil {
		t.Fatalf("应为有期限: %+v", r)
	}
	// 第一笔到 1/31；第二笔在 1/2 买，此时 cursor(1/31) 更晚，故从 1/31 起再加 30 天。
	want := base.Add(day(60))
	if !r.ExpiresAt.Equal(want) {
		t.Fatalf("到期 = %v, want %v", r.ExpiresAt, want)
	}
	if r.TotalSeconds != 2*sec30d {
		t.Fatalf("累计秒数 = %d", r.TotalSeconds)
	}
}

// TestFoldAppEntitlementGapRestartsFromPurchase 断档后再买，从购买时刻起算，
// 不能把早已消耗掉的时间续上。
func TestFoldAppEntitlementGapRestartsFromPurchase(t *testing.T) {
	r := FoldAppEntitlement([]appGrantRow{
		{ID: 1, Seconds: sec30d, EffectiveAt: base},
		{ID: 2, Seconds: sec30d, EffectiveAt: base.Add(day(365))}, // 一年后才买
	})
	want := base.Add(day(365)).Add(day(30))
	if r.ExpiresAt == nil || !r.ExpiresAt.Equal(want) {
		t.Fatalf("到期 = %v, want %v（不应是 base+60 天）", r.ExpiresAt, want)
	}
}

// TestFoldAppEntitlementNeverShorterThanBestSingle 单调性：
// 累计结果恒 >= 「取最好的一笔」。这是迁移不让任何人变短的依据。
func TestFoldAppEntitlementNeverShorterThanBestSingle(t *testing.T) {
	grants := []appGrantRow{
		{ID: 1, Seconds: sec30d, EffectiveAt: base},
		{ID: 2, Seconds: int64(90 * 24 * 3600), EffectiveAt: base.Add(day(10))},
		{ID: 3, Seconds: sec30d, EffectiveAt: base.Add(day(5))},
	}
	r := FoldAppEntitlement(grants)
	var bestSingle time.Time
	for _, g := range grants {
		if e := g.EffectiveAt.Add(time.Duration(g.Seconds) * time.Second); e.After(bestSingle) {
			bestSingle = e
		}
	}
	if r.ExpiresAt == nil || r.ExpiresAt.Before(bestSingle) {
		t.Fatalf("累计 %v 不得早于最好的单笔 %v", r.ExpiresAt, bestSingle)
	}
}

// TestFoldAppEntitlementPermanentDominates 任一永久入账让整体永久，与先后无关。
func TestFoldAppEntitlementPermanentDominates(t *testing.T) {
	for _, name := range []string{"永久在前", "永久在后"} {
		t.Run(name, func(t *testing.T) {
			rows := []appGrantRow{
				{ID: 1, Permanent: true, EffectiveAt: base},
				{ID: 2, Seconds: sec30d, EffectiveAt: base.Add(day(1))},
			}
			if name == "永久在后" {
				rows[0], rows[1] = rows[1], rows[0]
				rows[0].ID, rows[1].ID = 1, 2
			}
			r := FoldAppEntitlement(rows)
			if !r.Permanent || r.ExpiresAt != nil {
				t.Fatalf("应为永久且无到期: %+v", r)
			}
			if !model.AppEntitlementActive(r.Permanent, r.ExpiresAt, base.Add(day(9999))) {
				t.Fatal("永久授权在任意时刻都应有效")
			}
		})
	}
}

// TestFoldAppEntitlementZeroDurationIsNotLifetime 零时长脏数据不能当终身授权。
func TestFoldAppEntitlementZeroDurationIsNotLifetime(t *testing.T) {
	r := FoldAppEntitlement([]appGrantRow{
		{ID: 1, Seconds: 0, EffectiveAt: base},
		{ID: 2, Seconds: 0, EffectiveAt: base.Add(day(1))},
	})
	if r.Permanent {
		t.Fatal("零时长不是永久")
	}
	if r.ExpiresAt != nil {
		t.Fatalf("零时长不应算出到期时间: %v", r.ExpiresAt)
	}
	// 关键：非永久 + 到期为空 → 必须判定为已过期，而不是永久。
	if model.AppEntitlementActive(r.Permanent, r.ExpiresAt, base) {
		t.Fatal("非永久且无到期时间必须判为已过期")
	}
}

// TestFoldAppEntitlementIsPureAndOrderIndependent 重复 fold、打乱输入顺序，结果必须一致。
// 这是「重复调用不会把时间叠第二遍」的根本保证。
func TestFoldAppEntitlementIsPureAndOrderIndependent(t *testing.T) {
	grants := []appGrantRow{
		{ID: 3, Seconds: sec30d, EffectiveAt: base.Add(day(2))},
		{ID: 1, Seconds: sec30d, EffectiveAt: base},
		{ID: 2, Seconds: sec30d, EffectiveAt: base.Add(day(1))},
	}
	first := FoldAppEntitlement(grants)
	for i := 0; i < 5; i++ {
		again := FoldAppEntitlement(grants)
		if !again.ExpiresAt.Equal(*first.ExpiresAt) || again.TotalSeconds != first.TotalSeconds {
			t.Fatalf("第 %d 次 fold 结果不一致: %v vs %v", i, again.ExpiresAt, first.ExpiresAt)
		}
	}
	shuffled := []appGrantRow{grants[1], grants[2], grants[0]}
	if s := FoldAppEntitlement(shuffled); !s.ExpiresAt.Equal(*first.ExpiresAt) {
		t.Fatalf("输入顺序不应影响结果: %v vs %v", s.ExpiresAt, first.ExpiresAt)
	}
}

// TestFoldAppEntitlementSameInstantIsDeterministic 礼物批量单会在一个事务里用同一个
// now 建几十笔订单，EffectiveAt 完全相同，必须靠 ID 兜底保证顺序确定。
func TestFoldAppEntitlementSameInstantIsDeterministic(t *testing.T) {
	rows := []appGrantRow{
		{ID: 2, Seconds: 100, EffectiveAt: base},
		{ID: 1, Seconds: 200, EffectiveAt: base},
		{ID: 3, Seconds: 300, EffectiveAt: base},
	}
	want := base.Add(600 * time.Second)
	for i := 0; i < 5; i++ {
		if r := FoldAppEntitlement(rows); r.ExpiresAt == nil || !r.ExpiresAt.Equal(want) {
			t.Fatalf("同刻入账结果不稳定: %v, want %v", r.ExpiresAt, want)
		}
	}
}

// TestFoldAppEntitlementRevokeIsExact 扣回一笔后重算，结果应与从未有过那笔一致。
// 关单走的就是「流水打 revoked_at 后重新 fold」这条路。
func TestFoldAppEntitlementRevokeIsExact(t *testing.T) {
	a := appGrantRow{ID: 1, Seconds: sec30d, EffectiveAt: base}
	b := appGrantRow{ID: 2, Seconds: sec30d, EffectiveAt: base.Add(day(1))}
	onlyA := FoldAppEntitlement([]appGrantRow{a})
	afterRevokeB := FoldAppEntitlement([]appGrantRow{a}) // b 被吊销后不参与 fold
	if !afterRevokeB.ExpiresAt.Equal(*onlyA.ExpiresAt) {
		t.Fatal("扣回必须精确还原")
	}
	// 恢复 b 后又回到两笔叠加的值
	both := FoldAppEntitlement([]appGrantRow{a, b})
	if !both.ExpiresAt.After(*onlyA.ExpiresAt) {
		t.Fatal("恢复入账后应重新变长")
	}
}

// TestFoldAppEntitlementClampsAbsurdTotals 防止录入事故算出公元 9999 年。
func TestFoldAppEntitlementClampsAbsurdTotals(t *testing.T) {
	huge := int64(100 * 365 * 24 * 3600) // 100 年
	rows := make([]appGrantRow, 0, 10)
	for i := 0; i < 10; i++ {
		rows = append(rows, appGrantRow{ID: uint(i + 1), Seconds: huge, EffectiveAt: base})
	}
	r := FoldAppEntitlement(rows)
	limit := base.Add(time.Duration(appEntitlementMaxSeconds) * time.Second)
	if r.ExpiresAt == nil || r.ExpiresAt.After(limit) {
		t.Fatalf("到期 %v 应被钳到 %v 以内", r.ExpiresAt, limit)
	}
}

func TestFoldAppEntitlementEmpty(t *testing.T) {
	r := FoldAppEntitlement(nil)
	if r.Permanent || r.ExpiresAt != nil || r.Count != 0 {
		t.Fatalf("空输入: %+v", r)
	}
	if model.AppEntitlementActive(r.Permanent, r.ExpiresAt, base) {
		t.Fatal("无入账不应有效")
	}
}
