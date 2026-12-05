package database

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 单商家系统：整个 PointShop 只为一个商家服务。
// 这里在启动时确保一条 code=default 的商家存在，并把 super-admin 自动登记为 owner。
//
// 业务/前端通过 service.MerchantService.GetDefault() 拿到它，
// 商品创建时 merchant_id 默认指向这一条。
const DefaultMerchantCode = "default"

func upsertDefaultMerchant(db *gorm.DB, ownerUserID uint) error {
	var m model.Merchant
	err := db.Where("code = ?", DefaultMerchantCode).First(&m).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		m = model.Merchant{
			Code:        DefaultMerchantCode,
			Name:        "PointShop",
			Description: "默认商家",
			ContactInfo: "{}",
			IsEnabled:   true,
		}
		if err := db.Create(&m).Error; err != nil {
			return err
		}
	case err != nil:
		return err
	}
	if ownerUserID == 0 {
		return nil
	}
	// 确保 owner 存在；已有 owner 则不动
	var owner model.MerchantMember
	err = db.Where("merchant_id = ? AND role = ?", m.ID, model.MerchantRoleOwner).
		First(&owner).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		mb := model.MerchantMember{
			MerchantID:  m.ID,
			UserID:      ownerUserID,
			Role:        model.MerchantRoleOwner,
			Permissions: "[]",
		}
		return db.Create(&mb).Error
	}
	return err
}
