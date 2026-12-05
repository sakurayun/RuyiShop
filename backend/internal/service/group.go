package service

import (
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

type GroupService struct{ db *gorm.DB }

func NewGroup(db *gorm.DB) *GroupService { return &GroupService{db: db} }

type GroupInput struct {
	Code        string `json:"code" binding:"required"`
	Name        string `json:"name" binding:"required"`
	Description string `json:"description"`
}

func (s *GroupService) List() ([]model.UserGroup, error) {
	var gs []model.UserGroup
	err := s.db.Preload("Roles").Preload("Users").Order("id asc").Find(&gs).Error
	return gs, err
}

func (s *GroupService) Get(id uint) (*model.UserGroup, error) {
	var g model.UserGroup
	err := s.db.Preload("Roles").Preload("Users").First(&g, id).Error
	if err != nil {
		return nil, err
	}
	return &g, nil
}

func (s *GroupService) Create(in GroupInput) (*model.UserGroup, error) {
	g := &model.UserGroup{Code: in.Code, Name: in.Name, Description: in.Description}
	if err := s.db.Create(g).Error; err != nil {
		return nil, err
	}
	return g, nil
}

func (s *GroupService) Update(id uint, in GroupInput) (*model.UserGroup, error) {
	var g model.UserGroup
	if err := s.db.First(&g, id).Error; err != nil {
		return nil, err
	}
	g.Code = in.Code
	g.Name = in.Name
	g.Description = in.Description
	if err := s.db.Save(&g).Error; err != nil {
		return nil, err
	}
	return &g, nil
}

func (s *GroupService) Delete(id uint) error {
	return s.db.Select("Roles", "Users").Delete(&model.UserGroup{Base: model.Base{ID: id}}).Error
}

func (s *GroupService) AssignUsers(groupID uint, userIDs []uint) error {
	var g model.UserGroup
	if err := s.db.First(&g, groupID).Error; err != nil {
		return err
	}
	users := make([]model.User, 0, len(userIDs))
	if len(userIDs) > 0 {
		if err := s.db.Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return err
		}
	}
	return s.db.Model(&g).Association("Users").Replace(&users)
}

func (s *GroupService) AssignRoles(groupID uint, roleIDs []uint) error {
	var g model.UserGroup
	if err := s.db.First(&g, groupID).Error; err != nil {
		return err
	}
	roles := make([]model.Role, 0, len(roleIDs))
	if len(roleIDs) > 0 {
		if err := s.db.Where("id IN ?", roleIDs).Find(&roles).Error; err != nil {
			return err
		}
	}
	return s.db.Model(&g).Association("Roles").Replace(&roles)
}
