package service

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

var (
	ErrOfflinePhraseNotFound = errors.New("短语不存在")
	ErrOfflinePhraseEmpty    = errors.New("提示短语不能为空")
	ErrOfflinePhraseTooLong  = fmt.Errorf("提示短语最多 %d 字", model.OfflinePhraseMaxRunes)
	ErrOfflineNotEnabled     = errors.New("该规格未开启线下交易")
	ErrOfflineCurrency       = errors.New("线下交易绑定币种无效")
	ErrOfflineNoPhrase       = errors.New("请先配置线下交易提示短语")
	ErrOfflinePayChannel     = errors.New("无效的付款方式")
	// ErrOfflineUnavailable 买家下单时：店铺的线下交易没配好（币种 / 提示短语），不对买家说配置细节。
	ErrOfflineUnavailable  = errors.New("这个规格暂不支持线下交易，请换一种付款方式")
	ErrOfflineMixedChannel = errors.New("不能把线下交易与余额支付混在同一单")
)

type OfflineTradeService struct{ db *gorm.DB }

func NewOfflineTrade(db *gorm.DB) *OfflineTradeService {
	return &OfflineTradeService{db: db}
}

type OfflinePhraseInput struct {
	Body      string `json:"body"`
	IsDefault *bool  `json:"is_default"`
}

type SkuOfflineTradeInput struct {
	Enabled      bool                `json:"enabled"`
	CurrencyCode string              `json:"currency_code"`
	PhraseID     *uint               `json:"phrase_id"`
	NewPhrase    *OfflinePhraseInput `json:"new_phrase"`
}

func NormalizePayChannel(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return model.PayChannelWallet, nil
	}
	switch s {
	case model.PayChannelWallet, model.PayChannelOffline:
		return s, nil
	default:
		return "", ErrOfflinePayChannel
	}
}

func joinPhraseSnapshots(parts []string) string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return strings.Join(out, "\n\n")
}

func normalizePhraseBody(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return "", ErrOfflinePhraseEmpty
	}
	if utf8.RuneCountInString(body) > model.OfflinePhraseMaxRunes {
		return "", ErrOfflinePhraseTooLong
	}
	return body, nil
}

func (s *OfflineTradeService) ListPhrases(merchantID uint) ([]model.OfflineTradePhrase, error) {
	var rows []model.OfflineTradePhrase
	err := s.db.Where("merchant_id = ?", merchantID).
		Order("is_default DESC, sort_order ASC, id ASC").
		Find(&rows).Error
	return rows, err
}

func (s *OfflineTradeService) CreatePhrase(merchantID uint, in OfflinePhraseInput) (*model.OfflineTradePhrase, error) {
	body, err := normalizePhraseBody(in.Body)
	if err != nil {
		return nil, err
	}
	row := &model.OfflineTradePhrase{
		MerchantID: merchantID,
		Body:       body,
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&model.OfflineTradePhrase{}).
			Where("merchant_id = ?", merchantID).Count(&n).Error; err != nil {
			return err
		}
		wantDefault := n == 0
		if in.IsDefault != nil && *in.IsDefault {
			wantDefault = true
		}
		if wantDefault {
			if err := clearPhraseDefaults(tx, merchantID); err != nil {
				return err
			}
		}
		row.IsDefault = wantDefault
		return tx.Create(row).Error
	})
	if err != nil {
		return nil, err
	}
	return row, nil
}

func (s *OfflineTradeService) UpdatePhrase(merchantID, id uint, in OfflinePhraseInput) (*model.OfflineTradePhrase, error) {
	var row model.OfflineTradePhrase
	if err := s.db.Where("id = ? AND merchant_id = ?", id, merchantID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrOfflinePhraseNotFound
		}
		return nil, err
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{}
		if strings.TrimSpace(in.Body) != "" {
			body, err := normalizePhraseBody(in.Body)
			if err != nil {
				return err
			}
			updates["body"] = body
			row.Body = body
		}
		if in.IsDefault != nil && *in.IsDefault && !row.IsDefault {
			if err := clearPhraseDefaults(tx, merchantID); err != nil {
				return err
			}
			updates["is_default"] = true
			row.IsDefault = true
		}
		if len(updates) == 0 {
			return nil
		}
		return tx.Model(&row).Updates(updates).Error
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *OfflineTradeService) DeletePhrase(merchantID, id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.OfflineTradePhrase
		if err := tx.Where("id = ? AND merchant_id = ?", id, merchantID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOfflinePhraseNotFound
			}
			return err
		}
		if err := tx.Model(&model.Sku{}).
			Where("offline_phrase_id = ?", row.ID).
			Update("offline_phrase_id", nil).Error; err != nil {
			return err
		}
		if err := tx.Delete(&row).Error; err != nil {
			return err
		}
		if !row.IsDefault {
			return nil
		}
		var next model.OfflineTradePhrase
		err := tx.Where("merchant_id = ?", merchantID).
			Order("sort_order ASC, id ASC").First(&next).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return tx.Model(&next).Update("is_default", true).Error
	})
}

func clearPhraseDefaults(tx *gorm.DB, merchantID uint) error {
	return tx.Model(&model.OfflineTradePhrase{}).
		Where("merchant_id = ? AND is_default = ?", merchantID, true).
		Update("is_default", false).Error
}

func (s *OfflineTradeService) SetSkuOffline(productID, skuID uint, in SkuOfflineTradeInput) (*SkuView, error) {
	skuSvc := NewMallSku(s.db)
	var sk model.Sku
	if err := s.db.Where("id = ? AND product_id = ?", skuID, productID).First(&sk).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSkuNotFound
		}
		return nil, err
	}
	var prod model.Product
	if err := s.db.Where("id = ?", productID).First(&prod).Error; err != nil {
		return nil, err
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"offline_enabled": in.Enabled,
		}
		if !in.Enabled {
			return tx.Model(&sk).Updates(updates).Error
		}

		code := strings.TrimSpace(in.CurrencyCode)
		if code == "" {
			return errors.New("请选择线下交易绑定币种")
		}
		var cur model.Currency
		if err := tx.Where("UPPER(code) = ?", strings.ToUpper(code)).First(&cur).Error; err != nil {
			return ErrOfflineCurrency
		}
		var price model.SkuPrice
		if err := tx.Where("sku_id = ? AND currency_id = ? AND is_enabled = ?", sk.ID, cur.ID, true).
			First(&price).Error; err != nil {
			return ErrOfflineCurrency
		}
		updates["offline_currency_id"] = cur.ID

		if in.PhraseID != nil && in.NewPhrase != nil {
			return errors.New("不能同时指定已有短语和新建短语")
		}
		tmp := sk
		tmp.OfflineEnabled = true
		tmp.OfflineCurrencyID = &cur.ID
		if in.NewPhrase != nil {
			created, err := s.createPhraseTx(tx, prod.MerchantID, *in.NewPhrase)
			if err != nil {
				return err
			}
			updates["offline_phrase_id"] = created.ID
			id := created.ID
			tmp.OfflinePhraseID = &id
		} else if in.PhraseID != nil {
			var ph model.OfflineTradePhrase
			if err := tx.Where("id = ? AND merchant_id = ?", *in.PhraseID, prod.MerchantID).
				First(&ph).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrOfflinePhraseNotFound
				}
				return err
			}
			updates["offline_phrase_id"] = ph.ID
			tmp.OfflinePhraseID = &ph.ID
		} else {
			updates["offline_phrase_id"] = nil
			tmp.OfflinePhraseID = nil
		}
		if _, err := resolveOfflinePhraseTx(tx, prod.MerchantID, tmp); err != nil {
			return err
		}
		return tx.Model(&sk).Updates(updates).Error
	})
	if err != nil {
		return nil, err
	}
	return skuSvc.Get(productID, skuID)
}

func (s *OfflineTradeService) createPhraseTx(tx *gorm.DB, merchantID uint, in OfflinePhraseInput) (*model.OfflineTradePhrase, error) {
	body, err := normalizePhraseBody(in.Body)
	if err != nil {
		return nil, err
	}
	var n int64
	if err := tx.Model(&model.OfflineTradePhrase{}).
		Where("merchant_id = ?", merchantID).Count(&n).Error; err != nil {
		return nil, err
	}
	wantDefault := n == 0
	if in.IsDefault != nil && *in.IsDefault {
		wantDefault = true
	}
	if wantDefault {
		if err := clearPhraseDefaults(tx, merchantID); err != nil {
			return nil, err
		}
	}
	row := &model.OfflineTradePhrase{
		MerchantID: merchantID,
		Body:       body,
		IsDefault:  wantDefault,
	}
	if err := tx.Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func resolveOfflinePhraseTx(tx *gorm.DB, merchantID uint, sku model.Sku) (string, error) {
	if sku.OfflinePhraseID != nil && *sku.OfflinePhraseID != 0 {
		var ph model.OfflineTradePhrase
		if err := tx.Where("id = ? AND merchant_id = ?", *sku.OfflinePhraseID, merchantID).
			First(&ph).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", ErrOfflineNoPhrase
			}
			return "", err
		}
		body := strings.TrimSpace(ph.Body)
		if body == "" {
			return "", ErrOfflineNoPhrase
		}
		return body, nil
	}
	var ph model.OfflineTradePhrase
	if err := tx.Where("merchant_id = ? AND is_default = ?", merchantID, true).
		First(&ph).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", ErrOfflineNoPhrase
		}
		return "", err
	}
	body := strings.TrimSpace(ph.Body)
	if body == "" {
		return "", ErrOfflineNoPhrase
	}
	return body, nil
}

// AssertOfflineReady 校验 SKU 已开启线下、绑定币种匹配，并返回解析后的短语（买家下单 / 加购时用）。
func AssertOfflineReady(db *gorm.DB, sku model.Sku, merchantID, currencyID uint) (string, error) {
	if !sku.OfflineEnabled {
		return "", ErrOfflineNotEnabled
	}
	if sku.OfflineCurrencyID == nil || *sku.OfflineCurrencyID != currencyID {
		return "", ErrOfflineUnavailable
	}
	var price model.SkuPrice
	if err := db.Where("sku_id = ? AND currency_id = ? AND is_enabled = ?", sku.ID, currencyID, true).
		First(&price).Error; err != nil {
		return "", ErrOfflineUnavailable
	}
	phrase, err := resolveOfflinePhraseTx(db, merchantID, sku)
	if errors.Is(err, ErrOfflineNoPhrase) {
		return "", ErrOfflineUnavailable
	}
	return phrase, err
}

func publicOfflineOffer(sku model.Sku, prices []model.SkuPrice, curCodeByID map[uint]string) (enabled bool, currencyID *uint, code string) {
	if !sku.OfflineEnabled || sku.OfflineCurrencyID == nil {
		return false, nil, ""
	}
	cid := *sku.OfflineCurrencyID
	ok := false
	for _, p := range prices {
		if p.SkuID == sku.ID && p.CurrencyID == cid && p.IsEnabled {
			ok = true
			break
		}
	}
	if !ok {
		return false, nil, ""
	}
	return true, sku.OfflineCurrencyID, curCodeByID[cid]
}
