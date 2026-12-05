package database

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/secretbox"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RotatePlaceholderJWTSecret 启动入口（NV-03 追加）：config.LoadForStartup 给出轮换计划时，在 database.Init 之后调用。
// 换掉公开占位的 jwt.secret，并把后台加密保存的设置迁移到新密钥；步骤与崩溃恢复见 config/rotate.go。
// 成功后 cfg.JWT.Secret 已是新密钥；返回错误时必须拒绝启动。
func RotatePlaceholderJWTSecret(ctx context.Context, db *gorm.DB, r *config.SecretRotation) error {
	logger.L.Warn("[SECURITY] jwt.secret 是公开的占位值，开始自动换成随机密钥", "config", r.File)
	// 同一份配置同时启动两个进程（例如服务已在跑、又手动运行了一次）时，没有这把锁两边会各生成一个新密钥：
	// 后提交的一方解不开前一方迁移过的字段，配置文件最后又可能写成另一把，加密设置就丢了。
	// 拿到锁的一方完成轮换；另一方拿到锁后发现配置文件已经变了（Rotate 会检查），拒绝启动，重启即可。
	unlock, err := lockJWTRotation(ctx, db)
	if err != nil {
		return fmt.Errorf("获取 jwt.secret 轮换锁失败，未做任何改动，拒绝启动：%w", err)
	}
	defer unlock()
	var stats ResealStats
	res, err := r.Rotate(func(oldKey, newKey []byte) error {
		var err error
		stats, err = ResealSettingSecrets(ctx, db, oldKey, newKey)
		return err
	})
	if err != nil {
		return err
	}
	logger.L.Warn("[SECURITY] jwt.secret 已换成随机密钥并写回配置文件",
		"config", r.File, "backup", res.BackupPath, "resumed", res.Resumed,
		"settings_rows", stats.Rows, "resealed", stats.Resealed, "already_rotated", stats.AlreadyRotated, "skipped", stats.Skipped)
	logger.L.Warn("[SECURITY] 所有登录会话已失效，用户需要重新登录")
	if stats.Skipped > 0 {
		logger.L.Warn("[SECURITY] 部分加密设置无法用旧密钥解开，保持原样，需要在后台重新填写（见上面按设置项列出的告警）", "fields", stats.Skipped)
	}
	return nil
}

// jwtRotationLockKey 占位 jwt.secret 轮换用的 PostgreSQL 会话级 advisory 锁（"PSJWTROT"）。
const jwtRotationLockKey int64 = 0x50534a5754524f54

// jwtRotationLockWait 等另一个进程完成轮换的上限；正常轮换远用不了这么久。
const jwtRotationLockWait = 2 * time.Minute

// lockJWTRotation 在一条专用连接上拿 advisory 锁（进程退出 / 连接断开时数据库自动释放）。
func lockJWTRotation(ctx context.Context, db *gorm.DB) (func(), error) {
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(jwtRotationLockWait)
	for waited := false; ; waited = true {
		var ok bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", jwtRotationLockKey).Scan(&ok); err != nil {
			_ = conn.Close()
			return nil, err
		}
		if ok {
			break
		}
		if !waited {
			logger.L.Warn("[SECURITY] 另一个进程正在轮换 jwt.secret，等待它完成")
		}
		if time.Now().After(deadline) {
			_ = conn.Close()
			return nil, fmt.Errorf("等了 %s，另一个进程仍在轮换 jwt.secret", jwtRotationLockWait)
		}
		select {
		case <-ctx.Done():
			_ = conn.Close()
			return nil, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return func() {
		_, _ = conn.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", jwtRotationLockKey)
		_ = conn.Close()
	}, nil
}

// ResealStats 重新加密的统计（不含任何值）。
type ResealStats struct {
	Rows           int // 改写了的设置行
	Resealed       int // 从旧 key 换成新 key 的字段
	AlreadyRotated int // 已经是新 key（上次轮换中断后重试）的字段
	Skipped        int // 新旧 key 都解不开、原样保留的字段
}

// ResealSettingSecrets 在一个事务里把 system_settings 中所有 secretbox 封装（"enc:v1:"）的字段从 oldKey 换成 newKey。
//
// 不按设置项逐个列字段，而是遍历每行 JSON 里所有以 enc:v1: 开头的字符串：现有的 auth.sms（短信 / 人机验证
// AccessKey Secret）、storage.config（S3 Secret、CloudFront 私钥），以及以后按同一约定（AAD = 设置项 key）新增的
// 加密字段都会被覆盖。每个字段先用 oldKey 解，成功就用 newKey 重新封装；解不开再用 newKey 试，能解开说明上次轮换
// 已迁移过，保持不变；都解不开的保持原样，并按设置项 key 记一条 WARN（只记 key 和字段数，不记值）。
func ResealSettingSecrets(ctx context.Context, db *gorm.DB, oldKey, newKey []byte) (ResealStats, error) {
	var stats ResealStats
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		stats = ResealStats{}
		var rows []model.SystemSetting
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("value::text LIKE ?", "%"+secretbox.Prefix+"%").Order("id").Find(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			out, rs, err := resealSettingValue(row.Key, row.Value, oldKey, newKey)
			if err != nil {
				return fmt.Errorf("设置 %s: %w", row.Key, err)
			}
			stats.Resealed += rs.Resealed
			stats.AlreadyRotated += rs.AlreadyRotated
			stats.Skipped += rs.Skipped
			if rs.Skipped > 0 {
				logger.L.Warn("[SECURITY] 加密设置无法用旧密钥解开，保持原样（需要在后台重新填写）", "key", row.Key, "fields", rs.Skipped)
			}
			if rs.Resealed == 0 {
				continue
			}
			if err := tx.Model(&model.SystemSetting{}).Where("id = ?", row.ID).Update("value", out).Error; err != nil {
				return fmt.Errorf("设置 %s: %w", row.Key, err)
			}
			stats.Rows++
		}
		return nil
	})
	return stats, err
}

// resealSettingValue 处理一行设置的 JSON。数字按原文保留（UseNumber），不经 float64。
func resealSettingValue(aad, value string, oldKey, newKey []byte) (string, ResealStats, error) {
	var stats ResealStats
	dec := json.NewDecoder(strings.NewReader(value))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return "", stats, fmt.Errorf("解析 JSON: %w", err)
	}
	var walk func(v any) (any, error)
	walk = func(v any) (any, error) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				nv, err := walk(e)
				if err != nil {
					return nil, err
				}
				x[k] = nv
			}
		case []any:
			for i, e := range x {
				nv, err := walk(e)
				if err != nil {
					return nil, err
				}
				x[i] = nv
			}
		case string:
			if !secretbox.IsSealed(x) {
				return x, nil
			}
			plain, err := secretbox.Open(oldKey, x, aad)
			if err != nil {
				if _, nerr := secretbox.Open(newKey, x, aad); nerr == nil {
					stats.AlreadyRotated++
				} else {
					stats.Skipped++
				}
				return x, nil
			}
			sealed, err := secretbox.Seal(newKey, plain, aad)
			if err != nil {
				return nil, err
			}
			stats.Resealed++
			return sealed, nil
		}
		return v, nil
	}
	doc, err := walk(doc)
	if err != nil {
		return "", stats, err
	}
	if stats.Resealed == 0 {
		return value, stats, nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		return "", stats, err
	}
	return strings.TrimSuffix(buf.String(), "\n"), stats, nil
}
