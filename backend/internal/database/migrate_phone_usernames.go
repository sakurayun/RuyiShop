package database

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// migratePhoneUsernames 把泄漏了手机号的用户名就地改写成与号码无关的随机名。
//
// 起因：findOrCreateByPhone 历史上直接把手机号写进 users.username（撞名时 "m"+手机号）。
// username 会出现在后台用户选择器、用户组、购物车等处，而且昵称为空时前端普遍
// 回退显示用户名（nickname || username），等于把号码公开出去。
//
// 命中条件（两类历史数据都要覆盖）：
//   - username 是 11 位大陆手机号形状 —— 即便该行的 phone 列后来被解绑置空了；
//   - username 等于本行 phone 列的 "m"+号码 —— 12 位，不匹配上面的形状。
//
// 昵称同样处理：昵称是手机号形状的一律清空，让用户下次登录被引导自己设置
// （空昵称是 model.User.ProfileIncomplete 的判据之一）。
//
// 幂等：在 system_settings 写 marker，存在即跳过。改写逐行进行并对唯一索引冲突重试，
// 避免一次性 UPDATE 撞上 username 唯一索引导致整个迁移失败。
const phoneUsernameMarkerKey = "user.phone_username_scrubbed_at"

func migratePhoneUsernames(db *gorm.DB) error {
	var marked int64
	if err := db.Table("system_settings").
		Where("key = ?", phoneUsernameMarkerKey).
		Count(&marked).Error; err != nil {
		return err
	}
	if marked > 0 {
		return nil
	}

	type row struct {
		ID       uint
		Username string
		Phone    *string
		Nickname string
	}
	var rows []row
	// 先粗筛到「纯数字开头的短用户名 或 m 开头」，再用 Go 精确判定，
	// 避免把判定规则复制成一份 SQL 又和 Go 那份慢慢漂移。
	if err := db.Table("users").
		Select("id", "username", "phone", "nickname").
		Where("username ~ '^m?1[3-9][0-9]{9}$' OR nickname ~ '^1[3-9][0-9]{9}$'").
		Scan(&rows).Error; err != nil {
		return err
	}

	scrubbedName, scrubbedNick := 0, 0
	for _, r := range rows {
		u := model.User{Username: r.Username, Phone: r.Phone}
		updates := map[string]any{}
		if u.UsernameIsPhonePlaceholder() {
			name, err := freshAnonymousUsername(db)
			if err != nil {
				return err
			}
			updates["username"] = name
		}
		if model.LooksLikePhone(r.Nickname) {
			updates["nickname"] = ""
		}
		if len(updates) == 0 {
			continue
		}
		if err := db.Table("users").Where("id = ?", r.ID).Updates(updates).Error; err != nil {
			return err
		}
		if _, ok := updates["username"]; ok {
			scrubbedName++
		}
		if _, ok := updates["nickname"]; ok {
			scrubbedNick++
		}
	}

	val := `"` + time.Now().UTC().Format(time.RFC3339) + `"`
	if err := db.Exec(
		`INSERT INTO system_settings (created_at, updated_at, key, value, description, updated_by)
		 VALUES (NOW(), NOW(), ?, ?::jsonb, ?, 0)
		 ON CONFLICT (key) DO NOTHING`,
		phoneUsernameMarkerKey, val,
		"手机号泄漏型用户名/昵称清洗完成时间；存在即跳过",
	).Error; err != nil {
		return err
	}
	if scrubbedName > 0 || scrubbedNick > 0 {
		logger.L.Info("scrubbed phone-derived identities",
			"usernames", scrubbedName, "nicknames", scrubbedNick, "marker", phoneUsernameMarkerKey)
	}
	return nil
}

// freshAnonymousUsername 生成一个未被占用的随机用户名。与 AuthService.newAnonymousUsername
// 同构，但迁移期不能依赖 service 层（database 包在其之下）。
func freshAnonymousUsername(db *gorm.DB) (string, error) {
	for i := 0; i < 16; i++ {
		b := make([]byte, 5)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		name := "u_" + hex.EncodeToString(b)
		var n int64
		if err := db.Table("users").Where("username = ?", name).Count(&n).Error; err != nil {
			return "", err
		}
		if n == 0 {
			return name, nil
		}
	}
	return "", errors.New("生成随机用户名失败：连续撞名")
}
