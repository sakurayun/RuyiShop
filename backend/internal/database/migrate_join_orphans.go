package database

import (
	"fmt"

	"github.com/pointshop/backend/internal/logger"
	"gorm.io/gorm"
)

// joinOrphanSpec 描述一张 GORM many2many 中间表对父表的引用。
// AutoMigrate 会给这些列加 FK；父行已删时必须先清孤儿，否则 PostgreSQL 报 23503，
// 启动死在 ALTER TABLE ... ADD CONSTRAINT。
type joinOrphanSpec struct {
	table    string
	column   string
	refTable string
	refCol   string
}

func joinOrphanSpecs() []joinOrphanSpec {
	return []joinOrphanSpec{
		{"user_roles", "user_id", "users", "id"},
		{"user_roles", "role_id", "roles", "id"},
		{"user_group_users", "user_id", "users", "id"},
		{"user_group_users", "user_group_id", "user_groups", "id"},
		{"user_group_roles", "role_id", "roles", "id"},
		{"user_group_roles", "user_group_id", "user_groups", "id"},
		{"role_permissions", "role_id", "roles", "id"},
		{"role_permissions", "permission_id", "permissions", "id"},
		{"role_menus", "role_id", "roles", "id"},
		{"role_menus", "menu_id", "menus", "id"},
		{"announcement_target_users", "user_id", "users", "id"},
		{"announcement_target_users", "announcement_id", "announcements", "id"},
		{"announcement_target_roles", "role_id", "roles", "id"},
		{"announcement_target_roles", "announcement_id", "announcements", "id"},
		{"announcement_target_groups", "user_group_id", "user_groups", "id"},
		{"announcement_target_groups", "announcement_id", "announcements", "id"},
		{"order_form_submissions", "order_id", "orders", "id"},
		{"order_form_entries", "order_id", "orders", "id"},
	}
}

func postgresTableExists(db *gorm.DB, name string) (bool, error) {
	var exists bool
	err := db.Raw(`SELECT to_regclass(?) IS NOT NULL`, "public."+name).Scan(&exists).Error
	return exists, err
}

// pruneJoinOrphans 删除中间表 / 子表里指向已不存在父行的记录。
// 表不存在时跳过（全新库尚未 AutoMigrate）。标识符来自静态清单，不拼接外部输入。
func pruneJoinOrphans(db *gorm.DB) error {
	for _, spec := range joinOrphanSpecs() {
		okTable, err := postgresTableExists(db, spec.table)
		if err != nil {
			return err
		}
		okRef, err := postgresTableExists(db, spec.refTable)
		if err != nil {
			return err
		}
		if !okTable || !okRef {
			continue
		}
		q := fmt.Sprintf(
			`DELETE FROM %s t WHERE t.%s IS NOT NULL AND NOT EXISTS (SELECT 1 FROM %s r WHERE r.%s = t.%s)`,
			spec.table, spec.column, spec.refTable, spec.refCol, spec.column,
		)
		res := db.Exec(q)
		if res.Error != nil {
			return fmt.Errorf("prune %s.%s: %w", spec.table, spec.column, res.Error)
		}
		if res.RowsAffected > 0 && logger.L != nil {
			logger.L.Info("pruned join orphans",
				"table", spec.table, "column", spec.column, "rows", res.RowsAffected)
		}
	}
	return nil
}
