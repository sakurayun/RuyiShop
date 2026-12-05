package service

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

var (
	ErrAddrChangeNotFound   = errors.New("改址申请不存在")
	ErrAddrChangeForbid     = errors.New("无权修改收货地址")
	ErrAddrChangeBadStatus  = errors.New("改址申请不在待处理状态")
	ErrAddrChangePending    = errors.New("订单已存在待审批的改址申请")
	ErrAddrChangeShipped    = errors.New("订单已发货，无法修改地址")
	ErrAddrOrderNoAddress   = errors.New("订单未关联收货地址")
	ErrAddrAlreadySet       = errors.New("订单已存在收货地址，请走改址申请")
	ErrAddrOrderNotPhysical = errors.New("仅实体商品订单需要收货地址")
	ErrAddrOrderNotEditable = errors.New("订单当前状态不支持设置收货地址")
)

// OrderAddressService 订单收货地址 + 改址申请审批。
type OrderAddressService struct {
	db        *gorm.DB
	notify    *NotificationService
	addresses *UserAddressService
}

func NewOrderAddress(db *gorm.DB, notify *NotificationService, addresses *UserAddressService) *OrderAddressService {
	return &OrderAddressService{db: db, notify: notify, addresses: addresses}
}

// CreateChangeInput 用户提交改址申请的内容（新地址 + 原因）。
// EnsureAdminOrderAccess 校验后台用户是否能访问订单所属商家。
func (s *OrderAddressService) EnsureAdminOrderAccess(orderCode string, userID uint, action string) error {
	var order model.Order
	if err := s.db.Where("code = ?", orderCode).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrOrderNotFound
		}
		return err
	}
	ok, err := CanAccessMerchant(s.db, userID, order.MerchantID, action)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOrderForbidden
	}
	return nil
}

type CreateChangeInput struct {
	NewRecipientName string `json:"new_recipient_name"`
	NewPhone         string `json:"new_phone"`
	NewProvince      string `json:"new_province"`
	NewCity          string `json:"new_city"`
	NewDistrict      string `json:"new_district"`
	NewStreet        string `json:"new_street"`
	NewDetail        string `json:"new_detail"`
	Reason           string `json:"reason"`
	// 可选：从地址簿挑一条，用其值填充上面字段（前端便利；service 层只信任前端传过来的具体字段）
	SourceAddressID uint `json:"source_address_id"`
}

func (in CreateChangeInput) validate() error {
	if strings.TrimSpace(in.NewRecipientName) == "" || strings.TrimSpace(in.NewPhone) == "" ||
		strings.TrimSpace(in.NewProvince) == "" || strings.TrimSpace(in.NewCity) == "" ||
		strings.TrimSpace(in.NewDetail) == "" {
		return errors.New("新地址不完整")
	}
	if r := strings.TrimSpace(in.Reason); r == "" {
		return errors.New("修改原因不能为空")
	} else if len([]rune(r)) > 500 {
		return errors.New("修改原因不超过 500 字")
	}
	return nil
}

// CreateRequest 用户提交改址申请。
//
//   - 订单必须存在且属于该用户
//   - 订单必须有 OrderAddress（即实体商品已关联地址）
//   - 订单不允许已存在 pending 申请；已发货订单（shipment.status != pending）禁止
func (s *OrderAddressService) CreateRequest(orderCode string, userID uint, in CreateChangeInput) (*model.OrderAddressChangeRequest, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	var (
		order   model.Order
		oldAddr model.OrderAddress
		row     *model.OrderAddressChangeRequest
	)
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("code = ?", orderCode).First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOrderNotFound
			}
			return err
		}
		if order.BuyerUserID != userID {
			return ErrAddrChangeForbid
		}
		if err := tx.Where("order_id = ?", order.ID).First(&oldAddr).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddrOrderNoAddress
			}
			return err
		}
		// 已发货则禁止
		var ship model.OrderShipment
		if err := tx.Where("order_id = ?", order.ID).First(&ship).Error; err == nil {
			if ship.Status != model.ShipmentStatusPending {
				return ErrAddrChangeShipped
			}
		}
		// 不允许重复 pending
		var pending int64
		if err := tx.Model(&model.OrderAddressChangeRequest{}).
			Where("order_id = ? AND status = ?", order.ID, model.AddrChangeStatusPending).
			Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 {
			return ErrAddrChangePending
		}

		row = &model.OrderAddressChangeRequest{
			OrderID:          order.ID,
			OrderCode:        order.Code,
			MerchantID:       order.MerchantID,
			RequestedBy:      userID,
			Status:           model.AddrChangeStatusPending,
			OldRecipientName: oldAddr.RecipientName,
			OldPhone:         oldAddr.Phone,
			OldProvince:      oldAddr.Province,
			OldCity:          oldAddr.City,
			OldDistrict:      oldAddr.District,
			OldStreet:        oldAddr.Street,
			OldDetail:        oldAddr.Detail,
			NewRecipientName: in.NewRecipientName,
			NewPhone:         in.NewPhone,
			NewProvince:      in.NewProvince,
			NewCity:          in.NewCity,
			NewDistrict:      in.NewDistrict,
			NewStreet:        in.NewStreet,
			NewDetail:        in.NewDetail,
			Reason:           in.Reason,
		}
		return tx.Create(row).Error
	})
	if err != nil {
		return nil, err
	}
	// 通知商家成员
	s.notifyMerchant(order.MerchantID, fmt.Sprintf("订单 %s 收到改址申请", order.Code),
		fmt.Sprintf("用户提交了收货地址修改申请，理由：%s", in.Reason),
		"/owner/mall/orders/"+order.Code, "address_change")
	return row, nil
}

// CancelRequest 用户主动撤回 pending 申请。
func (s *OrderAddressService) CancelRequest(orderCode string, userID, requestID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.OrderAddressChangeRequest
		if err := tx.First(&row, "id = ?", requestID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddrChangeNotFound
			}
			return err
		}
		if row.OrderCode != orderCode || row.RequestedBy != userID {
			return ErrAddrChangeForbid
		}
		if row.Status != model.AddrChangeStatusPending {
			return ErrAddrChangeBadStatus
		}
		row.Status = model.AddrChangeStatusCanceled
		now := time.Now()
		row.ReviewedAt = &now
		return tx.Save(&row).Error
	})
}

// ListByOrder 按订单查询所有申请（按时间倒序，含历史审批）。
func (s *OrderAddressService) ListByOrder(orderCode string) ([]model.OrderAddressChangeRequest, error) {
	var rows []model.OrderAddressChangeRequest
	err := s.db.Where("order_code = ?", orderCode).
		Order("id DESC").Find(&rows).Error
	return rows, err
}

// PendingByOrder 取订单当前待审批申请（最多一条）。
func (s *OrderAddressService) PendingByOrder(orderID uint) (*model.OrderAddressChangeRequest, error) {
	var row model.OrderAddressChangeRequest
	err := s.db.Where("order_id = ? AND status = ?", orderID, model.AddrChangeStatusPending).
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// HasPending 发货前置校验：是否存在 pending 改址申请。
func (s *OrderAddressService) HasPending(orderID uint) (bool, error) {
	var cnt int64
	err := s.db.Model(&model.OrderAddressChangeRequest{}).
		Where("order_id = ? AND status = ?", orderID, model.AddrChangeStatusPending).
		Count(&cnt).Error
	return cnt > 0, err
}

// Approve 商家审批通过：把订单 OrderAddress 替换为新地址，留痕。
func (s *OrderAddressService) Approve(orderCode string, reviewerID, requestID uint, note string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.OrderAddressChangeRequest
		if err := tx.First(&row, "id = ?", requestID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddrChangeNotFound
			}
			return err
		}
		if row.OrderCode != orderCode {
			return ErrAddrChangeForbid
		}
		if row.Status != model.AddrChangeStatusPending {
			return ErrAddrChangeBadStatus
		}
		// 再次校验未发货
		var ship model.OrderShipment
		if err := tx.Where("order_id = ?", row.OrderID).First(&ship).Error; err == nil {
			if ship.Status != model.ShipmentStatusPending {
				return ErrAddrChangeShipped
			}
		}
		// 覆盖订单地址
		updates := map[string]any{
			"recipient_name": row.NewRecipientName,
			"phone":          row.NewPhone,
			"province":       row.NewProvince,
			"city":           row.NewCity,
			"district":       row.NewDistrict,
			"street":         row.NewStreet,
			"detail":         row.NewDetail,
		}
		if err := tx.Model(&model.OrderAddress{}).
			Where("order_id = ?", row.OrderID).Updates(updates).Error; err != nil {
			return err
		}
		now := time.Now()
		row.Status = model.AddrChangeStatusApproved
		row.ReviewedBy = &reviewerID
		row.ReviewedAt = &now
		row.ReviewNote = note
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		// 通知用户
		s.notifyUser(row.RequestedBy, fmt.Sprintf("订单 %s 改址申请已通过", row.OrderCode),
			"商家已审批通过你的收货地址修改申请。"+note,
			"/orders/"+row.OrderCode, "address_change")
		return nil
	})
}

// Reject 商家审批拒绝。
func (s *OrderAddressService) Reject(orderCode string, reviewerID, requestID uint, note string) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.OrderAddressChangeRequest
		if err := tx.First(&row, "id = ?", requestID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddrChangeNotFound
			}
			return err
		}
		if row.OrderCode != orderCode {
			return ErrAddrChangeForbid
		}
		if row.Status != model.AddrChangeStatusPending {
			return ErrAddrChangeBadStatus
		}
		now := time.Now()
		row.Status = model.AddrChangeStatusRejected
		row.ReviewedBy = &reviewerID
		row.ReviewedAt = &now
		row.ReviewNote = note
		if err := tx.Save(&row).Error; err != nil {
			return err
		}
		s.notifyUser(row.RequestedBy, fmt.Sprintf("订单 %s 改址申请已被驳回", row.OrderCode),
			"商家驳回了你的改址申请。"+note,
			"/orders/"+row.OrderCode, "address_change")
		return nil
	})
}

// === 礼物订单直接改址（无审批，截止时间前可多次） ===

// DirectChangeGiftAddress 礼物订单专属自助改址：截止时间前用户直接覆盖 OrderAddress，无审批。
//
//   - order.source 必须为 gift_batch 且属于该用户
//   - 未发货（无 shipment 或 shipment.status==pending）
//   - 任务/收件人有效改址策略允许且未过截止时间
//   - 旧值写入一条 status=approved 的 OrderAddressChangeRequest 留痕；允许反复调用
func (s *OrderAddressService) DirectChangeGiftAddress(orderCode string, userID uint, in CreateChangeInput) (*model.OrderAddress, error) {
	if strings.TrimSpace(in.NewRecipientName) == "" || strings.TrimSpace(in.NewPhone) == "" ||
		strings.TrimSpace(in.NewDetail) == "" {
		return nil, errors.New("收件人、电话、收货地址不能为空")
	}
	var result model.OrderAddress
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Where("code = ?", orderCode).First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOrderNotFound
			}
			return err
		}
		if order.BuyerUserID != userID {
			return ErrAddrChangeForbid
		}
		if order.Source != model.OrderSourceGiftBatch {
			return ErrGiftAddrNotAllowed
		}
		// 已发货禁止
		var ship model.OrderShipment
		if err := tx.Where("order_id = ?", order.ID).First(&ship).Error; err == nil {
			if ship.Status != model.ShipmentStatusPending {
				return ErrAddrChangeShipped
			}
		}
		// 计算有效改址策略
		var task model.BatchOrderTask
		if err := tx.First(&task, order.BatchTaskID).Error; err != nil {
			return ErrGiftAddrNotAllowed
		}
		var recipient model.BatchOrderRecipient
		var rp *model.BatchOrderRecipient
		if err := tx.Where("order_id = ?", order.ID).First(&recipient).Error; err == nil {
			rp = &recipient
		}
		allow, deadline := EffectiveAddressPolicy(&task, rp)
		if !allow {
			return ErrGiftAddrNotAllowed
		}
		if deadline != nil && time.Now().After(*deadline) {
			return ErrGiftAddrDeadline
		}
		// 旧地址快照（覆盖前留存）
		var oldAddr model.OrderAddress
		hasOld := tx.Where("order_id = ?", order.ID).First(&oldAddr).Error == nil

		newFields := map[string]any{
			"order_id":       order.ID,
			"order_code":     order.Code,
			"recipient_name": strings.TrimSpace(in.NewRecipientName),
			"phone":          strings.TrimSpace(in.NewPhone),
			"province":       strings.TrimSpace(in.NewProvince),
			"city":           strings.TrimSpace(in.NewCity),
			"district":       strings.TrimSpace(in.NewDistrict),
			"street":         strings.TrimSpace(in.NewStreet),
			"detail":         strings.TrimSpace(in.NewDetail),
		}
		if hasOld {
			if err := tx.Model(&model.OrderAddress{}).Where("order_id = ?", order.ID).
				Updates(newFields).Error; err != nil {
				return err
			}
		} else {
			create := &model.OrderAddress{
				OrderID:       order.ID,
				OrderCode:     order.Code,
				RecipientName: strings.TrimSpace(in.NewRecipientName),
				Phone:         strings.TrimSpace(in.NewPhone),
				Province:      strings.TrimSpace(in.NewProvince),
				City:          strings.TrimSpace(in.NewCity),
				District:      strings.TrimSpace(in.NewDistrict),
				Street:        strings.TrimSpace(in.NewStreet),
				Detail:        strings.TrimSpace(in.NewDetail),
			}
			if err := tx.Create(create).Error; err != nil {
				return err
			}
		}
		// 留痕
		now := time.Now()
		change := &model.OrderAddressChangeRequest{
			OrderID:          order.ID,
			OrderCode:        order.Code,
			MerchantID:       order.MerchantID,
			RequestedBy:      userID,
			Status:           model.AddrChangeStatusApproved,
			OldRecipientName: oldAddr.RecipientName,
			OldPhone:         oldAddr.Phone,
			OldProvince:      oldAddr.Province,
			OldCity:          oldAddr.City,
			OldDistrict:      oldAddr.District,
			OldStreet:        oldAddr.Street,
			OldDetail:        oldAddr.Detail,
			NewRecipientName: strings.TrimSpace(in.NewRecipientName),
			NewPhone:         strings.TrimSpace(in.NewPhone),
			NewProvince:      strings.TrimSpace(in.NewProvince),
			NewCity:          strings.TrimSpace(in.NewCity),
			NewDistrict:      strings.TrimSpace(in.NewDistrict),
			NewStreet:        strings.TrimSpace(in.NewStreet),
			NewDetail:        strings.TrimSpace(in.NewDetail),
			Reason:           "礼物订单自助改址",
			ReviewedAt:       &now,
		}
		if err := tx.Create(change).Error; err != nil {
			return err
		}
		return tx.Where("order_id = ?", order.ID).First(&result).Error
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// === 管理员后台直接改址 ===

// AdminSetAddress 管理员在后台直接修改某订单的收货地址——仅此订单生效、无需审批，
// 不动用户地址簿。旧值写入一条 status=approved 的留痕记录。
func (s *OrderAddressService) AdminSetAddress(orderCode string, reviewerID uint, in CreateChangeInput) (*model.OrderAddress, error) {
	if strings.TrimSpace(in.NewRecipientName) == "" || strings.TrimSpace(in.NewPhone) == "" ||
		strings.TrimSpace(in.NewDetail) == "" {
		return nil, errors.New("收件人、电话、收货地址不能为空")
	}
	var result model.OrderAddress
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Where("code = ?", orderCode).First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOrderNotFound
			}
			return err
		}
		// 旧地址快照（覆盖前留存）
		var oldAddr model.OrderAddress
		hasOld := tx.Where("order_id = ?", order.ID).First(&oldAddr).Error == nil

		fields := map[string]any{
			"order_id":       order.ID,
			"order_code":     order.Code,
			"recipient_name": strings.TrimSpace(in.NewRecipientName),
			"phone":          strings.TrimSpace(in.NewPhone),
			"province":       strings.TrimSpace(in.NewProvince),
			"city":           strings.TrimSpace(in.NewCity),
			"district":       strings.TrimSpace(in.NewDistrict),
			"street":         strings.TrimSpace(in.NewStreet),
			"detail":         strings.TrimSpace(in.NewDetail),
		}
		if hasOld {
			if err := tx.Model(&model.OrderAddress{}).Where("order_id = ?", order.ID).
				Updates(fields).Error; err != nil {
				return err
			}
		} else {
			create := &model.OrderAddress{
				OrderID:       order.ID,
				OrderCode:     order.Code,
				RecipientName: strings.TrimSpace(in.NewRecipientName),
				Phone:         strings.TrimSpace(in.NewPhone),
				Province:      strings.TrimSpace(in.NewProvince),
				City:          strings.TrimSpace(in.NewCity),
				District:      strings.TrimSpace(in.NewDistrict),
				Street:        strings.TrimSpace(in.NewStreet),
				Detail:        strings.TrimSpace(in.NewDetail),
			}
			if err := tx.Create(create).Error; err != nil {
				return err
			}
		}
		// 留痕
		now := time.Now()
		change := &model.OrderAddressChangeRequest{
			OrderID:          order.ID,
			OrderCode:        order.Code,
			MerchantID:       order.MerchantID,
			RequestedBy:      reviewerID,
			Status:           model.AddrChangeStatusApproved,
			OldRecipientName: oldAddr.RecipientName,
			OldPhone:         oldAddr.Phone,
			OldProvince:      oldAddr.Province,
			OldCity:          oldAddr.City,
			OldDistrict:      oldAddr.District,
			OldStreet:        oldAddr.Street,
			OldDetail:        oldAddr.Detail,
			NewRecipientName: strings.TrimSpace(in.NewRecipientName),
			NewPhone:         strings.TrimSpace(in.NewPhone),
			NewProvince:      strings.TrimSpace(in.NewProvince),
			NewCity:          strings.TrimSpace(in.NewCity),
			NewDistrict:      strings.TrimSpace(in.NewDistrict),
			NewStreet:        strings.TrimSpace(in.NewStreet),
			NewDetail:        strings.TrimSpace(in.NewDetail),
			Reason:           "管理员后台修改地址",
			ReviewedBy:       &reviewerID,
			ReviewedAt:       &now,
		}
		if err := tx.Create(change).Error; err != nil {
			return err
		}
		return tx.Where("order_id = ?", order.ID).First(&result).Error
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// === 通知 helpers ===

func (s *OrderAddressService) notifyUser(userID uint, title, content, link, category string) {
	if s.notify == nil || userID == 0 {
		return
	}
	_, _ = s.notify.Send(NotificationSendInput{
		Target:   RecipientTarget{UserIDs: []uint{userID}},
		Title:    title,
		Content:  content,
		LinkURL:  link,
		Category: category,
	})
}

// notifyMerchant 推送给商家的所有 owner/admin/staff（MerchantMember）。
func (s *OrderAddressService) notifyMerchant(merchantID uint, title, content, link, category string) {
	if s.notify == nil || merchantID == 0 {
		return
	}
	var ids []uint
	if err := s.db.Model(&model.MerchantMember{}).
		Where("merchant_id = ?", merchantID).
		Pluck("user_id", &ids).Error; err != nil || len(ids) == 0 {
		return
	}
	_, _ = s.notify.Send(NotificationSendInput{
		Target:   RecipientTarget{UserIDs: ids},
		Title:    title,
		Content:  content,
		LinkURL:  link,
		Category: category,
	})
}

// === 补录地址（无审批）===

// 允许补录地址的订单状态白名单。
// 已发货 / 已完成 / 已关闭 / 待报价 / 已报价 / 待支付 都不允许。
func canSetAddressInitial(status string) bool {
	switch status {
	case model.OrderStatusPendingForm,
		model.OrderStatusInProgress,
		model.OrderStatusPendingAccept:
		return true
	}
	return false
}

// SetAddressIfMissing 用户为"未关联收货地址的实体订单"补录地址。
//
//   - 订单必须属于该用户
//   - 订单 product_type 必须是 physical（service 层通过 mall_order.LoadOrderWithProduct 校验）
//   - 订单 status ∈ {pending_form, in_progress, pending_accept}
//   - 订单不能已发货（无 shipment 或 shipment.status==pending）
//   - 订单不能已存在 OrderAddress（重复补录请走改址申请）
func (s *OrderAddressService) SetAddressIfMissing(orderCode string, userID, sourceAddressID uint) (*model.OrderAddress, error) {
	if s.addresses == nil {
		return nil, errors.New("地址服务未配置")
	}
	addr, err := s.addresses.Get(userID, sourceAddressID)
	if err != nil {
		return nil, err
	}
	var oa model.OrderAddress
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var order model.Order
		if err := tx.Where("code = ?", orderCode).First(&order).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOrderNotFound
			}
			return err
		}
		if order.BuyerUserID != userID {
			return ErrAddrChangeForbid
		}
		// 校验状态
		if !canSetAddressInitial(order.Status) {
			return ErrAddrOrderNotEditable
		}
		// 校验非物流终态
		var ship model.OrderShipment
		if err := tx.Where("order_id = ?", order.ID).First(&ship).Error; err == nil {
			if ship.Status != model.ShipmentStatusPending {
				return ErrAddrChangeShipped
			}
		}
		// 校验商品类型
		var product model.Product
		if err := tx.Where("id = ?", order.ProductID).First(&product).Error; err != nil {
			return err
		}
		if product.ProductType != model.ProductTypePhysical {
			return ErrAddrOrderNotPhysical
		}
		// 已有地址 → 拒绝（必须走审批）
		var existing int64
		if err := tx.Model(&model.OrderAddress{}).
			Where("order_id = ?", order.ID).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return ErrAddrAlreadySet
		}

		oa = model.OrderAddress{
			OrderID:         order.ID,
			OrderCode:       order.Code,
			RecipientName:   addr.RecipientName,
			Phone:           addr.Phone,
			Province:        addr.Province,
			City:            addr.City,
			District:        addr.District,
			Street:          addr.Street,
			Detail:          addr.Detail,
			SourceAddressID: addr.ID,
		}
		return tx.Create(&oa).Error
	})
	if err != nil {
		return nil, err
	}
	s.addresses.MarkUsed(addr.ID)
	return &oa, nil
}
