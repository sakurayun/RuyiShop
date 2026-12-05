package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/legal"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/aliyuncaptcha"
	"github.com/pointshop/backend/internal/pkg/dypns"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/mailcode"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/gorm"
)

// BootstrapFirstUserFn 由 main 在装配阶段注入到 AuthService。
// 给定运行中的事务 + 新建用户 ID，应在同一事务里完成：
//  1. 把 super-admin 角色挂上
//  2. 创建/补齐默认商家 owner
//  3. （可选）种入示例商品
//
// 任何步骤失败应返回 error 让 Register 整体回滚。
type BootstrapFirstUserFn func(tx *gorm.DB, userID uint) error

type AuthService struct {
	emailSMTP     mailcode.Config
	emailSettings *EmailSettingsService
	db            *gorm.DB
	jm            *jwt.Manager
	bootstrap     BootstrapFirstUserFn // 注入；nil 时即使首位用户也不会被自动提升
	sms           dypns.Client
	// smsSettings 后台可改的短信/人机验证配置；设置后优先于 sms（sms 仅供单测注入）。
	smsSettings *SMSSettingsService
	// captcha 单测注入的人机验证器；生产由 smsSettings 按后台配置构建。
	captcha aliyuncaptcha.Verifier
	// attemptStore 验证码 / 密码失败计数；nil 时用 Redis（不可用时退回进程内）。
	attemptStore attemptStore
	// oauthSessions 改密 / 重置密码时结束该用户的 OAuth 登录会话；nil 时跳过（单测）。
	oauthSessions OAuthSessionEnder
	// legal 当前协议版本（用户登录时同意的版本）；nil 时用打包默认正文的版本（单测）。
	legal *LegalService
}

// OAuthSessionEnder 由 OAuthService 实现：密码变更后让其它设备上的应用重新登录。
type OAuthSessionEnder interface {
	EndUserSessions(userID, exceptSessionID uint, reason string) (int64, error)
}

// SetOAuthSessionEnder 注入 OAuth 会话结束器（router 装配时调用）。
func (s *AuthService) SetOAuthSessionEnder(v OAuthSessionEnder) { s.oauthSessions = v }

func NewAuth(db *gorm.DB, jm *jwt.Manager) *AuthService { return &AuthService{db: db, jm: jm} }

// SetBootstrapFirstUser 注入"首位用户自动提升为超管"流水线。
// main.go 在 BuildDeps 之后调用一次：authSvc.SetBootstrapFirstUser(database.BootstrapFirstUser)
func (s *AuthService) SetBootstrapFirstUser(fn BootstrapFirstUserFn) {
	s.bootstrap = fn
}

type RegisterInput struct {
	Username string `json:"username" binding:"required,min=3,max=32"`
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required,min=6,max=64"`
	Nickname string `json:"nickname"`
}

// RegisterResult 是 Register 的返回；GrantedSuperAdmin=true 表示本次注册因为是
// 历史首位用户而被自动提升为超管，前端可以据此 toast 强调。
type RegisterResult struct {
	User              *model.User
	GrantedSuperAdmin bool
}

// ErrRegistrationClosed 已有用户后，用户名 / 邮箱注册对公众关闭（只用于首位用户初始化；
// 之后的新账号走手机号验证码登录自动注册，或由管理员创建）。HTTP 403。
var ErrRegistrationClosed = errors.New("注册入口已对公众关闭")

// Register 只用于首位用户初始化：users 表为空（首次部署）时创建该用户，自动提升为
// 超级管理员并初始化默认商家 + 示例商品。已有任何用户时返回 ErrRegistrationClosed。
//
// 并发正确性：整个流程在 Postgres 事务内执行，并先取一把 advisory 事务锁
// (`pg_advisory_xact_lock`)；同一时刻只有一个事务能跑到 count 判断，
// 所以"两人同时第一次注册"只有一个能成功。
func (s *AuthService) Register(in RegisterInput) (*RegisterResult, error) {
	if hasAny, err := s.HasAnyUser(context.Background()); err != nil {
		return nil, err
	} else if hasAny {
		return nil, ErrRegistrationClosed
	}
	var existing model.User
	if err := s.db.Where("username = ? OR email = ?", in.Username, in.Email).First(&existing).Error; err == nil {
		return nil, errors.New("用户名或邮箱已被占用")
	}
	hp, err := hash.Password(in.Password)
	if err != nil {
		return nil, err
	}

	result := &RegisterResult{}
	txErr := s.db.Transaction(func(tx *gorm.DB) error {
		// 整个 "Bootstrap 首位用户" 决策受同一个 advisory lock 串行化。
		// key 用一个稳定的 hash；选 0xB007 ("BOOT") 便于排查。
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", int64(0xB007)).Error; err != nil {
			return err
		}
		// 锁内再确认一次：并发的另一次注册可能刚刚建好首位用户。
		var before int64
		if err := tx.Model(&model.User{}).Limit(1).Count(&before).Error; err != nil {
			return err
		}
		if before > 0 {
			return ErrRegistrationClosed
		}

		u := &model.User{
			Username:     in.Username,
			Email:        in.Email,
			PasswordHash: hp,
			Nickname:     in.Nickname,
			Status:       model.UserStatusActive,
		}
		if err := tx.Create(u).Error; err != nil {
			return err
		}
		result.User = u

		var total int64
		if err := tx.Model(&model.User{}).Count(&total).Error; err != nil {
			return err
		}
		if total == 1 && s.bootstrap != nil {
			// 该用户是真正意义上的首位 → 接管 super-admin + 默认商家 + 示例商品
			if err := s.bootstrap(tx, u.ID); err != nil {
				return err
			}
			result.GrantedSuperAdmin = true
		}
		if err := GrantRegisteredAppLicenses(tx, u.ID); err != nil {
			return err
		}
		return nil
	})
	if txErr != nil {
		return nil, txErr
	}
	if result.GrantedSuperAdmin {
		logger.L.Warn("first user registered: granted super-admin",
			"user_id", result.User.ID,
			"username", result.User.Username,
		)
	}
	return result, nil
}

// HasAnyUser 给公开的 bootstrap-status 接口用：判断 users 表是否非空。
func (s *AuthService) HasAnyUser(ctx context.Context) (bool, error) {
	var total int64
	if err := s.db.WithContext(ctx).Model(&model.User{}).Limit(1).Count(&total).Error; err != nil {
		return false, err
	}
	return total > 0, nil
}

type LoginInput struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	// AgreeTerms 登录页勾选了《用户协议》《隐私政策》：记下同意的版本。
	AgreeTerms bool `json:"agree_terms"`
}

// Login 网页密码登录：只认用户名（应用内登录另走 AuthenticatePassword(allowPhone=true)）。
func (s *AuthService) Login(in LoginInput) (*model.User, jwt.Pair, error) {
	ctx := context.Background()
	u, err := s.AuthenticatePassword(ctx, in.Username, in.Password, false)
	if err != nil {
		return nil, jwt.Pair{}, err
	}
	pair, err := s.jm.Issue(u.ID, u.Username, u.TokenVersion)
	if err != nil {
		return nil, jwt.Pair{}, err
	}
	s.markLoggedIn(ctx, u)
	if in.AgreeTerms {
		s.RecordTermsAccepted(ctx, u)
	}
	return u, pair, nil
}

// RecordTermsAccepted 记下用户同意的《用户协议》《隐私政策》版本与时间（登录时勾选了同意）。
// best-effort：记录失败不影响登录。
func (s *AuthService) RecordTermsAccepted(ctx context.Context, u *model.User) {
	if u == nil {
		return
	}
	version := s.TermsVersion(ctx)
	// 后台还没有编写协议（版本为空）：没有可同意的版本，不记录、也不覆盖之前记下的版本。
	if version == "" || u.TermsVersion == version {
		return
	}
	now := time.Now()
	if err := s.db.WithContext(ctx).Model(&model.User{}).Where("id = ?", u.ID).
		Updates(map[string]any{"terms_version": version, "terms_accepted_at": &now}).Error; err == nil {
		u.TermsVersion, u.TermsAcceptedAt = version, &now
	}
}

// TermsVersion 当前协议版本（后台可编辑，见 LegalService）；未注入或还没有正文时为空串。
func (s *AuthService) TermsVersion(ctx context.Context) string {
	if s.legal != nil {
		return s.legal.CurrentVersion(ctx)
	}
	return legal.DefaultVersion
}

// SetLegal 注入协议服务（router 装配时调用）。
func (s *AuthService) SetLegal(v *LegalService) { s.legal = v }

// markLoggedIn 登录成功后的收尾：写 last_login_at（best-effort，失败不阻塞登录），
// 并清掉该号码的短信冷却与计数。
func (s *AuthService) markLoggedIn(ctx context.Context, u *model.User) {
	now := time.Now()
	_ = s.db.Model(&model.User{}).Where("id = ?", u.ID).Update("last_login_at", &now).Error
	u.LastLoginAt = &now
	if u.Phone != nil {
		if digest, err := model.PhoneDigest(s.db, *u.Phone); err == nil {
			rds.SMSQuotaReset(ctx, digest)
		}
	}
}

// ErrRefreshUnavailable 刷新令牌时服务端临时出错（数据库等）：不是登录失效，客户端不能因此把用户登出（503）。
var ErrRefreshUnavailable = errors.New("服务暂时不可用，请稍后再试")

func (s *AuthService) Refresh(ctx context.Context, refreshToken string) (jwt.Pair, error) {
	// 超长的值在查黑名单（整个值进 Redis）和解析之前拒绝。
	if jwt.TooLong(refreshToken) {
		return jwt.Pair{}, errors.New("refresh token 无效")
	}
	if rds.IsBlacklisted(ctx, refreshToken) {
		return jwt.Pair{}, errors.New("refresh token invalid")
	}
	c, err := s.jm.Parse(refreshToken)
	if err != nil || c.Type != jwt.TypeRefresh {
		return jwt.Pair{}, errors.New("refresh token 无效")
	}
	var u model.User
	if err := s.db.Select("id", "username", "status", "token_version").First(&u, c.UserID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return jwt.Pair{}, errors.New("refresh token invalid")
		}
		if logger.L != nil {
			logger.L.Warn("auth refresh: load user failed", "user", c.UserID, "err", err)
		}
		return jwt.Pair{}, ErrRefreshUnavailable
	}
	if u.Status != model.UserStatusActive {
		return jwt.Pair{}, errors.New("refresh token invalid")
	}
	// 会话版本比对：改密 / 重置后旧 refresh token 立即失效。
	if c.Ver != u.TokenVersion {
		return jwt.Pair{}, errors.New("refresh token invalid")
	}
	pair, err := s.jm.Issue(u.ID, u.Username, u.TokenVersion)
	if err != nil {
		if logger.L != nil {
			logger.L.Warn("auth refresh: issue token failed", "user", u.ID, "err", err)
		}
		return jwt.Pair{}, ErrRefreshUnavailable
	}
	// 轮换：作废刚用过的 refresh token（拉黑至其原过期时刻），防止同一 refresh
	// token 被重复使用；若被重放（已拉黑）会在上面的 IsBlacklisted 处被拒。
	if c.ExpiresAt != nil {
		if ttl := time.Until(c.ExpiresAt.Time); ttl > 0 {
			_ = rds.Blacklist(ctx, refreshToken, ttl)
		}
	}
	return pair, nil
}

type ResetPasswordInput struct {
	Username    string `json:"username" binding:"required"`
	Email       string `json:"email" binding:"required,email"`
	NewPassword string `json:"new_password" binding:"required,min=6,max=64"`
}

// ResetPassword 禁用公开直改密码流程。
// 旧实现仅凭 username + email 即可覆盖密码，无法证明账号所有权。
func (s *AuthService) ResetPassword(in ResetPasswordInput) error {
	// 公开直改密码接口已停用：仅凭用户名和邮箱不足以证明账号所有权。
	// 后续如恢复该能力，必须接入短期一次性验证码/重置令牌，并在成功后吊销旧会话。
	return ErrPasswordResetDisabled
}

type ChangePasswordInput struct {
	// OldPassword 仅当用户已设置密码时必填；B 站登录用户首次设置可留空。
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password" binding:"required,min=6,max=64"`
}

var (
	ErrOldPasswordRequired   = errors.New("请填写原密码")
	ErrOldPasswordWrong      = errors.New("原密码不正确")
	ErrSamePassword          = errors.New("新密码不能与原密码相同")
	ErrChangePwdUserNotFound = errors.New("用户不存在")
	ErrPasswordResetDisabled = errors.New("公开密码重置已停用，请登录后修改密码或联系管理员处理")
	ErrNicknameTooLong       = errors.New("用户名最多 64 个字符")
	ErrAvatarTooLong         = errors.New("头像地址过长")
	ErrAvatarInvalid         = errors.New("头像地址不支持")
	// ErrReauthRequired 应用（OAuth）设置 / 修改密码、完善资料只对官方应用开放，且首次设置密码要求刚登录不久：
	// 防止第三方应用或被盗的令牌给账号设上密码、再拿密码登录把账号据为己有。HTTP 403 + CodeReauthRequired。
	ErrReauthRequired = errors.New("为了账号安全，请重新登录后再设置密码")
)

// PasswordAuth 本次改密 / 设密请求的来源。网页 JWT 用零值。
type PasswordAuth struct {
	// ViaOAuth 请求来自应用（OAuth 令牌）。
	ViaOAuth bool
	// SessionID 应用的登录会话；改密后保留这台设备，结束其余设备。
	SessionID uint
	// ClientID 发起请求的应用；只有官方应用（IsFirstPartyClient）能经应用设置 / 修改密码。
	ClientID string
}

// OAuthPasswordFreshness 应用首次设置密码时，它的登录会话最多建立了多久。
// 刷新令牌轮换沿用原会话，所以这里看的是「多久前真正登录过」，而不是令牌多新。
const OAuthPasswordFreshness = 30 * time.Minute

// oauthSessionFresh 会话属于该用户与该应用、仍在线，且在 OAuthPasswordFreshness 内建立。
func (s *AuthService) oauthSessionFresh(ctx context.Context, uid, sessionID uint, clientID string) bool {
	if sessionID == 0 || clientID == "" {
		return false
	}
	var sess model.OAuthSession
	if err := s.db.WithContext(ctx).Select("id", "user_id", "client_id", "created_at", "ended_at").First(&sess, sessionID).Error; err != nil {
		return false
	}
	return sess.UserID == uid && sess.ClientID == clientID && sess.EndedAt == nil &&
		time.Since(sess.CreatedAt) <= OAuthPasswordFreshness
}

// oauthClientFirstParty 经应用写密码 / 用户名的请求，发起方必须是官方应用；网页请求不受限。
func (s *AuthService) oauthClientFirstParty(ctx context.Context, viaOAuth bool, clientID string) bool {
	return !viaOAuth || IsFirstPartyClientID(s.db.WithContext(ctx), clientID)
}

// endOAuthSessions 密码变了：其它设备上的应用都要重新登录。失败只记日志，不影响改密本身。
func (s *AuthService) endOAuthSessions(uid, exceptSessionID uint) {
	if s.oauthSessions == nil {
		return
	}
	if _, err := s.oauthSessions.EndUserSessions(uid, exceptSessionID, model.OAuthSessionEndPassword); err != nil {
		logger.L.Error("end oauth sessions after password change", "user_id", uid, "err", err)
	}
}

// VerifyPassword 校验当前用户的密码是否匹配（用于敏感操作的二次确认，例如轮换水印密钥）。
//
// 仅当用户已通过 /me/password 设置过密码（PasswordSet=true）时才允许校验：
// 否则该用户没有可对比的口令，应当先去设密码。
func (s *AuthService) VerifyPassword(uid uint, password string) error {
	var u model.User
	if err := s.db.Where("id = ?", uid).First(&u).Error; err != nil {
		return ErrChangePwdUserNotFound
	}
	if !u.PasswordSet {
		return ErrOldPasswordRequired
	}
	if !hash.Verify(u.PasswordHash, password) {
		return ErrOldPasswordWrong
	}
	return nil
}

// ChangePassword 登录用户主动修改 / 设置密码。
//   - 已设置过密码（u.PasswordSet=true）：必须校验旧密码。
//   - 未设置（B 站登录账号首次设密码）：跳过旧密码校验。
//
// 成功后将 PasswordSet 置为 true。修改（而非首次设置）后，该用户其它设备上的应用会话全部结束，
// 只保留发起修改的这台（auth.SessionID）。
func (s *AuthService) ChangePassword(uid uint, in ChangePasswordInput, auth PasswordAuth) error {
	var u model.User
	if err := s.db.Where("id = ?", uid).First(&u).Error; err != nil {
		return ErrChangePwdUserNotFound
	}
	if err := ValidateNewPassword(in.NewPassword); err != nil {
		return err
	}
	ctx := context.Background()
	// 第三方应用（含店铺自建的商品客户端）不能经 profile:write 设置或修改密码：它会因此知道用户的密码。
	if !s.oauthClientFirstParty(ctx, auth.ViaOAuth, auth.ClientID) {
		return ErrReauthRequired
	}
	if !u.PasswordSet && auth.ViaOAuth && !s.oauthSessionFresh(ctx, uid, auth.SessionID, auth.ClientID) {
		return ErrReauthRequired
	}
	if u.PasswordSet {
		if in.OldPassword == "" {
			return ErrOldPasswordRequired
		}
		if !hash.Verify(u.PasswordHash, in.OldPassword) {
			return ErrOldPasswordWrong
		}
		if in.OldPassword == in.NewPassword {
			return ErrSamePassword
		}
	}
	hp, err := hash.Password(in.NewPassword)
	if err != nil {
		return err
	}
	// 递增 token_version：使改密前签发的所有 access/refresh token 立即失效。
	if err := s.db.Model(&u).Updates(map[string]any{
		"password_hash": hp,
		"password_set":  true,
		"token_version": gorm.Expr("token_version + 1"),
	}).Error; err != nil {
		return err
	}
	if u.PasswordSet {
		s.endOAuthSessions(uid, auth.SessionID)
	}
	return nil
}

type UpdateProfileInput struct {
	Nickname *string `json:"nickname"`
	Avatar   *string `json:"avatar"`
}

// UpdateProfile 当前用户改展示名与头像。不接受、也不写入 username / id。
// 应用（auth.ViaOAuth）只能把头像设成本人上传到 avatar 场景的文件。
func (s *AuthService) UpdateProfile(uid uint, in UpdateProfileInput, auth ProfileAuth) (*model.User, error) {
	var u model.User
	if err := s.db.Where("id = ?", uid).First(&u).Error; err != nil {
		return nil, ErrChangePwdUserNotFound
	}
	updates, err := normalizeProfileUpdate(in)
	if err != nil {
		return nil, err
	}
	if av, ok := updates["avatar"].(string); ok && av != "" && auth.ViaOAuth &&
		!s.ownAvatarFile(context.Background(), uid, av) {
		return nil, ErrAvatarInvalid
	}
	if len(updates) == 0 {
		return s.Me(uid)
	}
	if err := s.db.Model(&u).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.Me(uid)
}

func normalizeProfileUpdate(in UpdateProfileInput) (map[string]any, error) {
	updates := map[string]any{}
	if in.Nickname != nil {
		nick := strings.TrimSpace(*in.Nickname)
		if utf8.RuneCountInString(nick) > 64 {
			return nil, ErrNicknameTooLong
		}
		// 昵称对外展示，填成手机号等于自己把号码公开出去。
		if model.LooksLikePhone(nick) {
			return nil, ErrNicknameIsPhone
		}
		updates["nickname"] = nick
	}
	if in.Avatar != nil {
		av := strings.TrimSpace(*in.Avatar)
		if len(av) > 512 {
			return nil, ErrAvatarTooLong
		}
		if !validAvatarURL(av) {
			return nil, ErrAvatarInvalid
		}
		updates["avatar"] = av
	}
	return updates, nil
}

func validAvatarURL(s string) bool {
	if s == "" {
		return true
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(lower, "data:") ||
		strings.HasPrefix(lower, "vbscript:") {
		return false
	}
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return true
	}
	return strings.HasPrefix(s, "/api/v1/files/")
}

func (s *AuthService) Me(uid uint) (*model.User, error) {
	var u model.User
	if err := s.db.Preload("Roles.Permissions").Preload("Groups").Where("id = ?", uid).First(&u).Error; err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *AuthService) Memberships(uid uint) ([]MerchantMembershipView, error) {
	return NewMallMerchant(s.db).ListMembershipsForUser(uid)
}
