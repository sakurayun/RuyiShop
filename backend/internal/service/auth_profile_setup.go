package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 手机号验证码登录只能确认「这个号码是我的」，拿不到用户名、昵称和密码：
// findOrCreateByPhone 会把手机号直接塞进 username 占位，昵称留空，密码是一段随机不可用哈希。
// 这个文件提供一次性的「完善资料」入口，把三项必填一把写完，写完才放行进商城。

// UsernamePattern 用户名只允许英文字母、数字和下划线。
// 手机号本身（纯数字）也符合这个形状，所以「是不是占位用户名」由
// model.User.UsernameIsPhonePlaceholder 单独判断，不能只靠这个正则。
var UsernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,32}$`)

var (
	ErrUsernameFormat     = errors.New("用户名只能用英文字母、数字和下划线，长度 3-32 位")
	ErrUsernameIsPhone    = errors.New("用户名不能是手机号，请换一个")
	ErrNicknameIsPhone    = errors.New("昵称不能是手机号，请换一个")
	ErrUsernameTaken      = errors.New("该用户名已被占用，请换一个")
	ErrSetupNicknameEmpty = errors.New("请填写昵称")
	ErrSetupNicknameLong  = errors.New("昵称最多 64 个字符")
	ErrSetupPasswordLen   = errors.New("请设置 6-64 位的密码")
	ErrSetupUserNotFound  = errors.New("用户不存在")
	ErrProfileAlreadyDone = errors.New("资料已完善，无需重复设置")
	// ErrPasswordAlreadySet 已有密码的账号不能借「完善资料」改密码 —— 那里不校验原密码，
	// 拿到一次登录态就能把密码换掉。改密走 /me/password。
	ErrPasswordAlreadySet = errors.New("已设置过密码，如需修改请使用「修改密码」")
)

// ProfileAuth 本次资料写入请求的来源。网页 JWT 用零值。
type ProfileAuth struct {
	// ViaOAuth 请求来自应用（OAuth 令牌）：资料只能完善一次（之后用户名只读），
	// 头像只能用本人上传到 avatar 场景的文件。
	ViaOAuth bool
	// SessionID 应用的登录会话；应用首次设置密码要求它刚建立不久（见 ErrReauthRequired）。
	SessionID uint
	// ClientID 发起请求的应用；只有官方应用（IsFirstPartyClient）能经应用完善资料（写用户名与密码）。
	ClientID string
}

// ownAvatarFile 头像地址是否指向本人上传到 avatar 场景的文件。
// 应用只能这样设头像：不能挂任意外链（追踪像素、不当内容），也不能盗用别人的文件。
func (s *AuthService) ownAvatarFile(ctx context.Context, uid uint, url string) bool {
	ref, ok := strings.CutPrefix(url, "/api/v1/files/")
	if !ok || ref == "" || strings.ContainsAny(ref, "/?#") {
		return false
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.File{}).
		Where("public_id = ? AND owner_id = ? AND scene_code = ?", ref, uid, "avatar").
		Count(&n).Error; err != nil {
		return false
	}
	return n > 0
}

// ProfileSetupInput 完善资料引导提交的内容。头像可留空，其余三项必填。
type ProfileSetupInput struct {
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Password string `json:"password"`
	Avatar   string `json:"avatar"`
}

// CompleteProfile 一次性写入用户名、昵称、密码和可选头像，并标记引导完成。
//
// 这里刻意不递增 TokenVersion：ChangePassword 递增是为了踢掉改密前签发的旧会话，
// 而这是首次设置密码，除了当前这条会话本来就没有别的会话，递增只会把用户自己踢下线。
// 正因为不踢会话，这里只允许「首次」设置密码；已有密码的账号传了密码直接拒绝。
func (s *AuthService) CompleteProfile(ctx context.Context, userID uint, in ProfileSetupInput, auth ProfileAuth) (*model.User, error) {
	username := strings.TrimSpace(in.Username)
	nickname := strings.TrimSpace(in.Nickname)
	avatar := strings.TrimSpace(in.Avatar)

	var cur model.User
	if err := s.db.WithContext(ctx).First(&cur, userID).Error; err != nil {
		return nil, ErrSetupUserNotFound
	}
	if auth.ViaOAuth && !cur.ProfileIncomplete() {
		return nil, ErrProfileAlreadyDone
	}
	// 完善资料会写下登录用户名和密码：第三方应用（含店铺自建的商品客户端）写了就等于拿到了网页登录凭据。
	if !s.oauthClientFirstParty(ctx, auth.ViaOAuth, auth.ClientID) {
		return nil, ErrReauthRequired
	}

	if !UsernamePattern.MatchString(username) {
		return nil, ErrUsernameFormat
	}
	// 用户名/昵称都会对外展示，填成手机号等于自己把号码公开出去。
	// 拦任意手机号而不只是本人的，顺带挡住冒充他人号码的用法。
	if model.LooksLikePhone(username) {
		return nil, ErrUsernameIsPhone
	}
	if nickname == "" {
		return nil, ErrSetupNicknameEmpty
	}
	if model.LooksLikePhone(nickname) {
		return nil, ErrNicknameIsPhone
	}
	if len([]rune(nickname)) > 64 {
		return nil, ErrSetupNicknameLong
	}
	// 已经设过密码的用户（多为存量账号，只是缺昵称）留空即保持原密码不变；
	// 强制他们再设一次密码是没有道理的副作用。
	setPassword := in.Password != ""
	if setPassword && cur.PasswordSet {
		return nil, ErrPasswordAlreadySet
	}
	if !setPassword && !cur.PasswordSet {
		return nil, ErrSetupPasswordLen
	}
	if setPassword {
		if err := ValidateNewPassword(in.Password); err != nil {
			if errors.Is(err, ErrPasswordLength) {
				return nil, ErrSetupPasswordLen
			}
			return nil, err
		}
		if auth.ViaOAuth && !s.oauthSessionFresh(ctx, userID, auth.SessionID, auth.ClientID) {
			return nil, ErrReauthRequired
		}
	}
	if avatar != "" && !validAvatarURL(avatar) {
		return nil, ErrAvatarInvalid
	}
	if len(avatar) > 512 {
		return nil, ErrAvatarTooLong
	}
	if avatar != "" && auth.ViaOAuth && !s.ownAvatarFile(ctx, userID, avatar) {
		return nil, ErrAvatarInvalid
	}

	var hash []byte
	if setPassword {
		var err error
		hash, err = bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
	}

	var out model.User
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var u model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&u, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrSetupUserNotFound
			}
			return err
		}
		// 锁行后再确认一次：并发的另一次提交可能刚刚设好了密码。
		if setPassword && u.PasswordSet {
			return ErrPasswordAlreadySet
		}
		// 用户名全局唯一；换名时要排除自己，否则原样提交会撞到自己那一行。
		var taken int64
		if err := tx.Model(&model.User{}).Where("username = ? AND id <> ?", username, u.ID).Count(&taken).Error; err != nil {
			return err
		}
		if taken > 0 {
			return ErrUsernameTaken
		}
		now := time.Now()
		updates := map[string]any{
			"username":             username,
			"nickname":             nickname,
			"profile_completed_at": &now,
		}
		if setPassword {
			updates["password_hash"] = string(hash)
			updates["password_set"] = true
		}
		if avatar != "" {
			updates["avatar"] = avatar
		}
		if err := tx.Model(&model.User{}).Where("id = ?", u.ID).Updates(updates).Error; err != nil {
			if isUniqueViolation(err) {
				return ErrUsernameTaken
			}
			return err
		}
		return tx.First(&out, u.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ProfileSetupState 引导页进来时先问一次：还要不要填、能预填什么。
type ProfileSetupState struct {
	Required          bool   `json:"required"`
	Username          string `json:"username"`
	UsernameIsDefault bool   `json:"username_is_default"` // true 表示当前用户名是手机号占位值
	Nickname          string `json:"nickname"`
	Avatar            string `json:"avatar"`
	PasswordSet       bool   `json:"password_set"`
}

func (s *AuthService) ProfileSetupStatus(ctx context.Context, userID uint) (*ProfileSetupState, error) {
	var u model.User
	if err := s.db.WithContext(ctx).First(&u, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSetupUserNotFound
		}
		return nil, err
	}
	placeholder := u.UsernameIsPhonePlaceholder()
	state := &ProfileSetupState{
		Required:          u.ProfileIncomplete(),
		UsernameIsDefault: placeholder,
		Nickname:          u.Nickname,
		Avatar:            u.Avatar,
		PasswordSet:       u.PasswordSet,
	}
	// 占位用户名是手机号，回显等于把号码填进输入框，没必要也不合适。
	if !placeholder {
		state.Username = u.Username
	}
	return state, nil
}
