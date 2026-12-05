package service

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrOnlineUnavailable = errors.New("店铺尚未获授权或未配置此人民币支付网关")
var ErrMerchantPaymentUnavailable = errors.New("商家尚未配置可用的支付服务，该商家的商品暂不能选择或结算")

// assertMerchantPaymentReady 与购物车展示使用同一可用性规则；事务内锁定配置，避免校验后被撤销。
func assertMerchantPaymentReady(db *gorm.DB, mid uint, lock bool) error {
	if lock {
		var config model.MerchantPaymentConfig
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).First(&config, "merchant_id = ?", mid).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrMerchantPaymentUnavailable
			}
			return err
		}
		var merchant model.Merchant
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).First(&merchant, mid).Error; err != nil {
			return err
		}
	}
	options, err := NewOnlinePayment(db, nil).AvailableGateways([]uint{mid})
	if err != nil {
		return err
	}
	if len(options) == 0 {
		return ErrMerchantPaymentUnavailable
	}
	if lock {
		ids := make([]uint, 0, len(options))
		for _, option := range options {
			ids = append(ids, option.ID)
		}
		var gateways []model.PaymentGateway
		if err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("id IN ? AND is_enabled = ?", ids, true).Order("id ASC").Find(&gateways).Error; err != nil {
			return err
		}
		if len(gateways) == 0 {
			return ErrMerchantPaymentUnavailable
		}
	}
	return nil
}

type GatewayInput struct {
	Name      string `json:"name"`
	BaseURL   string `json:"base_url"`
	PID       string `json:"pid"`
	Key       string `json:"key"`
	PayTypes  string `json:"pay_types"`
	SiteURL   string `json:"site_url"`
	IsEnabled bool   `json:"is_enabled"`
}

type OnlineGatewayOption struct {
	ID       uint   `json:"id"`
	Name     string `json:"name"`
	PayTypes string `json:"pay_types"`
}

func (s *OnlinePaymentService) SaveGateway(id uint, in GatewayInput) (*model.PaymentGateway, error) {
	row := model.PaymentGateway{}
	if id != 0 {
		if err := s.db.First(&row, id).Error; err != nil {
			return nil, err
		}
	}
	base, err := normalizePaymentURL(in.BaseURL)
	if err != nil {
		return nil, err
	}
	site, err := normalizePaymentURL(in.SiteURL)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.PID) == "" {
		return nil, errors.New("网关名称和商户号不能为空")
	}
	types := strings.Split(in.PayTypes, ",")
	for i, kind := range types {
		kind = strings.TrimSpace(kind)
		switch kind {
		case "alipay", "wxpay", "qqpay", "tenpay":
		default:
			return nil, errors.New("不支持的支付方式")
		}
		types[i] = kind
	}
	row.Name, row.BaseURL, row.PID, row.SiteURL = strings.TrimSpace(in.Name), base, strings.TrimSpace(in.PID), site
	row.PayTypes, row.IsEnabled = strings.Join(types, ","), in.IsEnabled
	if in.Key != "" {
		row.Key = strings.TrimSpace(in.Key)
	}
	if row.Key == "" {
		return nil, errors.New("请配置易支付密钥")
	}
	err = s.db.Save(&row).Error
	return &row, err
}

func (s *OnlinePaymentService) Gateways() ([]model.PaymentGateway, error) {
	rows := []model.PaymentGateway{}
	err := s.db.Order("id ASC").Find(&rows).Error
	return rows, err
}

func (s *OnlinePaymentService) MerchantConfig(mid uint) (*model.MerchantPaymentConfig, error) {
	row := model.MerchantPaymentConfig{MerchantID: mid, GatewayIDs: "[]"}
	err := s.db.First(&row, "merchant_id = ?", mid).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = nil
	}
	return &row, err
}

func (s *OnlinePaymentService) AuthorizeMerchant(mid uint, authorized bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var m model.Merchant
		if err := tx.First(&m, mid).Error; err != nil {
			return err
		}
		row := model.MerchantPaymentConfig{MerchantID: mid, Authorized: authorized, GatewayIDs: "[]"}
		changes := map[string]any{"authorized": authorized}
		if !authorized {
			changes["enabled"] = false
			changes["gateway_ids"] = "[]"
		}
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "merchant_id"}}, DoUpdates: clause.Assignments(changes)}).Create(&row).Error
	})
}

func (s *OnlinePaymentService) ConfigureMerchant(mid uint, enabled bool, ids []uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.MerchantPaymentConfig
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&row, "merchant_id = ?", mid).Error; err != nil {
			return ErrOnlineUnavailable
		}
		if !row.Authorized {
			return ErrOnlineUnavailable
		}
		ids = uniquePositiveIDs(ids)
		if ids == nil {
			ids = []uint{}
		}
		if enabled && len(ids) == 0 {
			return errors.New("至少选择一个人民币支付网关")
		}
		if len(ids) > 0 {
			var count int64
			if err := tx.Model(&model.PaymentGateway{}).Where("id IN ? AND is_enabled = ?", ids, true).Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(ids)) {
				return errors.New("所选网关不存在或已停用")
			}
		}
		raw, _ := json.Marshal(ids)
		return tx.Model(&row).Updates(map[string]any{"enabled": enabled, "gateway_ids": string(raw)}).Error
	})
}

// AvailableGateways 返回所有商家共同启用的网关；任一未授权时为空，绝不返回平台兜底网关。
func (s *OnlinePaymentService) AvailableGateways(mids []uint) ([]OnlineGatewayOption, error) {
	result := []OnlineGatewayOption{}
	mids = uniquePositiveIDs(mids)
	if len(mids) == 0 {
		return result, nil
	}
	var intersection map[uint]bool
	for _, mid := range mids {
		var merchant model.Merchant
		if err := s.db.First(&merchant, mid).Error; err != nil {
			return result, err
		}
		if !merchant.IsEnabled {
			return result, nil
		}
		cfg, err := s.MerchantConfig(mid)
		if err != nil {
			return nil, err
		}
		if !cfg.Authorized || !cfg.Enabled {
			return result, nil
		}
		var ids []uint
		if err := json.Unmarshal([]byte(cfg.GatewayIDs), &ids); err != nil {
			return nil, err
		}
		current := map[uint]bool{}
		for _, id := range ids {
			if intersection == nil || intersection[id] {
				current[id] = true
			}
		}
		intersection = current
	}
	ids := []uint{}
	for id := range intersection {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return result, nil
	}
	var rows []model.PaymentGateway
	if err := s.db.Where("id IN ? AND is_enabled = ?", ids, true).Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result = append(result, OnlineGatewayOption{ID: row.ID, Name: row.Name, PayTypes: row.PayTypes})
	}
	return result, nil
}
