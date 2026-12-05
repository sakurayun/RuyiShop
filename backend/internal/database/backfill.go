package database

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

// backfillOrderSpecText 把历史订单中含 "axis#X:option#Y" 占位的 sku_spec_text
// 重新生成为可读文本（颜色：黑色，尺寸：M）。仅一次性扫描，无副作用。
func backfillOrderSpecText(db *gorm.DB) error {
	var items []model.OrderItem
	if err := db.Where("sku_spec_text LIKE ?", "axis#%").Find(&items).Error; err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	updated := 0
	for _, it := range items {
		var opts []model.SkuOption
		if err := db.Where("sku_id = ?", it.SkuID).Find(&opts).Error; err != nil {
			return err
		}
		fresh := service.BuildSpecText(db, opts)
		if fresh == "" || strings.HasPrefix(fresh, "axis#") {
			continue // 仍查不到 axis/option（被删了），保持原占位
		}
		if err := db.Model(&model.OrderItem{}).Where("id = ?", it.ID).
			Update("sku_spec_text", fresh).Error; err != nil {
			return err
		}
		updated++
	}
	if updated > 0 {
		logger.L.Info("backfilled order_items.sku_spec_text", "rows", updated)
	}
	return nil
}

// backfillCartSpecText 同样修购物车快照。
func backfillCartSpecText(db *gorm.DB) error {
	var items []model.CartItem
	if err := db.Where("sku_spec_text LIKE ?", "axis#%").Find(&items).Error; err != nil {
		return err
	}
	if len(items) == 0 {
		return nil
	}
	updated := 0
	for _, it := range items {
		var opts []model.SkuOption
		if err := db.Where("sku_id = ?", it.SkuID).Find(&opts).Error; err != nil {
			return err
		}
		fresh := service.BuildSpecText(db, opts)
		if fresh == "" || strings.HasPrefix(fresh, "axis#") {
			continue
		}
		if err := db.Model(&model.CartItem{}).Where("id = ?", it.ID).
			Update("sku_spec_text", fresh).Error; err != nil {
			return err
		}
		updated++
	}
	if updated > 0 {
		logger.L.Info("backfilled cart_items.sku_spec_text", "rows", updated)
	}
	return nil
}

// backfillProductCategoryFromLegacyColumn 把旧的 products.category 自由文本字段
// 升级为 product_categories 表 + products.category_id 外键。
//   - 用 HasColumn 守门，已无旧列直接退出（幂等）
//   - 每个 distinct 字符串建一条顶级 ProductCategory（Code = slug）
//   - 设置 products.category_id 后 DropColumn 旧 category
func backfillProductCategoryFromLegacyColumn(db *gorm.DB) error {
	if !db.Migrator().HasColumn(&model.Product{}, "category") {
		return nil
	}
	type row struct{ Category string }
	var rows []row
	if err := db.Raw(
		`SELECT DISTINCT category FROM products WHERE category IS NOT NULL AND category <> ''`,
	).Scan(&rows).Error; err != nil {
		return err
	}
	created := 0
	for _, r := range rows {
		name := strings.TrimSpace(r.Category)
		if name == "" {
			continue
		}
		code, err := uniqueCategoryCode(db, slugifyCategory(name))
		if err != nil {
			return err
		}
		cat := model.ProductCategory{
			Name:      name,
			Code:      code,
			IsEnabled: true,
		}
		// Try find by name first to avoid duplicates if backfill ran half-way before.
		var existing model.ProductCategory
		err = db.Where("name = ? AND parent_id IS NULL", name).First(&existing).Error
		if err == nil {
			cat = existing
		} else if err == gorm.ErrRecordNotFound {
			if err := db.Create(&cat).Error; err != nil {
				return fmt.Errorf("create category %q: %w", name, err)
			}
			created++
		} else {
			return err
		}
		if err := db.Exec(
			`UPDATE products SET category_id = ? WHERE category = ?`,
			cat.ID, name,
		).Error; err != nil {
			return err
		}
	}
	if err := db.Migrator().DropColumn(&model.Product{}, "category"); err != nil {
		return fmt.Errorf("drop legacy products.category: %w", err)
	}
	logger.L.Info("migrated legacy product.category to product_categories",
		"created", created, "distinct", len(rows))
	return nil
}

var nonSlugRE = regexp.MustCompile(`[^a-z0-9]+`)

// slugifyCategory 把任意字符串归一为可作 Code 的 slug：
//   - 保留 ASCII 字母数字，其他全部以 - 替换并合并
//   - 中文/全 unicode 名字会得到空 slug，回退为 "cat-{n}"（uniqueCategoryCode 处理）
func slugifyCategory(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = nonSlugRE.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "cat"
	}
	if len(s) > 50 {
		s = s[:50]
	}
	return s
}

// uniqueCategoryCode 在 base 后追加 -2/-3… 直到 product_categories.code 不冲突。
func uniqueCategoryCode(db *gorm.DB, base string) (string, error) {
	candidate := base
	for i := 2; i < 1000; i++ {
		var n int64
		if err := db.Model(&model.ProductCategory{}).
			Where("code = ?", candidate).Count(&n).Error; err != nil {
			return "", err
		}
		if n == 0 {
			return candidate, nil
		}
		candidate = fmt.Sprintf("%s-%d", base, i)
	}
	return "", fmt.Errorf("could not generate unique category code for %q", base)
}
