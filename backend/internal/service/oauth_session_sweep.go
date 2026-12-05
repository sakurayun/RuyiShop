package service

import (
	"context"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 没有上报 device_id 的客户端（旧版本）每次重新登录都会开一个新会话；如果登录信息没能带回旧的
// refresh token（换了构建 / 本地存储读取失败），旧会话就没人吊销，一直挂到 refresh 过期，
// 一台电脑会显示成很多台设备。
//
// 判定为「已被取代」的旧会话：
//   - 没有 device_id（带 device_id 的由同设备重新登录直接接替，不走这里）；
//   - 之后同一用户在同一应用上又有了新登录，而它在那次新登录之后再没被使用过；
//   - 已经闲置超过 access token 有效期——此刻不在使用中，继续用只能靠刷新。
// 这类会话结束为 replaced，释放设备名额。

// sweepSupersededSessions 结束被新登录取代的无 device_id 旧会话。clientID 为空时处理全部应用。
func (s *OAuthService) sweepSupersededSessions(db *gorm.DB, clientID string, userID uint) (int64, error) {
	now := time.Now()
	idleBefore := now.Add(-time.Duration(s.cfg.AccessTTLHour) * time.Hour)
	var ids []uint
	q := db.Model(&model.OAuthSession{}).
		Where("ended_at IS NULL AND expires_at > ? AND device_id = ''", now).
		Where("COALESCE(last_used_at, created_at) < ?", idleBefore).
		Where(`EXISTS (SELECT 1 FROM oauth_sessions n WHERE n.client_id = oauth_sessions.client_id
  AND n.user_id = oauth_sessions.user_id AND n.id <> oauth_sessions.id
  AND n.created_at > COALESCE(oauth_sessions.last_used_at, oauth_sessions.created_at))`)
	if clientID != "" {
		q = q.Where("client_id = ? AND user_id = ?", clientID, userID)
	}
	if err := q.Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		return 0, err
	}
	var n int64
	err := db.Transaction(func(tx *gorm.DB) error {
		var err error
		n, err = endSessions(tx, func(q *gorm.DB) *gorm.DB { return q.Where("id IN ?", ids) },
			model.OAuthSessionEndReplaced, 0)
		return err
	})
	return n, err
}

// SweepSupersededSessions 全量清理一次（启动时与定时任务调用）。
func (s *OAuthService) SweepSupersededSessions(ctx context.Context) (int64, error) {
	return s.sweepSupersededSessions(s.db.WithContext(ctx), "", 0)
}

// StartSessionSweeper 启动后立即清理一次，之后每 interval 一次，ctx 取消即停。
func (s *OAuthService) StartSessionSweeper(ctx context.Context, interval time.Duration) {
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			if n, err := s.SweepSupersededSessions(ctx); err != nil {
				logger.L.Warn("oauth session sweep", "err", err)
			} else if n > 0 {
				logger.L.Info("oauth session sweep", "ended", n)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}
