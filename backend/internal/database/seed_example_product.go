package database

import (
	"errors"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// ensureExampleCategory 确保有一条"示例"顶级分类可挂示例商品；返回其 ID 指针。
// 已存在则复用；建表/迁移失败时返回 nil（不影响示例商品落库）。
func ensureExampleCategory(db *gorm.DB) *uint {
	const code = "example"
	var existing model.ProductCategory
	if err := db.Where("code = ?", code).First(&existing).Error; err == nil {
		return &existing.ID
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	cat := model.ProductCategory{
		Code:      code,
		Name:      "示例",
		IsEnabled: true,
		SortOrder: 0,
	}
	if err := db.Create(&cat).Error; err != nil {
		return nil
	}
	return &cat.ID
}

// 示例商品：仅在 products 表为空时种入，方便新机器一启动就有内容可看。
//
// 1 个 SPU "demo-art-pack"，2 个规格轴（画师等级 / 画幅），4 个 SKU 笛卡尔积，
// 各 SKU 配 CNY 价格 + 1 增项组（加急 fixed） + 2 条 FAQ。
func upsertExampleProduct(db *gorm.DB, merchantID, ownerUserID uint, cnyID uint) error {
	if merchantID == 0 || cnyID == 0 {
		return nil
	}
	var count int64
	if err := db.Model(&model.Product{}).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil // 已有任意商品 → 不再种
	}

	now := time.Now()
	cat := ensureExampleCategory(db)
	prod := model.Product{
		MerchantID:      merchantID,
		Code:            "demo-art-pack",
		Name:            "示例商品 · 画师约稿",
		Subtitle:        "选画师等级与画幅，立即下单",
		CategoryID:      cat,
		Brief:           "用来熟悉 PointShop 商城后台。可随时下架或删除。",
		DetailMD:        "## 商品介绍\n这是一个用于演示的商品。包含 2 个规格轴、4 个 SKU、1 个增项组。\n\n下单流程：选择规格 → 选择增项 → 加入购物车 → 结算（即时扣减积分）。",
		Status:          model.ProductStatusListed,
		SortOrder:       0,
		CreatedByUserID: ownerUserID,
		SpecSnapshot:    "{}",
	}
	if err := db.Create(&prod).Error; err != nil {
		return err
	}

	// 规格轴 + 选项
	axisTier := model.SpecAxis{
		ProductID: prod.ID, Code: "tier", Name: "画师等级",
		SortOrder: 1, IsRequired: true, IsEnabled: true,
	}
	axisSize := model.SpecAxis{
		ProductID: prod.ID, Code: "size", Name: "画幅",
		SortOrder: 2, IsRequired: true, IsEnabled: true,
	}
	if err := db.Create(&axisTier).Error; err != nil {
		return err
	}
	if err := db.Create(&axisSize).Error; err != nil {
		return err
	}

	tierOpts := []model.SpecOption{
		{AxisID: axisTier.ID, Code: "junior", Label: "新人画师", SortOrder: 1, IsEnabled: true},
		{AxisID: axisTier.ID, Code: "senior", Label: "资深画师", SortOrder: 2, IsEnabled: true},
	}
	sizeOpts := []model.SpecOption{
		{AxisID: axisSize.ID, Code: "fhd", Label: "1080p", SortOrder: 1, IsEnabled: true},
		{AxisID: axisSize.ID, Code: "4k", Label: "4K", SortOrder: 2, IsEnabled: true},
	}
	for i := range tierOpts {
		if err := db.Create(&tierOpts[i]).Error; err != nil {
			return err
		}
	}
	for i := range sizeOpts {
		if err := db.Create(&sizeOpts[i]).Error; err != nil {
			return err
		}
	}

	// 笛卡尔积 SKU：4 条
	prices := map[string]string{
		"junior-fhd": "100",
		"junior-4k":  "150",
		"senior-fhd": "300",
		"senior-4k":  "450",
	}
	for _, t := range tierOpts {
		for _, s := range sizeOpts {
			sk := model.Sku{
				ProductID:  prod.ID,
				Code:       "sku-" + t.Code + "-" + s.Code,
				ComboHash:  "demo-" + t.Code + "-" + s.Code, // 仅 seed 用，索引由 idx_sku_product_combo 兜唯一
				Status:     model.SkuStatusActive,
				StockTotal: 100,
				ExtraMeta:  "{}",
			}
			if err := db.Create(&sk).Error; err != nil {
				return err
			}
			tID, sID := t.ID, s.ID
			soTier := model.SkuOption{SkuID: sk.ID, AxisID: axisTier.ID, OptionID: &tID}
			soSize := model.SkuOption{SkuID: sk.ID, AxisID: axisSize.ID, OptionID: &sID}
			if err := db.Create(&soTier).Error; err != nil {
				return err
			}
			if err := db.Create(&soSize).Error; err != nil {
				return err
			}
			price := model.SkuPrice{
				SkuID: sk.ID, CurrencyID: cnyID,
				Price:     prices[t.Code+"-"+s.Code],
				IsEnabled: true,
			}
			// Omit CompareAtPrice：模型字段类型 string 零值是 ""，GORM 默认会把空串
			// 写进 INSERT，但 sku_prices.compare_at_price 是 numeric(18,2) 列，
			// Postgres 拒绝 '' 作为 numeric（SQLSTATE 22P02）。
			// 示例商品没有划线价，让该列保持 NULL。
			if err := db.Omit("CompareAtPrice").Create(&price).Error; err != nil {
				return err
			}
		}
	}

	// 增项组：加急（fixed）
	addon := model.ProductAddon{
		ProductID:   prod.ID,
		Code:        "rush",
		Name:        "加急",
		Description: "在常规交付时长基础上提前完成",
		SelectMode:  model.AddonSelectModeSingle,
		IsRequired:  false,
		SortOrder:   1,
		IsEnabled:   true,
	}
	if err := db.Create(&addon).Error; err != nil {
		return err
	}
	addonOpts := []model.ProductAddonOption{
		{
			AddonID: addon.ID, Code: "rush-3d", Label: "3 天加急",
			PriceDeltaMode: model.AddonDeltaFixed, PriceDeltaAmount: `{"CNY": 30}`,
			ApplicableSkuIDs: "[]", IsEnabled: true, SortOrder: 1,
		},
		{
			AddonID: addon.ID, Code: "rush-1d", Label: "1 天加急",
			PriceDeltaMode: model.AddonDeltaFixed, PriceDeltaAmount: `{"CNY": 80}`,
			ApplicableSkuIDs: "[]", IsEnabled: true, SortOrder: 2,
		},
	}
	for i := range addonOpts {
		// 同 SkuPrice.CompareAtPrice 的处理：PriceDeltaRate 列类型 numeric(8,4)，
		// 仅 rate 模式才用；这两条都是 fixed 模式，零值 "" 会被 GORM 写成空串
		// 触发 Postgres 22P02。Omit 让该列保持 NULL。
		if err := db.Omit("PriceDeltaRate").Create(&addonOpts[i]).Error; err != nil {
			return err
		}
	}

	// 2 条 FAQ
	faqs := []model.ProductQA{
		{
			ProductID:        prod.ID,
			QuestionByUserID: ownerUserID,
			QuestionText:     "下单后多久可以收到？",
			QuestionAt:       now,
			AnswerByUserID:   ownerUserID,
			AnswerText:       "常规 7-10 天；选加急可缩短到 1-3 天。",
			AnswerAt:         &now,
			IsPublic:         true,
			SortOrder:        1,
		},
		{
			ProductID:        prod.ID,
			QuestionByUserID: ownerUserID,
			QuestionText:     "是否提供源文件？",
			QuestionAt:       now,
			AnswerByUserID:   ownerUserID,
			AnswerText:       "默认提供 PNG；需要 PSD 源文件请提交工单。",
			AnswerAt:         &now,
			IsPublic:         true,
			SortOrder:        2,
		},
	}
	for i := range faqs {
		if err := db.Create(&faqs[i]).Error; err != nil {
			return err
		}
	}
	return nil
}

// findCNYID 取 CNY 币种 id；不存在返回 0（调用方应跳过种子）
func findCNYID(db *gorm.DB) uint {
	var c model.Currency
	err := db.Where("code = ?", "CNY").First(&c).Error
	if err != nil || errors.Is(err, gorm.ErrRecordNotFound) {
		return 0
	}
	return c.ID
}
