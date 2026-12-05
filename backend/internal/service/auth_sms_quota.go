package service

import (
	"context"
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
)

// 日上限按北京时间自然日计：用户理解的「一天」是当天 0 点到 24 点。
var smsQuotaZone = time.FixedZone("CST", 8*3600)

func smsQuotaDay(now time.Time) string { return now.In(smsQuotaZone).Format("2006-01-02") }

// secondsUntilNextDay 到北京时间次日 0 点的秒数，用作 Retry-After。
func secondsUntilNextDay(now time.Time) int {
	local := now.In(smsQuotaZone)
	next := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, smsQuotaZone)
	return int(next.Sub(local).Seconds()) + 1
}

// takeSMSDailyQuota 占用该手机号当天的一条名额；已满 SMSDailyLimit 条时返回限流错误。
//
// 用一条 UPSERT 同时完成「检查 + 计数」：计数未满才 +1，满了 WHERE 不成立、影响行数为 0。
// 数据库行锁保证并发请求不会越过上限。这里刻意不做 fail-open：数据库出错就不发。
func (s *AuthService) takeSMSDailyQuota(ctx context.Context, phone string) error {
	digest, err := model.PhoneDigest(s.db, phone)
	if err != nil {
		return err
	}
	now := time.Now()
	res := s.db.WithContext(ctx).Exec(`
INSERT INTO sms_daily_counts (phone, day, count, updated_at) VALUES (?, ?, 1, ?)
ON CONFLICT (phone, day) DO UPDATE SET count = sms_daily_counts.count + 1, updated_at = EXCLUDED.updated_at
WHERE sms_daily_counts.count < ?`, digest, smsQuotaDay(now), now, SMSDailyLimit)
	if res.Error != nil {
		logger.L.Error("sms daily quota", "err", res.Error)
		return fmt.Errorf("短信发送失败，请稍后再试")
	}
	if res.RowsAffected == 0 {
		return &SMSRateLimitError{
			msg:        fmt.Sprintf("该手机号今天已发送 %d 条验证码，请明天再试", SMSDailyLimit),
			RetryAfter: secondsUntilNextDay(now),
		}
	}
	return nil
}

// releaseSMSDailyQuota 短信实际没发出时归还名额。
func (s *AuthService) releaseSMSDailyQuota(ctx context.Context, phone string) {
	digest, keyErr := model.PhoneDigest(s.db, phone)
	if keyErr != nil {
		return
	}
	err := s.db.WithContext(ctx).Exec(
		`UPDATE sms_daily_counts SET count = count - 1 WHERE phone = ? AND day = ? AND count > 0`,
		digest, smsQuotaDay(time.Now())).Error
	if err != nil {
		logger.L.Error("sms daily quota release", "err", err)
	}
}
