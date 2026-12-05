package model

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/pointshop/backend/internal/pkg/secretbox"
	"gorm.io/gorm"
)

const phoneProtectionName = "pointshop.phone-protection"
const phoneAAD = "pointshop/users/phone/v1"

// PhoneProtection 密钥跟随数据库实例，不在客户端、数据库或全局变量里保存。
type PhoneProtection struct{ encryptionKey, lookupKey []byte }

func NewPhoneProtection(key []byte) (*PhoneProtection, error) {
	if len(key) != 32 {
		return nil, errors.New("PHONE_DATA_KEY 必须为 32 字节随机密钥的 Base64 编码")
	}
	enc, err := hkdf.Key(sha256.New, key, nil, phoneAAD+"/encryption", 32)
	if err != nil {
		return nil, err
	}
	lookup, err := hkdf.Key(sha256.New, key, nil, phoneAAD+"/lookup", 32)
	if err != nil {
		return nil, err
	}
	return &PhoneProtection{encryptionKey: enc, lookupKey: lookup}, nil
}

func (*PhoneProtection) Name() string              { return phoneProtectionName }
func (*PhoneProtection) Initialize(*gorm.DB) error { return nil }

func PhoneProtectionFor(db *gorm.DB) (*PhoneProtection, error) {
	p, ok := db.Config.Plugins[phoneProtectionName].(*PhoneProtection)
	if !ok {
		return nil, errors.New("手机号存储密钥未配置")
	}
	return p, nil
}

func (p *PhoneProtection) Digest(phone string) string {
	mac := hmac.New(sha256.New, p.lookupKey)
	mac.Write([]byte(phone))
	return hex.EncodeToString(mac.Sum(nil))
}

func (p *PhoneProtection) Protect(phone string) (string, string, error) {
	if !MainlandPhonePattern.MatchString(phone) {
		return "", "", errors.New("手机号必须先规范化")
	}
	cipher, err := secretbox.Seal(p.encryptionKey, phone, phoneAAD)
	if err != nil {
		return "", "", err
	}
	return cipher, p.Digest(phone), nil
}

func (p *PhoneProtection) Open(cipher string) (string, error) {
	phone, err := secretbox.Open(p.encryptionKey, cipher, phoneAAD)
	if err != nil {
		return "", errors.New("手机号解密失败，请检查 PHONE_DATA_KEY")
	}
	if !MainlandPhonePattern.MatchString(phone) {
		return "", errors.New("手机号密文内容无效")
	}
	return phone, nil
}

// PhoneDigest 查询和配额使用同一 HMAC，不允许无密钥时退回普通 SHA256。
func PhoneDigest(db *gorm.DB, phone string) (string, error) {
	p, err := PhoneProtectionFor(db)
	if err != nil {
		return "", err
	}
	return p.Digest(phone), nil
}

// PhoneUpdates 供 GORM map 更新使用；同时清理或写入两列，避免摘要和密文失配。
func PhoneUpdates(db *gorm.DB, phone *string) (map[string]any, error) {
	if phone == nil || *phone == "" {
		return map[string]any{"phone": nil, "phone_hash": nil}, nil
	}
	p, err := PhoneProtectionFor(db)
	if err != nil {
		return nil, err
	}
	cipher, digest, err := p.Protect(*phone)
	if err != nil {
		return nil, err
	}
	return map[string]any{"phone": cipher, "phone_hash": digest}, nil
}

// BeforeSave 结构体和 map 更新都在落库前保护号码；显式密文也必须通过解密检查。
func (u *User) BeforeSave(tx *gorm.DB) error {
	if updates, ok := tx.Statement.Dest.(map[string]interface{}); ok {
		value, present := updates["phone"]
		if !present {
			return nil
		}
		if value == nil {
			updates["phone_hash"] = nil
			return nil
		}
		phone, ok := value.(string)
		if !ok {
			return errors.New("手机号更新类型无效")
		}
		if secretbox.IsSealed(phone) {
			p, err := PhoneProtectionFor(tx)
			if err != nil {
				return err
			}
			plain, err := p.Open(phone)
			if err != nil {
				return err
			}
			updates["phone_hash"] = p.Digest(plain)
			return nil
		}
		protected, err := PhoneUpdates(tx, &phone)
		if err != nil {
			return err
		}
		for key, val := range protected {
			updates[key] = val
		}
		return nil
	}
	if u.Phone == nil || *u.Phone == "" {
		u.PhoneCipher, u.PhoneHash = nil, nil
		return nil
	}
	p, err := PhoneProtectionFor(tx)
	if err != nil {
		return err
	}
	cipher, digest, err := p.Protect(*u.Phone)
	if err != nil {
		return err
	}
	u.PhoneCipher, u.PhoneHash = &cipher, &digest
	return nil
}

// AfterFind 只在内存还原号码，现有短信和掩码展示逻辑继续使用 Phone。
func (u *User) AfterFind(tx *gorm.DB) error {
	u.Phone = nil
	if u.PhoneCipher == nil || *u.PhoneCipher == "" {
		return nil
	}
	p, err := PhoneProtectionFor(tx)
	if err != nil {
		return err
	}
	phone, err := p.Open(*u.PhoneCipher)
	if err != nil {
		return err
	}
	if u.PhoneHash != nil && !hmac.Equal([]byte(*u.PhoneHash), []byte(p.Digest(phone))) {
		return errors.New("手机号摘要与密文不一致")
	}
	u.Phone = &phone
	return nil
}
