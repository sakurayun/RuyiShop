package model

import (
	"regexp"
	"strings"
	"time"
)

const (
	UserStatusActive   = 1
	UserStatusDisabled = 0
)

// MainlandPhonePattern 大陆手机号形状。放在 model 层是因为用户名/昵称的隐私校验
// 和 ProfileIncomplete 都要用，而 service 依赖 model、反向不行。
var MainlandPhonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// LooksLikePhone 字符串是否长得像手机号。用户名和昵称都不允许是这个形状 ——
// 它们会出现在后台用户选择器、用户组、购物车等处，而且昵称为空时前端普遍
// 回退显示用户名，等于把号码公开出去。
func LooksLikePhone(v string) bool {
	return MainlandPhonePattern.MatchString(strings.TrimSpace(v))
}

// ProfileIncomplete 资料是否不全 —— 不全就必须先走完善资料引导才能进商城。
//
// 判定顺序：显式完成过引导的直接放行；否则实时看三项必填（用户名/昵称/密码）。
// 历史版本手机号注册时 findOrCreateByPhone 曾把手机号直接写进 username，
// 那是系统生成的占位值而不是用户自己取的名字，所以要单独识别出来。
func (u *User) ProfileIncomplete() bool {
	if u.ProfileCompletedAt != nil {
		return false
	}
	if !u.PasswordSet {
		return true
	}
	if strings.TrimSpace(u.Nickname) == "" {
		return true
	}
	return u.UsernameIsPhonePlaceholder()
}

// UsernameIsPhonePlaceholder 用户名是否泄漏了手机号。
// 两种来源都要认：任何 11 位手机号形状的用户名（历史上 findOrCreateByPhone
// 直接把号码写进了 username），以及撞名时的 "m"+手机号（12 位，不匹配上面的形状）。
func (u *User) UsernameIsPhonePlaceholder() bool {
	if LooksLikePhone(u.Username) {
		return true
	}
	if u.Phone == nil || *u.Phone == "" {
		return false
	}
	return u.Username == *u.Phone || u.Username == "m"+*u.Phone
}

type User struct {
	Base
	Username     string  `gorm:"size:64;uniqueIndex;not null" json:"username"`
	Email        string  `gorm:"size:128;uniqueIndex" json:"email"`
	Phone        *string `gorm:"-" json:"phone,omitempty"`
	PhoneCipher  *string `gorm:"column:phone;size:128" json:"-"`
	PhoneHash    *string `gorm:"size:64;uniqueIndex" json:"-"`
	PasswordHash string  `gorm:"size:128;not null" json:"-"`
	// PasswordSet 表示用户是否主动设置过密码。
	// B 站登录自动注册时为 false，用户走 /me/password 设置/修改后置为 true。
	// 默认 true 兼容历史用户名/邮箱注册账号。
	PasswordSet bool   `gorm:"default:true" json:"password_set"`
	Nickname    string `gorm:"size:64" json:"nickname"`
	Avatar      string `gorm:"size:512" json:"avatar"`
	BiliUID     string `gorm:"size:32;index" json:"bili_uid"`
	Status      int    `gorm:"default:1" json:"status"`
	// TokenVersion 会话版本号。签发 JWT 时写入 claim；改密 / 禁用 / 管理员重置密码
	// 时递增，使此前签发的 access/refresh token（版本落后）立即失效。
	TokenVersion int        `gorm:"default:0;not null" json:"-"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
	// ProfileCompletedAt 走完「设置用户名/昵称/密码」引导的时间。
	// 为空不代表资料一定不全——存量用户没走过引导但资料齐全，
	// 判定统一走 ProfileIncomplete()，所以这个字段不需要数据迁移回填。
	ProfileCompletedAt *time.Time `json:"profile_completed_at,omitempty"`
	// TermsVersion / TermsAcceptedAt 最近一次在应用内登录时同意的《用户协议》《隐私政策》版本与时间。
	TermsVersion    string     `gorm:"size:32;not null;default:''" json:"terms_version,omitempty"`
	TermsAcceptedAt *time.Time `json:"terms_accepted_at,omitempty"`

	Roles  []Role      `gorm:"many2many:user_roles" json:"roles,omitempty"`
	Groups []UserGroup `gorm:"many2many:user_group_users" json:"groups,omitempty"`
}
