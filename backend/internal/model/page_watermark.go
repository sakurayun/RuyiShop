package model

// PageWatermarkAudit 前端全站盲水印（watermark-js-plus BlindWatermark）的会话登记审计日志。
//
// 与频域水印（WatermarkAudit）完全解耦，独立建表。
// 用户/访客每个浏览器会话生成一个 token，访问任意页面时注册到本表；
// 后台可按 token 反查是谁在什么 IP / UA 下访问过，用于截图溯源。
type PageWatermarkAudit struct {
	Base
	// Token 前端 BlindWatermark 生成的会话唯一标识（16~64 位 hex）。
	Token string `gorm:"size:64;uniqueIndex;not null" json:"token"`
	// UserID 登录用户的 user_id；未登录访客为 0。
	UserID uint `gorm:"index" json:"user_id"`
	// Username 登录用户名快照；访客为空串。
	Username string `gorm:"size:64" json:"username"`
	// GuestID 浏览器 localStorage 持久化的访客指纹，跨会话追踪同一设备。
	GuestID string `gorm:"size:64;index" json:"guest_id"`
	// IsGuest 是否为未登录访客（UserID == 0）。
	IsGuest bool `gorm:"index" json:"is_guest"`
	// AccessIP 登记时的客户端 IP。
	AccessIP string `gorm:"size:45" json:"access_ip"`
	// UserAgent 登记时的浏览器 User-Agent（截断到 512 字节）。
	UserAgent string `gorm:"size:512" json:"user_agent"`
	// Page 登记时所在的前端路由路径（如 /mall/products/xxx）。
	Page string `gorm:"size:255" json:"page"`
}

// TableName 显式表名。
func (PageWatermarkAudit) TableName() string { return "page_watermark_audits" }
