package service

import (
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// phoneLookup 号码匹配仅使用带密钥摘要，原始号码不进入 SQL 参数。
func phoneLookup(db *gorm.DB, phone string) *gorm.DB {
	digest, err := model.PhoneDigest(db, phone)
	q := db.Where("phone_hash = ?", digest)
	if err != nil {
		q.AddError(err)
	}
	return q
}

// phoneSearchDigest 后台只支持完整号码查询；非号码关键字仍按用户名等字段查找。
func phoneSearchDigest(db *gorm.DB, raw string) string {
	phone, err := NormalizeMainlandPhone(raw)
	if err != nil {
		return ""
	}
	digest, err := model.PhoneDigest(db, phone)
	if err != nil {
		db.AddError(err)
	}
	return digest
}
