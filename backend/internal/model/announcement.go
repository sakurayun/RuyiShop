package model

import "time"

const (
	AnnouncementStatusDraft     int8 = 0
	AnnouncementStatusPublished int8 = 1
	AnnouncementStatusWithdrawn int8 = 2

	AnnouncementPriorityNormal int8 = 0
	AnnouncementPriorityImport int8 = 1
	AnnouncementPriorityUrgent int8 = 2
)

// Announcement 公告主表。受众采用"全员 OR 用户/角色/组并集"模型，
// 当 TargetAll=true 时其它三组可为空；否则至少其中之一非空。
type Announcement struct {
	Base
	Title      string     `gorm:"size:200;not null" json:"title"`
	Content    string     `gorm:"type:text;not null" json:"content"`
	Priority   int8       `gorm:"not null;default:0;index" json:"priority"`
	Pinned     bool       `gorm:"not null;default:false;index" json:"pinned"`
	ForcePopup bool       `gorm:"not null;default:false" json:"force_popup"`
	PublishAt  time.Time  `gorm:"index;not null" json:"publish_at"`
	ExpireAt   *time.Time `gorm:"index" json:"expire_at,omitempty"`
	Status     int8       `gorm:"not null;default:1;index" json:"status"`

	TargetAll    bool        `gorm:"not null;default:false" json:"target_all"`
	TargetUsers  []User      `gorm:"many2many:announcement_target_users;" json:"target_users,omitempty"`
	TargetRoles  []Role      `gorm:"many2many:announcement_target_roles;" json:"target_roles,omitempty"`
	TargetGroups []UserGroup `gorm:"many2many:announcement_target_groups;" json:"target_groups,omitempty"`

	CreatedBy uint `gorm:"index;not null" json:"created_by"`
}

// AnnouncementRead 记录每位用户对每条公告的"首次"已读时间。
// 主键为 (announcement_id, user_id)，写入时使用 ON CONFLICT DO NOTHING 保证幂等，
// 即使前端重复上报也不会覆盖最早的 ReadAt。
type AnnouncementRead struct {
	AnnouncementID uint      `gorm:"primaryKey;autoIncrement:false" json:"announcement_id"`
	UserID         uint      `gorm:"primaryKey;autoIncrement:false;index" json:"user_id"`
	ReadAt         time.Time `gorm:"not null" json:"read_at"`
}
