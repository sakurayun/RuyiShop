package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/pkg/mailcode"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/gorm"
)

const EmailResendSeconds = 60
const emailTTL = 10 * time.Minute

// 比较与删除在 Redis 内原子完成；输错保留正确验证码，成功只能消费一次。
const consumeEmailCodeScript = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
  redis.call('DEL', KEYS[1])
  return 1
end
return 0
`

var ErrEmailUnavailable = errors.New("邮箱注册暂时不可用，请稍后再试")
var ErrEmailCode = errors.New("邮箱验证码错误或已过期，请重新获取")
var ErrEmailTaken = errors.New("该邮箱已注册，请使用邮箱和密码登录")
var ErrEmailInitialization = errors.New("商城尚未初始化，请先完成管理员注册")

func (s *AuthService) SetSMTP(cfg mailcode.Config) { s.emailSMTP = cfg }
func (s *AuthService) EmailEnabled() bool          { return s.EmailEnabledContext(context.Background()) }

func emailKey(email string) string {
	h := sha256.Sum256([]byte(email))
	return "pointshop:email:register:" + hex.EncodeToString(h[:])
}

func (s *AuthService) SendEmailCode(ctx context.Context, raw string) error {
	email, err := mailcode.Normalize(raw)
	if err != nil {
		return err
	}
	cfg, configErr := s.emailConfig(ctx)
	if configErr != nil || !cfg.Configured() || rds.Client == nil {
		return ErrEmailUnavailable
	}
	key := emailKey(email)
	allowed, err := rds.Client.SetNX(ctx, key+":cooldown", "1", EmailResendSeconds*time.Second).Result()
	if err != nil {
		return ErrEmailUnavailable
	}
	if !allowed {
		return &SMSRateLimitError{RetryAfter: EmailResendSeconds}
	}
	code, err := mailcode.Code()
	if err == nil {
		err = rds.PutEphemeral(ctx, key, code, emailTTL)
	}
	if err == nil {
		err = cfg.Send(ctx, email, code)
	}
	if err != nil {
		_ = rds.Client.Del(context.WithoutCancel(ctx), key, key+":cooldown").Err()
		return ErrEmailUnavailable
	}
	return nil
}

type EmailRegisterInput struct {
	Email      string `json:"email"`
	Code       string `json:"code"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	AgreeTerms bool   `json:"agree_terms"`
}

func validateEmailRegister(in *EmailRegisterInput) error {
	var err error
	in.Email, err = mailcode.Normalize(in.Email)
	if err != nil {
		return err
	}
	in.Username = strings.TrimSpace(in.Username)
	in.Code = strings.TrimSpace(in.Code)
	if !in.AgreeTerms {
		return ErrOAuthNativeTerms
	}
	if !UsernamePattern.MatchString(in.Username) {
		return ErrUsernameFormat
	}
	if model.LooksLikePhone(in.Username) {
		return ErrUsernameIsPhone
	}
	if err := ValidateNewPassword(in.Password); err != nil {
		return err
	}
	if len(in.Code) != 6 || strings.Trim(in.Code, "0123456789") != "" {
		return ErrEmailCode
	}
	return nil
}

// RegisterEmail 创建普通账号；不调用首用户管理员初始化逻辑。
func (s *AuthService) RegisterEmail(ctx context.Context, in EmailRegisterInput) error {
	if err := validateEmailRegister(&in); err != nil {
		return err
	}
	if !s.EmailEnabledContext(ctx) || rds.Client == nil {
		return ErrEmailUnavailable
	}
	hp, err := hash.Password(in.Password)
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 与首用户初始化共用锁，避免普通账号抢先占据首用户位置。
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(0xB007)).Error; err != nil {
			return err
		}
		var initialized int64
		if err := tx.Model(&model.User{}).Limit(1).Count(&initialized).Error; err != nil {
			return err
		}
		if initialized == 0 {
			return ErrEmailInitialization
		}
		// 同一邮箱的大小写变体共用事务锁，避免并发注册重复账号。
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", in.Email).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&model.User{}).Where("LOWER(email) = ?", in.Email).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrEmailTaken
		}
		if err := tx.Model(&model.User{}).Where("username = ?", in.Username).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return ErrUsernameTaken
		}
		// 仅匹配成功时消费，避免误输或并发错误请求销毁正确验证码。
		consumed, err := rds.Client.Eval(ctx, consumeEmailCodeScript, []string{emailKey(in.Email)}, in.Code).Int64()
		if err != nil {
			return ErrEmailUnavailable
		}
		if consumed != 1 {
			return ErrEmailCode
		}
		now := time.Now()
		u := &model.User{Username: in.Username, Email: in.Email, Nickname: in.Username, PasswordHash: hp, PasswordSet: true, Status: model.UserStatusActive, ProfileCompletedAt: &now, TermsVersion: s.TermsVersion(ctx), TermsAcceptedAt: &now}
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		return GrantRegisteredAppLicenses(tx, u.ID)
	})
}
