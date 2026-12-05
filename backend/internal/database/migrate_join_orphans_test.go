package database

import (
	"os"
	"testing"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestJoinOrphanSpecsCoverUserRoles(t *testing.T) {
	var sawUser, sawRole bool
	for _, s := range joinOrphanSpecs() {
		if s.table == "user_roles" && s.column == "user_id" && s.refTable == "users" {
			sawUser = true
		}
		if s.table == "user_roles" && s.column == "role_id" && s.refTable == "roles" {
			sawRole = true
		}
	}
	if !sawUser || !sawRole {
		t.Fatalf("user_roles specs missing: user=%v role=%v", sawUser, sawRole)
	}
}

func TestJoinOrphanSpecsCoverOrderForms(t *testing.T) {
	var sawSub, sawEntry bool
	for _, s := range joinOrphanSpecs() {
		if s.table == "order_form_submissions" && s.column == "order_id" && s.refTable == "orders" {
			sawSub = true
		}
		if s.table == "order_form_entries" && s.column == "order_id" && s.refTable == "orders" {
			sawEntry = true
		}
	}
	if !sawSub || !sawEntry {
		t.Fatalf("order form specs missing: sub=%v entry=%v", sawSub, sawEntry)
	}
}

func TestPruneJoinOrphansRemovesDanglingUserRole(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := pruneJoinOrphans(db); err != nil {
		t.Fatalf("pre-prune: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Role{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var role model.Role
	if err := db.Where("code = ?", model.RoleSuperAdmin).First(&role).Error; err != nil {
		role = model.Role{Code: "prune_orphan_role", Name: "prune", Sensitive: false}
		if err := db.Create(&role).Error; err != nil {
			t.Fatalf("create role: %v", err)
		}
		t.Cleanup(func() {
			_ = db.Exec("DELETE FROM roles WHERE id = ?", role.ID).Error
		})
	}

	const ghostUserID uint = 999000001
	t.Cleanup(func() {
		_ = db.Exec("DELETE FROM user_roles WHERE user_id = ?", ghostUserID).Error
		_ = db.Exec(`ALTER TABLE user_roles DROP CONSTRAINT IF EXISTS fk_user_roles_user`).Error
		_ = db.Exec(`ALTER TABLE user_roles ADD CONSTRAINT fk_user_roles_user FOREIGN KEY (user_id) REFERENCES users(id)`).Error
	})

	if err := db.Exec(`ALTER TABLE user_roles DROP CONSTRAINT IF EXISTS fk_user_roles_user`).Error; err != nil {
		t.Fatalf("drop fk: %v", err)
	}
	if err := db.Exec(
		"INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)",
		ghostUserID, role.ID,
	).Error; err != nil {
		t.Fatalf("insert orphan: %v", err)
	}

	if err := pruneJoinOrphans(db); err != nil {
		t.Fatalf("prune: %v", err)
	}

	var n int64
	if err := db.Table("user_roles").Where("user_id = ?", ghostUserID).Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("orphan user_roles still present: %d", n)
	}
}
