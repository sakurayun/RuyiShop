package middleware

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"gorm.io/gorm"
)

// 商家成员守卫 —— PR-1 真实实现。
//
//	owner / admin → read & write 通过
//	staff         → 仅 read 通过；write 返回 404（避免暴露资源存在）
//	super-admin   → 始终穿透
//	非成员且非 super-admin → 404
//
// 设计参见 §6.3 / §13.7。

const (
	MallActionRead  = "read"
	MallActionWrite = "write"

	CtxMallMembership = "ctx_mall_membership" // *model.MerchantMember；handler 可取出做后续判定
)

// MallMerchantGuard URL :paramName 是商家 id（默认 "merchantId"）。
func MallMerchantGuard(db *gorm.DB, paramName string, action string) gin.HandlerFunc {
	if paramName == "" {
		paramName = "merchantId"
	}
	return func(c *gin.Context) {
		uid := CurrentUserID(c)
		if uid == 0 {
			response.Unauthorized(c, "not authenticated")
			return
		}
		idStr := c.Param(paramName)
		mid64, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil || mid64 == 0 {
			response.NotFound(c, "merchant not found")
			return
		}
		merchantID := uint(mid64)

		if isSuperAdmin(db, uid) {
			response.MarkStaff(c)
			c.Next()
			return
		}

		mb, err := loadMembership(db, merchantID, uid)
		if err != nil {
			response.ServerError(c, err.Error())
			return
		}
		if mb == nil {
			response.NotFound(c, "merchant not found")
			return
		}
		if !roleAllows(mb.Role, action) {
			response.NotFound(c, "merchant not found")
			return
		}
		c.Set(CtxMallMembership, mb)
		response.MarkStaff(c)
		c.Next()
	}
}

// MallProductMerchantGuard URL :paramName 是 product id；先查 product.merchant_id 再回落判定。
func MallProductMerchantGuard(db *gorm.DB, paramName string, action string) gin.HandlerFunc {
	if paramName == "" {
		paramName = "id"
	}
	return func(c *gin.Context) {
		uid := CurrentUserID(c)
		if uid == 0 {
			response.Unauthorized(c, "not authenticated")
			return
		}
		idStr := c.Param(paramName)
		pid64, err := strconv.ParseUint(idStr, 10, 64)
		if err != nil || pid64 == 0 {
			response.NotFound(c, "product not found")
			return
		}
		var p model.Product
		err = db.Select("id, merchant_id").First(&p, uint(pid64)).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				response.NotFound(c, "product not found")
				return
			}
			response.ServerError(c, err.Error())
			return
		}

		if isSuperAdmin(db, uid) {
			response.MarkStaff(c)
			c.Next()
			return
		}
		mb, err := loadMembership(db, p.MerchantID, uid)
		if err != nil {
			response.ServerError(c, err.Error())
			return
		}
		if mb == nil || !roleAllows(mb.Role, action) {
			response.NotFound(c, "product not found")
			return
		}
		c.Set(CtxMallMembership, mb)
		response.MarkStaff(c)
		c.Next()
	}
}

// CurrentMembership 在守卫通过后，handler 中读取已加载的成员记录。
// super-admin 穿透时返回 nil（调用方需自行处理）。
func CurrentMembership(c *gin.Context) *model.MerchantMember {
	v, _ := c.Get(CtxMallMembership)
	mb, _ := v.(*model.MerchantMember)
	return mb
}

func isSuperAdmin(db *gorm.DB, uid uint) bool {
	var count int64
	err := db.Table("users u").
		Joins("JOIN user_roles ur ON ur.user_id = u.id").
		Joins("JOIN roles r ON r.id = ur.role_id").
		Where("u.id = ? AND r.code = ?", uid, model.RoleSuperAdmin).
		Count(&count).Error
	return err == nil && count > 0
}

func loadMembership(db *gorm.DB, merchantID, userID uint) (*model.MerchantMember, error) {
	var mb model.MerchantMember
	err := db.Where("merchant_id = ? AND user_id = ?", merchantID, userID).First(&mb).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &mb, nil
}

func roleAllows(role, action string) bool {
	switch action {
	case MallActionRead:
		return role == model.MerchantRoleOwner ||
			role == model.MerchantRoleAdmin ||
			role == model.MerchantRoleStaff
	case MallActionWrite:
		return role == model.MerchantRoleOwner || role == model.MerchantRoleAdmin
	}
	return false
}
