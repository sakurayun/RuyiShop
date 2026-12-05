package database

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// ReservedDeckPluginCategoryCode 是 VtubeDeck 插件商品的预制分类编码。
const ReservedDeckPluginCategoryCode = "deck_plugin"

// ReservedApplicationCategoryCode 是桌面应用程序商品的预制分类编码。
const ReservedApplicationCategoryCode = "application"

// IsReservedCategoryCode 预制分类：不可改 code / 禁用 / 删除。
func IsReservedCategoryCode(code string) bool {
	return code == ReservedDeckPluginCategoryCode ||
		code == ReservedApplicationCategoryCode
}

// ensureDeckPluginCategory 种入顶级分类 code=deck_plugin。已存在则复用，不改名称以免覆盖运营文案。
func ensureDeckPluginCategory(db *gorm.DB) error {
	return ensureReservedCategory(db, ReservedDeckPluginCategoryCode, "Deck 插件", 21)
}

// ensureApplicationCategory 种入顶级分类 code=application。
func ensureApplicationCategory(db *gorm.DB) error {
	return ensureReservedCategory(db, ReservedApplicationCategoryCode, "应用程序", 22)
}

// ensureReservedCategory 分类不存在时建一个顶级分类；已存在则复用，不改名称 / 位置。
func ensureReservedCategory(db *gorm.DB, code, name string, sortOrder int) error {
	var existing model.ProductCategory
	err := db.Where("code = ?", code).First(&existing).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	row := model.ProductCategory{
		Code:      code,
		Name:      name,
		IsEnabled: true,
		SortOrder: sortOrder,
	}
	return db.Create(&row).Error
}
