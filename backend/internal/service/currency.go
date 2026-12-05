package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 余额变更/字典管理统一入口。
// 设计参见 docs/plans/2026-04-21-mall-catalog.md §13.4。

var (
	ErrCurrencyNotFound  = errors.New("币种不存在")
	ErrCurrencyDisabled  = errors.New("币种已被禁用")
	ErrInsufficientFunds = errors.New("余额不足")
	ErrInsufficientFroz  = errors.New("冻结余额不足")
	ErrInvalidLedgerKind = errors.New("无效的流水类型")
	ErrLedgerRefRequired = errors.New("ref_type 和 ref_id 不能为空")
)

type CurrencyService struct{ db *gorm.DB }

func NewCurrency(db *gorm.DB) *CurrencyService { return &CurrencyService{db: db} }

// === 字典管理 ===

type CurrencyInput struct {
	Code          string `json:"code"`
	Name          string `json:"name"`
	Symbol        string `json:"symbol"`
	DecimalPlaces int    `json:"decimal_places"`
	IsEnabled     *bool  `json:"is_enabled"`
	SortOrder     int    `json:"sort_order"`
}

func (s *CurrencyService) List(onlyEnabled bool) ([]model.Currency, error) {
	var rows []model.Currency
	q := s.db.Order("sort_order asc, id asc")
	if onlyEnabled {
		q = q.Where("is_enabled = ?", true)
	}
	err := q.Find(&rows).Error
	return rows, err
}

func (s *CurrencyService) Get(id uint) (*model.Currency, error) {
	var row model.Currency
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCurrencyNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (s *CurrencyService) GetByCode(code string) (*model.Currency, error) {
	var row model.Currency
	err := s.db.Where("code = ?", code).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCurrencyNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (s *CurrencyService) Create(in CurrencyInput) (*model.Currency, error) {
	if strings.TrimSpace(in.Code) == "" || strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("编码和名称不能为空")
	}
	if in.DecimalPlaces < 0 || in.DecimalPlaces > 8 {
		return nil, errors.New("小数位必须在 [0,8] 范围内")
	}
	enabled := true
	if in.IsEnabled != nil {
		enabled = *in.IsEnabled
	}
	row := model.Currency{
		Code:          strings.ToUpper(strings.TrimSpace(in.Code)),
		Name:          in.Name,
		Symbol:        in.Symbol,
		DecimalPlaces: in.DecimalPlaces,
		IsEnabled:     enabled,
		SortOrder:     in.SortOrder,
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *CurrencyService) Update(id uint, in CurrencyInput) (*model.Currency, error) {
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	updates["symbol"] = in.Symbol
	if in.DecimalPlaces >= 0 && in.DecimalPlaces <= 8 {
		updates["decimal_places"] = in.DecimalPlaces
	}
	if in.IsEnabled != nil {
		updates["is_enabled"] = *in.IsEnabled
	}
	updates["sort_order"] = in.SortOrder
	if err := s.db.Model(row).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.Get(id)
}

func (s *CurrencyService) Delete(id uint) error {
	// 简化：硬删；若已被 SkuPrice/Balance 引用，DB 外键失败由调用方接错误
	return s.db.Delete(&model.Currency{}, id).Error
}

// === 余额查询 ===

type BalanceView struct {
	CurrencyID    uint              `json:"currency_id"`
	CurrencyCode  string            `json:"currency_code"`
	CurrencyName  string            `json:"currency_name"`
	Symbol        string            `json:"symbol"`
	DecimalPlaces int               `json:"decimal_places"`
	Balance       string            `json:"balance"`
	Frozen        string            `json:"frozen"`
	ExpiringSoon  *ExpiringSoonView `json:"expiring_soon,omitempty"`
}

// MyBalances 返回用户在所有"启用"币种上的余额；不存在的币种以 0/0 占位。
func (s *CurrencyService) MyBalances(userID uint) ([]BalanceView, error) {
	currencies, err := s.List(true)
	if err != nil {
		return nil, err
	}
	if len(currencies) == 0 {
		return []BalanceView{}, nil
	}
	ids := make([]uint, 0, len(currencies))
	for _, c := range currencies {
		ids = append(ids, c.ID)
	}
	var balances []model.CurrencyBalance
	if err := s.db.Where("user_id = ? AND currency_id IN ?", userID, ids).Find(&balances).Error; err != nil {
		return nil, err
	}
	bMap := make(map[uint]model.CurrencyBalance, len(balances))
	for _, b := range balances {
		bMap[b.CurrencyID] = b
	}
	out := make([]BalanceView, 0, len(currencies))
	for _, c := range currencies {
		b := bMap[c.ID]
		bal, frz := b.Balance, b.Frozen
		if bal == "" {
			bal = "0"
		}
		if frz == "" {
			frz = "0"
		}
		view := BalanceView{
			CurrencyID:    c.ID,
			CurrencyCode:  c.Code,
			CurrencyName:  c.Name,
			Symbol:        c.Symbol,
			DecimalPlaces: c.DecimalPlaces,
			Balance:       bal,
			Frozen:        frz,
		}
		if c.Code == model.PointCurrencyCode {
			if es, err := s.expiringSoon(userID, c.ID, 30); err == nil {
				view.ExpiringSoon = es
			}
		}
		out = append(out, view)
	}
	return out, nil
}

type LedgerListInput struct {
	UserID       uint
	CurrencyCode string
	Kind         string
	Page         int
	Size         int
}

func (s *CurrencyService) ListLedger(in LedgerListInput) ([]model.CurrencyLedger, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Model(&model.CurrencyLedger{}).Where("user_id = ?", in.UserID)
	if in.CurrencyCode != "" {
		// 兼容大小写：积分种子是小写 "points"，其余传统币种是大写 "CNY"
		code := in.CurrencyCode
		c, err := s.GetByCode(code)
		if err != nil && errors.Is(err, ErrCurrencyNotFound) {
			c, err = s.GetByCode(strings.ToUpper(code))
		}
		if err != nil {
			if errors.Is(err, ErrCurrencyNotFound) {
				return []model.CurrencyLedger{}, 0, nil
			}
			return nil, 0, err
		}
		q = q.Where("currency_id = ?", c.ID)
	}
	if in.Kind != "" {
		q = q.Where("kind = ?", in.Kind)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.CurrencyLedger
	err := q.Order("id desc").Offset((in.Page - 1) * in.Size).Limit(in.Size).Find(&rows).Error
	return rows, total, err
}

// === 管理：单用户钱包聚合 ===

// PendingPointsView B 站积分体系的两类"还未到账钱包"的聚合视图。
//   - PendingClaim    : 用户 bili_uid 匹配上、status=pending 的 BiliPendingGrant 总额
//     （上游来自 B 站直播主播尚未注册或未绑定时挂起的积分）
//   - PendingAllocate : matched_user_id=本用户、status ∈ {pending, issued_pending_pool}
//     的 BiliPayoutItem 总额（已计算但管理员还没点发放）
type PendingPointsView struct {
	Amount string `json:"amount"` // 聚合总额，numeric 文本
	Count  int    `json:"count"`  // 涉及条目数
}

// UserWalletSummary 后台单用户视图：身份 + 各币种余额（含积分近过期摘要）+ 最近流水
// + B 站待领取 / 待分配积分两块聚合。
type UserWalletSummary struct {
	User            model.User             `json:"user"`
	Balances        []BalanceView          `json:"balances"`
	RecentLedger    []model.CurrencyLedger `json:"recent_ledger"`
	PendingClaim    PendingPointsView      `json:"pending_claim"`
	PendingAllocate PendingPointsView      `json:"pending_allocate"`
}

// AdminGetUserSummary 给管理后台用户钱包页用，user 仅必要字段。
func (s *CurrencyService) AdminGetUserSummary(userID uint) (*UserWalletSummary, error) {
	var u model.User
	if err := s.db.First(&u, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("用户不存在")
		}
		return nil, err
	}
	balances, err := s.MyBalances(userID)
	if err != nil {
		return nil, err
	}
	// 给积分余额补 expiring_soon
	for i := range balances {
		if balances[i].CurrencyCode != model.PointCurrencyCode {
			continue
		}
		es, err := s.expiringSoon(userID, balances[i].CurrencyID, 30)
		if err != nil {
			return nil, err
		}
		balances[i].ExpiringSoon = es
	}
	ledger, _, err := s.ListLedger(LedgerListInput{UserID: userID, Page: 1, Size: 20})
	if err != nil {
		return nil, err
	}

	// 抹掉 password
	u.PasswordHash = ""
	return &UserWalletSummary{
		User:            u,
		Balances:        balances,
		RecentLedger:    ledger,
		PendingClaim:    PendingPointsView{Amount: "0"},
		PendingAllocate: PendingPointsView{Amount: "0"},
	}, nil
}

// PointBatchView 给后台展示某用户的批次。
type PointBatchView struct {
	model.PointBatch
	CurrencyCode string `json:"currency_code"`
}

// AdminListUserBatches 列出某用户在某币种的批次（默认 active）。
func (s *CurrencyService) AdminListUserBatches(userID uint, currencyCode, status string, page, size int) ([]PointBatchView, int64, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 50
	}
	q := s.db.Model(&model.PointBatch{}).Where("user_id = ?", userID)
	var cur *model.Currency
	if currencyCode != "" {
		c, err := s.GetByCode(currencyCode)
		if err != nil && errors.Is(err, ErrCurrencyNotFound) {
			c, err = s.GetByCode(strings.ToUpper(currencyCode))
		}
		if err != nil {
			if errors.Is(err, ErrCurrencyNotFound) {
				return []PointBatchView{}, 0, nil
			}
			return nil, 0, err
		}
		cur = c
		q = q.Where("currency_id = ?", c.ID)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.PointBatch
	if err := q.Order("expires_at ASC NULLS LAST, id ASC").
		Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	// 注入 currency_code
	out := make([]PointBatchView, 0, len(rows))
	codeByID := map[uint]string{}
	if cur != nil {
		codeByID[cur.ID] = cur.Code
	} else {
		var cs []model.Currency
		if err := s.db.Find(&cs).Error; err == nil {
			for _, c := range cs {
				codeByID[c.ID] = c.Code
			}
		}
	}
	for _, r := range rows {
		out = append(out, PointBatchView{PointBatch: r, CurrencyCode: codeByID[r.CurrencyID]})
	}
	return out, total, nil
}

// MyPointBatches 用户自查自己的积分批次（默认按过期时间升序，过期日为空的排最后）。
// 直接复用 AdminListUserBatches 的实现：相同 user_id 即只能看到自己的数据。
func (s *CurrencyService) MyPointBatches(userID uint, currencyCode, status string, page, size int) ([]PointBatchView, int64, error) {
	if currencyCode == "" {
		currencyCode = model.PointCurrencyCode
	}
	return s.AdminListUserBatches(userID, currencyCode, status, page, size)
}

// MyExpiringSoonDetail 给用户自查"即将过期"页用：摘要 + 批次明细。
type MyExpiringSoonDetail struct {
	Summary *ExpiringSoonView `json:"summary"`
	Batches []PointBatchView  `json:"batches"`
}

// MyExpiringSoon 返回未来 days 内将过期的积分摘要 + 批次明细。
func (s *CurrencyService) MyExpiringSoon(userID uint, currencyCode string, days int) (*MyExpiringSoonDetail, error) {
	if currencyCode == "" {
		currencyCode = model.PointCurrencyCode
	}
	if days <= 0 {
		days = 30
	}
	cur, err := s.GetByCode(currencyCode)
	if err != nil {
		if errors.Is(err, ErrCurrencyNotFound) {
			return &MyExpiringSoonDetail{Summary: nil, Batches: []PointBatchView{}}, nil
		}
		return nil, err
	}
	summary, err := s.expiringSoon(userID, cur.ID, days)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().AddDate(0, 0, days)
	var rows []model.PointBatch
	if err := s.db.Where(
		"user_id = ? AND currency_id = ? AND status = ? AND expires_at IS NOT NULL AND expires_at <= ?",
		userID, cur.ID, model.PointBatchActive, deadline,
	).Order("expires_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	batches := make([]PointBatchView, 0, len(rows))
	for _, r := range rows {
		batches = append(batches, PointBatchView{PointBatch: r, CurrencyCode: cur.Code})
	}
	return &MyExpiringSoonDetail{Summary: summary, Batches: batches}, nil
}

// expiringSoon 计算某币种内"未来 N 天内即将过期"的累计 remaining 与最近一条过期日。
func (s *CurrencyService) expiringSoon(userID, currencyID uint, days int) (*ExpiringSoonView, error) {
	var rows []model.PointBatch
	deadline := time.Now().AddDate(0, 0, days)
	if err := s.db.Where("user_id = ? AND currency_id = ? AND status = ? AND expires_at IS NOT NULL AND expires_at <= ?",
		userID, currencyID, model.PointBatchActive, deadline).
		Order("expires_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	total := decimal.Zero
	for _, r := range rows {
		amt, _ := decimal.NewFromString(emptyAsZero(r.RemainingAmount))
		total = total.Add(amt)
	}
	return &ExpiringSoonView{
		Amount:    total.String(),
		ExpiresAt: rows[0].ExpiresAt,
		Batches:   len(rows),
	}, nil
}

// ExpiringSoonView 即将过期摘要。
type ExpiringSoonView struct {
	Amount    string     `json:"amount"`
	ExpiresAt *time.Time `json:"expires_at"`
	Batches   int        `json:"batches"`
}

// === 余额变更核心 ===

// ApplyOpts 描述一次余额变更的语义。
//
//	Change      作用于 balance 的增量，正/负
//	DeltaFrozen 作用于 frozen 的增量，正/负
//	Kind        语义标签；用于审计与幂等键
//	RefType+RefID 业务来源；幂等三元组 (ref_type, ref_id, kind) 唯一
//	ExpiresAt   仅积分类币种发放时使用：覆盖币种 default_validity_days 派生的过期日。
//
// 各 Kind 的语义建议（service 不强校验，由调用方组织好 Change/DeltaFrozen）：
//
//	recharge: Change=+x, DeltaFrozen=0
//	spend:    Change=-x, DeltaFrozen=0
//	freeze:   Change=-x, DeltaFrozen=+x  （净 0）
//	unfreeze: Change=+x, DeltaFrozen=-x  （净 0）
//	settle:   Change=0,  DeltaFrozen=-x  （冻结款真正离场）
//	refund:   Change=+x, DeltaFrozen=0
//	adjust:   任意（仅管理员）
//	expire:   Change=-x, DeltaFrozen=0  （由 RunExpireSweep 内部使用）
type ApplyOpts struct {
	UserID     uint
	CurrencyID uint
	Kind       string
	Change     decimal.Decimal
	DeltaFroz  decimal.Decimal
	RefType    string
	RefID      string
	Memo       string
	Operator   uint
	ExpiresAt  *time.Time
	// AllowNegative 仅在 Kind=revoke 等"撤销"语义下置 true，绕过余额非负校验。
	// 普通业务路径（spend / refund / adjust 等）不应启用，避免意外让用户余额变负。
	AllowNegative bool
}

func validKind(k string) bool {
	switch k {
	case model.LedgerKindRecharge, model.LedgerKindSpend, model.LedgerKindFreeze,
		model.LedgerKindUnfreeze, model.LedgerKindSettle, model.LedgerKindRefund,
		model.LedgerKindAdjust, model.LedgerKindExpire, model.LedgerKindRevoke:
		return true
	}
	return false
}

// isPointCurrency 判断给定 currency_id 是否为积分类币种。
// 命中则进入 PointBatch 分流；其他币种沿用现有 Apply 路径。
func (s *CurrencyService) isPointCurrency(tx *gorm.DB, currencyID uint) (bool, *model.Currency, error) {
	var cur model.Currency
	if err := tx.Where("id = ?", currencyID).First(&cur).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil, ErrCurrencyNotFound
		}
		return false, nil, err
	}
	return cur.Code == model.PointCurrencyCode, &cur, nil
}

// Apply 在事务内：① 行锁余额行 → ② 校验非负 → ③ 写流水（幂等）→ ④ 更新余额。
//
// 幂等：若 (RefType, RefID, Kind) 命中唯一索引冲突，则视为重放，回查现有 ledger 直接返回，不再改余额。
//
// 积分（currency.code == "points"）特殊路径：
//
//	recharge / refund / adjust(正数) → applyCore + 创建 PointBatch
//	spend / adjust(负数)             → 按 expires_at ASC 锁 batch、扣 remaining、写多条 Consumption + applyCore
//	expire                           → 仅 sweep 内部用；扣余额并标 batch=expired
//
// 其他币种走原始路径，零变更。
func (s *CurrencyService) Apply(ctx context.Context, opts ApplyOpts) (*model.CurrencyLedger, error) {
	var out *model.CurrencyLedger
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		led, err := s.ApplyTx(tx, opts)
		out = led
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ApplyTx 同 Apply，但在调用方已开启的事务里执行（余额行同样 FOR UPDATE 锁住）：调用方的事务
// 回滚时流水与余额一起回滚。下单用它把扣款与写订单放进同一个事务（NV-33）。
func (s *CurrencyService) ApplyTx(tx *gorm.DB, opts ApplyOpts) (*model.CurrencyLedger, error) {
	if !validKind(opts.Kind) {
		return nil, ErrInvalidLedgerKind
	}
	if opts.RefType == "" || opts.RefID == "" {
		return nil, ErrLedgerRefRequired
	}
	if opts.UserID == 0 || opts.CurrencyID == 0 {
		return nil, errors.New("user_id 和 currency_id 不能为空")
	}
	isPoint, cur, err := s.isPointCurrency(tx, opts.CurrencyID)
	if err != nil {
		return nil, err
	}
	var out *model.CurrencyLedger
	if isPoint {
		out, err = s.applyPoint(tx, opts, cur)
	} else {
		out, err = s.applyCore(tx, opts)
	}
	if err != nil {
		return nil, err
	}
	if out == nil {
		return &CurrencyLedger0, nil
	}
	return out, nil
}

// applyCore 执行原始的"行锁 → 校验 → 写流水 → 更新余额"逻辑，
// 不做任何 PointBatch 副作用。所有币种共用此函数。
func (s *CurrencyService) applyCore(tx *gorm.DB, opts ApplyOpts) (*model.CurrencyLedger, error) {
	// 0) 幂等预检：先查重放
	var existed model.CurrencyLedger
	err := tx.Where("ref_type = ? AND ref_id = ? AND kind = ?", opts.RefType, opts.RefID, opts.Kind).
		First(&existed).Error
	if err == nil {
		return &existed, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// 1) 行锁取余额（不存在则插 0）
	var bal model.CurrencyBalance
	err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ? AND currency_id = ?", opts.UserID, opts.CurrencyID).
		First(&bal).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		bal = model.CurrencyBalance{
			UserID:     opts.UserID,
			CurrencyID: opts.CurrencyID,
			Balance:    "0",
			Frozen:     "0",
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&bal).Error; err != nil {
			return nil, err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ? AND currency_id = ?", opts.UserID, opts.CurrencyID).
			First(&bal).Error; err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}

	curBal, _ := decimal.NewFromString(emptyAsZero(bal.Balance))
	curFrz, _ := decimal.NewFromString(emptyAsZero(bal.Frozen))
	newBal := curBal.Add(opts.Change)
	newFrz := curFrz.Add(opts.DeltaFroz)

	if newBal.IsNegative() && !opts.AllowNegative {
		return nil, fmt.Errorf("%w（还差 %s）", ErrInsufficientFunds, newBal.Neg().String())
	}
	if newFrz.IsNegative() {
		return nil, fmt.Errorf("%w（还差 %s）", ErrInsufficientFroz, newFrz.Neg().String())
	}

	ledger := &model.CurrencyLedger{
		UserID:         opts.UserID,
		CurrencyID:     opts.CurrencyID,
		Kind:           opts.Kind,
		Change:         opts.Change.String(),
		BalanceAfter:   newBal.String(),
		FrozenAfter:    newFrz.String(),
		RefType:        opts.RefType,
		RefID:          opts.RefID,
		Memo:           opts.Memo,
		OperatorUserID: opts.Operator,
	}
	if err := tx.Create(ledger).Error; err != nil {
		if isUniqueViolation(err) {
			if e := tx.Where("ref_type = ? AND ref_id = ? AND kind = ?",
				opts.RefType, opts.RefID, opts.Kind).First(&existed).Error; e == nil {
				return &existed, nil
			}
		}
		return nil, err
	}

	if err := tx.Model(&model.CurrencyBalance{}).
		Where("id = ?", bal.ID).
		Updates(map[string]any{
			"balance": newBal.String(),
			"frozen":  newFrz.String(),
			"version": gorm.Expr("version + 1"),
		}).Error; err != nil {
		return nil, err
	}
	return ledger, nil
}

// applyPoint 处理积分类币种：发放新建 PointBatch；消费按近过期排序行锁扣 remaining；
// 退款按订单反查 Consumption 回填；过期由 sweep 写 expire 流水。
func (s *CurrencyService) applyPoint(tx *gorm.DB, opts ApplyOpts, cur *model.Currency) (*model.CurrencyLedger, error) {
	switch opts.Kind {
	case model.LedgerKindRecharge, model.LedgerKindRefund:
		return s.applyPointGrant(tx, opts, cur)
	case model.LedgerKindAdjust:
		if opts.Change.IsPositive() {
			return s.applyPointGrant(tx, opts, cur)
		}
		if opts.Change.IsNegative() {
			return s.applyPointSpend(tx, opts)
		}
		// Change == 0：仅写流水，不动余额/批次
		return s.applyCore(tx, opts)
	case model.LedgerKindSpend:
		return s.applyPointSpend(tx, opts)
	case model.LedgerKindExpire:
		// sweep 内部已经构造好 ApplyOpts，这里按普通负向扣减写 ledger，
		// 不再扣 batch（batch 由 sweep 自己 status=expired）
		return s.applyCore(tx, opts)
	default:
		// freeze / unfreeze / settle：暂不支持积分冻结，按原逻辑透传
		return s.applyCore(tx, opts)
	}
}

// applyPointGrant 发放：先 applyCore 写流水/加余额，再创建 PointBatch（remaining=granted）。
// expires_at 优先用 opts.ExpiresAt，其次按 currency.DefaultValidityDays 派生。
func (s *CurrencyService) applyPointGrant(tx *gorm.DB, opts ApplyOpts, cur *model.Currency) (*model.CurrencyLedger, error) {
	if !opts.Change.IsPositive() {
		return nil, errors.New("积分发放金额必须为正")
	}
	led, err := s.applyCore(tx, opts)
	if err != nil {
		return nil, err
	}
	// 幂等回放：若 ledger 已存在则同时检查 batch 是否已建过
	var existedBatch model.PointBatch
	bErr := tx.Where("source_ledger_id = ?", led.ID).First(&existedBatch).Error
	if bErr == nil {
		return led, nil
	}
	if !errors.Is(bErr, gorm.ErrRecordNotFound) {
		return nil, bErr
	}

	var expiresAt *time.Time
	if opts.ExpiresAt != nil {
		expiresAt = opts.ExpiresAt
	} else if cur.DefaultValidityDays != nil && *cur.DefaultValidityDays > 0 {
		t := time.Now().AddDate(0, 0, *cur.DefaultValidityDays)
		expiresAt = &t
	}

	batch := model.PointBatch{
		UserID:          opts.UserID,
		CurrencyID:      opts.CurrencyID,
		GrantedAmount:   opts.Change.String(),
		RemainingAmount: opts.Change.String(),
		GrantedAt:       time.Now(),
		ExpiresAt:       expiresAt,
		Status:          model.PointBatchActive,
		SourceRefType:   opts.RefType,
		SourceRefID:     opts.RefID,
		SourceLedgerID:  led.ID,
		Memo:            opts.Memo,
	}
	if err := tx.Create(&batch).Error; err != nil {
		return nil, err
	}
	return led, nil
}

// applyPointSpend 消费：按 expires_at ASC 行锁 active 批次，逐个扣 remaining，
// 写多条 PointBatchConsumption；最终写一条 spend 流水（applyCore 内部）。
func (s *CurrencyService) applyPointSpend(tx *gorm.DB, opts ApplyOpts) (*model.CurrencyLedger, error) {
	need := opts.Change.Abs()
	if !need.IsPositive() {
		return nil, errors.New("积分消费金额必须非零")
	}

	// 0) 幂等：若已有相同 (ref_type, ref_id, kind) 流水则直接返回
	var existed model.CurrencyLedger
	if err := tx.Where("ref_type = ? AND ref_id = ? AND kind = ?",
		opts.RefType, opts.RefID, opts.Kind).First(&existed).Error; err == nil {
		return &existed, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// 1) 锁所有可用 batch（按近过期），逐批扣减
	var batches []model.PointBatch
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("user_id = ? AND currency_id = ? AND status = ?",
			opts.UserID, opts.CurrencyID, model.PointBatchActive).
		Where("expires_at IS NULL OR expires_at > ?", time.Now()).
		Order("expires_at ASC NULLS LAST, id ASC").
		Find(&batches).Error; err != nil {
		return nil, err
	}

	type hit struct {
		batchID uint
		amount  decimal.Decimal
	}
	hits := make([]hit, 0, len(batches))
	remainingNeed := need
	for i := range batches {
		if !remainingNeed.IsPositive() {
			break
		}
		b := &batches[i]
		bRem, _ := decimal.NewFromString(emptyAsZero(b.RemainingAmount))
		if !bRem.IsPositive() {
			continue
		}
		take := decimal.Min(bRem, remainingNeed)
		hits = append(hits, hit{batchID: b.ID, amount: take})
		remainingNeed = remainingNeed.Sub(take)
	}
	if remainingNeed.IsPositive() {
		return nil, fmt.Errorf("%w（还差 %s）", ErrInsufficientFunds, remainingNeed.String())
	}

	// 2) applyCore 写 spend 流水 + 扣余额
	led, err := s.applyCore(tx, opts)
	if err != nil {
		return nil, err
	}

	// 3) 更新 batch.remaining + 写 consumption
	for _, h := range hits {
		// 重新读 batch 计算新 remaining
		var b model.PointBatch
		if err := tx.First(&b, h.batchID).Error; err != nil {
			return nil, err
		}
		bRem, _ := decimal.NewFromString(emptyAsZero(b.RemainingAmount))
		newRem := bRem.Sub(h.amount)
		updates := map[string]any{"remaining_amount": newRem.String()}
		if !newRem.IsPositive() {
			updates["status"] = model.PointBatchExhausted
		}
		if err := tx.Model(&model.PointBatch{}).Where("id = ?", b.ID).
			Updates(updates).Error; err != nil {
			return nil, err
		}
		cons := model.PointBatchConsumption{
			BatchID:  b.ID,
			LedgerID: led.ID,
			UserID:   opts.UserID,
			RefType:  opts.RefType,
			RefID:    opts.RefID,
			Amount:   h.amount.String(),
		}
		if err := tx.Create(&cons).Error; err != nil {
			return nil, err
		}
	}
	return led, nil
}

// RefundPointsByOrder 退款专用：按订单反查所有 Consumption，回填原批次 remaining。
// 已过期的 batch 跳过（金额视为永久消耗）。最终写一条 refund 流水（数额=未过期部分之和）。
//
// 退款流程目前没有上层入口，本函数留作售后接入点；幂等键 (ref_type=order_refund, ref_id, refund)。
func (s *CurrencyService) RefundPointsByOrder(ctx context.Context, userID, currencyID uint, orderCode string, operator uint, memo string) (*model.CurrencyLedger, error) {
	var order model.Order
	if err := s.db.WithContext(ctx).Where("code = ?", orderCode).Limit(1).Find(&order).Error; err != nil {
		return nil, err
	}
	var out *model.CurrencyLedger
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 找该订单的所有 spend consumption
		var cons []model.PointBatchConsumption
		if err := tx.Where("ref_type = ? AND ref_id = ?", "order", orderCode).Find(&cons).Error; err != nil {
			return err
		}
		if len(cons) == 0 {
			return errors.New("该订单未找到积分消费记录")
		}
		now := time.Now()
		refundable := decimal.Zero
		for _, c := range cons {
			amt, _ := decimal.NewFromString(emptyAsZero(c.Amount))
			var b model.PointBatch
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&b, c.BatchID).Error; err != nil {
				return err
			}
			if b.ExpiresAt != nil && !b.ExpiresAt.After(now) {
				// 原批次已过期：金额沉没，不回填
				continue
			}
			bRem, _ := decimal.NewFromString(emptyAsZero(b.RemainingAmount))
			newRem := bRem.Add(amt)
			updates := map[string]any{
				"remaining_amount": newRem.String(),
				"status":           model.PointBatchActive,
			}
			if err := tx.Model(&model.PointBatch{}).Where("id = ?", b.ID).Updates(updates).Error; err != nil {
				return err
			}
			refundable = refundable.Add(amt)
		}
		// 删除 consumption 记录避免二次退款
		if err := tx.Where("ref_type = ? AND ref_id = ?", "order", orderCode).
			Delete(&model.PointBatchConsumption{}).Error; err != nil {
			return err
		}
		// 写 refund 流水（applyCore 直接路径，避免再次创建 batch）
		led, err := s.applyCore(tx, ApplyOpts{
			UserID:     userID,
			CurrencyID: currencyID,
			Kind:       model.LedgerKindRefund,
			Change:     refundable,
			RefType:    "order_refund",
			RefID:      orderCode,
			Memo:       memo,
			Operator:   operator,
		})
		if err != nil {
			return err
		}
		out = led
		return nil
	})
	return out, err
}

// === 撤销发放（专门用于 B 站积分发放周期的「撤销」操作） ===

var (
	ErrBatchNotFound     = errors.New("积分批次不存在")
	ErrBatchNotRevocable = errors.New("当前批次状态不可撤销")
)

// RevokeBatchOpts 见 RevokeBatch。
type RevokeBatchOpts struct {
	BatchID     uint
	DeductSpent bool   // true：全额回收 GrantedAmount；false：只回收 RemainingAmount
	RefType     string // 业务方传 "bili_payout_revoke"
	RefID       string // c{cycleID}_i{itemID}
	Memo        string
	Operator    uint
}

// RevokeBatch 撤销一个 PointBatch。
//
// 不走 spend 路径（spend 按 expires_at ASC 全局扣减，可能扣到别的批次）；
// 这里要精确扣这一个 batch。事务步骤：
//  1. 锁 batch；幂等：若已撤销则直接返回已存在的 revoke ledger
//  2. 算回收金额：DeductSpent ? GrantedAmount : RemainingAmount
//  3. applyCore 写 revoke ledger（AllowNegative=true）+ 扣 balance
//  4. UPDATE batch SET remaining_amount=0, status=revoked
//
// 幂等键：(RefType, RefID, Kind=revoke) 唯一索引保证重放无副作用。
func (s *CurrencyService) RevokeBatch(ctx context.Context, opts RevokeBatchOpts) (*model.CurrencyLedger, error) {
	if opts.BatchID == 0 {
		return nil, errors.New("batch_id 不能为空")
	}
	if opts.RefType == "" || opts.RefID == "" {
		return nil, ErrLedgerRefRequired
	}

	var out *model.CurrencyLedger
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 0) 幂等：找已有 revoke ledger
		var existed model.CurrencyLedger
		if err := tx.Where("ref_type = ? AND ref_id = ? AND kind = ?",
			opts.RefType, opts.RefID, model.LedgerKindRevoke).First(&existed).Error; err == nil {
			out = &existed
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// 1) 锁 batch
		var b model.PointBatch
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&b, opts.BatchID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrBatchNotFound
			}
			return err
		}
		// active / exhausted 都允许撤销；expired / revoked 拒绝
		if b.Status != model.PointBatchActive && b.Status != model.PointBatchExhausted {
			return fmt.Errorf("%w: 当前 status=%s", ErrBatchNotRevocable, b.Status)
		}

		granted, _ := decimal.NewFromString(emptyAsZero(b.GrantedAmount))
		remaining, _ := decimal.NewFromString(emptyAsZero(b.RemainingAmount))

		// 2) 算回收金额
		var amount decimal.Decimal
		if opts.DeductSpent {
			amount = granted
		} else {
			amount = remaining
		}

		// 3) 写 revoke ledger（即使 amount=0 也走一次以留下审计；core 内幂等）
		var led *model.CurrencyLedger
		if amount.IsPositive() {
			l, err := s.applyCore(tx, ApplyOpts{
				UserID:        b.UserID,
				CurrencyID:    b.CurrencyID,
				Kind:          model.LedgerKindRevoke,
				Change:        amount.Neg(),
				RefType:       opts.RefType,
				RefID:         opts.RefID,
				Memo:          opts.Memo,
				Operator:      opts.Operator,
				AllowNegative: true,
			})
			if err != nil {
				return err
			}
			led = l
		}

		// 4) UPDATE batch
		if err := tx.Model(&model.PointBatch{}).Where("id = ?", b.ID).
			Updates(map[string]any{
				"remaining_amount": "0",
				"status":           model.PointBatchRevoked,
			}).Error; err != nil {
			return err
		}

		out = led
		return nil
	})
	return out, err
}

// CurrencyLedger0 占位空值，仅 Apply 末尾兜底用
var CurrencyLedger0 = model.CurrencyLedger{}

// 尝试简单识别 PG/SQLite 的唯一索引冲突；若不命中，调用方按普通错误处理。
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "duplicate key value") ||
		strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "23505")
}

func emptyAsZero(s string) string {
	if strings.TrimSpace(s) == "" {
		return "0"
	}
	return s
}

// === 积分到期回收 ===

// StartExpireSweepDaemon 启动一个 goroutine，按日触发 RunExpireSweep。
// hour/minute 指定每日运行时刻（本地时区）。ctx 取消时退出。
func (s *CurrencyService) StartExpireSweepDaemon(ctx context.Context, hour, minute int) {
	go func() {
		// 启动后先等到下一次目标时刻
		next := nextDailyAt(time.Now(), hour, minute)
		for {
			wait := time.Until(next)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if _, err := s.RunExpireSweep(ctx); err != nil {
				// 失败不致命，下一次再跑
				_ = err
			}
			next = next.Add(24 * time.Hour)
		}
	}()
}

func nextDailyAt(now time.Time, hour, minute int) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
	if !t.After(now) {
		t = t.Add(24 * time.Hour)
	}
	return t
}

// ExpireSweepResult sweep 任务的执行结果摘要。
type ExpireSweepResult struct {
	BatchesExpired int    `json:"batches_expired"`
	AmountReclaim  string `json:"amount_reclaim"`
}

// RunExpireSweep 扫描所有 active 且已过期的 PointBatch：
//
//  1. 单事务、行锁（每个用户一段一段处理，按批次 id 升序）；
//  2. 把 batch.status 标 expired、remaining 清零；
//  3. 写一条 expire 流水，幂等键 (batch_expire, batch.id, expire)；
//  4. 扣 CurrencyBalance.balance。
//
// 重入幂等：第二次跑同一个 batch 会因唯一索引冲突命中 applyCore 重放分支，不会重复扣余额。
func (s *CurrencyService) RunExpireSweep(ctx context.Context) (*ExpireSweepResult, error) {
	out := &ExpireSweepResult{}
	totalReclaim := decimal.Zero

	for {
		// 每轮取一小批，避免单事务过长
		var batches []model.PointBatch
		if err := s.db.WithContext(ctx).
			Where("status = ? AND expires_at IS NOT NULL AND expires_at <= ? AND remaining_amount::numeric > 0",
				model.PointBatchActive, time.Now()).
			Order("id asc").Limit(500).Find(&batches).Error; err != nil {
			return out, err
		}
		if len(batches) == 0 {
			break
		}
		for _, b := range batches {
			amt, _ := decimal.NewFromString(emptyAsZero(b.RemainingAmount))
			if !amt.IsPositive() {
				// 并发安全：先在事务里 mark expired
				_ = s.db.WithContext(ctx).Model(&model.PointBatch{}).Where("id = ?", b.ID).
					Update("status", model.PointBatchExpired).Error
				continue
			}
			err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
				// 行锁 batch 防止并发 sweep
				var locked model.PointBatch
				if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&locked, b.ID).Error; err != nil {
					return err
				}
				if locked.Status != model.PointBatchActive {
					return nil // 已被处理
				}
				lockedAmt, _ := decimal.NewFromString(emptyAsZero(locked.RemainingAmount))
				if !lockedAmt.IsPositive() {
					return tx.Model(&model.PointBatch{}).Where("id = ?", locked.ID).
						Update("status", model.PointBatchExpired).Error
				}
				// 写 expire 流水（applyCore 内幂等）
				if _, err := s.applyCore(tx, ApplyOpts{
					UserID:     locked.UserID,
					CurrencyID: locked.CurrencyID,
					Kind:       model.LedgerKindExpire,
					Change:     lockedAmt.Neg(),
					RefType:    "batch_expire",
					RefID:      fmt.Sprintf("%d", locked.ID),
					Memo:       "积分到期回收",
				}); err != nil {
					return err
				}
				// 标 batch=expired，remaining 清零
				return tx.Model(&model.PointBatch{}).Where("id = ?", locked.ID).
					Updates(map[string]any{
						"status":           model.PointBatchExpired,
						"remaining_amount": "0",
					}).Error
			})
			if err != nil {
				return out, err
			}
			out.BatchesExpired++
			totalReclaim = totalReclaim.Add(amt)
		}
		if len(batches) < 500 {
			break
		}
	}
	out.AmountReclaim = totalReclaim.String()
	return out, nil
}

// ExpireBatchManually 手动过期单个 PointBatch。
//
//   - 仅支持 status=active 的批次；其它状态直接返回错误；
//   - 写一条 kind=expire 流水（ref_type=batch_manual_expire，ref_id=batch.id）；
//     幂等键 (batch_manual_expire, batch.id, expire) → 重入安全；
//   - 扣 CurrencyBalance.balance；
//   - 把 batch.remaining_amount 清零、status 标 expired。
//
// 与 sweep 的区别仅在 ref_type 不同：分开是为了流水里能区分"自动到期" vs "管理员手动过期"。
func (s *CurrencyService) ExpireBatchManually(ctx context.Context, batchID, operatorUserID uint, reason string) (*model.PointBatch, error) {
	var out model.PointBatch
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var locked model.PointBatch
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&locked, batchID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("批次不存在")
			}
			return err
		}
		if locked.Status != model.PointBatchActive {
			return fmt.Errorf("批次状态为 %s，无法过期", locked.Status)
		}
		amt, _ := decimal.NewFromString(emptyAsZero(locked.RemainingAmount))
		memo := "管理员手动过期积分"
		if reason != "" {
			memo = memo + "：" + reason
		}
		if amt.IsPositive() {
			if _, err := s.applyCore(tx, ApplyOpts{
				UserID:     locked.UserID,
				CurrencyID: locked.CurrencyID,
				Kind:       model.LedgerKindExpire,
				Change:     amt.Neg(),
				RefType:    "batch_manual_expire",
				RefID:      fmt.Sprintf("%d", locked.ID),
				Memo:       memo,
				Operator:   operatorUserID,
			}); err != nil {
				return err
			}
		}
		if err := tx.Model(&model.PointBatch{}).Where("id = ?", locked.ID).
			Updates(map[string]any{
				"status":           model.PointBatchExpired,
				"remaining_amount": "0",
			}).Error; err != nil {
			return err
		}
		return tx.First(&out, locked.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ResetBalance 把指定用户在指定币种上的可用余额清零（不动 frozen）。
//
//   - 当前余额 == 0 → 直接返回 nil（幂等，不写流水）
//   - 余额 > 0      → 写一条 kind=adjust，change = -balance 的 ledger
//   - 余额 < 0      → 写一条 kind=adjust，change = -balance（即正数）补回 0
//
// 对积分类币种，applyPointSpend 会按 expires_at ASC 锁批次扣减；负向 adjust 也走该路径。
func (s *CurrencyService) ResetBalance(ctx context.Context, userID, currencyID, operator uint, memo string) (*model.CurrencyLedger, error) {
	var bal model.CurrencyBalance
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND currency_id = ?", userID, currencyID).
		First(&bal).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	current, _ := decimal.NewFromString(bal.Balance)
	if current.IsZero() {
		return nil, nil
	}
	change := current.Neg()
	if memo == "" {
		memo = "管理员清零余额"
	}
	refID := fmt.Sprintf("reset:%d:%d:%d", operator, userID, time.Now().UnixNano())
	return s.Apply(ctx, ApplyOpts{
		UserID:     userID,
		CurrencyID: currencyID,
		Kind:       model.LedgerKindAdjust,
		Change:     change,
		RefType:    "admin_reset",
		RefID:      refID,
		Memo:       memo,
		Operator:   operator,
	})
}

// AdminResetReport 批量清零结果。
type AdminResetReport struct {
	Total   int              `json:"total"`
	Reset   int              `json:"reset"`
	Skipped int              `json:"skipped"` // 余额已为 0 跳过
	Failed  int              `json:"failed"`
	Items   []AdminResetItem `json:"items"`
}

type AdminResetItem struct {
	UserID     uint   `json:"user_id"`
	CurrencyID uint   `json:"currency_id"`
	OK         bool   `json:"ok"`
	OldBalance string `json:"old_balance,omitempty"`
	Skipped    bool   `json:"skipped,omitempty"`
	Error      string `json:"error,omitempty"`
}

// AdminBatchReset 批量清零：对每个 (userID, currencyID) 调一次 ResetBalance。
// 当 currencyID == 0 时表示该用户在所有启用币种上一并清零。
// 任一失败不影响其它，单条记录在 Items 中报告。
func (s *CurrencyService) AdminBatchReset(ctx context.Context, userIDs []uint, currencyID, operator uint, memo string) (*AdminResetReport, error) {
	rep := &AdminResetReport{}
	if len(userIDs) == 0 {
		return rep, nil
	}
	currencyIDs := []uint{currencyID}
	if currencyID == 0 {
		var rows []model.Currency
		if err := s.db.WithContext(ctx).Where("is_enabled = ?", true).
			Find(&rows).Error; err != nil {
			return nil, err
		}
		currencyIDs = currencyIDs[:0]
		for _, r := range rows {
			currencyIDs = append(currencyIDs, r.ID)
		}
	}
	for _, uid := range userIDs {
		for _, cid := range currencyIDs {
			rep.Total++
			var bal model.CurrencyBalance
			oldBal := "0"
			if err := s.db.WithContext(ctx).
				Where("user_id = ? AND currency_id = ?", uid, cid).
				First(&bal).Error; err == nil {
				oldBal = bal.Balance
			}
			led, err := s.ResetBalance(ctx, uid, cid, operator, memo)
			if err != nil {
				rep.Failed++
				rep.Items = append(rep.Items, AdminResetItem{
					UserID: uid, CurrencyID: cid, OK: false, Error: err.Error(),
				})
				continue
			}
			if led == nil {
				rep.Skipped++
				rep.Items = append(rep.Items, AdminResetItem{
					UserID: uid, CurrencyID: cid, OK: true, Skipped: true,
				})
				continue
			}
			rep.Reset++
			rep.Items = append(rep.Items, AdminResetItem{
				UserID: uid, CurrencyID: cid, OK: true, OldBalance: oldBal,
			})
		}
	}
	return rep, nil
}
