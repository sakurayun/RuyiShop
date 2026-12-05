package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 使用独立 schema，测试不会读取或修改已有用户和余额。
func userListTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset")
	}
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("user_list_test_%d", time.Now().UnixNano())
	if err := root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	db, err := gorm.Open(postgres.Open(dsn+" search_path="+schema), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn, _ := db.DB()
		conn.Close()
		root.Exec("DROP SCHEMA " + schema + " CASCADE")
		conn, _ = root.DB()
		conn.Close()
	})
	protection, err := model.NewPhoneProtection(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Use(protection); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Currency{}, &model.CurrencyBalance{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE orders (buyer_user_id bigint, placed_at timestamptz)").Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestUserListSearchAndBalances(t *testing.T) {
	db := userListTestDB(t)
	svc := NewUser(db)
	phone := "13800138000"
	u := model.User{Username: "ShopAlice", Nickname: "小猫", Email: "alice@test.invalid", Phone: &phone, PasswordHash: "not-public"}
	v := model.User{Username: "bob", Nickname: "小狗", Email: "bob@test.invalid", PasswordHash: "x"}
	create := func(value any) {
		t.Helper()
		if err := db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&u)
	create(&v)
	if err := db.Model(&v).Update("status", 0).Error; err != nil {
		t.Fatal(err)
	}
	role := model.Role{Code: model.RoleSuperAdmin, Name: "超级管理员"}
	create(&role)
	if err := db.Model(&u).Association("Roles").Append(&role); err != nil {
		t.Fatal(err)
	}
	for _, keyword := range []string{"shopALICE", " 小猫 ", "13800138000", "+86 138-0013-8000", "ALICE@test"} {
		rows, total, err := svc.List(1, 1, keyword)
		if err != nil || total != 1 || len(rows) != 1 || rows[0].ID != u.ID {
			t.Fatalf("search %q: rows=%+v total=%d err=%v", keyword, rows, total, err)
		}
	}
	if _, total, err := svc.List(1, 10, "13800138"); err != nil || total != 0 {
		t.Fatal("加密手机号不应支持片段检索")
	}
	rows, total, err := svc.List(1, 1, "", 0)
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ID != v.ID {
		t.Fatalf("status filter: %v %d %v", rows, total, err)
	}
	rows, total, err = svc.List(2, 1, "")
	if err != nil || total != 2 || len(rows) != 1 || rows[0].ID != u.ID {
		t.Fatalf("pagination: %v %d %v", rows, total, err)
	}
	points := model.Currency{Code: "points", Name: "积分", SortOrder: 1}
	cny := model.Currency{Code: "CNY", Name: "人民币", SortOrder: 2}
	usd := model.Currency{Code: "USD", Name: "美元", SortOrder: 3}
	off := model.Currency{Code: "OFF", Name: "停用"}
	create(&points)
	create(&cny)
	create(&usd)
	create(&off)
	db.Model(&off).Update("is_enabled", false)
	create(&model.CurrencyBalance{UserID: u.ID, CurrencyID: points.ID, Balance: "45", Frozen: "0"})
	create(&model.CurrencyBalance{UserID: u.ID, CurrencyID: cny.ID, Balance: "12345678901234.56", Frozen: "1.25"})
	create(&model.CurrencyBalance{UserID: u.ID, CurrencyID: off.ID, Balance: "999", Frozen: "0"})
	if err := db.Exec("INSERT INTO orders VALUES (?, ?), (?, ?)", u.ID, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), u.ID, time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)).Error; err != nil {
		t.Fatal(err)
	}
	enriched, total, err := svc.ListEnriched(context.Background(), u.ID, 1, 1, "小猫")
	if err != nil || total != 1 || len(enriched) != 1 {
		t.Fatalf("enrich: %v %d %v", enriched, total, err)
	}
	a := enriched[0]
	if len(a.Balances) != 3 || a.Balances[1].Balance != "12345678901234.56" || a.Balances[1].Frozen != "1.25" || a.Balances[2].Balance != "0" || a.Balances[2].Frozen != "0" || a.PointsBalance != "45.00" {
		t.Fatalf("balances: %+v", a)
	}
	if a.LastOrderAt == nil || !strings.Contains(*a.LastOrderAt, "2026-10-02") {
		t.Fatalf("last order: %+v", a.LastOrderAt)
	}
	encoded, err := json.Marshal(enriched)
	if err != nil || strings.Contains(string(encoded), "not-public") || strings.Contains(string(encoded), "password_hash") {
		t.Fatalf("private fields: %s %v", encoded, err)
	}
	empty, total, err := svc.ListEnriched(context.Background(), u.ID, 1, 20, "unknown")
	if err != nil || total != 0 || len(empty) != 0 {
		t.Fatalf("empty: %v %d %v", empty, total, err)
	}
	if err := db.Exec("DROP TABLE currency_balances").Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ListEnriched(context.Background(), u.ID, 1, 20, ""); err == nil {
		t.Fatal("balance query failure must not report zero balances")
	}
}
