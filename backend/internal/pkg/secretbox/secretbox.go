// Package secretbox 把要落库的密钥（AWS Secret、CloudFront 私钥等）用 AES-256-GCM 加密成 "enc:v1:<base64>"。
// 密钥由 config.SettingsSecret() 从 jwt.secret 派生：手动更换 jwt.secret 后旧值无法解密，需要在后台重新填写
// （启动时自动轮换公开占位值会把 system_settings 里所有 enc:v1: 字段迁移到新密钥，见 database.ResealSettingSecrets，
// 因此新增加密字段请沿用「AAD = 设置项 key」的约定）。与 service/auth_sms_settings.go 里的格式一致。
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
)

const Prefix = "enc:v1:"

var (
	ErrNoKey     = errors.New("服务端未配置加密密钥，无法保存密钥")
	ErrBadFormat = errors.New("密钥存储格式无效，请在后台重新填写")
	ErrDecrypt   = errors.New("密钥无法解密（可能更换过 jwt.secret），请在后台重新填写")
)

// IsSealed 是否已经是加密格式。
func IsSealed(s string) bool { return strings.HasPrefix(s, Prefix) }

// Seal 加密；空串原样返回。aad 把密文绑定到用途（如设置项的 key），挪到别处用会解密失败。
func Seal(key []byte, plain, aad string) (string, error) {
	if plain == "" {
		return "", nil
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), []byte(aad))
	return Prefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open 解密；空串原样返回。
func Open(key []byte, stored, aad string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !IsSealed(stored) {
		return "", ErrBadFormat
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, Prefix))
	if err != nil {
		return "", ErrBadFormat
	}
	gcm, err := newGCM(key)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", ErrDecrypt
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(aad))
	if err != nil {
		return "", ErrDecrypt
	}
	return string(plain), nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, ErrNoKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}
