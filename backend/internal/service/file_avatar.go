package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/model"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/gorm"
)

// 头像场景（NV-60）：任何登录用户都能上传、文件公开可读，不加约束就成了免费的公开文件托管。
//   - 每用户每天最多 avatarDailyUploadLimit 次上传（multipart 与直传共用一个计数，见 rds.WindowTake）；
//   - 清理任务删除头像场景里超过 avatarOrphanGrace、且没有任何 users.avatar 引用的文件（引用计数安全删除）。
const (
	avatarSceneCode        = "avatar"
	avatarDailyUploadLimit = 20
	avatarOrphanGrace      = 7 * 24 * time.Hour
	avatarSweepBatch       = 500
)

// ErrUploadQuotaExceeded 该场景当天的上传次数已用完。
var ErrUploadQuotaExceeded = errors.New("今天上传的头像太多了，请明天再试")

// takeUploadQuota 占用一次场景上传额度（目前只有头像场景有）。超出返回 ErrUploadQuotaExceeded。
func (s *FileService) takeUploadQuota(ctx context.Context, scene *model.FileScene, userID uint) error {
	if scene == nil || scene.Code != avatarSceneCode || userID == 0 {
		return nil
	}
	day, ttl := rds.DayWindow(time.Now())
	ok, _ := rds.WindowTake(ctx, rds.Window{Key: fmt.Sprintf("pointshop:quota:upload:avatar:u%d:%s", userID, day),
		Limit: avatarDailyUploadLimit, Window: ttl})
	if !ok {
		return ErrUploadQuotaExceeded
	}
	return nil
}

// avatarUnreferencedSQL 文件没有被任何用户的头像地址引用（头像地址形如 /api/v1/files/<public_id>）。
const avatarUnreferencedSQL = "NOT EXISTS (SELECT 1 FROM users u WHERE u.avatar <> '' AND strpos(u.avatar, files.public_id) > 0)"

// SweepOrphanAvatars 删除头像场景中创建早于 now-avatarOrphanGrace、且没有被 users.avatar 引用的文件。
// 每批最多 avatarSweepBatch 个；删除走 deleteFileRow（事务内复核引用 + blob 引用计数）。返回删除个数。
func (s *FileService) SweepOrphanAvatars(ctx context.Context, now time.Time) (int, error) {
	var rows []model.File
	if err := s.db.WithContext(ctx).
		Where("scene_code = ? AND public_id <> '' AND created_at < ?", avatarSceneCode, now.Add(-avatarOrphanGrace)).
		Where(avatarUnreferencedSQL).
		Order("id").Limit(avatarSweepBatch).Find(&rows).Error; err != nil {
		return 0, err
	}
	n := 0
	for i := range rows {
		f := &rows[i]
		err := s.deleteFileRow(ctx, f, func(tx *gorm.DB) error {
			// 查询之后可能刚被设成头像：事务内再确认一次。
			var refs int64
			if err := tx.Table("users").Where("avatar <> '' AND strpos(avatar, ?) > 0", f.PublicID).Count(&refs).Error; err != nil {
				return err
			}
			if refs > 0 {
				return ErrFileInUse
			}
			return nil
		})
		if errors.Is(err, ErrFileInUse) {
			continue
		}
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
