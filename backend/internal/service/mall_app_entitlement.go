package service

import (
	"sort"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// appEntitlementMaxSeconds 累计期限上限：200 年。
// 单个规格值的时长上限已有 100 年的约束，但叠加没有天然上限；
// 一次录入事故就能算出公元 9999 年，把客户端的日期解析搞挂。
const appEntitlementMaxSeconds int64 = 200 * 365 * 24 * 3600

// appGrantRow fold 的输入。刻意不用 model 结构体：fold 是纯函数，不该碰 ORM。
type appGrantRow struct {
	ID          uint
	Permanent   bool
	Seconds     int64
	EffectiveAt time.Time
}

// appEntitlementResult fold 的输出。
type appEntitlementResult struct {
	Permanent bool
	StartsAt  *time.Time
	ExpiresAt *time.Time
	// TotalSeconds 累计授予秒数（展示用），永久时为 0。
	TotalSeconds int64
	// MaxSingleSeconds 单笔最大贡献，用于兼容对外的 validity_seconds 字段语义。
	MaxSingleSeconds int64
	Count            int
}

// FoldAppEntitlement 把入账流水按生效时间顺序叠加成累计期限。
//
// 纯函数：同一组 grants 永远得到同一结果。这是「重复调用不会把时间叠第二遍」的
// 根本保证 —— 比任何调用点上的条件判断都可靠。
//
// 规则：
//  1. 任一永久入账 → 整体永久，ExpiresAt=nil（不论先后顺序）。
//  2. 其余按 (EffectiveAt, ID) 升序 fold：
//     base   = max(EffectiveAt, cursor)   // 断档后重新买，从买的那一刻起算
//     cursor = base + Seconds
//  3. Seconds<=0 且非永久：算「已购」，但不推进 cursor（脏数据不当终身授权）。
//
// 第 2 条的 max 是整个设计的关键。它保证结果恒 >= 「取最好的单笔」：
// 对每笔入账 i 都有 cursor_i >= EffectiveAt_i + Seconds_i，且 cursor 单调不减。
// 所以迁移到累计制不会让任何人的有效期变短 —— 这是定理，不需要抽查。
// 同时它也让「过期很久后再买」从购买时刻起算，而不是把早已消耗掉的时间续上。
func FoldAppEntitlement(grants []appGrantRow) appEntitlementResult {
	out := appEntitlementResult{Count: len(grants)}
	if len(grants) == 0 {
		return out
	}
	rows := make([]appGrantRow, len(grants))
	copy(rows, grants)
	// 礼物批量派单会在一个事务里用同一个 now 建几十笔订单，EffectiveAt 完全相同，
	// 必须用 ID 兜底才能保证顺序确定、重算结果稳定。
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].EffectiveAt.Equal(rows[j].EffectiveAt) {
			return rows[i].EffectiveAt.Before(rows[j].EffectiveAt)
		}
		return rows[i].ID < rows[j].ID
	})

	var start *time.Time
	for i := range rows {
		if start == nil || rows[i].EffectiveAt.Before(*start) {
			t := rows[i].EffectiveAt
			start = &t
		}
		if rows[i].Permanent {
			out.Permanent = true
		}
		if rows[i].Seconds > out.MaxSingleSeconds {
			out.MaxSingleSeconds = rows[i].Seconds
		}
	}
	out.StartsAt = start
	if out.Permanent {
		// 永久压倒一切：忽略所有到期时间，也不累加秒数。
		return out
	}

	var cursor time.Time
	var advanced bool
	for _, g := range rows {
		if g.Seconds <= 0 {
			continue
		}
		base := g.EffectiveAt
		if advanced && cursor.After(base) {
			base = cursor
		}
		cursor = base.Add(time.Duration(g.Seconds) * time.Second)
		out.TotalSeconds += g.Seconds
		advanced = true
	}
	if !advanced {
		// 全是零时长脏数据：算已购但无有效期，AppEntitlementActive 会判为已过期。
		return out
	}
	if start != nil {
		if max := start.Add(time.Duration(appEntitlementMaxSeconds) * time.Second); cursor.After(max) {
			cursor = max
		}
	}
	out.ExpiresAt = &cursor
	return out
}

// appEntitlementFromResult 把 fold 结果落成物化行的字段。
func appEntitlementFromResult(userID, productID uint, r appEntitlementResult, now time.Time) model.ProductAppEntitlement {
	return model.ProductAppEntitlement{
		UserID:       userID,
		ProductID:    productID,
		Permanent:    r.Permanent,
		StartsAt:     r.StartsAt,
		ExpiresAt:    r.ExpiresAt,
		TotalSeconds: r.TotalSeconds,
		GrantCount:   r.Count,
		RecomputedAt: now,
	}
}
