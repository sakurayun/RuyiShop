package model

import "time"

// NotificationTemplate 通知模板：管理员可以预定义模板（含 {var} 占位符），
// 业务侧通过 Code 调用并传入变量字典进行渲染。
type NotificationTemplate struct {
	Base
	Code     string `gorm:"size:64;uniqueIndex;not null" json:"code"`
	Title    string `gorm:"size:200;not null" json:"title"`
	Content  string `gorm:"type:text;not null" json:"content"`
	Category string `gorm:"size:32;not null;default:'system';index" json:"category"`
	Enabled  bool   `gorm:"not null;default:true" json:"enabled"`
}

// Notification 站内通知。一人一行：广播给角色/组时由 service 展开为多条记录。
// 与公告不同，通知通常是一次性、个人化的（如"订单已发货"、"积分已到账"）。
type Notification struct {
	Base
	UserID   uint       `gorm:"index;not null" json:"user_id"`
	Category string     `gorm:"size:32;not null;index" json:"category"`
	Title    string     `gorm:"size:200;not null" json:"title"`
	Content  string     `gorm:"type:text;not null" json:"content"`
	LinkURL  string     `gorm:"size:512" json:"link_url,omitempty"`
	Payload  string     `gorm:"type:text" json:"payload,omitempty"` // 业务附加 JSON 串
	ReadAt   *time.Time `gorm:"index" json:"read_at,omitempty"`
	Source   string     `gorm:"size:64" json:"source,omitempty"` // template code or "manual" or 业务事件名
}
