package model

import "time"

// 币种字典 / 用户余额 / 流水
//
// 设计参见 docs/plans/2026-04-21-mall-catalog.md §13。
// 余额变更必须经由 service.CurrencyService.Apply() 单一入口，
// 以保证：行锁、负余额拒绝、(ref_type,ref_id,kind) 幂等。

const (
	LedgerKindRecharge = "recharge" // 充值/赠送（+balance）
	LedgerKindSpend    = "spend"    // 实际扣减（-balance）
	LedgerKindFreeze   = "freeze"   // 冻结（-balance, +frozen，净 0）
	LedgerKindUnfreeze = "unfreeze" // 解冻（+balance, -frozen，净 0）
	LedgerKindSettle   = "settle"   // 验收完成（-frozen，净 -frozen）
	LedgerKindRefund   = "refund"   // 退款（+balance）
	LedgerKindAdjust   = "adjust"   // 管理员手工调整
	LedgerKindExpire   = "expire"   // 批次到期回收（-balance），仅积分类币种
	LedgerKindRevoke   = "revoke"   // 撤销发放（-balance，可使余额变负，专用 RevokeBatch 入口）
)

// PointCurrencyCode 启用"批次过期"逻辑的积分币种 code（与 seed_currency.go 对齐）。
// 仅当 currency.code == PointCurrencyCode 时，Apply 会走 PointBatch 分流。
const PointCurrencyCode = "points"

const (
	PointBatchActive    = "active"
	PointBatchExhausted = "exhausted"
	PointBatchExpired   = "expired"
	PointBatchRevoked   = "revoked" // 管理员主动撤销发放
)

// Currency 多币种字典。
// code 是业务侧主键（例：CNY/USD/points），handler 一律按 code 暴露，不暴露 id。
type Currency struct {
	Base
	Code          string `gorm:"size:32;uniqueIndex;not null" json:"code"`
	Name          string `gorm:"size:60;not null" json:"name"`
	Symbol        string `gorm:"size:8" json:"symbol"`
	DecimalPlaces int    `gorm:"not null;default:2" json:"decimal_places"`
	IsEnabled     bool   `gorm:"not null;default:true" json:"is_enabled"`
	SortOrder     int    `gorm:"default:0" json:"sort_order"`
	// DefaultValidityDays 仅对积分类币种生效：
	//   nil 表示永不过期；>0 表示发放时若未指定 expires_at，则按 now()+N 天派生。
	DefaultValidityDays *int `gorm:"default:null" json:"default_validity_days,omitempty"`
}

// CurrencyBalance 用户在某币种下的余额快照。
//
//	balance 可用余额（>=0）
//	frozen  已冻结（>=0）；下单/支付期间挂在这里，验收完成才真正扣
//	(user_id, currency_id) 唯一
type CurrencyBalance struct {
	Base
	UserID     uint   `gorm:"not null;uniqueIndex:uk_user_currency,priority:1" json:"user_id"`
	CurrencyID uint   `gorm:"not null;uniqueIndex:uk_user_currency,priority:2" json:"currency_id"`
	Balance    string `gorm:"type:numeric(18,2);not null;default:0" json:"balance"`
	Frozen     string `gorm:"type:numeric(18,2);not null;default:0" json:"frozen"`
	Version    int    `gorm:"not null;default:0" json:"version"`
}

// CurrencyLedger 余额变更流水。
//
// 唯一索引 idx_ledger_idem (ref_type, ref_id, kind) 保证幂等：
// 同一业务来源（如 order#1234）的同一动作（如 freeze）只允许一行。
// 该索引由 SQL 迁移补齐（见 db/migrations/20260502_0001_currency_ledger_idem.up.sql），
// AutoMigrate 仅建普通索引。
type CurrencyLedger struct {
	Base
	UserID         uint   `gorm:"not null;index" json:"user_id"`
	CurrencyID     uint   `gorm:"not null;index" json:"currency_id"`
	Kind           string `gorm:"size:24;not null;index" json:"kind"`
	Change         string `gorm:"type:numeric(18,2);not null" json:"change"`
	BalanceAfter   string `gorm:"type:numeric(18,2);not null" json:"balance_after"`
	FrozenAfter    string `gorm:"type:numeric(18,2);not null" json:"frozen_after"`
	RefType        string `gorm:"size:32;index" json:"ref_type"`
	RefID          string `gorm:"size:64;index" json:"ref_id"`
	Memo           string `gorm:"size:255" json:"memo"`
	OperatorUserID uint   `gorm:"index" json:"operator_user_id,omitempty"`
}

// PointBatch 积分发放批次。一次发放（recharge / refund / adjust 正数）产生一条。
//
//	GrantedAmount   原始发放总额
//	RemainingAmount 剩余可消费余额（消费时按近过期优先递减）
//	ExpiresAt       NULL = 永不过期
//	Status          active / exhausted / expired
//	SourceLedgerID  发放当时写的那条 CurrencyLedger.ID，便于追溯
//
// 复合索引 (user_id, currency_id, status, expires_at ASC) 由 SQL 迁移建立，
// 用于 SELECT ... ORDER BY expires_at ASC FOR UPDATE 的近过期消费扫描。
type PointBatch struct {
	Base
	UserID          uint       `gorm:"not null;index" json:"user_id"`
	CurrencyID      uint       `gorm:"not null;index" json:"currency_id"`
	GrantedAmount   string     `gorm:"type:numeric(18,2);not null" json:"granted_amount"`
	RemainingAmount string     `gorm:"type:numeric(18,2);not null;index" json:"remaining_amount"`
	GrantedAt       time.Time  `gorm:"not null" json:"granted_at"`
	ExpiresAt       *time.Time `gorm:"index" json:"expires_at,omitempty"`
	Status          string     `gorm:"size:16;not null;default:active;index" json:"status"`
	SourceRefType   string     `gorm:"size:32;index" json:"source_ref_type,omitempty"`
	SourceRefID     string     `gorm:"size:64;index" json:"source_ref_id,omitempty"`
	SourceLedgerID  uint       `gorm:"index" json:"source_ledger_id,omitempty"`
	Memo            string     `gorm:"size:255" json:"memo,omitempty"`
}

// PointBatchConsumption 一次消费命中某个 batch 的记录。
// 一次 spend 可能跨多个 batch，每命中一个 batch 写一行。
// 退款时按 (ref_type, ref_id) 反查所有命中的批次，按记录回填 remaining。
type PointBatchConsumption struct {
	Base
	BatchID  uint   `gorm:"not null;index" json:"batch_id"`
	LedgerID uint   `gorm:"not null;index" json:"ledger_id"`
	UserID   uint   `gorm:"not null;index" json:"user_id"`
	RefType  string `gorm:"size:32;index" json:"ref_type"`
	RefID    string `gorm:"size:64;index" json:"ref_id"`
	Amount   string `gorm:"type:numeric(18,2);not null" json:"amount"`
}
