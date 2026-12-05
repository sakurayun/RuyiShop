package service

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/vtdplugin"
	"gorm.io/gorm"
)

// BuyerDeckPluginRelease 已购 Deck 插件发行摘要（含 MD5 / 签名，仅买家目录返回）。
type BuyerDeckPluginRelease struct {
	PluginID     string     `json:"plugin_id"`
	PluginIDMD5  string     `json:"plugin_id_md5"`
	Version      string     `json:"version"`
	MD5          string     `json:"md5"`
	Signature    string     `json:"signature"`
	ProductID    uint       `json:"product_id"`
	ProductName  string     `json:"product_name"`
	OrderCode    string     `json:"order_code"`
	IsLatest     bool       `json:"is_latest"`
	CoverURL     string     `json:"cover_url,omitempty"`
	Permanent    bool       `json:"permanent"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

type DeckPluginVerifyResult struct {
	Official    bool   `json:"official"`
	PluginID    string `json:"plugin_id"`
	PluginIDMD5 string `json:"plugin_id_md5"`
	Version     string `json:"version"`
	MD5         string `json:"md5"`
	Signature   string `json:"signature"`
	ProductID   uint   `json:"product_id"`
}

func (s *DeckPluginService) ListBuyerReleases(userID uint) ([]BuyerDeckPluginRelease, error) {
	if userID == 0 {
		return nil, ErrOrderForbidden
	}
	set, err := DeckPluginCategoryIDSet(s.db)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		return []BuyerDeckPluginRelease{}, nil
	}
	catIDs := make([]uint, 0, len(set))
	for id := range set {
		catIDs = append(catIDs, id)
	}
	type row struct {
		OrderCode          string
		PaidAt             *time.Time
		PlacedAt           time.Time
		LicensePermanent   bool
		ValiditySeconds    int64
		ProductID          uint
		ProductName        string
		CoverURL           string
		PluginID           string
		PluginIDMD5        string
		Version            string
		FileMD5            string
		Signature          string
		IsLatest           bool
	}
	var rows []row
	paidStatuses := []string{
		model.OrderStatusInProgress,
		model.OrderStatusPendingAccept,
		model.OrderStatusCompleted,
	}
	// 必须把 OR 包进括号，否则会变成 (buyer AND category AND status) OR paid_at，泄露他人订单。
	err = s.db.Raw(`
SELECT o.code AS order_code, o.paid_at AS paid_at, o.placed_at AS placed_at,
       oi.plugin_license_permanent AS license_permanent,
       oi.plugin_validity_seconds AS validity_seconds,
       p.id AS product_id, p.name AS product_name, p.cover_url AS cover_url,
       r.plugin_id, r.plugin_id_md5, r.version, r.file_md5, r.signature, r.is_latest
FROM orders o
JOIN order_items oi ON oi.order_id = o.id
JOIN skus sk ON sk.id = oi.sku_id
JOIN products p ON p.id = sk.product_id
JOIN product_deck_plugin_releases r ON r.product_id = p.id
WHERE o.buyer_user_id = ?
  AND p.category_id IN ?
  AND o.status <> 'closed' AND (o.paid_at IS NOT NULL OR o.status IN ?)
UNION
SELECT o.code AS order_code, o.paid_at AS paid_at, o.placed_at AS placed_at,
       TRUE AS license_permanent, 0 AS validity_seconds,
       p.id AS product_id, p.name AS product_name, p.cover_url AS cover_url,
       r.plugin_id, r.plugin_id_md5, r.version, r.file_md5, r.signature, r.is_latest
FROM orders o
JOIN products p ON p.id = o.product_id
JOIN product_deck_plugin_releases r ON r.product_id = p.id
WHERE o.buyer_user_id = ?
  AND p.category_id IN ?
  AND o.status <> 'closed' AND (o.paid_at IS NOT NULL OR o.status IN ?)
  AND NOT EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id)
ORDER BY plugin_id, is_latest DESC, version DESC
`, userID, catIDs, paidStatuses, userID, catIDs, paidStatuses).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	now := time.Now()
	type picked struct {
		row       BuyerDeckPluginRelease
		permanent bool
		expires   *time.Time
	}
	best := map[string]picked{}
	for _, r := range rows {
		if !model.PluginLicenseSnapshotActive(r.LicensePermanent, r.ValiditySeconds, r.PaidAt, r.PlacedAt, now) {
			continue
		}
		start := model.SpecLicenseStart(r.PaidAt, r.PlacedAt)
		exp := model.SpecLicenseExpiresAt(start, r.LicensePermanent, r.ValiditySeconds)
		item := BuyerDeckPluginRelease{
			PluginID:    r.PluginID,
			PluginIDMD5: r.PluginIDMD5,
			Version:     r.Version,
			MD5:         r.FileMD5,
			Signature:   r.Signature,
			ProductID:   r.ProductID,
			ProductName: r.ProductName,
			OrderCode:   r.OrderCode,
			IsLatest:    r.IsLatest,
			CoverURL:    r.CoverURL,
			Permanent:   r.LicensePermanent,
			ExpiresAt:   exp,
		}
		key := r.PluginID + "/" + r.Version
		prev, ok := best[key]
		if !ok || licenseBetter(item, prev.row) {
			best[key] = picked{row: item, permanent: item.Permanent, expires: exp}
		}
	}
	out := make([]BuyerDeckPluginRelease, 0, len(best))
	for _, p := range best {
		out = append(out, p.row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PluginID != out[j].PluginID {
			return out[i].PluginID < out[j].PluginID
		}
		if out[i].IsLatest != out[j].IsLatest {
			return out[i].IsLatest
		}
		return out[i].Version > out[j].Version
	})
	return out, nil
}

func licenseBetter(next, prev BuyerDeckPluginRelease) bool {
	if next.Permanent && !prev.Permanent {
		return true
	}
	if !next.Permanent && prev.Permanent {
		return false
	}
	if next.ExpiresAt != nil && prev.ExpiresAt != nil {
		return next.ExpiresAt.After(*prev.ExpiresAt)
	}
	return false
}

func (s *DeckPluginService) buyerOwnsPluginID(userID uint, pluginID string) (uint, error) {
	rows, err := s.ListBuyerReleases(userID)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		if r.PluginID == pluginID {
			return r.ProductID, nil
		}
	}
	return 0, ErrDeckPluginNotPurchased
}

func (s *DeckPluginService) Verify(ctx context.Context, userID uint, pluginID, version, fileMD5 string) (*DeckPluginVerifyResult, error) {
	pluginID = strings.TrimSpace(pluginID)
	version = strings.TrimSpace(version)
	fileMD5 = strings.ToLower(strings.TrimSpace(fileMD5))
	if pluginID == "" || version == "" || fileMD5 == "" {
		return nil, ErrDeckPluginVerifyFail
	}
	productID, err := s.buyerOwnsPluginID(userID, pluginID)
	if err != nil {
		return nil, err
	}
	var row model.ProductDeckPluginRelease
	err = s.db.WithContext(ctx).
		Where("plugin_id = ? AND version = ? AND file_md5 = ?", pluginID, version, fileMD5).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrDeckPluginVerifyFail
	}
	if err != nil {
		return nil, err
	}
	if row.ProductID != productID {
		return nil, ErrDeckPluginNotPurchased
	}
	secret, err := s.settings.GetDeckPluginSecret(ctx)
	if err != nil {
		return nil, err
	}
	if !vtdplugin.Verify(secret, row.PluginID, row.Version, row.FileMD5, row.Signature) {
		return nil, ErrDeckPluginVerifyFail
	}
	return &DeckPluginVerifyResult{
		Official:    true,
		PluginID:    row.PluginID,
		PluginIDMD5: row.PluginIDMD5,
		Version:     row.Version,
		MD5:         row.FileMD5,
		Signature:   row.Signature,
		ProductID:   row.ProductID,
	}, nil
}

func (s *DeckPluginService) BuyerDownload(ctx context.Context, orderCode string, userID uint, version string) ([]byte, string, error) {
	order, err := s.buyerPaidOrder(orderCode, userID)
	if err != nil {
		return nil, "", err
	}
	if err := s.assertOrderPluginLicenseActive(order); err != nil {
		return nil, "", err
	}
	pids, err := s.orderDeckPluginProductIDs(order)
	if err != nil {
		return nil, "", err
	}
	if len(pids) == 0 {
		return nil, "", ErrDeckPluginNoPackage
	}
	q := s.db.WithContext(ctx).Where("product_id IN ?", pids)
	version = strings.TrimSpace(version)
	if version != "" {
		q = q.Where("version = ?", version)
	} else {
		q = q.Where("is_latest = ?", true)
	}
	var row model.ProductDeckPluginRelease
	if err := q.Order("id desc").First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", ErrDeckPluginNoPackage
		}
		return nil, "", err
	}
	_, _, rc, err := s.files.Open(ctx, row.FileID)
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	raw, err := io.ReadAll(rc)
	if err != nil {
		return nil, "", err
	}
	name := row.OriginalFilename
	if name == "" {
		name = row.PluginID + "-" + row.Version + ".vtdplugin"
	} else if !strings.HasSuffix(strings.ToLower(name), ".vtdplugin") {
		name = strings.TrimSuffix(name, filepath.Ext(name)) + ".vtdplugin"
	}
	return raw, name, nil
}

func (s *DeckPluginService) buyerPaidOrder(code string, userID uint) (*model.Order, error) {
	if userID == 0 {
		return nil, ErrOrderForbidden
	}
	var order model.Order
	if err := s.db.Where("code = ?", code).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	if order.BuyerUserID != userID {
		return nil, ErrOrderNotFound
	}
	if !OrderIsPaid(&order) {
		return nil, ErrDeckPluginNotPurchased
	}
	return &order, nil
}

func (s *DeckPluginService) assertOrderPluginLicenseActive(order *model.Order) error {
	if order == nil {
		return ErrDeckPluginNotPurchased
	}
	var items []model.OrderItem
	if err := s.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	now := time.Now()
	for i := range items {
		if model.OrderItemPluginLicenseActive(order, &items[i], now) {
			return nil
		}
	}
	return ErrDeckPluginLicenseExpired
}

func (s *DeckPluginService) orderDeckPluginProductIDs(order *model.Order) ([]uint, error) {
	var items []model.OrderItem
	if err := s.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return nil, err
	}
	skuIDs := make([]uint, 0, len(items))
	for _, it := range items {
		if it.SkuID != 0 {
			skuIDs = append(skuIDs, it.SkuID)
		}
	}
	all := CollectOrderProductIDs(s.db, order.ProductID, skuIDs)
	if len(all) == 0 {
		return nil, nil
	}
	set, err := DeckPluginCategoryIDSet(s.db)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		return nil, nil
	}
	var products []model.Product
	if err := s.db.Select("id", "category_id").Where("id IN ?", all).Find(&products).Error; err != nil {
		return nil, err
	}
	out := make([]uint, 0, len(products))
	for _, p := range products {
		if p.CategoryID != nil {
			if _, ok := set[*p.CategoryID]; ok {
				out = append(out, p.ID)
			}
		}
	}
	return out, nil
}

// OrderHasDeckPluginClientDelivery 订单是否含 Deck 插件分类商品。
func (s *OrderService) OrderHasDeckPluginClientDelivery(order *model.Order) (bool, error) {
	if order == nil {
		return false, nil
	}
	var items []model.OrderItem
	if err := s.db.Where("order_id = ?", order.ID).Find(&items).Error; err != nil {
		return false, err
	}
	skuIDs := make([]uint, 0, len(items))
	for _, it := range items {
		if it.SkuID != 0 {
			skuIDs = append(skuIDs, it.SkuID)
		}
	}
	pids := CollectOrderProductIDs(s.db, order.ProductID, skuIDs)
	return AnyProductInDeckPluginCategory(s.db, pids)
}