package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/aliyuncaptcha"
	"github.com/pointshop/backend/internal/pkg/dypns"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/pkg/jwt"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

const (
	SMSSceneLogin  = "login"
	SMSSceneBind   = "bind"
	SMSSceneRebind = "rebind"
	// SMSSceneRebindOld 换绑前验证当前绑定的号码（NV-12）：验证码只发到账号现在绑定的手机。
	SMSSceneRebindOld = "rebind_old"
	SMSSceneUnbind    = "unbind"
	SMSSceneReset     = "reset"
)

var (
	ErrSMSNotConfigured = errors.New("短信验证码暂时不可用，请用其它方式登录")
	ErrSMSPhoneInvalid  = errors.New("手机号格式不正确")
	ErrSMSSceneInvalid  = errors.New("不支持的短信场景")
	ErrSMSCodeInvalid   = errors.New("验证码错误或已过期")
	ErrSMSRateLimited   = errors.New("发送过于频繁，请稍后再试")
	ErrSMSPhoneTaken    = errors.New("该手机号已被绑定")
	ErrSMSAlreadyBound  = errors.New("已绑定手机号，请使用换绑")
	ErrSMSNotBound      = errors.New("尚未绑定手机号")
	ErrSMSPhoneMismatch = errors.New("手机号与当前绑定不一致")
	ErrSMSUserDisabled  = errors.New("账户已被禁用")
	ErrSMSResetGeneric  = errors.New("无法重置密码")
	ErrSMSLoginGeneric  = errors.New("验证码错误或已过期")
	ErrSMSLoginDisabled = errors.New("手机号登录暂未开放")
	// ErrSMSCaptcha 人机验证未通过 / 缺失 / 配置有误，统一按 400 返回，前端据此重新拉起验证。
	ErrSMSCaptcha = errors.New("人机验证未通过")
	// ErrSMSCodeLocked 同一号码同一场景连续输错验证码太多次，必须重新获取。
	ErrSMSCodeLocked = errors.New("验证码错误次数过多，请重新获取验证码")

	// 绑定 / 换绑手机号的现有因子证明（NV-12）。
	ErrPhoneProofRequired    = errors.New("请先验证当前绑定的手机号；收不到验证码时可改用登录密码验证")
	ErrPhoneOldCodeInvalid   = errors.New("当前手机号的验证码错误或已过期")
	ErrPhonePasswordRequired = errors.New("请输入登录密码")
	ErrPhonePasswordWrong    = errors.New("登录密码不正确")
	ErrPhonePasswordLocked   = errors.New("密码错误次数过多，请稍后再试")
)

// 验证码只有 6 位：不限制校验次数的话，冷却期内就能把 10^6 种组合在线试完。
// 同一号码同一场景连续错 smsCheckMaxFailures 次后不再去阿里云校验，直到重新发码。
const (
	smsCheckMaxFailures = 5
	smsCheckFailWindow  = 15 * time.Minute
)

func smsAttemptKey(scene, phone string) string { return "sms:" + scene + ":" + phone }

// checkSMSCode 带失败计数的验证码校验。返回 (false, nil) 表示验证码不对。
func (s *AuthService) checkSMSCode(ctx context.Context, rt *smsRuntime, phone, scene, code string) (bool, error) {
	digest, err := model.PhoneDigest(s.db, phone)
	if err != nil {
		return false, err
	}
	key := smsAttemptKey(scene, digest)
	store := s.attempts()
	if n, _ := store.Failures(ctx, key); n >= smsCheckMaxFailures {
		return false, ErrSMSCodeLocked
	}
	ok, err := rt.client.Check(ctx, phone, scene, code)
	if err != nil {
		return false, err
	}
	if !ok {
		store.Fail(ctx, key, smsCheckFailWindow)
		return false, nil
	}
	store.Clear(ctx, key)
	return true, nil
}

var mainlandPhoneRE = regexp.MustCompile(`^1[3-9]\d{9}$`)

func NormalizeMainlandPhone(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "-", "")
	if strings.HasPrefix(s, "+86") {
		s = s[3:]
	} else if strings.HasPrefix(s, "86") && len(s) == 13 {
		s = s[2:]
	}
	if !mainlandPhoneRE.MatchString(s) {
		return "", ErrSMSPhoneInvalid
	}
	return s, nil
}

// SetSMS 直接注入短信客户端（单测用）。生产走 SetSMSSettings，按后台配置动态构建。
func (s *AuthService) SetSMS(c dypns.Client) { s.sms = c }

// SetSMSSettings 注入后台短信配置服务。
func (s *AuthService) SetSMSSettings(v *SMSSettingsService) { s.smsSettings = v }

// SetCaptcha 注入人机验证器（单测用）。
func (s *AuthService) SetCaptcha(v aliyuncaptcha.Verifier) { s.captcha = v }

// SMSSettings 后台短信配置服务（handler 读公开配置用）。
func (s *AuthService) SMSSettings() *SMSSettingsService { return s.smsSettings }

// smsRuntime 取本次请求生效的短信配置；未注入后台配置时（单测）用默认值 + 注入的客户端。
func (s *AuthService) smsRuntime(ctx context.Context) (*smsRuntime, error) {
	if s.smsSettings != nil {
		return s.smsSettings.runtime(ctx)
	}
	return &smsRuntime{client: s.sms, cfg: defaultAuthSMSSettings(), captcha: s.captcha}, nil
}

func (s *AuthService) requireSMS(ctx context.Context) (*smsRuntime, error) {
	rt, err := s.smsRuntime(ctx)
	if err != nil {
		return nil, err
	}
	if rt.client == nil || !rt.client.Configured() {
		return nil, ErrSMSNotConfigured
	}
	return rt, nil
}

// smsCaptchaError 人机验证失败：errors.Is(err, ErrSMSCaptcha) 成立，文案直接给用户看（不再叠一层「人机验证未通过：」）。
type smsCaptchaError struct{ msg string }

func (e smsCaptchaError) Error() string        { return e.msg }
func (e smsCaptchaError) Is(target error) bool { return target == ErrSMSCaptcha }

// verifyCaptcha 发短信前的人机验证。未开启时直接放行。
func (s *AuthService) verifyCaptcha(ctx context.Context, rt *smsRuntime, param string) error {
	if rt.captchaErr != nil {
		logger.L.Error("sms captcha misconfigured", "err", rt.captchaErr)
		return smsCaptchaError{"人机验证暂时不可用，请稍后再试"}
	}
	if rt.captcha == nil {
		return nil
	}
	degraded, err := rt.captcha.Verify(ctx, param)
	if err != nil {
		if errors.Is(err, aliyuncaptcha.ErrMissing) || errors.Is(err, aliyuncaptcha.ErrRejected) {
			return smsCaptchaError{err.Error()}
		}
		logger.L.Error("sms captcha verify error", "err", err)
		return smsCaptchaError{"人机验证暂时不可用，请稍后再试"}
	}
	if degraded {
		// 阿里云文档要求：服务不可用时容灾放行。日上限仍然兜底。
		logger.L.Warn("sms captcha degraded: verify service unavailable, allowed by fallback")
	}
	return nil
}

// takeSMSSendQuota 先过 Redis 冷却（两次发送间隔），再占数据库里的当日名额。
// 返回的 release 在短信实际没发出时调用，把两处名额都还回去。
func (s *AuthService) takeSMSSendQuota(ctx context.Context, phone string) (release func(), err error) {
	digest, err := model.PhoneDigest(s.db, phone)
	if err != nil {
		return nil, err
	}
	if err := takeSMSQuota(ctx, digest); err != nil {
		return nil, err
	}
	if err := s.takeSMSDailyQuota(ctx, phone); err != nil {
		rds.SMSQuotaRelease(ctx, digest)
		return nil, err
	}
	return func() {
		rds.SMSQuotaRelease(ctx, digest)
		s.releaseSMSDailyQuota(ctx, phone)
	}, nil
}

type SMSSendPublicInput struct {
	Phone string `json:"phone"`
	Scene string `json:"scene"`
	// CaptchaVerifyParam 前端阿里云验证码回调给出的验证参数，原样透传。
	CaptchaVerifyParam string `json:"captcha_verify_param"`
}

func (s *AuthService) SendPublicSMS(ctx context.Context, in SMSSendPublicInput) error {
	phone, err := NormalizeMainlandPhone(in.Phone)
	if err != nil {
		return err
	}
	scene := strings.TrimSpace(in.Scene)
	if scene != SMSSceneLogin && scene != SMSSceneReset {
		return ErrSMSSceneInvalid
	}
	rt, err := s.requireSMS(ctx)
	if err != nil {
		return err
	}
	if scene == SMSSceneLogin && !rt.cfg.PhoneLoginEnabled {
		return ErrSMSLoginDisabled
	}
	tpl, err := rt.cfg.template(scene)
	if err != nil {
		return err
	}
	// 人机验证放在占名额之前：机器请求连名额都碰不到，不会耗光别人号码的当日额度。
	if err := s.verifyCaptcha(ctx, rt, in.CaptchaVerifyParam); err != nil {
		return err
	}
	release, err := s.takeSMSSendQuota(ctx, phone)
	if err != nil {
		return err
	}
	// 新码新机会：重新发码后清掉这个场景的输错计数（未注册号码同样清，保持行为一致）。
	digest, err := model.PhoneDigest(s.db, phone)
	if err != nil {
		release()
		return err
	}
	s.attempts().Clear(ctx, smsAttemptKey(scene, digest))
	// 这两种情况不真正发短信，但照常占名额、照常返回成功——否则可以从响应差异枚举号码是否注册：
	//   - 找回密码：号码没有对应的可用账号；
	//   - 关闭了自动注册时的登录：号码没有注册。
	if scene == SMSSceneReset || (scene == SMSSceneLogin && !rt.cfg.PhoneRegisterEnabled) {
		var u model.User
		err := phoneLookup(s.db.Select("id", "status"), phone).First(&u).Error
		if err != nil || u.Status != model.UserStatusActive {
			return nil
		}
	}
	if err := rt.client.Send(ctx, phone, scene, tpl); err != nil {
		if errors.Is(err, dypns.ErrNotConfigured) {
			release()
			return ErrSMSNotConfigured
		}
		// 重置只对已绑号打阿里云；把发送失败回给调用方会与未绑号的成功响应对照，从而枚举账号。
		// 同理，重置场景失败也不归还名额，否则可从限额差异反推号码是否已绑定。
		if scene == SMSSceneReset {
			return nil
		}
		release()
		return err
	}
	return nil
}

type SMSLoginInput struct {
	Phone string `json:"phone"`
	Code  string `json:"code"`
	// AgreeTerms 登录页勾选了《用户协议》《隐私政策》：记下同意的版本。
	AgreeTerms bool `json:"agree_terms"`
}

// LoginBySMS 网页短信登录：校验验证码（未注册号码按后台开关自动开户）并签发网页 JWT。
func (s *AuthService) LoginBySMS(ctx context.Context, in SMSLoginInput) (*model.User, jwt.Pair, error) {
	u, err := s.AuthenticateSMS(ctx, in.Phone, in.Code)
	if err != nil {
		return nil, jwt.Pair{}, err
	}
	pair, err := s.jm.Issue(u.ID, u.Username, u.TokenVersion)
	if err != nil {
		return nil, jwt.Pair{}, err
	}
	if in.AgreeTerms {
		s.RecordTermsAccepted(ctx, u)
	}
	return u, pair, nil
}

// AuthenticateSMS 校验登录验证码，找到（或按后台开关自动创建）该号码的账号；不签发任何令牌。
// 网页登录与应用内登录共用。
func (s *AuthService) AuthenticateSMS(ctx context.Context, rawPhone, rawCode string) (*model.User, error) {
	phone, err := NormalizeMainlandPhone(rawPhone)
	if err != nil {
		return nil, err
	}
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return nil, ErrSMSCodeInvalid
	}
	rt, err := s.requireSMS(ctx)
	if err != nil {
		return nil, err
	}
	if !rt.cfg.PhoneLoginEnabled {
		return nil, ErrSMSLoginDisabled
	}
	ok, err := s.checkSMSCode(ctx, rt, phone, SMSSceneLogin, code)
	if err != nil {
		switch {
		case errors.Is(err, dypns.ErrNotConfigured):
			return nil, ErrSMSNotConfigured
		case errors.Is(err, ErrSMSCodeLocked):
			return nil, err
		}
		return nil, ErrSMSLoginGeneric
	}
	if !ok {
		return nil, ErrSMSLoginGeneric
	}

	u, err := s.findOrCreateByPhone(phone, rt.cfg.PhoneRegisterEnabled)
	if err != nil {
		return nil, err
	}
	if u.Status != model.UserStatusActive {
		return nil, ErrSMSUserDisabled
	}
	s.markLoggedIn(ctx, u)
	return u, nil
}

// newAnonymousUsername 生成与手机号无关的占位用户名。
//
// 历史上这里直接用手机号本身（撞名时 "m"+手机号）做用户名，是个隐私泄漏：
// username 会出现在后台用户选择器、用户组、购物车等处，而且昵称为空时前端普遍
// 回退显示用户名（nickname || username），等于把号码公开出去。
//
// 昵称仍然留空 —— 这是 ProfileIncomplete 的判据之一，用户下次进来会被引导自己设置。
func (s *AuthService) newAnonymousUsername() (string, error) {
	for i := 0; i < 8; i++ {
		b := make([]byte, 5)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		name := "u_" + hex.EncodeToString(b)
		var clash model.User
		err := s.db.Select("id").Where("username = ?", name).First(&clash).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("生成用户名失败，请稍后重试")
}

// findOrCreateByPhone allowRegister=false（后台关闭了手机号自动注册）时，未注册号码按验证码错误处理，
// 与发送阶段对未注册号码「假装发送」保持一致，不暴露号码是否注册。
func (s *AuthService) findOrCreateByPhone(phone string, allowRegister bool) (*model.User, error) {
	var existing model.User
	err := phoneLookup(s.db, phone).First(&existing).Error
	if err == nil {
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if !allowRegister {
		return nil, ErrSMSLoginGeneric
	}

	hp, err := randomUnusablePasswordHash()
	if err != nil {
		return nil, err
	}
	username, err := s.newAnonymousUsername()
	if err != nil {
		return nil, err
	}
	u := &model.User{
		Username:     username,
		Phone:        &phone,
		PasswordHash: hp,
		PasswordSet:  false,
		Status:       model.UserStatusActive,
	}
	// PasswordSet=false 是 Go 零值；Create 会省略该列，Postgres default:true 会写成已设密。
	txErr := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit("Email").Create(u).Error; err != nil {
			return err
		}
		if err := tx.Model(u).Update("password_set", false).Error; err != nil {
			return err
		}
		u.PasswordSet = false
		return GrantRegisteredAppLicenses(tx, u.ID)
	})
	if txErr != nil {
		var again model.User
		if phoneLookup(s.db, phone).First(&again).Error == nil {
			return &again, nil
		}
		return nil, txErr
	}
	return u, nil
}

type SMSResetInput struct {
	Phone       string `json:"phone"`
	Code        string `json:"code"`
	NewPassword string `json:"new_password"`
}

func (s *AuthService) ResetPasswordBySMS(ctx context.Context, in SMSResetInput) error {
	phone, err := NormalizeMainlandPhone(in.Phone)
	if err != nil {
		return err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return ErrSMSResetGeneric
	}
	if err := ValidateNewPassword(in.NewPassword); err != nil {
		return err
	}
	rt, err := s.requireSMS(ctx)
	if err != nil {
		return err
	}
	ok, err := s.checkSMSCode(ctx, rt, phone, SMSSceneReset, code)
	if errors.Is(err, ErrSMSCodeLocked) {
		return err
	}
	if err != nil || !ok {
		return ErrSMSResetGeneric
	}
	var u model.User
	if err := phoneLookup(s.db, phone).First(&u).Error; err != nil {
		return ErrSMSResetGeneric
	}
	if u.Status != model.UserStatusActive {
		return ErrSMSUserDisabled
	}
	hp, err := hash.Password(in.NewPassword)
	if err != nil {
		return err
	}
	if err := s.db.Model(&u).Updates(map[string]any{
		"password_hash": hp,
		"password_set":  true,
		"token_version": gorm.Expr("token_version + 1"),
	}).Error; err != nil {
		return err
	}
	// 找回密码往往意味着账号可能已不安全：所有设备上的应用一律重新登录，已建立的实时连接也关闭。
	s.endOAuthSessions(u.ID, 0)
	ws.H.RevalidateUser(u.ID)
	return nil
}

type SMSSendMeInput struct {
	Phone              string `json:"phone"`
	Scene              string `json:"scene"`
	CaptchaVerifyParam string `json:"captcha_verify_param"`
}

func (s *AuthService) SendMeSMS(ctx context.Context, uid uint, in SMSSendMeInput) error {
	if uid == 0 {
		return ErrChangePwdUserNotFound
	}
	var u model.User
	if err := s.db.First(&u, uid).Error; err != nil {
		return ErrChangePwdUserNotFound
	}
	scene := strings.TrimSpace(in.Scene)
	rt, err := s.requireSMS(ctx)
	if err != nil {
		return err
	}
	tpl, err := rt.cfg.template(scene)
	if err != nil {
		return err
	}
	var phone string
	switch scene {
	case SMSSceneBind:
		if u.Phone != nil && *u.Phone != "" {
			return ErrSMSAlreadyBound
		}
		phone, err = NormalizeMainlandPhone(in.Phone)
		if err != nil {
			return err
		}
	case SMSSceneRebind:
		if u.Phone == nil || *u.Phone == "" {
			return ErrSMSNotBound
		}
		phone, err = NormalizeMainlandPhone(in.Phone)
		if err != nil {
			return err
		}
		if phone == *u.Phone {
			return errors.New("新手机号不能与当前绑定相同")
		}
	case SMSSceneUnbind, SMSSceneRebindOld:
		// 解绑与换绑前的旧号验证：只发到账号当前绑定的号码，忽略请求里的 phone。
		if u.Phone == nil || *u.Phone == "" {
			return ErrSMSNotBound
		}
		phone = *u.Phone
	default:
		return ErrSMSSceneInvalid
	}
	// 绑定场景可以向任意号码发码，登录用户同样要过人机验证与当日上限。
	if err := s.verifyCaptcha(ctx, rt, in.CaptchaVerifyParam); err != nil {
		return err
	}
	release, err := s.takeSMSSendQuota(ctx, phone)
	if err != nil {
		return err
	}
	digest, err := model.PhoneDigest(s.db, phone)
	if err != nil {
		release()
		return err
	}
	s.attempts().Clear(ctx, smsAttemptKey(scene, digest))
	if err := rt.client.Send(ctx, phone, scene, tpl); err != nil {
		release()
		if errors.Is(err, dypns.ErrNotConfigured) {
			return ErrSMSNotConfigured
		}
		return err
	}
	return nil
}

// PhoneChangeInput 绑定 / 换绑手机号的请求。新号码一律要验证码；另外要证明持有账号现有的因子（NV-12）：
//   - 换绑：发到当前绑定号码的 rebind_old 验证码（OldCode），收不到时已设密码的账号可改用登录密码（Password）；
//     两者都没有的找管理员处理；
//   - 绑定（当前没有号码）：已设密码的账号要登录密码；没设过密码的账号没有别的因子，只验新号验证码。
type PhoneChangeInput struct {
	Phone    string `json:"phone"`
	Code     string `json:"code"`
	OldCode  string `json:"old_code"`
	Password string `json:"password"`
}

// PhoneChangeResult 绑定 / 换绑成功：会话版本已递增（其它网页登录与应用全部退出），
// Token 是给当前这次网页登录重新签发的令牌，前端换上后继续使用。
type PhoneChangeResult struct {
	User  *model.User `json:"user"`
	Token jwt.Pair    `json:"token"`
}

func (s *AuthService) BindPhone(ctx context.Context, uid uint, in PhoneChangeInput) (*PhoneChangeResult, error) {
	res, err := s.mutatePhone(ctx, uid, SMSSceneBind, in, func(_ *smsRuntime, u *model.User, _ string) error {
		if u.Phone != nil && *u.Phone != "" {
			return ErrSMSAlreadyBound
		}
		// 绑定会给账号加上短信登录与找回密码的因子：已设密码的账号必须先输入登录密码，
		// 否则拿到一次网页登录就能挂上自己的号码，再用短信重置密码把主人锁在外面。
		if u.PasswordSet {
			return s.verifyPhoneChangePassword(ctx, u, in.Password)
		}
		return nil
	})
	return res, err
}

func (s *AuthService) RebindPhone(ctx context.Context, uid uint, in PhoneChangeInput) (*PhoneChangeResult, error) {
	return s.mutatePhone(ctx, uid, SMSSceneRebind, in, func(rt *smsRuntime, u *model.User, p string) error {
		if u.Phone == nil || *u.Phone == "" {
			return ErrSMSNotBound
		}
		if p == *u.Phone {
			return errors.New("新手机号不能与当前绑定相同")
		}
		return s.verifyRebindProof(ctx, rt, u, in)
	})
}

// verifyRebindProof 换绑前证明持有当前因子：旧号验证码优先，否则（已设密码时）登录密码。
func (s *AuthService) verifyRebindProof(ctx context.Context, rt *smsRuntime, u *model.User, in PhoneChangeInput) error {
	if oldCode := strings.TrimSpace(in.OldCode); oldCode != "" {
		ok, err := s.checkSMSCode(ctx, rt, *u.Phone, SMSSceneRebindOld, oldCode)
		if errors.Is(err, ErrSMSCodeLocked) {
			return err
		}
		if err != nil || !ok {
			return ErrPhoneOldCodeInvalid
		}
		return nil
	}
	if in.Password != "" && u.PasswordSet {
		return s.verifyPhoneChangePassword(ctx, u, in.Password)
	}
	return ErrPhoneProofRequired
}

// phoneChangePasswordKey 绑定 / 换绑时校验登录密码的防爆破计数键：按账号计，
// 规则与密码登录一致（窗口内错满 passwordMaxFailures 次锁到窗口结束）。
func phoneChangePasswordKey(uid uint) string { return fmt.Sprintf("pwd:phone-change:%d", uid) }

func (s *AuthService) verifyPhoneChangePassword(ctx context.Context, u *model.User, password string) error {
	if password == "" {
		return ErrPhonePasswordRequired
	}
	key := phoneChangePasswordKey(u.ID)
	store := s.attempts()
	if n, _ := store.Failures(ctx, key); n >= passwordMaxFailures {
		return ErrPhonePasswordLocked
	}
	if !hash.Verify(u.PasswordHash, password) {
		if store.Fail(ctx, key, passwordFailWindow) >= passwordMaxFailures {
			return ErrPhonePasswordLocked
		}
		return ErrPhonePasswordWrong
	}
	store.Clear(ctx, key)
	return nil
}

func (s *AuthService) UnbindPhone(ctx context.Context, uid uint, code string) (*model.User, error) {
	var u model.User
	if err := s.db.First(&u, uid).Error; err != nil {
		return nil, ErrChangePwdUserNotFound
	}
	if u.Phone == nil || *u.Phone == "" {
		return nil, ErrSMSNotBound
	}
	phone := *u.Phone
	rt, err := s.requireSMS(ctx)
	if err != nil {
		return nil, err
	}
	ok, err := s.checkSMSCode(ctx, rt, phone, SMSSceneUnbind, strings.TrimSpace(code))
	if errors.Is(err, ErrSMSCodeLocked) {
		return nil, err
	}
	if err != nil || !ok {
		return nil, ErrSMSCodeInvalid
	}
	if err := s.db.Model(&u).Updates(map[string]any{"phone": nil, "phone_hash": nil}).Error; err != nil {
		return nil, err
	}
	return s.Me(uid)
}

// mutatePhone 绑定 / 换绑的公共流程：先过 check（绑定状态 + 现有因子证明），再验新号码的验证码，
// 然后写入号码并递增会话版本、结束全部应用会话、发站内通知，最后给当前网页登录重新签发令牌。
func (s *AuthService) mutatePhone(
	ctx context.Context,
	uid uint,
	scene string,
	in PhoneChangeInput,
	check func(rt *smsRuntime, u *model.User, phone string) error,
) (*PhoneChangeResult, error) {
	phone, err := NormalizeMainlandPhone(in.Phone)
	if err != nil {
		return nil, err
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, ErrSMSCodeInvalid
	}
	var u model.User
	if err := s.db.First(&u, uid).Error; err != nil {
		return nil, ErrChangePwdUserNotFound
	}
	rt, err := s.requireSMS(ctx)
	if err != nil {
		return nil, err
	}
	if err := check(rt, &u, phone); err != nil {
		return nil, err
	}
	ok, err := s.checkSMSCode(ctx, rt, phone, scene, code)
	if errors.Is(err, ErrSMSCodeLocked) {
		return nil, err
	}
	if err != nil || !ok {
		return nil, ErrSMSCodeInvalid
	}
	if err := s.claimPhone(u.ID, phone); err != nil {
		return nil, err
	}
	s.afterPhoneChanged(&u, phone)
	me, err := s.Me(uid)
	if err != nil {
		return nil, err
	}
	pair, err := s.jm.Issue(me.ID, me.Username, me.TokenVersion)
	if err != nil {
		return nil, err
	}
	return &PhoneChangeResult{User: me, Token: pair}, nil
}

// afterPhoneChanged 号码变了等于短信登录 / 找回密码的因子变了：所有设备上的应用重新登录、已建立的实时连接关闭
// （会话版本已在 claimPhone 里递增，旧的网页令牌随之失效），并给账号发一条站内通知。失败只记日志。
func (s *AuthService) afterPhoneChanged(before *model.User, phone string) {
	if s.oauthSessions != nil {
		if _, err := s.oauthSessions.EndUserSessions(before.ID, 0, model.OAuthSessionEndPhone); err != nil && logger.L != nil {
			logger.L.Error("end oauth sessions after phone change", "user_id", before.ID, "err", err)
		}
	}
	ws.H.RevalidateUser(before.ID)

	title, content := "手机号已绑定", fmt.Sprintf("你的账号已绑定手机号 %s，可用于短信登录和找回密码。", maskPhone(phone))
	if before.Phone != nil && *before.Phone != "" {
		title = "手机号已更换"
		content = fmt.Sprintf("你的账号绑定的手机号已从 %s 更换为 %s。", maskPhone(*before.Phone), maskPhone(phone))
	}
	content += "为了安全，其他设备上的登录和应用已退出。如果这不是你本人的操作，请立即修改密码并联系管理员。"
	if _, err := NewNotification(s.db).Send(NotificationSendInput{
		Target:   RecipientTarget{UserIDs: []uint{before.ID}},
		Title:    title,
		Content:  content,
		Category: PhoneChangeNotificationCategory,
	}); err != nil && logger.L != nil {
		logger.L.Warn("notify phone change", "user_id", before.ID, "err", err)
	}
}

// PhoneChangeNotificationCategory 绑定 / 换绑手机号的站内通知分类。
const PhoneChangeNotificationCategory = "account_security"

// claimPhone 写入号码并递增会话版本（同一条 UPDATE），旧的网页令牌立即失效。
func (s *AuthService) claimPhone(uid uint, phone string) error {
	var other model.User
	err := phoneLookup(s.db.Select("id"), phone).Where("id <> ?", uid).First(&other).Error
	if err == nil {
		return ErrSMSPhoneTaken
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	updates, err := model.PhoneUpdates(s.db, &phone)
	if err != nil {
		return err
	}
	updates["token_version"] = gorm.Expr("token_version + 1")
	if err := s.db.Model(&model.User{}).Where("id = ?", uid).Updates(updates).Error; err != nil {
		if isPhoneUniqueViolation(err) {
			return ErrSMSPhoneTaken
		}
		return err
	}
	return nil
}

func isPhoneUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "23505") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "UNIQUE constraint")
}

// 同一手机号（不分场景）两次发送至少间隔 smsSendInterval，由 Redis 冷却键控制；阿里云侧 Interval 须与之一致。
// 每天最多 SMSDailyLimit 条由数据库计数保证（见 auth_sms_quota.go），Redis 这里不再计次：
// 把次数上限设成永远够不着，只留冷却。Redis 不可用或登录成功清零都不会影响日上限。
const (
	smsSendLimit    = 1 << 20
	smsSendWindow   = time.Hour
	smsSendInterval = 120 * time.Second
)

// SMSRateLimitError 携带需等待的秒数，errors.Is(err, ErrSMSRateLimited) 仍成立。
type SMSRateLimitError struct {
	msg        string
	RetryAfter int
}

func (e *SMSRateLimitError) Error() string        { return e.msg }
func (e *SMSRateLimitError) Is(target error) bool { return target == ErrSMSRateLimited }

func takeSMSQuota(ctx context.Context, phone string) error {
	state, wait := rds.SMSQuotaTake(ctx, phone, smsSendLimit, smsSendWindow, smsSendInterval)
	secs := int((wait + time.Second - 1) / time.Second)
	switch state {
	case rds.SMSQuotaCooldown:
		return &SMSRateLimitError{msg: fmt.Sprintf("发送过于频繁，请 %d 秒后再试", secs), RetryAfter: secs}
	case rds.SMSQuotaExhausted:
		return &SMSRateLimitError{msg: "发送过于频繁，请稍后再试", RetryAfter: secs}
	}
	return nil
}

func randomUnusablePasswordHash() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hash.Password(hex.EncodeToString(b))
}
