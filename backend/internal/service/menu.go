package service

import (
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

type MenuService struct{ db *gorm.DB }

func NewMenu(db *gorm.DB) *MenuService { return &MenuService{db: db} }

type MenuInput struct {
	ParentID *uint  `json:"parent_id"`
	Code     string `json:"code" binding:"required"`
	Title    string `json:"title" binding:"required"`
	Path     string `json:"path"`
	Icon     string `json:"icon"`
	Sort     int    `json:"sort"`
	Section  string `json:"section"`
	NavKind  string `json:"nav_kind"`
	PermCode string `json:"perm_code"`
	Hidden   bool   `json:"hidden"`
}

// MyMenu 树形节点（仅当前用户可见的子集）
type MyMenu struct {
	ID       uint     `json:"id"`
	ParentID *uint    `json:"parent_id"`
	Code     string   `json:"code"`
	Title    string   `json:"title"`
	Path     string   `json:"path"`
	Icon     string   `json:"icon"`
	Sort     int      `json:"sort"`
	Section  string   `json:"section,omitempty"`
	NavKind  string   `json:"nav_kind,omitempty"`
	Children []MyMenu `json:"children,omitempty"`
}

// ListAll 管理用：列出全部菜单（含 Roles）
func (s *MenuService) ListAll() ([]model.Menu, error) {
	var ms []model.Menu
	err := s.db.Preload("Roles").Order("sort asc, id asc").Find(&ms).Error
	return ms, err
}

func (s *MenuService) Get(id uint) (*model.Menu, error) {
	var m model.Menu
	err := s.db.Preload("Roles").First(&m, id).Error
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *MenuService) Create(in MenuInput) (*model.Menu, error) {
	m := &model.Menu{
		ParentID: in.ParentID, Code: in.Code, Title: in.Title, Path: in.Path,
		Icon: in.Icon, Sort: in.Sort, Section: in.Section, NavKind: in.NavKind,
		PermCode: in.PermCode, Hidden: in.Hidden,
	}
	if err := s.db.Create(m).Error; err != nil {
		return nil, err
	}
	return m, nil
}

func (s *MenuService) Update(id uint, in MenuInput) (*model.Menu, error) {
	var m model.Menu
	if err := s.db.First(&m, id).Error; err != nil {
		return nil, err
	}
	m.ParentID = in.ParentID
	m.Code = in.Code
	m.Title = in.Title
	m.Path = in.Path
	m.Icon = in.Icon
	m.Sort = in.Sort
	m.Section = in.Section
	m.NavKind = in.NavKind
	m.PermCode = in.PermCode
	m.Hidden = in.Hidden
	if err := s.db.Save(&m).Error; err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *MenuService) Delete(id uint) error {
	return s.db.Select("Roles").Delete(&model.Menu{Base: model.Base{ID: id}}).Error
}

func (s *MenuService) AssignRoles(menuID uint, roleIDs []uint) error {
	var m model.Menu
	if err := s.db.First(&m, menuID).Error; err != nil {
		return err
	}
	// 收集"变更前后"受影响的用户：当前持有 → 替换后持有
	notifyUsersOfMenu(s.db, menuID, ws.EventMenuChanged)
	roles := make([]model.Role, 0, len(roleIDs))
	if len(roleIDs) > 0 {
		if err := s.db.Where("id IN ?", roleIDs).Find(&roles).Error; err != nil {
			return err
		}
	}
	if err := s.db.Model(&m).Association("Roles").Replace(&roles); err != nil {
		return err
	}
	notifyUsersOfMenu(s.db, menuID, ws.EventMenuChanged)
	return nil
}

// MyMenus 返回用户可见的菜单树（按角色聚合 + perm_code 二次过滤 + 树形组装）
func (s *MenuService) MyMenus(userID uint) ([]MyMenu, error) {
	// 1) 取用户拥有的角色对应的菜单（distinct）
	var menus []model.Menu
	err := s.db.Distinct("menus.*").
		Joins("JOIN role_menus rm ON rm.menu_id = menus.id").
		Joins("JOIN user_roles ur ON ur.role_id = rm.role_id").
		Where("ur.user_id = ? AND menus.hidden = ?", userID, false).
		Order("menus.sort asc, menus.id asc").
		Find(&menus).Error
	if err != nil {
		return nil, err
	}

	// 2) 取用户全部权限码（用于按 perm_code 过滤）
	permCodes, err := s.userPermCodes(userID)
	if err != nil {
		return nil, err
	}

	// 3) 过滤：perm_code。
	visible := menus[:0]
	for _, m := range menus {
		if m.PermCode == "" || permCodes[m.PermCode] {
			visible = append(visible, m)
		}
	}

	// 4) 组装树
	byParent := map[uint][]MyMenu{}
	flat := make(map[uint]MyMenu, len(visible))
	for _, m := range visible {
		flat[m.ID] = MyMenu{
			ID: m.ID, ParentID: m.ParentID, Code: m.Code, Title: m.Title,
			Path: m.Path, Icon: m.Icon, Sort: m.Sort,
			Section: m.Section, NavKind: m.NavKind,
		}
	}
	var roots []MyMenu
	for _, m := range visible {
		node := flat[m.ID]
		if m.ParentID == nil || flat[*m.ParentID].ID == 0 {
			roots = append(roots, node)
		} else {
			byParent[*m.ParentID] = append(byParent[*m.ParentID], node)
		}
	}
	var attach func([]MyMenu) []MyMenu
	attach = func(ns []MyMenu) []MyMenu {
		out := make([]MyMenu, 0, len(ns))
		for i := range ns {
			ns[i].Children = attach(byParent[ns[i].ID])
			// 剪枝：无 path 且无可见子节点的「文件夹」不展示，避免空业务域占位
			if ns[i].Path == "" && len(ns[i].Children) == 0 {
				continue
			}
			out = append(out, ns[i])
		}
		return out
	}
	return attach(roots), nil
}

func (s *MenuService) userPermCodes(userID uint) (map[string]bool, error) {
	var codes []string
	err := s.db.Table("permissions p").
		Distinct("p.code").
		Joins("JOIN role_permissions rp ON rp.permission_id = p.id").
		Joins("JOIN user_roles ur ON ur.role_id = rp.role_id").
		Where("ur.user_id = ?", userID).
		Pluck("p.code", &codes).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(codes))
	for _, c := range codes {
		out[c] = true
	}
	return out, nil
}
