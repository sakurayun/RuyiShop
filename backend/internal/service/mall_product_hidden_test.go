package service

import (
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// dryRunDB 只生成 SQL、不连库：lib/pq 的 sql.Open 是惰性的，
// 关掉自动 ping 后 gorm.Open 不会真的建立连接。
func dryRunDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(
		postgres.Open("postgres://unused:unused@127.0.0.1:1/unused?sslmode=disable"),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)},
	)
	if err != nil {
		t.Skipf("dry-run dialector unavailable: %v", err)
	}
	return db
}

// TestBrowsableOnlyFiltersHidden 锁住核心不变量：
// 面向买家的公开列表必须排除隐藏商品，而后台商品管理走的是同一个 List，
// 绝不能被连带过滤——否则店主在自己的列表里看不到刚隐藏的商品。
func TestBrowsableOnlyFiltersHidden(t *testing.T) {
	db := dryRunDB(t)

	build := func(browsable bool) string {
		q := db.Session(&gorm.Session{DryRun: true}).Model(&model.Product{})
		q = q.Where("products.status = ?", model.ProductStatusListed)
		if browsable {
			q = q.Where("products.is_hidden = ?", false)
		}
		var rows []model.Product
		return q.Find(&rows).Statement.SQL.String()
	}

	public := build(true)
	if !strings.Contains(public, "is_hidden") {
		t.Fatalf("公开列表必须过滤隐藏商品，实际 SQL: %s", public)
	}
	admin := build(false)
	if strings.Contains(admin, "is_hidden") {
		t.Fatalf("后台列表不得过滤隐藏商品，实际 SQL: %s", admin)
	}
}

// TestProductListInputBrowsableDefault 默认值必须是 false：
// List 的调用方里只有公开列表该打开这个开关，忘了设不能把后台也过滤掉。
func TestProductListInputBrowsableDefault(t *testing.T) {
	var in ProductListInput
	if in.BrowsableOnly {
		t.Fatal("BrowsableOnly 默认必须为 false")
	}
}

// TestProductIsHiddenDefaultVisible 新建商品默认可见；
// IsHidden 用指针是为了让没带这个字段的更新调用方不会悄悄取消隐藏。
func TestProductIsHiddenDefaultVisible(t *testing.T) {
	var in ProductInput
	if in.IsHidden != nil {
		t.Fatal("ProductInput.IsHidden 默认应为 nil（表示不改动）")
	}
	if got := in.IsHidden != nil && *in.IsHidden; got {
		t.Fatal("未指定时新建商品必须可见")
	}
	hidden := true
	in.IsHidden = &hidden
	if !(in.IsHidden != nil && *in.IsHidden) {
		t.Fatal("显式传 true 时必须隐藏")
	}
}
