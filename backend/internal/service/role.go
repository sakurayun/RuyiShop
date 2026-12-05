package service

import (
	"context"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

type RoleService struct{ db *gorm.DB }

func NewRole(db *gorm.DB) *RoleService { return &RoleService{db: db} }

type RoleInput struct {
	Code        string `json:"code" binding:"required"`
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
}

func (s *RoleService) List() ([]model.Role, error) {
	var roles []model.Role
	err := s.db.Preload("Permissions").Order("id asc").Find(&roles).Error
	return roles, err
}

func (s *RoleService) Get(id uint) (*model.Role, error) {
	var r model.Role
	err := s.db.Preload("Permissions").First(&r, id).Error
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *RoleService) Create(in RoleInput) (*model.Role, error) {
	r := &model.Role{Code: in.Code, Name: in.Name, Description: in.Description}
	if err := s.db.Create(r).Error; err != nil {
		return nil, err
	}
	return r, nil
}

func (s *RoleService) Update(id uint, in RoleInput) (*model.Role, error) {
	var r model.Role
	if err := s.db.First(&r, id).Error; err != nil {
		return nil, err
	}
	if r.Sensitive {
		return nil, ErrSensitiveRoleImmutable
	}
	r.Code = in.Code
	r.Name = in.Name
	r.Description = in.Description
	if err := s.db.Save(&r).Error; err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *RoleService) Delete(id uint) error {
	var r model.Role
	if err := s.db.First(&r, id).Error; err != nil {
		return err
	}
	if r.Sensitive {
		return ErrSensitiveRoleImmutable
	}
	return s.db.Select("Permissions", "Menus").Delete(&r).Error
}

// AssignPermissions 修改某角色的权限。
// 若该角色为敏感角色，操作者必须是 super-admin 本人（委托请求不算，NV-09）。
func (s *RoleService) AssignPermissions(ctx context.Context, operatorID, roleID uint, permIDs []uint) error {
	var r model.Role
	if err := s.db.First(&r, roleID).Error; err != nil {
		return err
	}
	if r.Sensitive {
		isSuper, err := IsSuperAdminDirect(ctx, s.db, operatorID)
		if err != nil {
			return err
		}
		if !isSuper {
			return ErrForbiddenSensitiveRole
		}
	}
	perms := make([]model.Permission, 0, len(permIDs))
	if len(permIDs) > 0 {
		if err := s.db.Where("id IN ?", permIDs).Find(&perms).Error; err != nil {
			return err
		}
	}
	if err := s.db.Model(&r).Association("Permissions").Replace(&perms); err != nil {
		return err
	}
	// 拥有该角色的所有用户：通知刷新
	notifyUsersOfRole(s.db, roleID, ws.EventPermsChanged)
	return nil
}
