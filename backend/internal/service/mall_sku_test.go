package service

import (
	"os"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// sku_prices.compare_at_price（可空 numeric）的回归测试：无划线价时必须落库为 SQL NULL，
// 而不是空串 ""。旧代码把 "" 写进 numeric 列会触发 Postgres 22P02
// （invalid input syntax for type numeric: ""），造成补齐/改价接口 500。
//
// 只在 POSTGRES_TEST_DSN 设置时运行（与 currency_test.go 的 newTestDB 一致）。
// 故意不用 SQLite：其类型亲和很宽松，对 numeric 列写空串不会报错，
// 无法复现也就无法守护 22P02 这个 Postgres 专有行为。

func newMallDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	lvl := logger.Silent
	if os.Getenv("GORM_LOG") != "" {
		lvl = logger.Info
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(lvl),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// DropTable 无先后依赖：这些 model 未声明外键约束。
	tables := []any{
		&model.SkuPrice{}, &model.SkuOption{}, &model.Sku{},
		&model.SpecOption{}, &model.SpecAxis{}, &model.Currency{},
	}
	if err := db.Migrator().DropTable(tables...); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// (sku_id, currency_id) 唯一索引由生产迁移 SQL 建，AutoMigrate 不会自动补；
	// ReplacePrices/BulkSetPrices 的 ON CONFLICT 依赖它，测试里手动建一遍。
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uk_sku_price_sku_currency ` +
		`ON sku_prices (sku_id, currency_id)`).Error; err != nil {
		t.Fatalf("idx: %v", err)
	}
	return db
}

// mkSku 建一条最小可用 SKU。
func mkSku(t *testing.T, db *gorm.DB, productID uint, code, comboHash string) model.Sku {
	t.Helper()
	sk := model.Sku{
		ProductID: productID, Code: code, ComboHash: comboHash,
		Status: model.SkuStatusHidden, ExtraMeta: "{}",
	}
	if err := db.Create(&sk).Error; err != nil {
		t.Fatalf("create sku %s: %v", code, err)
	}
	return sk
}

// countCompare 按条件统计 sku_prices 行数。断言 NULL 必须走 SQL 的 IS [NOT] NULL —
// Scanner 会把 NULL 读成空串，Go 侧无法区分 NULL 与 ""。
func countCompare(t *testing.T, db *gorm.DB, whereSQL string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&model.SkuPrice{}).Where(whereSQL, args...).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	return n
}

// 路径一：Rebuild 复制价格模板。模板 SKU 的 compare_at_price 为 NULL（历史/seed 数据），
// 补齐时复制到新 SKU 不能退化成空串。
func TestRebuild_CopiesNullCompareTemplate(t *testing.T) {
	db := newMallDB(t)
	svc := NewMallSku(db)
	cur := mkCurrency(t, db, "CNY", 2)
	const pid = uint(92)

	// 一个必选轴 + 两个启用选项 → 笛卡尔积生成 2 个组合。
	axis := model.SpecAxis{ProductID: pid, Code: "color", Name: "颜色", IsRequired: true, IsEnabled: true}
	if err := db.Create(&axis).Error; err != nil {
		t.Fatalf("axis: %v", err)
	}
	for _, o := range []model.SpecOption{
		{AxisID: axis.ID, Code: "red", Label: "红", IsEnabled: true},
		{AxisID: axis.ID, Code: "blue", Label: "蓝", IsEnabled: true},
	} {
		opt := o
		if err := db.Create(&opt).Error; err != nil {
			t.Fatalf("option %s: %v", opt.Code, err)
		}
	}

	// 模拟历史数据：已存在一个 SKU，带一条启用价、compare_at_price 为 NULL。
	// 用 Omit 直接落 NULL，让 fixture 不依赖被测的 NullableNumeric 逻辑。
	// combo_hash 取一个不会与生成组合碰撞的值，保证两个新组合都会被创建。
	tmpl := mkSku(t, db, pid, "p92-template", "seed-template-hash")
	tmplPrice := model.SkuPrice{SkuID: tmpl.ID, CurrencyID: cur.ID, Price: "10.00", IsEnabled: true}
	if err := db.Omit("CompareAtPrice").Create(&tmplPrice).Error; err != nil {
		t.Fatalf("template price: %v", err)
	}
	if n := countCompare(t, db, "sku_id = ? AND compare_at_price IS NOT NULL", tmpl.ID); n != 0 {
		t.Fatalf("fixture broken: template compare_at_price not NULL (n=%d)", n)
	}

	created, skipped, priced, err := svc.Rebuild(pid)
	if err != nil {
		t.Fatalf("Rebuild error (regression: empty compare → 22P02): %v", err)
	}
	if created != 2 || priced != 2 {
		t.Fatalf("created=%d skipped=%d priced=%d; want created=2 priced=2", created, skipped, priced)
	}

	// 复制出来的价（新 SKU，排除模板自身）必须全部是 NULL，且确实复制了 2 条。
	if n := countCompare(t, db, "sku_id <> ? AND compare_at_price IS NOT NULL", tmpl.ID); n != 0 {
		t.Fatalf("copied prices have non-NULL compare_at_price (n=%d), want NULL", n)
	}
	if n := countCompare(t, db, "sku_id <> ?", tmpl.ID); n != 2 {
		t.Fatalf("copied price rows = %d, want 2", n)
	}
}

// 路径二：ReplacePrices 整批替换，用户不填划线价。
func TestReplacePrices_EmptyCompareStoresNull(t *testing.T) {
	db := newMallDB(t)
	svc := NewMallSku(db)
	mkCurrency(t, db, "CNY", 2)
	const pid = uint(92)
	sku := mkSku(t, db, pid, "p92-sku-1", "h1")

	prices, err := svc.ReplacePrices(pid, sku.ID, ReplacePricesInput{
		Prices: []SkuPriceItem{{CurrencyCode: "CNY", Price: "9.90", CompareAtPrice: ""}},
	})
	if err != nil {
		t.Fatalf("ReplacePrices error (regression: empty compare → 22P02): %v", err)
	}
	if len(prices) != 1 {
		t.Fatalf("returned prices = %d, want 1", len(prices))
	}
	if n := countCompare(t, db, "sku_id = ? AND compare_at_price IS NOT NULL", sku.ID); n != 0 {
		t.Fatalf("compare_at_price stored non-NULL (n=%d), want NULL", n)
	}
}

// 路径三：BulkSetPrices 部分 upsert，用户不填划线价。
// 该方法把单条失败收集进 res.Failed 而非返回 err，所以断言看 Success/Failed。
func TestBulkSetPrices_EmptyCompareStoresNull(t *testing.T) {
	db := newMallDB(t)
	svc := NewMallSku(db)
	mkCurrency(t, db, "CNY", 2)
	const pid = uint(92)
	sku := mkSku(t, db, pid, "p92-sku-1", "h1")

	res, err := svc.BulkSetPrices(pid, []uint{sku.ID}, []SkuPriceItem{
		{CurrencyCode: "CNY", Price: "9.90", CompareAtPrice: ""},
	})
	if err != nil {
		t.Fatalf("BulkSetPrices error: %v", err)
	}
	if len(res.Success) != 1 || len(res.Failed) != 0 {
		t.Fatalf("success=%v failed=%v; want 1 success / 0 failed (regression: 22P02 lands in Failed.Reason)",
			res.Success, res.Failed)
	}
	if n := countCompare(t, db, "sku_id = ? AND compare_at_price IS NOT NULL", sku.ID); n != 0 {
		t.Fatalf("compare_at_price stored non-NULL (n=%d), want NULL", n)
	}
}
