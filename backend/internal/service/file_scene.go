package service

import (
	"errors"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

type FileSceneService struct {
	db       *gorm.DB
	onChange func()
}

func NewFileScene(db *gorm.DB) *FileSceneService { return &FileSceneService{db: db} }

// OnChange 场景增改删之后回调（存储策略缓存失效）。
func (s *FileSceneService) OnChange(f func()) { s.onChange = f }

func (s *FileSceneService) changed() {
	if s.onChange != nil {
		s.onChange()
	}
}

type FileSceneInput struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	AllowedMimes string `json:"allowed_mimes"`
	AllowedExts  string `json:"allowed_exts"`
	MaxBytes     int64  `json:"max_bytes"`
	Visibility   string `json:"visibility"`
	UploadPerm   string `json:"upload_perm"`
	ReadPerm     string `json:"read_perm"`
	Description  string `json:"description"`
	// Deprecated: 老字段；前端不再写入；保留以防外部脚本仍带它。
	WatermarkEnabled bool `json:"watermark_enabled"`

	WatermarkVisibleEnabled bool `json:"watermark_visible_enabled"`
	WatermarkBlindEnabled   bool `json:"watermark_blind_enabled"`
	WatermarkBinaryEnabled  bool `json:"watermark_binary_enabled"`
	WatermarkFixedEnabled   bool `json:"watermark_fixed_enabled"`

	// Storage 存储与 CDN 设置；nil 表示不修改（更新时）。
	Storage *model.SceneStorage `json:"storage"`
}

var (
	ErrSystemScene         = errors.New("系统场景不能删除，也只能修改名称、说明与存储设置")
	ErrSystemSceneReserved = errors.New("sys- 开头的编码留给系统场景")
)

var ErrSceneNotFound = errors.New("上传场景不存在")

func validVisibility(v string) bool {
	switch v {
	case model.SceneVisibilityPublic, model.SceneVisibilityAuthenticated, model.SceneVisibilityRole:
		return true
	}
	return false
}

func (s *FileSceneService) List() ([]model.FileScene, error) {
	var rows []model.FileScene
	err := s.db.Order("code asc").Find(&rows).Error
	return rows, err
}

func (s *FileSceneService) Get(id uint) (*model.FileScene, error) {
	var row model.FileScene
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSceneNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (s *FileSceneService) GetByCode(code string) (*model.FileScene, error) {
	var row model.FileScene
	err := s.db.Where("code = ?", code).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSceneNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (s *FileSceneService) Create(in FileSceneInput) (*model.FileScene, error) {
	if strings.TrimSpace(in.Code) == "" || strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("编码和名称不能为空")
	}
	if in.MaxBytes <= 0 {
		return nil, errors.New("max_bytes 必须大于 0")
	}
	if !validVisibility(in.Visibility) {
		return nil, errors.New("无效的可见性")
	}
	if strings.HasPrefix(strings.TrimSpace(in.Code), "sys-") {
		return nil, ErrSystemSceneReserved
	}
	var st model.SceneStorage
	if in.Storage != nil {
		if err := ValidateSceneStorage(*in.Storage, in.Visibility); err != nil {
			return nil, err
		}
		st = *in.Storage
	}
	row := model.FileScene{
		Storage:                 st,
		Code:                    in.Code,
		Name:                    in.Name,
		AllowedMimes:            in.AllowedMimes,
		AllowedExts:             in.AllowedExts,
		MaxBytes:                in.MaxBytes,
		Visibility:              in.Visibility,
		UploadPerm:              in.UploadPerm,
		ReadPerm:                in.ReadPerm,
		Description:             in.Description,
		WatermarkEnabled:        in.WatermarkEnabled,
		WatermarkVisibleEnabled: in.WatermarkVisibleEnabled,
		WatermarkBlindEnabled:   in.WatermarkBlindEnabled,
		WatermarkBinaryEnabled:  in.WatermarkBinaryEnabled,
		WatermarkFixedEnabled:   in.WatermarkFixedEnabled,
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, err
	}
	s.changed()
	return &row, nil
}

func (s *FileSceneService) Update(id uint, in FileSceneInput) (*model.FileScene, error) {
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if in.Storage != nil {
		vis := row.Visibility
		if in.Visibility != "" && !row.IsSystem {
			vis = in.Visibility
		}
		if err := ValidateSceneStorage(*in.Storage, vis); err != nil {
			return nil, err
		}
	}
	if row.IsSystem {
		// 系统场景只改名称、说明、存储设置。
		updates := map[string]any{"description": in.Description}
		if strings.TrimSpace(in.Name) != "" {
			updates["name"] = in.Name
		}
		if in.Storage != nil {
			updates["storage"] = *in.Storage
		}
		if err := s.db.Model(row).Updates(updates).Error; err != nil {
			return nil, err
		}
		s.changed()
		return s.Get(id)
	}
	updates := map[string]any{}
	if in.Storage != nil {
		updates["storage"] = *in.Storage
	}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	updates["allowed_mimes"] = in.AllowedMimes
	updates["allowed_exts"] = in.AllowedExts
	if in.MaxBytes > 0 {
		updates["max_bytes"] = in.MaxBytes
	}
	if in.Visibility != "" {
		if !validVisibility(in.Visibility) {
			return nil, errors.New("无效的可见性")
		}
		updates["visibility"] = in.Visibility
	}
	updates["upload_perm"] = in.UploadPerm
	updates["read_perm"] = in.ReadPerm
	updates["description"] = in.Description
	updates["watermark_enabled"] = in.WatermarkEnabled
	updates["watermark_visible_enabled"] = in.WatermarkVisibleEnabled
	updates["watermark_blind_enabled"] = in.WatermarkBlindEnabled
	updates["watermark_binary_enabled"] = in.WatermarkBinaryEnabled
	updates["watermark_fixed_enabled"] = in.WatermarkFixedEnabled
	if err := s.db.Model(row).Updates(updates).Error; err != nil {
		return nil, err
	}
	s.changed()
	return s.Get(id)
}

func (s *FileSceneService) Delete(id uint) error {
	row, err := s.Get(id)
	if err != nil {
		return err
	}
	if row.IsSystem {
		return ErrSystemScene
	}
	if err := s.db.Delete(&model.FileScene{}, id).Error; err != nil {
		return err
	}
	s.changed()
	return nil
}

// HasPerm 借用 user→roles→permissions 的 SQL 校验权限码（与 middleware/perm 一致）。
func HasPerm(db *gorm.DB, userID uint, code string) (bool, error) {
	if code == "" {
		return true, nil
	}
	if userID == 0 {
		return false, nil
	}
	var count int64
	err := db.Table("users u").
		Joins("JOIN user_roles ur ON ur.user_id = u.id").
		Joins("JOIN role_permissions rp ON rp.role_id = ur.role_id").
		Joins("JOIN permissions p ON p.id = rp.permission_id").
		Where("u.id = ? AND p.code = ?", userID, code).
		Count(&count).Error
	return count > 0, err
}
