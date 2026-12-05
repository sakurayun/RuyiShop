package database

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

const (
	PlatformVtubeDeckProductCode = "platform-vtubedeck"
	PlatformVUPNewsProductCode   = "platform-vupnews"
)

type platformAppProductSpec struct {
	Code     string
	Name     string
	Brief    string
	ClientID string
	SKUCode  string
}

func platformAppProductSpecs() []platformAppProductSpec {
	var out []platformAppProductSpec
	for _, c := range seededPublicOAuthClients {
		spec := platformAppProductSpec{
			ClientID: c.ClientID,
			Name:     c.Name,
			Brief:    c.Description,
		}
		switch c.ClientID {
		case VtubeDeckOAuthClientID:
			spec.Code = PlatformVtubeDeckProductCode
		case VUPNewsOAuthClientID:
			spec.Code = PlatformVUPNewsProductCode
		default:
			continue
		}
		spec.SKUCode = "sku-" + spec.Code + "-cny0"
		out = append(out, spec)
	}
	return out
}

// ensurePlatformAppProducts 在已有商家时 upsert 平台应用程序商品并绑定公共 OAuth 客户端。
// 无商家则跳过，待 BootstrapFirstUser 后再跑。
func ensurePlatformAppProducts(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	merchant, ok := defaultOrAnyMerchant(db)
	if !ok {
		return nil
	}
	var cat model.ProductCategory
	if err := db.Where("code = ?", ReservedApplicationCategoryCode).First(&cat).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	cnyID := findCNYID(db)
	createdBy := merchantOwnerUserID(db, merchant.ID)
	for _, spec := range platformAppProductSpecs() {
		if err := upsertPlatformAppProduct(db, merchant, cat.ID, createdBy, cnyID, spec); err != nil {
			return fmt.Errorf("upsert %s: %w", spec.Code, err)
		}
	}
	return backfillRegisteredAppLicenses(db)
}

func defaultOrAnyMerchant(db *gorm.DB) (model.Merchant, bool) {
	var m model.Merchant
	if err := db.Where("code = ?", DefaultMerchantCode).First(&m).Error; err == nil {
		return m, true
	}
	if err := db.Where("is_enabled = ?", true).Order("id ASC").First(&m).Error; err == nil {
		return m, true
	}
	return m, false
}

func merchantOwnerUserID(db *gorm.DB, merchantID uint) uint {
	var row model.MerchantMember
	if err := db.Where("merchant_id = ? AND role = ?", merchantID, model.MerchantRoleOwner).
		Order("id ASC").First(&row).Error; err == nil {
		return row.UserID
	}
	return 0
}

func upsertPlatformAppProduct(db *gorm.DB, merchant model.Merchant, catID, createdBy, cnyID uint, spec platformAppProductSpec) error {
	var prod model.Product
	err := db.Where("merchant_id = ? AND code = ?", merchant.ID, spec.Code).First(&prod).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		prod = model.Product{
			MerchantID:           merchant.ID,
			Code:                 spec.Code,
			Name:                 spec.Name,
			Brief:                spec.Brief,
			CategoryID:           &catID,
			ProductType:          model.ProductTypeVirtual,
			Status:               model.ProductStatusListed,
			SpecSnapshot:         "{}",
			CreatedByUserID:      createdBy,
			OAuthMaxDevices:      2,
			GrantToAllRegistered: true,
		}
		if err := db.Create(&prod).Error; err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if err := db.Model(&prod).Updates(map[string]any{
			"name":                    spec.Name,
			"brief":                   spec.Brief,
			"category_id":             catID,
			"product_type":            model.ProductTypeVirtual,
			"status":                  model.ProductStatusListed,
			"oauth_max_devices":       2,
			"grant_to_all_registered": true,
		}).Error; err != nil {
			return err
		}
	}

	if err := bindOAuthClientToProduct(db, spec.ClientID, prod.ID); err != nil {
		return err
	}
	if cnyID == 0 {
		return nil
	}
	return ensureZeroCNYSKU(db, prod.ID, spec.SKUCode, cnyID)
}

func bindOAuthClientToProduct(db *gorm.DB, clientID string, productID uint) error {
	var client model.OAuthClient
	if err := db.Where("client_id = ?", clientID).First(&client).Error; err != nil {
		return err
	}
	if client.ProductID != nil && *client.ProductID == productID {
		return nil
	}
	if err := db.Model(&model.OAuthClient{}).
		Where("product_id = ? AND client_id <> ?", productID, clientID).
		Update("product_id", nil).Error; err != nil {
		return err
	}
	return db.Model(&client).Update("product_id", productID).Error
}

func ensureZeroCNYSKU(db *gorm.DB, productID uint, skuCode string, cnyID uint) error {
	var sku model.Sku
	err := db.Where("code = ?", skuCode).First(&sku).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		sku = model.Sku{
			ProductID:  productID,
			Code:       skuCode,
			ComboHash:  "platform-app-empty",
			Status:     model.SkuStatusActive,
			StockTotal: 1_000_000,
			ExtraMeta:  "{}",
		}
		if err := db.Create(&sku).Error; err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if err := db.Model(&sku).Updates(map[string]any{
			"product_id":  productID,
			"status":      model.SkuStatusActive,
			"stock_total": gorm.Expr("GREATEST(stock_total, ?)", 1_000_000),
		}).Error; err != nil {
			return err
		}
	}
	var price model.SkuPrice
	err = db.Where("sku_id = ? AND currency_id = ?", sku.ID, cnyID).First(&price).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		price = model.SkuPrice{
			SkuID:      sku.ID,
			CurrencyID: cnyID,
			Price:      "0",
			IsEnabled:  true,
		}
		return db.Create(&price).Error
	case err != nil:
		return err
	default:
		return db.Model(&price).Updates(map[string]any{
			"price":      "0",
			"is_enabled": true,
		}).Error
	}
}

// grantRegisteredAppLicenses 给单个用户补发所有「默认发放」应用程序的 order_id=0 许可证。
// 与 service.GrantRegisteredAppLicenses 行为对齐。
func grantRegisteredAppLicenses(db *gorm.DB, userID uint) error {
	if db == nil || userID == 0 {
		return nil
	}
	var products []model.Product
	err := db.Raw(`
WITH RECURSIVE tree AS (
  SELECT id FROM product_categories WHERE code = ?
  UNION ALL
  SELECT c.id FROM product_categories c JOIN tree t ON c.parent_id = t.id
)
SELECT p.* FROM products p
WHERE p.grant_to_all_registered = TRUE
  AND p.category_id IN (SELECT id FROM tree)
`, ReservedApplicationCategoryCode).Scan(&products).Error
	if err != nil {
		return err
	}
	for i := range products {
		if err := insertAutoAppLicense(db, userID, products[i].ID); err != nil {
			return err
		}
	}
	return nil
}

func insertAutoAppLicense(db *gorm.DB, userID, productID uint) error {
	var n int64
	if err := db.Model(&model.ProductAppLicense{}).
		Where("user_id = ? AND product_id = ? AND order_id = ? AND revoked_at IS NULL",
			userID, productID, 0).
		Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	token, err := newSeedAppLicenseToken()
	if err != nil {
		return err
	}
	row := model.ProductAppLicense{
		ProductID: productID,
		UserID:    userID,
		OrderID:   0,
		Token:     token,
	}
	if err := db.Create(&row).Error; err != nil {
		if isSeedUniqueViolation(err) {
			return nil
		}
		return err
	}
	return nil
}

func backfillRegisteredAppLicenses(db *gorm.DB) error {
	var userIDs []uint
	if err := db.Model(&model.User{}).Pluck("id", &userIDs).Error; err != nil {
		return err
	}
	for _, uid := range userIDs {
		if err := grantRegisteredAppLicenses(db, uid); err != nil {
			return err
		}
	}
	return nil
}

func newSeedAppLicenseToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return model.AppLicenseTokenPrefix + hex.EncodeToString(raw[:]), nil
}

func isSeedUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "duplicate key value") ||
		strings.Contains(msg, "UNIQUE constraint failed") ||
		strings.Contains(msg, "23505")
}
