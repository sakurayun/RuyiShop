package database

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// migrateFilePublicID 文件服务「不可枚举 token」一次性迁移：
//  1. 切换 files 索引：删旧 storage_key 唯一索引（去重需多行共享 blob）+ 补 (sha256,size) 复合索引。
//  2. 回填所有 files.public_id（32 位 base62 token），回填完成后 SET NOT NULL。
//  3. 把全库所有 `/api/v1/files/{数字 id}` 引用就地改写为 `/api/v1/files/{token}`——
//     覆盖 URL 字符串列、富文本 HTML 内嵌列、jsonb 列；仅匹配数字 id 的值才动，外链/已是 token 的值跳过。
//
// 幂等：marker `file.public_id_migrated_at` 存在即跳过；token 含字母不会再匹配 `\d+`，故各改写天然可重跑。
// 列改写按列容错（表/列不存在记 warning 跳过，不阻断启动）；回填与 NOT NULL 失败则不写 marker，下次启动重试。
const filePublicIDMarkerKey = "file.public_id_migrated_at"

// fileNumericURLRE 仅匹配「数字 id」形式的内部文件 URL；token（32 位 base62 含字母）匹配不上 → 改写幂等。
var fileNumericURLRE = regexp.MustCompile(`/api/v1/files/(\d+)`)

const filePublicIDAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// randFileToken 生成 32 位 base62 token（与 service.newPublicID 同算法，避免跨包耦合）。
func randFileToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = filePublicIDAlphabet[int(b[i])%len(filePublicIDAlphabet)]
	}
	return string(b[:]), nil
}

// filePublicIDMigrated 判定 marker 是否已写。
func filePublicIDMigrated(db *gorm.DB) (bool, error) {
	var count int64
	if err := db.Table("system_settings").Where("key = ?", filePublicIDMarkerKey).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func migrateFilePublicID(db *gorm.DB) error {
	done, err := filePublicIDMigrated(db)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	// 1) 索引切换（幂等 DDL）：删旧 storage_key 唯一索引（GORM 默认名 idx_files_storage_key，
	//    或表约束 uni_files_storage_key），补普通索引 + (sha256,size) 去重查询索引。
	for _, ddl := range []string{
		`DROP INDEX IF EXISTS idx_files_storage_key`,
		`ALTER TABLE files DROP CONSTRAINT IF EXISTS uni_files_storage_key`,
		`CREATE INDEX IF NOT EXISTS idx_files_storage_key ON files (storage_key)`,
		`CREATE INDEX IF NOT EXISTS idx_files_sha_size ON files (sha256, size)`,
	} {
		if err := db.Exec(ddl).Error; err != nil {
			return fmt.Errorf("file public_id 迁移：索引切换失败 [%s]: %w", ddl, err)
		}
	}

	// 2) 回填 public_id（分批，必须成功，否则不写 marker 下次重试）。
	if err := backfillFilePublicIDs(db); err != nil {
		return fmt.Errorf("file public_id 迁移：回填失败: %w", err)
	}
	if err := db.Exec(`ALTER TABLE files ALTER COLUMN public_id SET NOT NULL`).Error; err != nil {
		return fmt.Errorf("file public_id 迁移：SET NOT NULL 失败: %w", err)
	}

	// 3) 全库引用改写（数字 id → token）。按列容错：表/列不存在记 warning 跳过。
	resolve := newFileTokenResolver(db)
	for _, c := range fileURLTextColumns {
		if err := rewriteFileURLColumn(db, c.table, c.col, false, resolve); err != nil {
			logger.L.Warn("file public_id 迁移：列改写失败（跳过）", "table", c.table, "col", c.col, "err", err.Error())
		}
	}
	for _, c := range fileURLJSONBColumns {
		if err := rewriteFileURLColumn(db, c.table, c.col, true, resolve); err != nil {
			logger.L.Warn("file public_id 迁移：jsonb 列改写失败（跳过）", "table", c.table, "col", c.col, "err", err.Error())
		}
	}

	// 4) 写 marker（最后一步：前面崩溃可整体重跑）。
	val := `"` + time.Now().UTC().Format(time.RFC3339) + `"`
	if err := db.Exec(
		`INSERT INTO system_settings (created_at, updated_at, key, value, description, updated_by)
		 VALUES (NOW(), NOW(), ?, ?::jsonb, ?, 0)
		 ON CONFLICT (key) DO NOTHING`,
		filePublicIDMarkerKey, val,
		"文件 public_id token 迁移（回填 + 全库引用改写）完成时间；存在即跳过",
	).Error; err != nil {
		return err
	}
	logger.L.Info("file public_id migrated", "marker", filePublicIDMarkerKey)
	return nil
}

// backfillFilePublicIDs 给 public_id 为空的行逐个赋唯一 token。
func backfillFilePublicIDs(db *gorm.DB) error {
	const batch = 500
	for {
		var rows []model.File
		if err := db.Where("public_id IS NULL OR public_id = ''").
			Order("id asc").Limit(batch).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, r := range rows {
			tok, err := genUniqueFileToken(db)
			if err != nil {
				return err
			}
			if err := db.Model(&model.File{}).Where("id = ?", r.ID).
				Update("public_id", tok).Error; err != nil {
				return err
			}
		}
		if len(rows) < batch {
			return nil
		}
	}
}

// genUniqueFileToken 生成一个 files 表中尚未占用的 token（62^32 空间下几乎首次即得）。
func genUniqueFileToken(db *gorm.DB) (string, error) {
	for i := 0; i < 8; i++ {
		tok, err := randFileToken()
		if err != nil {
			return "", err
		}
		var cnt int64
		if err := db.Model(&model.File{}).Where("public_id = ?", tok).Count(&cnt).Error; err != nil {
			return "", err
		}
		if cnt == 0 {
			return tok, nil
		}
	}
	return "", fmt.Errorf("无法生成唯一文件 public_id")
}

// newFileTokenResolver 返回一个 id→token 解析闭包（带缓存；查不到缓存为空串，保留原数字引用）。
func newFileTokenResolver(db *gorm.DB) func(id uint) string {
	cache := map[uint]string{}
	return func(id uint) string {
		if tok, ok := cache[id]; ok {
			return tok
		}
		var f model.File
		tok := ""
		if err := db.Select("public_id").Where("id = ?", id).First(&f).Error; err == nil {
			tok = f.PublicID
		}
		cache[id] = tok
		return tok
	}
}

// rewriteFileURLColumn 把某文本/jsonb 列内所有 `/api/v1/files/{数字}` 段就地改写为 token，分批、仅变更才 UPDATE。
// jsonb 列按 ::text 读、::jsonb 写；查询/转换均保留行内多个不同 id 与任意 query 后缀。
func rewriteFileURLColumn(db *gorm.DB, table, col string, jsonb bool, resolve func(uint) string) error {
	readExpr := col
	if jsonb {
		readExpr = col + "::text"
	}
	const batch = 500
	var lastID uint
	for {
		type rowKV struct {
			ID  uint
			Val string
		}
		var rows []rowKV
		// WHERE 也用 readExpr：jsonb 列没有 `~` 操作符，必须 ::text 后再正则匹配。
		q := fmt.Sprintf(
			`SELECT id, %s AS val FROM %s WHERE %s ~ '/api/v1/files/[0-9]+' AND id > ? ORDER BY id ASC LIMIT %d`,
			readExpr, table, readExpr, batch,
		)
		if err := db.Raw(q, lastID).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, r := range rows {
			lastID = r.ID
			nv := fileNumericURLRE.ReplaceAllStringFunc(r.Val, func(match string) string {
				sub := fileNumericURLRE.FindStringSubmatch(match)
				if len(sub) != 2 {
					return match
				}
				id64, err := strconv.ParseUint(sub[1], 10, 64)
				if err != nil {
					return match
				}
				tok := resolve(uint(id64))
				if tok == "" {
					return match // 解析不到（孤儿引用）：保留原值
				}
				return "/api/v1/files/" + tok
			})
			if nv == r.Val {
				continue
			}
			var upd string
			if jsonb {
				upd = fmt.Sprintf(`UPDATE %s SET %s = ?::jsonb WHERE id = ?`, table, col)
			} else {
				upd = fmt.Sprintf(`UPDATE %s SET %s = ? WHERE id = ?`, table, col)
			}
			if err := db.Exec(upd, nv, r.ID).Error; err != nil {
				return err
			}
		}
		if len(rows) < batch {
			return nil
		}
	}
}

// fileURLTextColumns 存「文件引用」的文本/varchar 列（URL 字符串列 + 富文本 HTML 列）。
// 改写仅命中 `/api/v1/files/[0-9]+` 的值，外链（http/B站头像等）自动跳过。
var fileURLTextColumns = []struct{ table, col string }{
	// —— URL 字符串列 ——
	{"guard_gift_images", "url"},
	{"showcase_images", "url"},
	{"showcase_groups", "cover_url"},
	{"fanwork_posts", "cover_url"},
	{"fanwork_attachments", "url"},
	{"qa_question_attachments", "url"},
	{"qa_attachments", "url"},
	{"products", "cover_url"},
	{"cart_items", "product_cover"}, // 购物车下单快照的商品封面 URL
	{"product_media", "url"},
	{"product_attachments", "url"},
	{"product_addon_options", "cover_url"},
	{"skus", "cover_url"},
	{"spec_options", "swatch_url"},
	{"product_categories", "icon_url"},
	{"merchants", "logo_url"},
	{"users", "avatar"},
	{"live_organizations", "avatar_url"},
	{"live_organizations", "url"},
	{"live_performers", "avatar_url"},
	{"live_performers", "url"},
	{"live_channels", "url"},
	{"live_streams", "url"},
	{"live_streams", "thumbnail_url"},
	{"oauth_clients", "logo_url"},
	// —— 富文本 HTML 内嵌列（一行可有多个不同 id）——
	{"products", "detail_md"},
	{"announcements", "content"},
	{"notifications", "content"},
	{"notification_templates", "content"},
	{"songs", "note"},
	{"showcase_groups", "summary"},
	{"showcase_images", "caption"},
	{"qa_announcements", "content"},
	{"qa_questions", "content"},
	{"guard_gift_activities", "intro"},
	{"guard_gift_groups", "intro"},
	{"product_qas", "question_text"},
	{"product_qas", "answer_text"},
	{"product_reviews", "content"},
	{"product_reviews", "reply_text"},
	{"fanwork_posts", "content"},
}

// fileURLJSONBColumns 存「文件引用」的 jsonb 列（按文本改写后回写 jsonb）。
var fileURLJSONBColumns = []struct{ table, col string }{
	{"order_form_entries", "response"}, // 用户订单交付表单提交值（file 字段）
	{"system_settings", "value"},       // 外观 appearance：hero image_url / image_urls 等
	{"product_reviews", "media"},       // 评价图片数组（当前 UI 未上传，恒 []；防御性纳入）
}
