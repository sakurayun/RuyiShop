package database

import (
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// backfillOAuthSessions 为引入「登录会话」之前签发、仍然有效的令牌各补一个会话，
// 让设备数统计与设备列表覆盖存量登录。已失效的旧令牌无法还原刷新链，不补历史。
//
// 幂等：只处理 session_id = 0 的有效令牌，处理完即不再命中。
func backfillOAuthSessions(db *gorm.DB) error {
	var toks []model.OAuthToken
	if err := db.Where("session_id = 0 AND revoked = false AND refresh_expires_at > ?", time.Now()).
		Order("id ASC").Find(&toks).Error; err != nil {
		return err
	}
	for _, t := range toks {
		err := db.Transaction(func(tx *gorm.DB) error {
			sess := model.OAuthSession{
				GrantID:    t.GrantID,
				ClientID:   t.ClientID,
				UserID:     t.UserID,
				FirstIP:    t.IP,
				UserAgent:  t.UserAgent,
				IP:         t.IP,
				LastUsedAt: t.LastUsedAt,
				ExpiresAt:  t.RefreshExpiresAt,
			}
			sess.CreatedAt = t.CreatedAt
			if err := tx.Create(&sess).Error; err != nil {
				return err
			}
			return tx.Model(&model.OAuthToken{}).Where("id = ?", t.ID).Update("session_id", sess.ID).Error
		})
		if err != nil {
			return fmt.Errorf("backfill oauth session for token %d: %w", t.ID, err)
		}
	}
	return nil
}
