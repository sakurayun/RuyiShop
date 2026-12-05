package model

import "time"

// SMSDailyCount 每个手机号每个自然日（北京时间）已发送的验证码条数。
//
// 这是「一个手机号一天最多 N 条」的权威计数：放在数据库而不是 Redis，
// 是因为 Redis 限流在不可用时会放行，且登录成功会清空，都守不住日上限。
// 占用名额用单条 UPSERT 完成（见 service.takeSMSDailyQuota），并发下不会超发。
type SMSDailyCount struct {
	Phone     string    `gorm:"size:64;primaryKey" json:"-"`
	Day       string    `gorm:"size:10;primaryKey" json:"day"` // 2006-01-02，北京时间
	Count     int       `gorm:"not null;default:0" json:"count"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (SMSDailyCount) TableName() string { return "sms_daily_counts" }
