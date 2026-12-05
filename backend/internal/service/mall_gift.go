package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 商品赠送（见 model.ProductGift）：店铺的所有者 / 管理员（本店商品）和超管（任意商品）把一个商品直接送给某个用户，
// 永久或按时长。每次赠送生成一笔真实订单（订单号、零元、Source=gift、状态已完成；实体商品为处理中并带收件人的
// 默认地址），收件人在「我的订单」里看到它并像买到的一样使用：应用授权、插件许可按赠送时长生效，其它按已购买处理。
// 撤销：订单关闭并清掉付款时间（所有「已购买」判断都不再算它），收回应用授权。
// 按时长赠送的到期后由巡检自动按撤销处理（实体商品只能永久赠送）。

const giftMaxDays = 36500

var (
	ErrGiftRevoked      = errors.New("这次赠送已经撤销或到期")
	ErrGiftNoSku        = errors.New("商品还没有规格，无法赠送")
	ErrGiftNoRecipient  = errors.New("找不到收件人，或该账号已停用")
	ErrGiftPhysicalTerm = errors.New("实体商品只能永久赠送")
	ErrGiftNoAddress    = errors.New("收件人还没有收货地址，实体商品需要收件人先在商城里添加收货地址")
	ErrGiftOrderLocked  = errors.New("这是已撤销的赠送订单，不能重新打开；需要的话请重新赠送")
)

type GiftService struct {
	db     *gorm.DB
	notify *NotificationService
}

func NewGift(db *gorm.DB) *GiftService { return &GiftService{db: db} }

// AttachNotifier 赠送 / 撤销时通知收件人（nil = 不通知）。
func (s *GiftService) AttachNotifier(n *NotificationService) { s.notify = n }

// GiftInput 赠送参数：SkuID 为 0 时取商品的第一个规格；Permanent=false 时按 Days / Hours 计时长。
type GiftInput struct {
	UserID    uint   `json:"user_id"`
	SkuID     uint   `json:"sku_id"`
	Permanent bool   `json:"permanent"`
	Days      int    `json:"days"`
	Hours     int    `json:"hours"`
	Note      string `json:"note"`
}

// GiftUser 收件人 / 操作人。
type GiftUser struct {
	ID       uint   `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar,omitempty"`
}

// GiftView 一次赠送（后台列表、订单详情）。
type GiftView struct {
	model.ProductGift
	Status      string    `json:"status"`
	ProductName string    `json:"product_name"`
	SkuCode     string    `json:"sku_code"`
	SkuSpecText string    `json:"sku_spec_text"`
	Recipient   GiftUser  `json:"recipient"`
	Granter     *GiftUser `json:"granter,omitempty"`
	Revoker     *GiftUser `json:"revoker,omitempty"`
}

func giftDuration(in GiftInput) (bool, int64, error) {
	if in.Permanent {
		return true, 0, nil
	}
	if in.Days < 0 || in.Hours < 0 || in.Days > giftMaxDays || in.Hours > 24*giftMaxDays {
		return false, 0, errors.New("赠送时长无效")
	}
	secs := int64(in.Days)*86400 + int64(in.Hours)*3600
	if secs <= 0 {
		return false, 0, errors.New("请填写赠送时长（天 / 小时），或选择永久赠送")
	}
	if secs > int64(giftMaxDays)*86400 {
		return false, 0, fmt.Errorf("赠送时长最多 %d 天", giftMaxDays)
	}
	return false, secs, nil
}

// Create 赠送：生成零元订单 + 赠送记录，发放应用授权，通知收件人。
func (s *GiftService) Create(ctx context.Context, operatorUID, productID uint, in GiftInput) (*GiftView, error) {
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > 500 {
		return nil, errors.New("备注最多 500 个字")
	}
	permanent, secs, err := giftDuration(in)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	var prod model.Product
	if err := db.First(&prod, productID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrProductNotFound
		}
		return nil, err
	}
	physical := prod.ProductType == model.ProductTypePhysical
	if physical && !permanent {
		return nil, ErrGiftPhysicalTerm
	}
	var sku model.Sku
	q := db.Where("product_id = ?", productID)
	if in.SkuID != 0 {
		q = q.Where("id = ?", in.SkuID)
	}
	if err := q.Order("id ASC").First(&sku).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if in.SkuID != 0 {
				return nil, errors.New("规格不属于这个商品")
			}
			return nil, ErrGiftNoSku
		}
		return nil, err
	}
	var user model.User
	if err := db.Where("id = ? AND status = 1", in.UserID).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrGiftNoRecipient
		}
		return nil, err
	}
	var addr *model.UserAddress
	if physical {
		var a model.UserAddress
		if err := db.Where("user_id = ?", user.ID).Order("is_default DESC, used_at DESC NULLS LAST, id DESC").First(&a).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrGiftNoAddress
			}
			return nil, err
		}
		addr = &a
	}
	var opts []model.SkuOption
	if err := db.Where("sku_id = ?", sku.ID).Find(&opts).Error; err != nil {
		return nil, err
	}
	specText := BuildSpecText(db, opts)

	now := time.Now()
	gift := model.ProductGift{MerchantID: prod.MerchantID, ProductID: prod.ID, SkuID: sku.ID, UserID: user.ID, GrantedBy: operatorUID,
		Permanent: permanent, DurationSeconds: secs, Note: note}
	if !permanent {
		exp := now.Add(time.Duration(secs) * time.Second)
		gift.ExpiresAt = &exp
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		code, err := newOrderCode()
		if err != nil {
			return err
		}
		status := model.OrderStatusCompleted
		closedAt := &now
		if physical {
			status, closedAt = model.OrderStatusInProgress, nil
		}
		orderNote := "商品赠送：" + prod.Name + "（" + giftTermText(permanent, secs) + "）"
		if note != "" {
			orderNote += "；" + note
		}
		order := &model.Order{Code: code, MerchantID: prod.MerchantID, ProductID: prod.ID, BuyerUserID: user.ID,
			Subtotal: "0", AddonAmount: "0", TotalAmount: "0", Status: status, Note: orderNote, Source: model.OrderSourceGift,
			PlacedAt: now, PaidAt: &now, ClosedAt: closedAt}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		item := &model.OrderItem{OrderID: order.ID, SkuID: sku.ID, SkuCode: sku.Code, ProductName: prod.Name, SkuSpecText: specText,
			Qty: 1, UnitBasePrice: "0", UnitAddonAmount: "0", UnitPriceFinal: "0", LineTotal: "0"}
		if err := stampOrderItemPluginLicense(tx, item); err != nil {
			return err
		}
		// 赠送的时长覆盖规格自带的时长（应用授权、插件许可都按订单项的这两个字段生效）。
		item.PluginLicensePermanent, item.PluginValiditySeconds = permanent, secs
		if err := tx.Create(item).Error; err != nil {
			return err
		}
		if addr != nil {
			if err := tx.Create(&model.OrderAddress{OrderID: order.ID, OrderCode: order.Code, RecipientName: addr.RecipientName,
				Phone: addr.Phone, Province: addr.Province, City: addr.City, District: addr.District, Street: addr.Street,
				Detail: addr.Detail, SourceAddressID: addr.ID}).Error; err != nil {
				return err
			}
		}
		gift.OrderID, gift.OrderCode = order.ID, order.Code
		if err := tx.Create(&gift).Error; err != nil {
			return err
		}
		return ensureAppLicensesForPaidOrder(tx, order)
	})
	if err != nil {
		return nil, err
	}
	s.send(user.ID, "您收到一份赠送", fmt.Sprintf("「%s」已赠送给您（%s），订单号 %s，可以在「我的订单」中查看。",
		prod.Name, giftTermText(permanent, secs), gift.OrderCode))
	return s.view(ctx, &gift)
}

func giftTermText(permanent bool, secs int64) string {
	if permanent {
		return "永久"
	}
	days, hours := secs/86400, (secs%86400)/3600
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%d 天 %d 小时", days, hours)
	case days > 0:
		return fmt.Sprintf("%d 天", days)
	default:
		return fmt.Sprintf("%d 小时", hours)
	}
}

// Revoke 撤销一次赠送（只能撤销这个商品的赠送）。
func (s *GiftService) Revoke(ctx context.Context, operatorUID, productID, giftID uint, reason string) (*GiftView, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > 500 {
		return nil, errors.New("原因最多 500 个字")
	}
	g, err := s.revoke(ctx, giftID, productID, &operatorUID, reason, false)
	if err != nil {
		return nil, err
	}
	return s.view(ctx, g)
}

// revoke 撤销 / 到期收回：订单关闭并清掉付款时间，收回应用授权，然后跑撤销钩子并通知收件人。
func (s *GiftService) revoke(ctx context.Context, giftID, productID uint, operator *uint, reason string, expired bool) (*model.ProductGift, error) {
	var g model.ProductGift
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", giftID)
		if productID != 0 {
			q = q.Where("product_id = ?", productID)
		}
		if err := q.First(&g).Error; err != nil {
			return err
		}
		if g.RevokedAt != nil {
			return ErrGiftRevoked
		}
		now := time.Now()
		updates := map[string]any{"revoked_at": now, "revoked_by": operator, "revoke_reason": reason}
		g.RevokedAt, g.RevokedBy, g.RevokeReason = &now, operator, reason
		if expired {
			updates["expired_at"] = now
			g.ExpiredAt = &now
		}
		if err := tx.Model(&g).Updates(updates).Error; err != nil {
			return err
		}
		// 统一关单：关闭、清掉付款时间（原值留作审计）、收回应用授权（见 closeOrderTx）。
		var order model.Order
		if err := tx.First(&order, g.OrderID).Error; err != nil {
			return err
		}
		return closeOrderTx(tx, &order)
	})
	if err != nil {
		return nil, err
	}
	var prod model.Product
	_ = s.db.WithContext(ctx).Select("id", "name").First(&prod, g.ProductID).Error
	if expired {
		s.send(g.UserID, "赠送已到期", fmt.Sprintf("赠送给您的「%s」已到期（订单号 %s）。", prod.Name, g.OrderCode))
	} else {
		content := fmt.Sprintf("赠送给您的「%s」已被撤销（订单号 %s）。", prod.Name, g.OrderCode)
		if reason != "" {
			content += "原因：" + reason
		}
		s.send(g.UserID, "赠送已撤销", content)
	}
	return &g, nil
}

// ExpireDue 收回已到期的按时长赠送，返回处理的数量。
func (s *GiftService) ExpireDue(ctx context.Context) (int, error) {
	var ids []uint
	if err := s.db.WithContext(ctx).Model(&model.ProductGift{}).
		Where("revoked_at IS NULL AND expires_at IS NOT NULL AND expires_at <= ?", time.Now()).
		Order("id ASC").Limit(200).Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if _, err := s.revoke(ctx, id, 0, nil, "赠送时长已到", true); err != nil {
			if !errors.Is(err, ErrGiftRevoked) {
				logger.L.Warn("gift expiry", "gift", id, "err", err)
			}
			continue
		}
		n++
	}
	return n, nil
}

// StartExpirySweeper 每 interval 收回一次到期的赠送（启动 1 分钟后开始）。
func (s *GiftService) StartExpirySweeper(ctx context.Context, interval time.Duration) {
	go func() {
		t := time.NewTimer(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if n, err := s.ExpireDue(ctx); err != nil {
				logger.L.Warn("gift expiry sweep", "err", err)
			} else if n > 0 {
				logger.L.Info("gift expiry sweep", "expired", n)
			}
			t.Reset(interval)
		}
	}()
}

// List 商品的全部赠送（新的在前）。
func (s *GiftService) List(ctx context.Context, productID uint) ([]GiftView, error) {
	var rows []model.ProductGift
	if err := s.db.WithContext(ctx).Where("product_id = ?", productID).Order("id DESC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	return s.views(ctx, rows)
}

// ForOrder 订单对应的赠送（订单详情展示）；不是赠送订单返回 nil。
func (s *GiftService) ForOrder(ctx context.Context, orderID uint) (*GiftView, error) {
	var rows []model.ProductGift
	if err := s.db.WithContext(ctx).Where("order_id = ?", orderID).Limit(1).Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil, err
	}
	return s.view(ctx, &rows[0])
}

// SearchRecipients 按 ID / 手机号 / 用户名 / 昵称找收件人（最多 20 个，只含启用的账号）。
func (s *GiftService) SearchRecipients(ctx context.Context, keyword string) ([]GiftUser, error) {
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		return []GiftUser{}, nil
	}
	var users []model.User
	q := grantUserMatch(s.db.WithContext(ctx).Model(&model.User{}).Select("id", "username", "nickname", "avatar").Where("status = 1"), "", kw, false)
	if err := q.Order("id ASC").Limit(20).Find(&users).Error; err != nil {
		return nil, err
	}
	out := make([]GiftUser, 0, len(users))
	for _, u := range users {
		out = append(out, GiftUser{ID: u.ID, Username: u.Username, Nickname: u.Nickname, Avatar: u.Avatar})
	}
	return out, nil
}

// GuardGiftOrderReopen 已撤销的赠送订单不能通过改订单状态重新生效（AdminSetStatus 调用）。
func GuardGiftOrderReopen(db *gorm.DB, order *model.Order, status string) error {
	if order.Source != model.OrderSourceGift || status == model.OrderStatusClosed {
		return nil
	}
	var n int64
	if err := db.Model(&model.ProductGift{}).Where("order_id = ? AND revoked_at IS NOT NULL", order.ID).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return ErrGiftOrderLocked
	}
	return nil
}

func (s *GiftService) view(ctx context.Context, g *model.ProductGift) (*GiftView, error) {
	vs, err := s.views(ctx, []model.ProductGift{*g})
	if err != nil || len(vs) == 0 {
		return nil, err
	}
	return &vs[0], nil
}

func (s *GiftService) views(ctx context.Context, rows []model.ProductGift) ([]GiftView, error) {
	out := make([]GiftView, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	db := s.db.WithContext(ctx)
	uids, pids, orderIDs := []uint{}, []uint{}, []uint{}
	for _, g := range rows {
		uids = append(uids, g.UserID, g.GrantedBy)
		if g.RevokedBy != nil {
			uids = append(uids, *g.RevokedBy)
		}
		pids = append(pids, g.ProductID)
		orderIDs = append(orderIDs, g.OrderID)
	}
	var users []model.User
	if err := db.Select("id", "username", "nickname", "avatar").Where("id IN ?", uids).Find(&users).Error; err != nil {
		return nil, err
	}
	byUser := map[uint]GiftUser{}
	for _, u := range users {
		byUser[u.ID] = GiftUser{ID: u.ID, Username: u.Username, Nickname: u.Nickname, Avatar: u.Avatar}
	}
	var prods []model.Product
	if err := db.Select("id", "name").Where("id IN ?", pids).Find(&prods).Error; err != nil {
		return nil, err
	}
	names := map[uint]string{}
	for _, p := range prods {
		names[p.ID] = p.Name
	}
	var items []model.OrderItem
	if err := db.Select("order_id", "sku_code", "sku_spec_text").Where("order_id IN ?", orderIDs).Find(&items).Error; err != nil {
		return nil, err
	}
	byOrder := map[uint]model.OrderItem{}
	for _, it := range items {
		byOrder[it.OrderID] = it
	}
	for _, g := range rows {
		v := GiftView{ProductGift: g, Status: g.Status(), ProductName: names[g.ProductID], Recipient: byUser[g.UserID],
			SkuCode: byOrder[g.OrderID].SkuCode, SkuSpecText: byOrder[g.OrderID].SkuSpecText}
		if v.Recipient.ID == 0 {
			v.Recipient = GiftUser{ID: g.UserID}
		}
		if u, ok := byUser[g.GrantedBy]; ok {
			v.Granter = &u
		}
		if g.RevokedBy != nil {
			if u, ok := byUser[*g.RevokedBy]; ok {
				v.Revoker = &u
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *GiftService) send(userID uint, title, content string) {
	if s.notify == nil {
		return
	}
	if _, err := s.notify.Send(NotificationSendInput{Target: RecipientTarget{UserIDs: []uint{userID}}, Title: title, Content: content,
		Category: "order"}); err != nil {
		logger.L.Warn("gift notify", "user", userID, "err", err)
	}
}
