package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 全局订单兑换 + 兑换防刷。
//
//   - 全局兑换：用户只输入B站订单号，系统在所有已接入的B站店铺（工坊与小店两套订单接口）里并发查单，
//     命中后按那家店的规格绑定定位到商城商品，再走与商品页兑换相同的建单流程（claim）。
//   - 防刷：两个入口的每次输入都记一条 WorkshopRedeemAttempt。计入的失败（订单号无效、查无此单、
//     已被他人兑换、不是这个商品的订单）累加到用户的 WorkshopRedeemGuard，连续 5 次禁用兑换，
//     中途成功一次清零；禁用后只有超管能在「兑换统计」页解除。B站接口故障、店铺配置问题、
//     订单已找到但暂不满足兑换条件（未收货 / 售后中）不计入。

var (
	ErrWorkshopRedeemBlocked = fmt.Errorf("连续兑换失败 %d 次，兑换功能已暂停，请联系管理员解除", model.WorkshopRedeemMaxFailures)
	ErrWorkshopRedeemBusy    = errors.New("上一次兑换还在进行中，请稍候再试")
)

// workshopNoCountError 兑换没有成功，但不是用户输入造成的：不计入连续失败次数。
type workshopNoCountError struct{ err error }

func (e workshopNoCountError) Error() string { return e.err.Error() }
func (e workshopNoCountError) Unwrap() error { return e.err }

func noCount(err error) error {
	if err == nil {
		return nil
	}
	return workshopNoCountError{err}
}

// workshopPrivateError 兑换失败时，给用户看的说法与内部原因分开：Error() 只有用户该看到的，不提店铺号、
// B站登录失效、接口故障这些店内信息；Detail 是具体原因，只写进兑换记录（超管「兑换统计」）和日志。
type workshopPrivateError struct {
	user   string
	detail string
}

func (e workshopPrivateError) Error() string { return e.user }

func privateErr(user, detail string) error { return workshopPrivateError{user: user, detail: detail} }

// redeemLogMessage 兑换记录里的原因：有内部原因时记内部原因，并附上用户看到的说法。
func redeemLogMessage(err error) string {
	var p workshopPrivateError
	if errors.As(err, &p) {
		return p.detail + "｜用户看到：" + p.user
	}
	return err.Error()
}

// redeemTechnical 数据库 / 网络 / 存储这类技术错误不是用户的错：不计入连续失败次数，用户只看到通用说法，
// 原文进兑换记录。已经分好「用户说法 / 内部原因」的错误原样返回。
func redeemTechnical(err error) error {
	if err == nil {
		return nil
	}
	var p workshopPrivateError
	if errors.As(err, &p) {
		return err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) || response.LooksTechnical(err.Error()) {
		return noCount(privateErr("兑换暂时没有成功，请稍后再试", err.Error()))
	}
	return err
}

// countsAsFailure 这次失败是否计入用户的连续失败次数。
func countsAsFailure(err error) bool {
	if err == nil || errors.Is(err, ErrWorkshopRedeemBusy) || errors.Is(err, ErrWorkshopRedeemBlocked) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var nc workshopNoCountError
	var ineligible workshopIneligibleError
	return !errors.As(err, &nc) && !errors.As(err, &ineligible)
}

// WorkshopRedeemMeta 调用来源，只用于记录。
type WorkshopRedeemMeta struct {
	ClientID string
	IP       string
}

type WorkshopRedeemAnyInput struct {
	OrderID   string `json:"order_id"`
	AddressID uint   `json:"address_id"`
	// ProductCode 可选：已知是哪个商品时（如实物商品补选收货地址后再提交）直接按该商品兑换。
	ProductCode string `json:"product_code"`
}

// WorkshopRedeemProduct 兑换到的商品。
type WorkshopRedeemProduct struct {
	ID          uint   `json:"id"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	CoverURL    string `json:"cover_url"`
	ProductType string `json:"product_type"`
}

// WorkshopRedeemResult 全局兑换的结果。
type WorkshopRedeemResult struct {
	Order   *model.Order           `json:"order,omitempty"`
	Product *WorkshopRedeemProduct `json:"product,omitempty"`
	// Already 这张B站订单之前已由本人兑换，返回的是当时的商城订单。
	Already bool `json:"already"`
	// NeedAddress 实物商品：请选择收货地址后带上 product_code 与 address_id 再提交（不算失败）。
	NeedAddress bool `json:"need_address"`
}

// WorkshopRedeemStatus 当前用户的兑换状态（前端据此提前提示）。
type WorkshopRedeemStatus struct {
	Blocked     bool `json:"blocked"`
	Failures    int  `json:"failures"`
	MaxFailures int  `json:"max_failures"`
	Remaining   int  `json:"remaining"`
}

// ---------- 全局兑换 ----------

// RedeemAny 全局兑换（不经防刷，见 RedeemAnyGuarded）。
func (s *BiliWorkshopService) RedeemAny(ctx context.Context, userID uint, in WorkshopRedeemAnyInput) (*WorkshopRedeemResult, error) {
	return s.redeemAny(ctx, userID, in, WorkshopRedeemMeta{})
}

func (s *BiliWorkshopService) redeemAny(ctx context.Context, userID uint, in WorkshopRedeemAnyInput, meta WorkshopRedeemMeta) (*WorkshopRedeemResult, error) {
	in.OrderID = strings.TrimSpace(in.OrderID)
	in.ProductCode = strings.TrimSpace(in.ProductCode)
	if userID == 0 {
		return nil, noCount(errors.New("请先登录"))
	}
	if !workshopIDPattern.MatchString(in.OrderID) {
		return nil, errors.New("请输入有效的B站订单号")
	}
	redeemIn := WorkshopRedeemInput{OrderID: in.OrderID, AddressID: in.AddressID}
	if in.ProductCode != "" {
		order, err := s.Redeem(ctx, userID, in.ProductCode, redeemIn)
		if err != nil {
			return nil, err
		}
		return s.redeemResult(order, false)
	}

	// 已兑换过：本人兑换的直接返回当时的订单，别人的算失败。
	var prior model.BiliWorkshopRedemption
	err := s.db.WithContext(ctx).Where("external_order_id = ?", in.OrderID).First(&prior).Error
	if err == nil {
		if prior.BuyerUserID != userID {
			return nil, errors.New("该B站订单已经兑换")
		}
		var order model.Order
		if err := s.db.WithContext(ctx).First(&order, prior.OrderID).Error; err != nil {
			return nil, err
		}
		return s.redeemResult(&order, true)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	accounts, preferred, offline, err := s.redeemableAccounts(ctx)
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		detail := "没有已登录、启用并绑定了上架商品的B站店铺"
		if len(offline) > 0 {
			detail += "；B站登录失效的：" + workshopAccountLabels(offline)
		}
		return nil, noCount(privateErr("暂时无法用B站订单兑换，请稍后再试", detail))
	}
	scanCtx, cancel := context.WithTimeout(ctx, workshopRedeemBudget)
	defer cancel()
	hit, err := s.scanShops(scanCtx, accounts, offline, in.OrderID, func(a model.BiliWorkshopAccount) string { return preferred[a.ID] })
	if err != nil {
		var miss workshopPrivateError
		if errors.As(err, &miss) {
			// 全局入口没有「已绑定」的语境，换成面向全局入口的说法（计入与否不变，内部原因照旧进兑换记录）。
			var nc workshopNoCountError
			if errors.As(err, &nc) {
				return nil, noCount(privateErr("暂时无法查询B站订单，请稍后重试", miss.detail))
			}
			user := "没有找到这笔B站订单，请核对订单号（需为已完成的B站工坊 / 小店订单）"
			if strings.Contains(miss.user, "店铺暂时无法查询") {
				user += "；如果确认订单号无误，可能是店铺暂时无法查询，请稍后再试"
			}
			return nil, privateErr(user, miss.detail)
		}
		return nil, err
	}
	if err := s.fillWorkshopSkuIDs(ctx, hit.Account.Cookie, hit.Order); err != nil {
		return nil, noCount(privateErr("暂时无法核对这笔订单的规格，请稍后再试；一直不行请联系店主",
			workshopAccountLabel(hit.Account)+"：补订单规格失败："+err.Error()))
	}
	product, err := s.productForOrder(ctx, hit.Account, hit.Order)
	if err != nil {
		return nil, err
	}
	if err := workshopStartError(product.WorkshopRedeemStartAt, time.Now()); err != nil {
		return nil, err
	}
	if product.ProductType == model.ProductTypePhysical && in.AddressID == 0 {
		res, err := s.redeemResult(nil, false)
		if err != nil {
			return nil, err
		}
		res.Product = s.redeemProduct(product)
		res.NeedAddress = true
		return res, nil
	}
	order, err := s.claim(ctx, userID, *product, hit.Account, hit.Order, redeemIn)
	if err != nil {
		return nil, err
	}
	return s.redeemResult(order, false)
}

// redeemableAccounts 全部可用于兑换的B站店铺：已登录、启用，且至少绑定了一个上架商品（店铺也启用）。
// preferred 给出每家店先查哪套订单接口：它的绑定全来自小店时先查小店，否则先查工坊。
func (s *BiliWorkshopService) redeemableAccounts(ctx context.Context) ([]model.BiliWorkshopAccount, map[uint]string, []model.BiliWorkshopAccount, error) {
	bound := func(loggedIn bool) ([]model.BiliWorkshopAccount, error) {
		rows := []model.BiliWorkshopAccount{}
		q := s.db.WithContext(ctx).Table("bili_workshop_accounts a").Where("a.is_enabled = ?", true)
		if loggedIn {
			q = q.Where("a.cookie <> '' AND a.shop_id <> ''")
		} else {
			q = q.Where("(a.cookie = '' OR a.shop_id = '')")
		}
		err := q.Where(`EXISTS (SELECT 1 FROM bili_workshop_bindings b
			JOIN products p ON p.id = b.product_id
			JOIN merchants m ON m.id = p.merchant_id
			WHERE b.account_id = a.id AND p.status = ? AND m.is_enabled = ?)`, model.ProductStatusListed, true).
			Select("a.*").Order("a.id asc").Find(&rows).Error
		return rows, err
	}
	rows, err := bound(true)
	if err != nil {
		return nil, nil, nil, err
	}
	// B站登录失效的店铺查不了单：算作「没查成」（见 scanShops 的 offline）。
	offline, err := bound(false)
	if err != nil {
		return nil, nil, nil, err
	}
	preferred := make(map[uint]string, len(rows))
	type src struct {
		AccountID uint
		Source    string
	}
	var sources []src
	if len(rows) > 0 {
		ids := make([]uint, len(rows))
		for i, a := range rows {
			ids[i] = a.ID
		}
		if err := s.db.WithContext(ctx).Model(&model.BiliWorkshopBinding{}).Where("account_id IN ?", ids).
			Distinct("account_id", "source").Scan(&sources).Error; err != nil {
			return nil, nil, nil, err
		}
	}
	kinds := map[uint]map[string]bool{}
	for _, r := range sources {
		if kinds[r.AccountID] == nil {
			kinds[r.AccountID] = map[string]bool{}
		}
		kinds[r.AccountID][normalizeWorkshopSource(r.Source)] = true
	}
	for _, a := range rows {
		k := kinds[a.ID]
		if len(k) == 1 && k[WorkshopSourceShop] {
			preferred[a.ID] = WorkshopSourceShop
		} else {
			preferred[a.ID] = WorkshopSourceWorkshop
		}
	}
	return rows, preferred, offline, nil
}

// productForOrder 按命中店铺的规格绑定，找出这张B站订单对应的唯一商城商品。
func (s *BiliWorkshopService) productForOrder(ctx context.Context, account model.BiliWorkshopAccount, remote *workshopRedeemOrder) (*model.Product, error) {
	var bindings []model.BiliWorkshopBinding
	if err := s.db.WithContext(ctx).Where("account_id = ?", account.ID).Find(&bindings).Error; err != nil {
		return nil, err
	}
	productIDs := []uint{}
	seen := map[uint]bool{}
	for _, row := range remote.SKUs {
		for _, b := range bindings {
			if b.ItemID == row.ItemID && b.ExternalSkuID == row.SkuID && !seen[b.ProductID] {
				seen[b.ProductID] = true
				productIDs = append(productIDs, b.ProductID)
			}
		}
	}
	if len(productIDs) == 0 {
		return nil, noCount(privateErr("这笔订单里的商品还没有对应的商城商品，请联系店主",
			fmt.Sprintf("订单来自「%s」，但订单里的商品还没有绑定商城商品", workshopAccountLabel(account))))
	}
	// 只在上架的商品里找：下架 / 草稿 / 审核中的商品不能兑换，名字也不该出现在给用户的提示里。
	var products []model.Product
	if err := s.db.WithContext(ctx).Where("id IN ? AND status = ?", productIDs, model.ProductStatusListed).
		Order("id asc").Find(&products).Error; err != nil {
		return nil, err
	}
	if len(products) == 0 {
		return nil, noCount(privateErr("这笔订单对应的商品暂时不能兑换，请稍后再试或联系店主",
			fmt.Sprintf("订单来自「%s」，绑定的商城商品 %v 都已删除或未上架", workshopAccountLabel(account), productIDs)))
	}
	if len(products) > 1 {
		names := make([]string, len(products))
		for i, p := range products {
			names[i] = "「" + p.Name + "」"
		}
		return nil, noCount(fmt.Errorf("该订单对应多个商城商品（%s），请到要兑换的商品页输入订单号", strings.Join(names, "")))
	}
	return &products[0], nil
}

func (s *BiliWorkshopService) redeemResult(order *model.Order, already bool) (*WorkshopRedeemResult, error) {
	res := &WorkshopRedeemResult{Order: order, Already: already}
	if order == nil {
		return res, nil
	}
	pid := order.ProductID
	if pid == 0 {
		// 多行订单：取第一行的商品。
		var item model.OrderItem
		if err := s.db.Where("order_id = ?", order.ID).Order("id asc").First(&item).Error; err == nil {
			var sku model.Sku
			if s.db.Select("id", "product_id").First(&sku, item.SkuID).Error == nil {
				pid = sku.ProductID
			}
		}
	}
	var p model.Product
	if pid != 0 && s.db.First(&p, pid).Error == nil {
		res.Product = s.redeemProduct(&p)
	}
	return res, nil
}

func (s *BiliWorkshopService) redeemProduct(p *model.Product) *WorkshopRedeemProduct {
	// 封面：商品封面，没有就用第一张封面图（兑换结果里显示）。
	v := &WorkshopRedeemProduct{ID: p.ID, Code: p.Code, Name: p.Name, CoverURL: productCoverURLs(s.db, []uint{p.ID})[p.ID],
		ProductType: p.ProductType}
	return v
}

// ---------- 防刷 ----------

// RedeemAnyGuarded 全局兑换入口（经防刷）。
func (s *BiliWorkshopService) RedeemAnyGuarded(ctx context.Context, userID uint, in WorkshopRedeemAnyInput, meta WorkshopRedeemMeta) (*WorkshopRedeemResult, error) {
	var res *WorkshopRedeemResult
	err := s.guarded(ctx, userID, model.WorkshopRedeemEntryGlobal, in.OrderID, strings.TrimSpace(in.ProductCode), meta, func() (*attemptOutcome, error) {
		r, err := s.redeemAny(ctx, userID, in, meta)
		if err != nil {
			return nil, err
		}
		res = r
		out := &attemptOutcome{NeedAddress: r.NeedAddress}
		if r.Order != nil {
			out.OrderID = r.Order.ID
		}
		if r.Product != nil {
			out.ProductID, out.ProductCode = r.Product.ID, r.Product.Code
		}
		return out, nil
	})
	return res, err
}

// RedeemGuarded 商品页兑换入口（经防刷），失败同样计入连续失败次数。
func (s *BiliWorkshopService) RedeemGuarded(ctx context.Context, userID uint, code string, in WorkshopRedeemInput, meta WorkshopRedeemMeta) (*model.Order, error) {
	var order *model.Order
	err := s.guarded(ctx, userID, model.WorkshopRedeemEntryProduct, in.OrderID, code, meta, func() (*attemptOutcome, error) {
		o, err := s.Redeem(ctx, userID, code, in)
		if err != nil {
			return nil, err
		}
		order = o
		return &attemptOutcome{OrderID: o.ID}, nil
	})
	return order, err
}

type attemptOutcome struct {
	OrderID     uint
	ProductID   uint
	ProductCode string
	NeedAddress bool
}

// guarded 执行一次兑换：已禁用则直接拒绝；同一用户同时只能有一次兑换在查单（防止并发绕过计数）；
// 结束后按结果记录并更新连续失败次数。返回给用户的错误带上剩余次数 / 禁用说明。
func (s *BiliWorkshopService) guarded(ctx context.Context, userID uint, entry, orderInput, productCode string, meta WorkshopRedeemMeta, run func() (*attemptOutcome, error)) error {
	if userID == 0 {
		return errors.New("请先登录")
	}
	attempt := model.WorkshopRedeemAttempt{
		UserID: userID, Entry: entry, ExternalOrderID: clip(strings.TrimSpace(orderInput), 64),
		ProductCode: clip(productCode, 80), ClientID: clip(meta.ClientID, 100), IP: clip(meta.IP, 64),
	}
	if _, busy := s.inflight.LoadOrStore(userID, struct{}{}); busy {
		attempt.Result, attempt.Message = model.WorkshopRedeemResultError, ErrWorkshopRedeemBusy.Error()
		s.logAttempt(attempt)
		return ErrWorkshopRedeemBusy
	}
	defer s.inflight.Delete(userID)

	var guard model.WorkshopRedeemGuard
	if err := s.db.WithContext(ctx).Where("user_id = ?", userID).Limit(1).Find(&guard).Error; err != nil {
		return err
	}
	if guard.Blocked {
		attempt.Result, attempt.Failures = model.WorkshopRedeemResultBlocked, guard.Failures
		attempt.Message = ErrWorkshopRedeemBlocked.Error()
		s.logAttempt(attempt)
		return ErrWorkshopRedeemBlocked
	}

	started := time.Now()
	out, err := run()
	err = redeemTechnical(err)
	attempt.DurationMs = int(time.Since(started) / time.Millisecond)
	if out != nil {
		attempt.OrderID, attempt.ProductID = out.OrderID, out.ProductID
		if out.ProductCode != "" {
			attempt.ProductCode = clip(out.ProductCode, 80)
		}
	}
	if attempt.ProductID == 0 && productCode != "" {
		var p model.Product
		if s.db.Select("id").Where("code = ?", productCode).Limit(1).Find(&p).Error == nil {
			attempt.ProductID = p.ID
		}
	}
	switch {
	case err == nil && out != nil && out.NeedAddress:
		attempt.Result, attempt.Failures = model.WorkshopRedeemResultNeedAddress, guard.Failures
		s.logAttempt(attempt)
		return nil
	case err == nil:
		attempt.Result = model.WorkshopRedeemResultSuccess
		if guard.Failures > 0 {
			if uerr := s.db.Model(&model.WorkshopRedeemGuard{}).Where("user_id = ? AND blocked = ?", userID, false).
				Updates(map[string]any{"failures": 0, "first_failure_at": nil}).Error; uerr != nil {
				return uerr
			}
		}
		s.logAttempt(attempt)
		return nil
	case !countsAsFailure(err):
		attempt.Result, attempt.Failures, attempt.Message = model.WorkshopRedeemResultError, guard.Failures, clip(redeemLogMessage(err), 500)
		s.logAttempt(attempt)
		return err
	}

	failures, blocked, gerr := s.countFailure(userID)
	if gerr != nil {
		return gerr
	}
	attempt.Result, attempt.Counted, attempt.Failures, attempt.Message = model.WorkshopRedeemResultFailed, true, failures, clip(redeemLogMessage(err), 500)
	s.logAttempt(attempt)
	if blocked {
		// 这次正好满额：报这次的原因，同时让调用方识别为「已禁用」（errors.Is ErrWorkshopRedeemBlocked）。
		return fmt.Errorf("%s。%w", err.Error(), ErrWorkshopRedeemBlocked)
	}
	return fmt.Errorf("%w（已连续失败 %d 次，连续失败 %d 次将暂停兑换）", err, failures, model.WorkshopRedeemMaxFailures)
}

// countFailure 连续失败次数 +1，满额则禁用。返回加后的次数与是否禁用。
func (s *BiliWorkshopService) countFailure(userID uint) (int, bool, error) {
	var guard model.WorkshopRedeemGuard
	err := s.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.WorkshopRedeemGuard{UserID: userID}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", userID).First(&guard).Error; err != nil {
			return err
		}
		guard.Failures++
		if guard.FirstFailureAt == nil || guard.Failures == 1 {
			guard.FirstFailureAt = &now
		}
		guard.LastFailureAt = &now
		if guard.Failures >= model.WorkshopRedeemMaxFailures && !guard.Blocked {
			guard.Blocked, guard.BlockedAt = true, &now
		}
		return tx.Model(&model.WorkshopRedeemGuard{}).Where("user_id = ?", userID).Updates(map[string]any{
			"failures": guard.Failures, "first_failure_at": guard.FirstFailureAt, "last_failure_at": guard.LastFailureAt,
			"blocked": guard.Blocked, "blocked_at": guard.BlockedAt, "updated_at": now,
		}).Error
	})
	return guard.Failures, guard.Blocked, err
}

// logAttempt 记录不影响兑换本身：写失败只打日志。
func (s *BiliWorkshopService) logAttempt(a model.WorkshopRedeemAttempt) {
	if err := s.db.Create(&a).Error; err != nil {
		logger.L.Error("workshop redeem attempt log failed", "user", a.UserID, "order", a.ExternalOrderID, "err", err)
	}
}

// RedeemStatus 当前用户是否被禁用、已连续失败几次。
func (s *BiliWorkshopService) RedeemStatus(userID uint) (*WorkshopRedeemStatus, error) {
	var guard model.WorkshopRedeemGuard
	if err := s.db.Where("user_id = ?", userID).Limit(1).Find(&guard).Error; err != nil {
		return nil, err
	}
	st := &WorkshopRedeemStatus{Blocked: guard.Blocked, Failures: guard.Failures, MaxFailures: model.WorkshopRedeemMaxFailures}
	if !guard.Blocked {
		st.Remaining = model.WorkshopRedeemMaxFailures - guard.Failures
		if st.Remaining < 0 {
			st.Remaining = 0
		}
	}
	return st, nil
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// ---------- 超管：兑换统计 ----------

// WorkshopRedeemAttemptView 兑换记录一行（联表用户 / 商品 / 订单 / 操作人）。
type WorkshopRedeemAttemptView struct {
	model.WorkshopRedeemAttempt
	Username         string `json:"username"`
	Nickname         string `json:"nickname"`
	ProductName      string `json:"product_name"`
	OrderCode        string `json:"order_code"`
	OperatorUsername string `json:"operator_username"`
}

type WorkshopRedeemAttemptFilter struct {
	UserID  uint
	Result  string // success / failed / error / blocked / need_address / reset / block；"failures" = failed + error + blocked
	Entry   string
	Keyword string // 订单号 / 用户名 / 昵称 / 用户 ID / 商品
	Page    int
	Size    int
}

func pageArgs(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 50
	}
	return page, size
}

// AdminRedeemAttempts 全部兑换输入与超管操作，按时间倒序。
func (s *BiliWorkshopService) AdminRedeemAttempts(f WorkshopRedeemAttemptFilter) ([]WorkshopRedeemAttemptView, int64, error) {
	page, size := pageArgs(f.Page, f.Size)
	q := s.db.Table("workshop_redeem_attempts t").
		Joins("LEFT JOIN users u ON u.id = t.user_id").
		Joins("LEFT JOIN users op ON op.id = t.operator_id AND t.operator_id <> 0").
		Joins("LEFT JOIN products p ON p.id = t.product_id AND t.product_id <> 0").
		Joins("LEFT JOIN orders o ON o.id = t.order_id AND t.order_id <> 0")
	if f.UserID > 0 {
		q = q.Where("t.user_id = ?", f.UserID)
	}
	switch f.Result {
	case "":
	case "failures":
		q = q.Where("t.result IN ?", []string{model.WorkshopRedeemResultFailed, model.WorkshopRedeemResultError, model.WorkshopRedeemResultBlocked})
	default:
		q = q.Where("t.result = ?", f.Result)
	}
	if f.Entry != "" {
		q = q.Where("t.entry = ?", f.Entry)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + kw + "%"
		cond := "(t.external_order_id ILIKE ? OR u.username ILIKE ? OR u.nickname ILIKE ? OR t.product_code ILIKE ? OR p.name ILIKE ? OR o.code ILIKE ?"
		args := []any{like, like, like, like, like, like}
		if id, err := strconv.ParseUint(kw, 10, 64); err == nil {
			cond += " OR t.user_id = ?"
			args = append(args, id)
		}
		q = q.Where(cond+")", args...)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []WorkshopRedeemAttemptView{}
	err := q.Select(`t.*, COALESCE(u.username, '') AS username, COALESCE(u.nickname, '') AS nickname,
		COALESCE(p.name, '') AS product_name, COALESCE(o.code, '') AS order_code, COALESCE(op.username, '') AS operator_username`).
		Order("t.created_at DESC, t.id DESC").Offset((page - 1) * size).Limit(size).Scan(&rows).Error
	return rows, total, err
}

// WorkshopRedeemGuardView 有失败记录或被禁用的用户。
type WorkshopRedeemGuardView struct {
	model.WorkshopRedeemGuard
	Username      string `json:"username"`
	Nickname      string `json:"nickname"`
	ResetUsername string `json:"reset_username"`
	// Attempts / Successes 该用户累计的兑换输入与成功次数。
	Attempts  int64 `json:"attempts"`
	Successes int64 `json:"successes"`
}

type WorkshopRedeemGuardFilter struct {
	Status  string // blocked / failing（未禁用但有失败）/ 空 = 两者
	Keyword string
	Page    int
	Size    int
}

// AdminRedeemGuards 被禁用或正在累计失败的用户；被禁用的排前面。
func (s *BiliWorkshopService) AdminRedeemGuards(f WorkshopRedeemGuardFilter) ([]WorkshopRedeemGuardView, int64, error) {
	page, size := pageArgs(f.Page, f.Size)
	q := s.db.Table("workshop_redeem_guards g").
		Joins("LEFT JOIN users u ON u.id = g.user_id").
		Joins("LEFT JOIN users r ON r.id = g.reset_by AND g.reset_by <> 0")
	switch f.Status {
	case "blocked":
		q = q.Where("g.blocked = ?", true)
	case "failing":
		q = q.Where("g.blocked = ? AND g.failures > 0", false)
	default:
		q = q.Where("g.blocked = ? OR g.failures > 0", true)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + kw + "%"
		cond := "(u.username ILIKE ? OR u.nickname ILIKE ?"
		args := []any{like, like}
		if id, err := strconv.ParseUint(kw, 10, 64); err == nil {
			cond += " OR g.user_id = ?"
			args = append(args, id)
		}
		q = q.Where(cond+")", args...)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	rows := []WorkshopRedeemGuardView{}
	err := q.Select(`g.*, COALESCE(u.username, '') AS username, COALESCE(u.nickname, '') AS nickname, COALESCE(r.username, '') AS reset_username,
		(SELECT COUNT(*) FROM workshop_redeem_attempts a WHERE a.user_id = g.user_id AND a.entry <> 'admin') AS attempts,
		(SELECT COUNT(*) FROM workshop_redeem_attempts a WHERE a.user_id = g.user_id AND a.result = 'success') AS successes`).
		Order("g.blocked DESC, g.failures DESC, g.updated_at DESC").Offset((page - 1) * size).Limit(size).Scan(&rows).Error
	return rows, total, err
}

// WorkshopRedeemStats 统计页顶部的数字。
type WorkshopRedeemStats struct {
	Today         WorkshopRedeemCounts `json:"today"`
	Last7Days     WorkshopRedeemCounts `json:"last_7_days"`
	All           WorkshopRedeemCounts `json:"all"`
	BlockedUsers  int64                `json:"blocked_users"`
	FailingUsers  int64                `json:"failing_users"`
	MaxFailures   int                  `json:"max_failures"`
	GlobalEntries int64                `json:"global_entries"`
}

type WorkshopRedeemCounts struct {
	Attempts  int64 `json:"attempts"`
	Successes int64 `json:"successes"`
	Failures  int64 `json:"failures"`
	Blocked   int64 `json:"blocked"`
}

func (s *BiliWorkshopService) AdminRedeemStats() (*WorkshopRedeemStats, error) {
	st := &WorkshopRedeemStats{MaxFailures: model.WorkshopRedeemMaxFailures}
	counts := func(since *time.Time, out *WorkshopRedeemCounts) error {
		q := s.db.Model(&model.WorkshopRedeemAttempt{}).Where("entry <> ?", model.WorkshopRedeemEntryAdmin)
		if since != nil {
			q = q.Where("created_at >= ?", *since)
		}
		return q.Select(`COUNT(*) AS attempts,
			COUNT(*) FILTER (WHERE result = 'success') AS successes,
			COUNT(*) FILTER (WHERE result IN ('failed', 'error')) AS failures,
			COUNT(*) FILTER (WHERE result = 'blocked') AS blocked`).Scan(out).Error
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	week := today.AddDate(0, 0, -6)
	if err := counts(&today, &st.Today); err != nil {
		return nil, err
	}
	if err := counts(&week, &st.Last7Days); err != nil {
		return nil, err
	}
	if err := counts(nil, &st.All); err != nil {
		return nil, err
	}
	if err := s.db.Model(&model.WorkshopRedeemGuard{}).Where("blocked = ?", true).Count(&st.BlockedUsers).Error; err != nil {
		return nil, err
	}
	if err := s.db.Model(&model.WorkshopRedeemGuard{}).Where("blocked = ? AND failures > 0", false).Count(&st.FailingUsers).Error; err != nil {
		return nil, err
	}
	if err := s.db.Model(&model.WorkshopRedeemAttempt{}).Where("entry = ?", model.WorkshopRedeemEntryGlobal).Count(&st.GlobalEntries).Error; err != nil {
		return nil, err
	}
	return st, nil
}

// AdminResetRedeemGuard 解除禁用并把连续失败次数清零（超管）。
func (s *BiliWorkshopService) AdminResetRedeemGuard(operatorID, userID uint, note string) (*model.WorkshopRedeemGuard, error) {
	return s.adminSetGuard(operatorID, userID, false, note)
}

// AdminBlockRedeemGuard 手动禁用某用户的兑换（超管）。
func (s *BiliWorkshopService) AdminBlockRedeemGuard(operatorID, userID uint, note string) (*model.WorkshopRedeemGuard, error) {
	return s.adminSetGuard(operatorID, userID, true, note)
}

func (s *BiliWorkshopService) adminSetGuard(operatorID, userID uint, block bool, note string) (*model.WorkshopRedeemGuard, error) {
	if userID == 0 {
		return nil, errors.New("无效用户")
	}
	var n int64
	if err := s.db.Model(&model.User{}).Where("id = ?", userID).Count(&n).Error; err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, errors.New("用户不存在")
	}
	note = clip(strings.TrimSpace(note), 500)
	var guard model.WorkshopRedeemGuard
	err := s.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.WorkshopRedeemGuard{UserID: userID}).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("user_id = ?", userID).First(&guard).Error; err != nil {
			return err
		}
		updates := map[string]any{"reset_by": operatorID, "reset_at": &now, "note": note, "updated_at": now}
		result := model.WorkshopRedeemResultReset
		if block {
			result = model.WorkshopRedeemResultBlock
			updates["blocked"], updates["blocked_at"] = true, &now
		} else {
			updates["blocked"], updates["blocked_at"], updates["failures"], updates["first_failure_at"] = false, nil, 0, nil
		}
		if err := tx.Model(&model.WorkshopRedeemGuard{}).Where("user_id = ?", userID).Updates(updates).Error; err != nil {
			return err
		}
		msg := "超管解除禁用并清零连续失败次数"
		if block {
			msg = "超管手动禁用兑换"
		}
		if note != "" {
			msg += "：" + note
		}
		failures := 0
		if block {
			failures = guard.Failures
		}
		return tx.Create(&model.WorkshopRedeemAttempt{UserID: userID, Entry: model.WorkshopRedeemEntryAdmin, Result: result,
			Failures: failures, Message: clip(msg, 500), OperatorID: operatorID}).Error
	})
	if err != nil {
		return nil, err
	}
	if err := s.db.Where("user_id = ?", userID).First(&guard).Error; err != nil {
		return nil, err
	}
	return &guard, nil
}
