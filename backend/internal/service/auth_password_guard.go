package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/hash"
	"gorm.io/gorm"
)

// 密码登录的防爆破：同一账号输入在窗口内错满 passwordMaxFailures 次就锁到窗口结束。
//
// 计数键是「规范化后的输入串」而不是用户 ID：账号不存在时也照样计数、照样锁，
// 否则能从「锁 / 不锁」的差异枚举出哪些用户名存在。锁的只是密码登录，短信登录不受影响，
// 所以别人故意输错锁你的账号，你仍然能用手机号进来。
const (
	passwordMaxFailures = 5
	passwordFailWindow  = 15 * time.Minute
	// bcrypt 只取前 72 字节，超出部分会被 GenerateFromPassword 直接拒绝。
	passwordMaxBytes = 72
)

var (
	ErrLoginInvalid   = errors.New("账号或密码错误")
	ErrLoginDisabled  = errors.New("账户已被禁用")
	ErrLoginLocked    = errors.New("密码错误次数过多，请稍后再试")
	ErrPasswordLength = errors.New("密码长度须为 6–64 位")
	ErrPasswordBytes  = errors.New("密码过长：中文等字符占用更多长度，请缩短后再试")
)

// LoginLockedError 携带解锁前需等待的秒数，errors.Is(err, ErrLoginLocked) 仍成立。
type LoginLockedError struct{ RetryAfter int }

func (e *LoginLockedError) Error() string {
	mins := (e.RetryAfter + 59) / 60
	return fmt.Sprintf("密码错误次数过多，请 %d 分钟后再试，或改用手机验证码登录", mins)
}
func (e *LoginLockedError) Is(target error) bool { return target == ErrLoginLocked }

// ValidateNewPassword 新密码的统一校验：6–64 个字符，且不超过 bcrypt 的 72 字节上限。
func ValidateNewPassword(pw string) error {
	if n := utf8.RuneCountInString(pw); n < 6 || n > 64 {
		return ErrPasswordLength
	}
	if len(pw) > passwordMaxBytes {
		return ErrPasswordBytes
	}
	return nil
}

var (
	dummyHashOnce sync.Once
	dummyHash     string
)

// decoyVerify 账号不存在时也跑一次 bcrypt，让「账号不存在」和「密码错」耗时一致。
func decoyVerify(password string) {
	dummyHashOnce.Do(func() {
		dummyHash, _ = hash.Password("pointshop-decoy-password")
	})
	if dummyHash != "" {
		hash.Verify(dummyHash, password)
	}
}

// passwordAttemptKey 计数键。手机号形状的输入按规范化后的号码计（allowPhone 时它就是按手机号登录）。
func passwordAttemptKey(account string, allowPhone bool) (key, phone string) {
	if allowPhone {
		if p, err := NormalizeMainlandPhone(account); err == nil {
			return "pwd:phone:" + p, p
		}
	}
	return "pwd:name:" + strings.ToLower(account), ""
}

// AuthenticatePassword 校验账号 + 密码，返回用户；不签发任何令牌。
//
// account 是用户名；allowPhone=true 时也接受已绑定的手机号（应用内登录用，网页登录保持只认用户名）。
// 账号不存在、密码错误一律返回 ErrLoginInvalid；账号停用只在密码正确时才告知，避免泄漏账号状态。
func (s *AuthService) AuthenticatePassword(ctx context.Context, account, password string, allowPhone bool) (*model.User, error) {
	account = strings.TrimSpace(account)
	if account == "" || password == "" {
		return nil, ErrLoginInvalid
	}
	key, phone := passwordAttemptKey(account, allowPhone)
	if phone != "" {
		digest, err := model.PhoneDigest(s.db, phone)
		if err != nil {
			return nil, err
		}
		key = "pwd:phone:" + digest
	}
	store := s.attempts()
	if n, left := store.Failures(ctx, key); n >= passwordMaxFailures {
		return nil, &LoginLockedError{RetryAfter: retryAfterSeconds(left)}
	}
	fail := func() error {
		if store.Fail(ctx, key, passwordFailWindow) >= passwordMaxFailures {
			_, left := store.Failures(ctx, key)
			return &LoginLockedError{RetryAfter: retryAfterSeconds(left)}
		}
		return ErrLoginInvalid
	}

	var u model.User
	q := s.db.WithContext(ctx).Where("username = ?", account)
	if phone != "" {
		q = phoneLookup(s.db.WithContext(ctx), phone)
	}
	lookupErr := q.First(&u).Error
	// 原用户名优先，兼容管理员创建的含 @ 用户名；未命中时才使用邮箱。
	if errors.Is(lookupErr, gorm.ErrRecordNotFound) && phone == "" && strings.Contains(account, "@") {
		lookupErr = s.db.WithContext(ctx).Where("LOWER(email) = ?", strings.ToLower(account)).First(&u).Error
	}
	if lookupErr != nil {
		decoyVerify(password)
		return nil, fail()
	}
	if !hash.Verify(u.PasswordHash, password) {
		return nil, fail()
	}
	store.Clear(ctx, key)
	if u.Status != model.UserStatusActive {
		return nil, ErrLoginDisabled
	}
	return &u, nil
}
