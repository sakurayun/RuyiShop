package service

import (
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

type PermissionService struct{ db *gorm.DB }

func NewPermission(db *gorm.DB) *PermissionService { return &PermissionService{db: db} }

func (s *PermissionService) List() ([]model.Permission, error) {
	var ps []model.Permission
	err := s.db.Order("\"group\" asc, id asc").Find(&ps).Error
	return ps, err
}
