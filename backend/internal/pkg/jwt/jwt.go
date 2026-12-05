package jwt

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/pointshop/backend/internal/config"
)

type TokenType string

const (
	TypeAccess  TokenType = "access"
	TypeRefresh TokenType = "refresh"
)

type Claims struct {
	UserID   uint      `json:"uid"`
	Username string    `json:"uname"`
	Type     TokenType `json:"typ"`
	// Ver 绑定用户的 token_version。改密 / 禁用 / 管理员重置会递增用户的
	// token_version，使此前签发（Ver 落后）的 access/refresh token 立即失效。
	Ver int `json:"ver"`
	// RegisteredClaims.ID（jti）每个令牌随机生成，登出 / 刷新轮换按它吊销（见 RevocationKey）。
	jwt.RegisteredClaims
}

type Manager struct {
	secret     []byte
	accessTTL  time.Duration
	refreshTTL time.Duration
}

func New(cfg config.JWT) *Manager {
	return &Manager{
		secret:     []byte(cfg.Secret),
		accessTTL:  time.Duration(cfg.AccessTTLMin) * time.Minute,
		refreshTTL: time.Duration(cfg.RefreshTTLHour) * time.Hour,
	}
}

// jtiBytes jti 的随机字节数。
const jtiBytes = 16

func newJTI() (string, error) {
	b := make([]byte, jtiBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (m *Manager) issue(uid uint, name string, typ TokenType, ver int, ttl time.Duration) (string, error) {
	now := time.Now()
	jti, err := newJTI()
	if err != nil {
		return "", err
	}
	claims := &Claims{
		UserID:   uid,
		Username: name,
		Type:     typ,
		Ver:      ver,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        jti,
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			Subject:   "pointshop",
		},
	}
	t := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return t.SignedString(m.secret)
}

type Pair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (m *Manager) Issue(uid uint, name string, ver int) (Pair, error) {
	a, err := m.issue(uid, name, TypeAccess, ver, m.accessTTL)
	if err != nil {
		return Pair{}, err
	}
	r, err := m.issue(uid, name, TypeRefresh, ver, m.refreshTTL)
	if err != nil {
		return Pair{}, err
	}
	return Pair{AccessToken: a, RefreshToken: r, ExpiresIn: int64(m.accessTTL.Seconds())}, nil
}

// MaxTokenLen 网页 JWT（access / refresh）以及其他 Bearer 令牌的长度上限。本站签发的令牌都不到 1 KiB；
// 超长的值在查黑名单（会把整个值当 Redis key 发出去）和解析之前直接拒绝。
const MaxTokenLen = 8 << 10

// ErrTokenTooLong 令牌超过 MaxTokenLen。
var ErrTokenTooLong = errors.New("token too long")

// errNonCanonicalSignature 签名段不是规范的 base64url 写法（例如夹了换行）。
var errNonCanonicalSignature = errors.New("token signature not canonical")

// TooLong 令牌超过 MaxTokenLen，调用方应直接按无效令牌处理。
func TooLong(token string) bool { return len(token) > MaxTokenLen }

// parser 严格 base64（签名段末位字符的多余比特不能随意改写），只认 HS256。
var parser = jwt.NewParser(jwt.WithStrictDecoding(), jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))

func (m *Manager) Parse(token string) (*Claims, error) {
	if TooLong(token) {
		return nil, ErrTokenTooLong
	}
	parsed, err := parser.ParseWithClaims(token, &Claims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return m.secret, nil
	})
	if err != nil {
		return nil, err
	}
	c, ok := parsed.Claims.(*Claims)
	if !ok || !parsed.Valid {
		return nil, errors.New("invalid token")
	}
	// 严格 base64 仍会跳过 \r\n：签名段必须与解码出的字节重新编码后一字不差，同一个令牌只认一种写法。
	if i := strings.LastIndexByte(token, '.'); i < 0 || token[i+1:] != base64.RawURLEncoding.EncodeToString(parsed.Signature) {
		return nil, errNonCanonicalSignature
	}
	return c, nil
}

// RevocationKey 令牌在黑名单里的标识，与令牌的字符串写法无关：
//   - 带 jti：jti:<jti>；
//   - 不带 jti 的旧令牌：sig:<sha256(header.payload.规范签名)>，签名段先解码再按 base64url 重新编码，
//     换一种编码（末位多余比特、夹换行）得到的是同一个键。
//
// 不验签：只用于写 / 查黑名单，调用方仍须用 Parse 校验令牌本身（header.payload 改一个字节签名就对不上）。
// 无法拆解的值返回空串。
func RevocationKey(token string) string {
	if TooLong(token) {
		return ""
	}
	header, rest, ok := strings.Cut(token, ".")
	if !ok {
		return ""
	}
	payload, sig, ok := strings.Cut(rest, ".")
	if !ok || strings.Contains(sig, ".") {
		return ""
	}
	if raw, err := base64.RawURLEncoding.DecodeString(payload); err == nil {
		var body struct {
			ID string `json:"jti"`
		}
		if json.Unmarshal(raw, &body) == nil && body.ID != "" {
			return "jti:" + body.ID
		}
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(header + "." + payload + "." + base64.RawURLEncoding.EncodeToString(sigBytes)))
	return "sig:" + hex.EncodeToString(sum[:])
}

// IsLegacyRevocationKey 键是否属于不带 jti 的旧令牌（升级前它们的黑名单按原始字符串记录）。
func IsLegacyRevocationKey(key string) bool { return strings.HasPrefix(key, "sig:") }
