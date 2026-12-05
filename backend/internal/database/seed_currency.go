package database

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 币种字典种子。第一次启动注入；已存在则按 code 同步 name/symbol/decimal_places，
// is_enabled / sort_order 不覆盖管理员手工调整。
// pointDefaultValidityDays 积分默认 365 天有效期；可在管理端按币种修改。
var pointDefaultValidityDays = 365

var defaultCurrencies = []model.Currency{
	{Code: "CNY", Name: "人民币", Symbol: "¥", DecimalPlaces: 2, IsEnabled: true, SortOrder: 10},
	{Code: "USD", Name: "美元", Symbol: "$", DecimalPlaces: 2, IsEnabled: true, SortOrder: 20},
	{Code: "points", Name: "积分", Symbol: "pt", DecimalPlaces: 0, IsEnabled: true, SortOrder: 90,
		DefaultValidityDays: &pointDefaultValidityDays},
}

func upsertCurrencies(db *gorm.DB) error {
	for i := range defaultCurrencies {
		seed := defaultCurrencies[i]
		var existing model.Currency
		err := db.Where("code = ?", seed.Code).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&seed).Error; err != nil {
				return err
			}
		case err == nil:
			// 仅同步描述性字段，启用状态与排序保留管理员的手动改动
			existing.Name = seed.Name
			existing.Symbol = seed.Symbol
			existing.DecimalPlaces = seed.DecimalPlaces
			// 仅当数据库为空时回填默认有效期，避免覆盖管理员调整
			if existing.DefaultValidityDays == nil && seed.DefaultValidityDays != nil {
				existing.DefaultValidityDays = seed.DefaultValidityDays
			}
			if err := db.Save(&existing).Error; err != nil {
				return err
			}
		default:
			return err
		}
	}
	return nil
}
