package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/httpx"
	predis "github.com/pointshop/backend/internal/redis"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// LogisticsService 负责调用 showapi 物流接口、解析、写回 OrderShipment。
//
// 缓存策略：所有查询先看 OrderShipment.RefreshedAt + cache_ttl_minutes，过期才打远端；
//   force=true（管理员强制 / 用户手动按钮）跳过 TTL，但仍受用户冷却限制。
//
// 用户冷却：Redis SET NX EX；缺 Redis 时回落到内存表。
//
// 额度（NV-55）：全站每天 daily_quota 次（0 / 未填按默认 2000）；每家店（买家与店铺管理员刷新这家店的运单）
// 每天最多占全站额度的 25%，一家店用完不影响别家。店铺管理员刷新同一运单有 60 秒冷却（按店计）；
// 只有超管和平台巡检不受店铺冷却 / 店铺份额限制（仍计入全站额度）。

var (
	ErrShipmentNotFound       = errors.New("发货单不存在")
	ErrUserRefreshCooldown    = errors.New("刷新过于频繁，请稍后再试")
	ErrLogisticsNotConfigured = errors.New("物流服务未配置")
	ErrShipmentInputInvalid   = errors.New("发货参数无效")
	ErrDailyQuotaExceeded     = errors.New("物流单日配额已用尽")
	// ErrShopQuotaExceeded 本店当天的份额（全站额度的 25%）已用完；errors.Is(err, ErrDailyQuotaExceeded) 也成立。
	ErrShopQuotaExceeded = fmt.Errorf("%w：本店今日的物流查询份额已用完", ErrDailyQuotaExceeded)
	// ErrLogisticsPhoneRequired 远端要求提供收件人手机号后四位才能查询（典型：顺丰）。
	// 调用方应据此引导用户补填手机尾号后重试。
	ErrLogisticsPhoneRequired = errors.New("该物流需要收件人手机号后四位才能查询")
)

type LogisticsService struct {
	db        *gorm.DB
	settings  *SettingService
	http      *http.Client
	notifySvc *NotificationService // 可选：签收时发通知

	// 内存冷却 fallback：key=冷却键  value=到期时间（UnixNano）
	memCooldown sync.Map
}

const (
	// logisticsShopSharePercent 每家店每天最多占全站物流额度的百分比。
	logisticsShopSharePercent = 25
	// merchantRefreshCooldown 店铺管理员刷新同一运单的最小间隔（按店计，换个管理员账号也一样）。
	merchantRefreshCooldown = 60 * time.Second
)

// logisticsShopQuota 一家店每天的份额：全站额度的 25%，至少 1 次。
func logisticsShopQuota(daily int) int {
	n := daily * logisticsShopSharePercent / 100
	if n < 1 {
		n = 1
	}
	return n
}

func NewLogisticsService(db *gorm.DB, settings *SettingService) *LogisticsService {
	return &LogisticsService{
		db:       db,
		settings: settings,
		http:     httpx.NewClient(15 * time.Second),
	}
}

// AttachNotifier 注入通知服务（按需，避免循环依赖）。
func (s *LogisticsService) AttachNotifier(n *NotificationService) {
	s.notifySvc = n
}

// ===== 数据形态 =====

type ShipmentEvent struct {
	Time    string `json:"time"`
	Context string `json:"context"`
}

// showapiResponse 部分字段。
type showapiResponse struct {
	ResError string `json:"showapi_res_error"`
	ResCode  int    `json:"showapi_res_code"`
	Body     struct {
		Update       int64           `json:"update"`
		UpdateStr    string          `json:"updateStr"`
		Logo         string          `json:"logo"`
		DataSize     int             `json:"dataSize"`
		Status       int             `json:"status"`
		Tel          string          `json:"tel"`
		Data         []ShipmentEvent `json:"data"`
		ExpSpellName string          `json:"expSpellName"`
		ExpTextName  string          `json:"expTextName"`
		Msg          string          `json:"msg"`
		MailNo       string          `json:"mailNo"`
		RetCode      int             `json:"ret_code"`
		Flag         bool            `json:"flag"`
	} `json:"showapi_res_body"`
}

// MapRemoteStatus 把 showapi 的 status (1-10) 映射到 ShipmentStatus。
func MapRemoteStatus(remote int) string {
	switch remote {
	case 2, 8:
		return model.ShipmentStatusInTransit
	case 3:
		return model.ShipmentStatusDelivering
	case 4:
		return model.ShipmentStatusDelivered
	case 5, 6, 7, 9, 10:
		return model.ShipmentStatusException
	default: // 1 或未知
		return model.ShipmentStatusDispatched
	}
}

// ===== 创建发货 =====

type DispatchInput struct {
	CarrierCode    string `json:"carrier_code"`
	CarrierName    string `json:"carrier_name,omitempty"`
	TrackingNumber string `json:"tracking_number"`
	SenderPhone    string `json:"sender_phone,omitempty"`
	ReceiverPhone  string `json:"receiver_phone,omitempty"`
	Note           string `json:"note,omitempty"`
}

// EnsureShipment 为订单创建（或更新）发货记录；不会立即调远端，调用方决定是否拉取。
func (s *LogisticsService) EnsureShipment(ctx context.Context, order *model.Order, in DispatchInput) (*model.OrderShipment, error) {
	in.CarrierCode = strings.TrimSpace(in.CarrierCode)
	in.TrackingNumber = strings.TrimSpace(in.TrackingNumber)
	if in.CarrierCode == "" {
		in.CarrierCode = "auto"
	}
	if in.TrackingNumber == "" {
		return nil, ErrShipmentInputInvalid
	}
	now := time.Now()
	var ship model.OrderShipment
	err := s.db.WithContext(ctx).Where("order_id = ?", order.ID).First(&ship).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	firstDispatch := false
	if errors.Is(err, gorm.ErrRecordNotFound) {
		ship = model.OrderShipment{
			OrderID:        order.ID,
			OrderCode:      order.Code,
			CarrierCode:    in.CarrierCode,
			CarrierName:    in.CarrierName,
			TrackingNumber: in.TrackingNumber,
			SenderPhone:    in.SenderPhone,
			ReceiverPhone:  in.ReceiverPhone,
			// 管理员若在发货表单显式填了收件人电话，直接锁为查询用的手机尾号；
			// 没填则留空，由刷新时自动从收货地址推断。
			PhoneTail:    lastDigits(in.ReceiverPhone, 4),
			Status:       model.ShipmentStatusDispatched,
			DispatchedAt: &now,
			Note:         in.Note,
			Events:       "[]",
			RawResponse:  "{}",
		}
		if err := s.saveShipmentWithPaymentEvent(ctx, order, &ship, true); err != nil {
			return nil, err
		}
		firstDispatch = true
	} else {
		ship.CarrierCode = in.CarrierCode
		if in.CarrierName != "" {
			ship.CarrierName = in.CarrierName
		}
		ship.TrackingNumber = in.TrackingNumber
		ship.SenderPhone = in.SenderPhone
		ship.ReceiverPhone = in.ReceiverPhone
		// 管理员显式改了收件人电话 → 同步更新锁定的查询手机尾号；
		// 留空则保留既有 PhoneTail（可能是此前自动推断 / 用户补填并已验证的）。
		if in.ReceiverPhone != "" {
			ship.PhoneTail = lastDigits(in.ReceiverPhone, 4)
		}
		if in.Note != "" {
			ship.Note = in.Note
		}
		if ship.DispatchedAt == nil {
			ship.DispatchedAt = &now
		}
		if ship.Status == model.ShipmentStatusPending {
			ship.Status = model.ShipmentStatusDispatched
		}
		if err := s.saveShipmentWithPaymentEvent(ctx, order, &ship, false); err != nil {
			return nil, err
		}
	}

	// 首次发货：通知买家（best-effort）
	if firstDispatch && s.notifySvc != nil {
		s.notifyDispatched(ctx, &ship, order)
	}
	return &ship, nil
}

// saveShipmentWithPaymentEvent 将发货信息和线上订单流程记录一起保存。
func (s *LogisticsService) saveShipmentWithPaymentEvent(ctx context.Context, order *model.Order, ship *model.OrderShipment, create bool) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if order.PayChannel == model.PayChannelOnline {
			var locked model.Order
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&locked, order.ID).Error; err != nil {
				return err
			}
			if !OrderIsPaid(&locked) {
				return errors.New("线上订单尚未确认付款或已关闭，不能发货")
			}
			if err := recordOnlineOrderStatus(tx, &locked, "商家更新发货信息："+ship.CarrierCode+" / "+ship.TrackingNumber); err != nil {
				return err
			}
		}
		if create {
			return tx.Create(ship).Error
		}
		return tx.Save(ship).Error
	})
}

// notifyDispatched 给订单买家发送发货通知。
func (s *LogisticsService) notifyDispatched(ctx context.Context, ship *model.OrderShipment, order *model.Order) {
	if order.BuyerUserID == 0 {
		return
	}
	carrier := ship.CarrierName
	if carrier == "" {
		carrier = ship.CarrierCode
	}
	vars := map[string]string{
		"order_code": order.Code,
		"carrier":    carrier,
		"tracking":   ship.TrackingNumber,
	}
	target := RecipientTarget{UserIDs: []uint{order.BuyerUserID}}
	_, err := s.notifySvc.Send(NotificationSendInput{
		Target:   target,
		Template: "order.dispatched",
		Vars:     vars,
		LinkURL:  "/orders/" + order.Code,
		Category: "order",
	})
	if err == nil {
		return
	}
	if errors.Is(err, ErrNotificationTemplateMiss) || errors.Is(err, ErrNotificationTemplateOff) {
		_, fbErr := s.notifySvc.Send(NotificationSendInput{
			Target:   target,
			Title:    "您的订单已发货",
			Content:  fmt.Sprintf("订单 %s · %s %s 已发货", order.Code, carrier, ship.TrackingNumber),
			LinkURL:  "/orders/" + order.Code,
			Category: "order",
		})
		if fbErr != nil {
			logger.L.Warn("notify dispatched fallback failed", "err", fbErr, "order", order.Code)
		}
		return
	}
	logger.L.Warn("notify dispatched failed", "err", err, "order", order.Code)
}

// GetByOrderCode 取发货（不调用远端）。
func (s *LogisticsService) GetByOrderCode(ctx context.Context, code string) (*model.OrderShipment, error) {
	var ship model.OrderShipment
	err := s.db.WithContext(ctx).Where("order_code = ?", code).First(&ship).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrShipmentNotFound
		}
		return nil, err
	}
	return &ship, nil
}

// ===== 刷新（核心） =====

type RefreshOptions struct {
	Force bool // 跳过 TTL
	// IsAdmin 后台刷新（店铺管理员 / 平台）：不走买家冷却，改走按店铺的同运单冷却（merchantRefreshCooldown）。
	IsAdmin bool
	// Platform 超管 / 平台巡检：不受店铺冷却和店铺份额限制（仍计入全站额度）。
	Platform bool
	UserID   uint // 用于冷却 key
	// PhoneTail 调用方显式补填的收件人手机号后四位（用户在弹窗里输入）。
	// 为空时由 resolveReceiverTail 自动推断（已锁定的 PhoneTail / 收货地址手机号）。
	PhoneTail string
}

// Refresh 单条发货拉取最新轨迹，写回 DB，可能推进订单 status 到 completed。
func (s *LogisticsService) Refresh(ctx context.Context, ship *model.OrderShipment, opts RefreshOptions) (*model.OrderShipment, error) {
	cfg, err := s.settings.GetLogisticsConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Configured() {
		return nil, ErrLogisticsNotConfigured
	}

	// TTL 缓存：未 force 且最近刷过且未到 delivered → 直接返回
	if !opts.Force && ship.RefreshedAt != nil {
		ttl := time.Duration(cfg.CacheTTLMinutes) * time.Minute
		if time.Since(*ship.RefreshedAt) < ttl {
			return ship, nil
		}
	}
	// 终态不再请求远端
	if ship.Status == model.ShipmentStatusDelivered && !opts.Force {
		return ship, nil
	}

	merchantID := s.shipmentMerchantID(ctx, ship)

	// 冷却（force 也仍然受冷却限制——避免恶意点）：
	//   买家按「用户 + 订单」；店铺管理员按「店铺 + 订单」（不再因 IsAdmin 跳过）；只有超管 / 平台巡检不冷却。
	cooldownKey := ""
	if !opts.Platform {
		var ttl time.Duration
		switch {
		case opts.IsAdmin:
			cooldownKey = fmt.Sprintf("logistics:cooldown:m%d:%s", merchantID, ship.OrderCode)
			ttl = merchantRefreshCooldown
		case opts.UserID > 0:
			cooldownKey = fmt.Sprintf("logistics:cooldown:%d:%s", opts.UserID, ship.OrderCode)
			ttl = time.Duration(cfg.UserRefreshCooldownSeconds) * time.Second
		}
		if cooldownKey != "" {
			ok, err := s.acquireCooldown(ctx, cooldownKey, ttl)
			if err != nil {
				logger.L.Warn("logistics cooldown check failed", "err", err)
			} else if !ok {
				return nil, ErrUserRefreshCooldown
			}
		}
	}
	// 店铺份额：平台发起的刷新只计全站额度。
	quotaShop := merchantID
	if opts.Platform {
		quotaShop = 0
	}

	// 解析本次查询要用的收件人手机尾号：
	//   优先级 = 调用方显式补填(opts.PhoneTail) > 已锁定的 PhoneTail > 发货单 / 收货地址手机号后四位。
	// 单条刷新、批量刷新都会走到这里，因此「刷新时必带手机尾号」对两条路径都成立。
	tail := lastDigits(opts.PhoneTail, 4)
	if tail == "" {
		tail = s.resolveReceiverTail(ctx, ship)
	}

	parsed, raw, err := s.fetchRemote(ctx, cfg, quotaShop, ship.CarrierCode, ship.TrackingNumber, ship.SenderPhone, tail)
	if err != nil {
		return nil, err
	}

	// 远端明确返回"需要手机号才能查询"（典型：顺丰缺手机尾号 / 尾号不正确）：
	// 不写库，回报专用错误，前端据此弹窗 / 抽屉让用户补填后四位后重试。
	if remoteNeedsPhone(ship.CarrierCode, parsed) {
		// 补填尾号后马上重试是正常流程：解除这次的冷却（这次查询已计入额度，额度照样封顶）。
		s.releaseCooldown(ctx, cooldownKey)
		return nil, ErrLogisticsPhoneRequired
	}

	now := time.Now()
	ship.RemoteStatus = parsed.Body.Status
	ship.RemoteRetCode = parsed.Body.RetCode
	ship.RemoteMsg = parsed.Body.Msg
	if parsed.Body.Logo != "" {
		ship.Logo = parsed.Body.Logo
	}
	if parsed.Body.Tel != "" {
		ship.Tel = parsed.Body.Tel
	}
	if parsed.Body.ExpSpellName != "" && (ship.CarrierCode == "" || ship.CarrierCode == "auto") {
		ship.CarrierCode = parsed.Body.ExpSpellName
	}
	if parsed.Body.ExpTextName != "" {
		ship.CarrierName = parsed.Body.ExpTextName
	}
	if len(parsed.Body.Data) > 0 {
		evBytes, _ := json.Marshal(parsed.Body.Data)
		ship.Events = string(evBytes)
		// 第一条是最新（按 showapi 示例时间从新到旧）
		ship.LastEventText = parsed.Body.Data[0].Context
		if t, ok := parseTimeLoose(parsed.Body.Data[0].Time); ok {
			ship.LastEventTime = &t
		}
	}
	ship.RawResponse = string(raw)
	ship.RefreshedAt = &now

	// 本次查询成功且尚未锁定手机尾号 → 锁存生效的尾号，
	// 之后用户端 / 管理员端刷新都直接复用、不再弹窗询问。
	if ship.PhoneTail == "" && tail != "" && parsed.Body.Flag {
		ship.PhoneTail = tail
	}

	// 推进 ShipmentStatus
	if parsed.Body.RetCode == 0 && parsed.Body.Flag {
		ship.Status = MapRemoteStatus(parsed.Body.Status)
	} else if ship.Status == "" {
		ship.Status = model.ShipmentStatusDispatched
	}

	justDelivered := false
	if ship.Status == model.ShipmentStatusDelivered && ship.CompletedAt == nil {
		ship.CompletedAt = &now
		justDelivered = true
	}

	// 在事务中保存，并在签收时推进订单
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(ship).Error; err != nil {
			return err
		}
		if ship.Status == model.ShipmentStatusDelivered {
			var order model.Order
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&order, ship.OrderID).Error; err != nil {
				return err
			}
			if order.PayChannel == model.PayChannelOnline && !OrderIsPaid(&order) {
				return nil
			}
			if err := tx.Model(&model.Order{}).
				Where("id = ? AND status NOT IN ?", ship.OrderID, []string{model.OrderStatusCompleted, model.OrderStatusClosed}).
				Updates(map[string]any{
					"status":    model.OrderStatusCompleted,
					"closed_at": &now,
				}).Error; err != nil {
				return err
			}
			if justDelivered {
				if err := recordOnlineOrderStatus(tx, &order, "物流已签收，订单交付完成"); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 首次签收：通知买家（失败不阻塞）
	if justDelivered && s.notifySvc != nil {
		s.notifyDelivered(ctx, ship)
	}
	return ship, nil
}

// notifyDelivered 给订单买家发送签收通知（best-effort）。
func (s *LogisticsService) notifyDelivered(ctx context.Context, ship *model.OrderShipment) {
	var order model.Order
	if err := s.db.WithContext(ctx).Select("id", "code", "buyer_user_id", "product_id").
		Where("id = ?", ship.OrderID).First(&order).Error; err != nil {
		logger.L.Warn("notify delivered: load order failed", "err", err)
		return
	}
	if order.BuyerUserID == 0 {
		return
	}
	carrier := ship.CarrierName
	if carrier == "" {
		carrier = ship.CarrierCode
	}
	vars := map[string]string{
		"order_code": order.Code,
		"carrier":    carrier,
		"tracking":   ship.TrackingNumber,
	}
	target := RecipientTarget{UserIDs: []uint{order.BuyerUserID}}
	// 优先使用模板（管理员可在 /owner/notification-templates 改文案）
	_, err := s.notifySvc.Send(NotificationSendInput{
		Target:   target,
		Template: "order.delivered",
		Vars:     vars,
		LinkURL:  "/orders/" + order.Code,
		Category: "order",
	})
	if err == nil {
		return
	}
	// 模板缺失或被禁用：回退硬编码文案，保证用户始终能收到
	if errors.Is(err, ErrNotificationTemplateMiss) || errors.Is(err, ErrNotificationTemplateOff) {
		_, fbErr := s.notifySvc.Send(NotificationSendInput{
			Target:   target,
			Title:    "您的订单已签收",
			Content:  fmt.Sprintf("订单 %s · %s %s 已签收，感谢使用！", order.Code, carrier, ship.TrackingNumber),
			LinkURL:  "/orders/" + order.Code,
			Category: "order",
		})
		if fbErr != nil {
			logger.L.Warn("notify delivered fallback failed", "err", fbErr, "order", order.Code)
		}
		return
	}
	logger.L.Warn("notify delivered failed", "err", err, "order", order.Code)
}

// shipmentMerchantID 运单所属店铺（按订单）；查不到返回 0（只计全站额度）。
func (s *LogisticsService) shipmentMerchantID(ctx context.Context, ship *model.OrderShipment) uint {
	if ship == nil || ship.OrderID == 0 || s.db == nil {
		return 0
	}
	var ids []uint
	if err := s.db.WithContext(ctx).Model(&model.Order{}).Where("id = ?", ship.OrderID).Limit(1).
		Pluck("merchant_id", &ids).Error; err != nil || len(ids) == 0 {
		return 0
	}
	return ids[0]
}

// fetchRemote 调用 showapi。merchantID 非 0 时同时占用这家店当天的份额。
func (s *LogisticsService) fetchRemote(ctx context.Context, cfg *LogisticsConfig, merchantID uint, carrier, num, sender, receiver string) (*showapiResponse, []byte, error) {
	// 没有凭据就不发请求（不带 APPCODE 的请求只会被上游拒绝，还会消耗每日额度）。
	if !cfg.Configured() {
		return nil, nil, ErrLogisticsNotConfigured
	}
	if carrier == "" {
		carrier = "auto"
	}
	q := url.Values{}
	q.Set("com", carrier)
	q.Set("nu", num)
	if receiver != "" {
		q.Set("receiverPhone", receiver)
	}
	if sender != "" {
		q.Set("senderPhone", sender)
	}
	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = "https://ali-deliver.showapi.com/showapi_expInfo"
	}
	full := endpoint + "?" + q.Encode()

	// 每日额度检查（先扣后请）：全站额度与店铺份额在同一次原子操作里占用，任何一个满了都不扣、不请求。
	if err := s.takeRemoteQuota(ctx, cfg.DailyQuota, merchantID); err != nil {
		return nil, nil, err
	}

	timeout := time.Duration(cfg.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(rctx, http.MethodGet, full, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "APPCODE "+cfg.AppCode)
	req.Header.Set("Accept", "application/json")

	// 调试日志：不记录 Authorization(APPCODE) 凭证与完整 URL/query(含手机号)，
	// 仅保留排障所需的非敏感字段；手机号做掩码。
	logger.L.Debug("showapi request",
		"method", http.MethodGet,
		"carrier", carrier,
		"nu", num,
		"receiverPhone", maskPhone(receiver),
		"senderPhone", maskPhone(sender))

	resp, err := s.http.Do(req)
	if err != nil {
		// *url.Error 的文字带完整请求地址（query 里有收 / 寄件人手机号），日志和错误里都只留底层原因。
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		logger.L.Warn("showapi request failed", "carrier", carrier, "nu", num, "err", err)
		return nil, nil, fmt.Errorf("showapi: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}

	// 调试：仅记录状态码；响应体含收/寄件人 PII，不落日志。
	logger.L.Debug("showapi response", "status", resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		return nil, body, fmt.Errorf("showapi http %d: %s", resp.StatusCode, snippet(body))
	}
	var parsed showapiResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, body, fmt.Errorf("showapi parse: %w", err)
	}
	// raw_response 仅保存 body 部分
	rawBody, _ := json.Marshal(parsed.Body)
	return &parsed, rawBody, nil
}

// NewTransientShipment 构造一个不入库的 Shipment 对象（用于"测试连接"）。
func NewTransientShipment(carrier, tracking, sender, receiver string) *model.OrderShipment {
	if carrier == "" {
		carrier = "auto"
	}
	return &model.OrderShipment{
		CarrierCode:    carrier,
		TrackingNumber: tracking,
		SenderPhone:    sender,
		ReceiverPhone:  receiver,
		Status:         model.ShipmentStatusDispatched,
		Events:         "[]",
		RawResponse:    "{}",
	}
}

// RefreshTransient 仅调远端解析返回，不写库（OrderID==0 时跳过事务保存）。
func (s *LogisticsService) RefreshTransient(ctx context.Context, ship *model.OrderShipment) (*model.OrderShipment, error) {
	cfg, err := s.settings.GetLogisticsConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Configured() {
		return nil, ErrLogisticsNotConfigured
	}
	parsed, raw, err := s.fetchRemote(ctx, cfg, 0, ship.CarrierCode, ship.TrackingNumber, ship.SenderPhone, ship.ReceiverPhone)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	ship.RemoteStatus = parsed.Body.Status
	ship.RemoteRetCode = parsed.Body.RetCode
	ship.RemoteMsg = parsed.Body.Msg
	ship.Logo = parsed.Body.Logo
	ship.Tel = parsed.Body.Tel
	if parsed.Body.ExpSpellName != "" {
		ship.CarrierCode = parsed.Body.ExpSpellName
	}
	if parsed.Body.ExpTextName != "" {
		ship.CarrierName = parsed.Body.ExpTextName
	}
	if len(parsed.Body.Data) > 0 {
		evBytes, _ := json.Marshal(parsed.Body.Data)
		ship.Events = string(evBytes)
		ship.LastEventText = parsed.Body.Data[0].Context
		if t, ok := parseTimeLoose(parsed.Body.Data[0].Time); ok {
			ship.LastEventTime = &t
		}
	}
	ship.RawResponse = string(raw)
	ship.RefreshedAt = &now
	if parsed.Body.RetCode == 0 && parsed.Body.Flag {
		ship.Status = MapRemoteStatus(parsed.Body.Status)
	}
	return ship, nil
}

// ===== 批量刷新 =====

type BatchRefreshInput struct {
	OrderCodes          []string `json:"order_codes,omitempty"`
	OnlyOlderThanMins   int      `json:"only_older_than_minutes,omitempty"`
	Max                 int      `json:"max,omitempty"`
	MerchantIDs         []uint   `json:"-"`
	RestrictMerchantIDs bool     `json:"-"`
	// Platform 超管 / 平台巡检发起（不受店铺冷却与店铺份额限制，见 RefreshOptions.Platform）。
	Platform bool `json:"-"`
}

type BatchRefreshReport struct {
	Total     int                `json:"total"`
	Refreshed int                `json:"refreshed"`
	Failed    int                `json:"failed"`
	Skipped   int                `json:"skipped"`
	Items     []BatchRefreshItem `json:"items"`
}

type BatchRefreshItem struct {
	OrderCode string `json:"order_code"`
	OK        bool   `json:"ok"`
	Status    string `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (s *LogisticsService) BatchRefresh(ctx context.Context, in BatchRefreshInput) (*BatchRefreshReport, error) {
	cfg, err := s.settings.GetLogisticsConfig(ctx)
	if err != nil {
		return nil, err
	}
	max := in.Max
	if max <= 0 || max > cfg.BatchRefreshSize {
		max = cfg.BatchRefreshSize
	}

	q := s.db.WithContext(ctx).Model(&model.OrderShipment{})
	if in.RestrictMerchantIDs {
		if len(in.MerchantIDs) == 0 {
			return &BatchRefreshReport{Items: []BatchRefreshItem{}}, nil
		}
		q = q.Joins("JOIN orders AS o_scope ON o_scope.id = order_shipments.order_id").
			Where("o_scope.merchant_id IN ?", in.MerchantIDs)
	}
	if len(in.OrderCodes) > 0 {
		q = q.Where("order_code IN ?", in.OrderCodes)
	} else {
		// 默认：未签收 + 未异常的，按 refreshed_at 升序（NULLS FIRST）
		q = q.Where("status NOT IN ?", []string{model.ShipmentStatusDelivered})
		if in.OnlyOlderThanMins > 0 {
			cut := time.Now().Add(-time.Duration(in.OnlyOlderThanMins) * time.Minute)
			q = q.Where("refreshed_at IS NULL OR refreshed_at < ?", cut)
		}
		q = q.Order("refreshed_at ASC NULLS FIRST")
	}
	var rows []model.OrderShipment
	if err := q.Limit(max).Find(&rows).Error; err != nil {
		return nil, err
	}
	rep := &BatchRefreshReport{Total: len(rows), Items: make([]BatchRefreshItem, 0, len(rows))}
	for i := range rows {
		ship := rows[i]
		updated, err := s.Refresh(ctx, &ship, RefreshOptions{Force: true, IsAdmin: true, Platform: in.Platform})
		if err != nil {
			rep.Failed++
			rep.Items = append(rep.Items, BatchRefreshItem{OrderCode: ship.OrderCode, OK: false, Error: err.Error()})
			continue
		}
		rep.Refreshed++
		rep.Items = append(rep.Items, BatchRefreshItem{OrderCode: ship.OrderCode, OK: true, Status: updated.Status})
	}
	return rep, nil
}

// ===== 跨订单物流列表 =====

type ShipmentListInput struct {
	Status              string // pending/dispatched/in_transit/delivering/delivered/exception
	CarrierCode         string
	Keyword             string // 模糊匹配 tracking_number / order_code / buyer.bili_uid / buyer.username
	MerchantIDs         []uint
	RestrictMerchantIDs bool
	Page, Size          int
}

// ShipmentListRow 列表行：发货 + 订单 + 买家 + 商品 摘要
type ShipmentListRow struct {
	model.OrderShipment
	OrderStatus   string `json:"order_status"`
	OrderTotal    string `json:"order_total"`
	OrderCurrency string `json:"order_currency"`
	OrderPlacedAt string `json:"order_placed_at"`
	BuyerUserID   uint   `json:"buyer_user_id"`
	BuyerUsername string `json:"buyer_username"`
	BuyerNickname string `json:"buyer_nickname"`
	BuyerBiliUID  string `json:"buyer_bili_uid"`
	ProductName   string `json:"product_name"`
	ProductID     uint   `json:"product_id"`
}

func (s *LogisticsService) ListShipments(ctx context.Context, in ShipmentListInput) ([]ShipmentListRow, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.WithContext(ctx).Table("order_shipments AS s").
		Joins("LEFT JOIN orders AS o ON o.id = s.order_id").
		Joins("LEFT JOIN users AS u ON u.id = o.buyer_user_id").
		Joins("LEFT JOIN products AS p ON p.id = o.product_id")

	if in.RestrictMerchantIDs {
		if len(in.MerchantIDs) == 0 {
			return []ShipmentListRow{}, 0, nil
		}
		q = q.Where("o.merchant_id IN ?", in.MerchantIDs)
	}
	if in.Status != "" {
		q = q.Where("s.status = ?", in.Status)
	}
	if in.CarrierCode != "" {
		q = q.Where("s.carrier_code = ?", in.CarrierCode)
	}
	if kw := strings.TrimSpace(in.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where(
			"s.tracking_number ILIKE ? OR s.order_code ILIKE ? OR u.username ILIKE ? OR u.nickname ILIKE ? OR u.bili_uid ILIKE ?",
			like, like, like, like, like,
		)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []ShipmentListRow
	err := q.Select(`s.*,
		o.status AS order_status,
		o.total_amount AS order_total,
		o.currency_code AS order_currency,
		o.placed_at AS order_placed_at,
		o.buyer_user_id AS buyer_user_id,
		u.username AS buyer_username,
		u.nickname AS buyer_nickname,
		u.bili_uid AS buyer_bili_uid,
		p.name AS product_name,
		p.id AS product_id`).
		Order("s.refreshed_at DESC NULLS FIRST, s.id DESC").
		Offset((in.Page - 1) * in.Size).Limit(in.Size).
		Scan(&rows).Error
	return rows, total, err
}

// ===== 批量导入 =====

const (
	ImportIDOrderCode = "order_code"
	ImportIDBiliUID   = "bili_uid"
)

type ImportRow struct {
	Identifier     string `json:"identifier"` // 订单号 或 Bilibili UID
	CarrierCode    string `json:"carrier_code,omitempty"`
	TrackingNumber string `json:"tracking_number"`
	SenderPhone    string `json:"sender_phone,omitempty"`
	ReceiverPhone  string `json:"receiver_phone,omitempty"`
	Note           string `json:"note,omitempty"`
}

type ImportInput struct {
	IdentifierType string      `json:"identifier_type"` // order_code | bili_uid
	Items          []ImportRow `json:"items"`
	AutoRefresh    bool        `json:"auto_refresh"` // 是否立即拉一次远端
}

type ImportItemReport struct {
	Identifier     string `json:"identifier"`
	OrderCode      string `json:"order_code,omitempty"`
	OK             bool   `json:"ok"`
	Error          string `json:"error,omitempty"`
	TrackingNumber string `json:"tracking_number,omitempty"`
}

type ImportReport struct {
	Total   int                `json:"total"`
	Success int                `json:"success"`
	Failed  int                `json:"failed"`
	Items   []ImportItemReport `json:"items"`
}

// BulkImport 解析每行：根据 identifier_type 找到订单 → EnsureShipment。
//
// 找单逻辑：
//   - order_code：严格 1 对 1
//   - bili_uid：找到该 user，取其名下"实体 + 未完结 + 没有 shipment"的订单；
//     若有且仅一笔，匹配；否则报错（含具体提示）。
func (s *LogisticsService) BulkImport(ctx context.Context, in ImportInput) (*ImportReport, error) {
	if in.IdentifierType != ImportIDOrderCode && in.IdentifierType != ImportIDBiliUID {
		return nil, fmt.Errorf("identifier_type 必须是 order_code 或 bili_uid")
	}
	rep := &ImportReport{Total: len(in.Items), Items: make([]ImportItemReport, 0, len(in.Items))}

	for _, raw := range in.Items {
		row := raw
		row.Identifier = strings.TrimSpace(row.Identifier)
		row.TrackingNumber = strings.TrimSpace(row.TrackingNumber)
		row.CarrierCode = strings.TrimSpace(row.CarrierCode)
		if row.CarrierCode == "" {
			row.CarrierCode = "auto"
		}
		item := ImportItemReport{Identifier: row.Identifier, TrackingNumber: row.TrackingNumber}

		if row.Identifier == "" || row.TrackingNumber == "" {
			item.Error = "identifier and tracking_number are required"
			rep.Failed++
			rep.Items = append(rep.Items, item)
			continue
		}

		order, err := s.resolveOrder(ctx, in.IdentifierType, row.Identifier)
		if err != nil {
			item.Error = err.Error()
			rep.Failed++
			rep.Items = append(rep.Items, item)
			continue
		}
		item.OrderCode = order.Code

		ship, err := s.EnsureShipment(ctx, order, DispatchInput{
			CarrierCode:    row.CarrierCode,
			TrackingNumber: row.TrackingNumber,
			SenderPhone:    row.SenderPhone,
			ReceiverPhone:  row.ReceiverPhone,
			Note:           row.Note,
		})
		if err != nil {
			item.Error = err.Error()
			rep.Failed++
			rep.Items = append(rep.Items, item)
			continue
		}
		// 推进订单到 in_progress
		_ = s.db.WithContext(ctx).Model(&model.Order{}).
			Where("id = ? AND status NOT IN ?", order.ID,
				[]string{model.OrderStatusCompleted, model.OrderStatusClosed, model.OrderStatusInProgress}).
			Update("status", model.OrderStatusInProgress).Error

		// 可选：立即拉远端（失败不阻塞结果，仅 warn）
		if in.AutoRefresh {
			// 批量导入只有超管能用（handler 校验），按平台发起计。
			if _, refErr := s.Refresh(ctx, ship, RefreshOptions{Force: true, IsAdmin: true, Platform: true}); refErr != nil {
				logger.L.Warn("import auto refresh failed", "order", order.Code, "err", refErr)
			}
		}
		item.OK = true
		rep.Success++
		rep.Items = append(rep.Items, item)
	}
	return rep, nil
}

// resolveOrder 通过 identifier 找到订单。
func (s *LogisticsService) resolveOrder(ctx context.Context, idType, idValue string) (*model.Order, error) {
	switch idType {
	case ImportIDOrderCode:
		var o model.Order
		err := s.db.WithContext(ctx).Where("code = ?", idValue).First(&o).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("订单不存在：%s", idValue)
			}
			return nil, err
		}
		return &o, nil

	case ImportIDBiliUID:
		var u model.User
		err := s.db.WithContext(ctx).Select("id", "username", "bili_uid").
			Where("bili_uid = ?", idValue).First(&u).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, fmt.Errorf("未找到 B 站 UID 为 %s 的用户", idValue)
			}
			return nil, err
		}
		// 名下 "physical + 未完结 + 没有 shipment" 的订单
		var orders []model.Order
		err = s.db.WithContext(ctx).
			Table("orders AS o").
			Joins("JOIN products AS p ON p.id = o.product_id AND p.product_type = ?", model.ProductTypePhysical).
			Joins("LEFT JOIN order_shipments AS s ON s.order_id = o.id").
			Where("o.buyer_user_id = ?", u.ID).
			Where("o.status NOT IN ?", []string{model.OrderStatusCompleted, model.OrderStatusClosed}).
			Where("s.id IS NULL").
			Order("o.id DESC").
			Select("o.*").
			Scan(&orders).Error
		if err != nil {
			return nil, err
		}
		switch len(orders) {
		case 0:
			return nil, fmt.Errorf("B 站 UID %s 下没有待发货的实物订单", idValue)
		case 1:
			return &orders[0], nil
		default:
			codes := make([]string, 0, len(orders))
			for _, o := range orders {
				codes = append(codes, o.Code)
			}
			return nil, fmt.Errorf("B 站 UID %s 下有多个待处理订单，请改用订单号导入：%s",
				idValue, strings.Join(codes, ","))
		}
	}
	return nil, fmt.Errorf("不支持的 identifier_type")
}

// ===== 后台巡检 daemon =====

// StartRefreshDaemon 启动一个 goroutine，按 intervalMinutes 周期性批量刷新未签收的物流。
// 不会针对已 delivered/exception 反复请求。ctx 取消时退出。
//
// 推荐 intervalMinutes ≈ cache_ttl_minutes（默认 30 分钟），以避开 TTL 期内的重复扣费。
func (s *LogisticsService) StartRefreshDaemon(ctx context.Context, intervalMinutes int) {
	if intervalMinutes <= 0 {
		intervalMinutes = 30
	}
	interval := time.Duration(intervalMinutes) * time.Minute
	go func() {
		// 启动后先等一个周期再跑，避免冷启动同时发起爬虫流量
		t := time.NewTimer(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			rep, err := s.BatchRefresh(ctx, BatchRefreshInput{
				OnlyOlderThanMins: intervalMinutes,
				Platform:          true,
			})
			if err != nil {
				logger.L.Warn("logistics daemon batch refresh failed", "err", err)
			} else if rep.Total > 0 {
				logger.L.Info("logistics daemon swept",
					"total", rep.Total,
					"refreshed", rep.Refreshed,
					"failed", rep.Failed)
			}
			t.Reset(interval)
		}
	}()
}

// ===== 冷却 =====

// acquireCooldown 占用一个冷却键：ttl 内第二次占用返回 false。
func (s *LogisticsService) acquireCooldown(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	if ttl <= 0 {
		return true, nil
	}
	if predis.Client != nil {
		ok, err := predis.Client.SetNX(ctx, key, "1", ttl).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return false, err
		}
		return ok, nil
	}
	// Fallback：进程内
	now := time.Now().UnixNano()
	if v, ok := s.memCooldown.Load(key); ok {
		if exp, _ := v.(int64); exp > now {
			return false, nil
		}
	}
	s.memCooldown.Store(key, now+int64(ttl))
	return true, nil
}

// releaseCooldown 解除一个冷却键（key 为空时什么都不做）。
func (s *LogisticsService) releaseCooldown(ctx context.Context, key string) {
	if key == "" {
		return
	}
	if predis.Client != nil {
		_ = predis.Client.Del(ctx, key).Err()
		return
	}
	s.memCooldown.Delete(key)
}

// takeRemoteQuota 占用一次远端查询额度：全站当天 daily 次；merchantID 非 0 时同时占这家店的份额（全站的 25%）。
// 计数见 predis.WindowTake（原子、带 TTL；无 Redis 时进程内计数）。daily<=0 按默认值（不再表示不限）。
func (s *LogisticsService) takeRemoteQuota(ctx context.Context, daily int, merchantID uint) error {
	if daily <= 0 {
		daily = DefaultLogisticsDailyQuota
	}
	day, ttl := predis.DayWindow(time.Now())
	counters := []predis.Window{{Key: "logistics:quota:" + day, Limit: daily, Window: ttl}}
	if merchantID != 0 {
		counters = append(counters, predis.Window{Key: fmt.Sprintf("logistics:quota:%s:m%d", day, merchantID),
			Limit: logisticsShopQuota(daily), Window: ttl})
	}
	ok, idx := predis.WindowTake(ctx, counters...)
	switch {
	case ok:
		return nil
	case idx == 1:
		return ErrShopQuotaExceeded
	default:
		return ErrDailyQuotaExceeded
	}
}

// ===== 工具 =====

func snippet(b []byte) string {
	if len(b) > 200 {
		return string(b[:200])
	}
	return string(b)
}

// maskPhone 掩码手机号用于日志：保留后 4 位，其余以 * 替换；短串整体掩码。
func maskPhone(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if len(p) <= 4 {
		return strings.Repeat("*", len(p))
	}
	return strings.Repeat("*", len(p)-4) + p[len(p)-4:]
}

// lastDigits 取字符串里最后 n 位数字字符（忽略空格、连字符等非数字内容）。
// 例：lastDigits("138-0013-8000", 4) == "8000"。
func lastDigits(s string, n int) string {
	if n <= 0 {
		return ""
	}
	digits := make([]rune, 0, len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
		}
	}
	if len(digits) <= n {
		return string(digits)
	}
	return string(digits[len(digits)-n:])
}

// resolveReceiverTail 推断该发货单查询轨迹要用的收件人手机后四位。
// 顺序：已锁定的 PhoneTail → 发货单录入的 ReceiverPhone → 订单收货地址里的手机号。
func (s *LogisticsService) resolveReceiverTail(ctx context.Context, ship *model.OrderShipment) string {
	if t := lastDigits(ship.PhoneTail, 4); t != "" {
		return t
	}
	if t := lastDigits(ship.ReceiverPhone, 4); t != "" {
		return t
	}
	if ship.OrderCode == "" {
		return ""
	}
	var addr model.OrderAddress
	if err := s.db.WithContext(ctx).Select("phone").
		Where("order_code = ?", ship.OrderCode).First(&addr).Error; err != nil {
		return ""
	}
	return lastDigits(addr.Phone, 4)
}

// remoteNeedsPhone 判断 showapi 响应是否意味着"必须带收件人手机号后四位才能查询"。
//
// 顺丰等快递缺手机尾号时查询会失败；showapi 不同版本的报错文案不完全一致，
// 这里用两条启发式规则：
//  1. 报错文案里含手机号相关关键字；
//  2. 顺丰系快递且本次查询未成功（顺丰查询失败基本就是缺 / 错手机尾号）。
//
// 若日后发现实际文案不同，调整关键字列表或 isSFCarrier 即可。
func remoteNeedsPhone(carrierHint string, parsed *showapiResponse) bool {
	if parsed == nil {
		return false
	}
	b := parsed.Body
	// flag=true && ret_code=0 视为查询成功（即使暂时还没有轨迹），无需手机号。
	if b.Flag && b.RetCode == 0 {
		return false
	}
	// 关键字尽量取手机号专属词，避免「单号错误」等普通失败被误判为缺手机号。
	msg := strings.ToLower(b.Msg + " " + parsed.ResError)
	for _, kw := range []string{"手机", "电话", "尾号", "phone", "mobile"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return isSFCarrier(carrierHint) ||
		isSFCarrier(b.ExpSpellName) ||
		isSFCarrier(b.ExpTextName)
}

// isSFCarrier 判断是否顺丰系快递（顺丰必须随单号带手机尾号）。
func isSFCarrier(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return false
	}
	return s == "sf" || s == "shunfeng" || s == "shunfengkuaiyun" ||
		strings.Contains(s, "顺丰")
}

func parseTimeLoose(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
		time.RFC3339,
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, time.Local); err == nil {
			return t, true
		}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 1e9 {
		return time.Unix(n, 0), true
	}
	return time.Time{}, false
}
