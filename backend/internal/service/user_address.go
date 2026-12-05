package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

var (
	ErrAddressNotFound = errors.New("地址不存在")
	ErrLabelNotFound   = errors.New("地址标签不存在")
	ErrAddressForbid   = errors.New("无权操作该地址")
)

type UserAddressService struct {
	db     *gorm.DB
	parser *AddressParser
}

func NewUserAddress(db *gorm.DB, parser *AddressParser) *UserAddressService {
	return &UserAddressService{db: db, parser: parser}
}

// AddressInput 用户提交的地址数据。
type AddressInput struct {
	RecipientName string `json:"recipient_name"`
	Phone         string `json:"phone"`
	Province      string `json:"province"`
	City          string `json:"city"`
	District      string `json:"district"`
	Street        string `json:"street"`
	Detail        string `json:"detail"`
	RawAddress    string `json:"raw_address"`
	IsDefault     bool   `json:"is_default"`
	LabelID       *uint  `json:"label_id"`
}

func (in AddressInput) validate() error {
	if strings.TrimSpace(in.RecipientName) == "" {
		return errors.New("收件人不能为空")
	}
	if strings.TrimSpace(in.Phone) == "" {
		return errors.New("手机号不能为空")
	}
	if strings.TrimSpace(in.Province) == "" || strings.TrimSpace(in.City) == "" {
		return errors.New("省市不能为空")
	}
	if strings.TrimSpace(in.Detail) == "" {
		return errors.New("详细地址不能为空")
	}
	return nil
}

func (s *UserAddressService) List(userID uint) ([]model.UserAddress, error) {
	var rows []model.UserAddress
	err := s.db.Where("user_id = ?", userID).
		Order("is_default DESC, used_at DESC NULLS LAST, id DESC").
		Find(&rows).Error
	return rows, err
}

func (s *UserAddressService) Get(userID, id uint) (*model.UserAddress, error) {
	var row model.UserAddress
	if err := s.db.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAddressNotFound
		}
		return nil, err
	}
	if row.UserID != userID {
		return nil, ErrAddressForbid
	}
	return &row, nil
}

func (s *UserAddressService) Create(userID uint, in AddressInput) (*model.UserAddress, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	row := &model.UserAddress{
		UserID:        userID,
		RecipientName: in.RecipientName,
		Phone:         in.Phone,
		Province:      in.Province,
		City:          in.City,
		District:      in.District,
		Street:        in.Street,
		Detail:        in.Detail,
		RawAddress:    in.RawAddress,
		IsDefault:     in.IsDefault,
		LabelID:       in.LabelID,
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if in.LabelID != nil {
			if err := s.assertLabelOwned(tx, userID, *in.LabelID); err != nil {
				return err
			}
		}
		// 若用户尚无地址，自动设默认
		var cnt int64
		if err := tx.Model(&model.UserAddress{}).Where("user_id = ?", userID).Count(&cnt).Error; err != nil {
			return err
		}
		if cnt == 0 {
			row.IsDefault = true
		}
		if row.IsDefault {
			if err := tx.Model(&model.UserAddress{}).
				Where("user_id = ? AND is_default = true", userID).
				Update("is_default", false).Error; err != nil {
				return err
			}
		}
		return tx.Create(row).Error
	})
	return row, err
}

func (s *UserAddressService) Update(userID, id uint, in AddressInput) (*model.UserAddress, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	var row model.UserAddress
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.First(&row, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddressNotFound
			}
			return err
		}
		if row.UserID != userID {
			return ErrAddressForbid
		}
		if in.LabelID != nil {
			if err := s.assertLabelOwned(tx, userID, *in.LabelID); err != nil {
				return err
			}
		}
		row.RecipientName = in.RecipientName
		row.Phone = in.Phone
		row.Province = in.Province
		row.City = in.City
		row.District = in.District
		row.Street = in.Street
		row.Detail = in.Detail
		row.RawAddress = in.RawAddress
		row.LabelID = in.LabelID
		if in.IsDefault && !row.IsDefault {
			if err := tx.Model(&model.UserAddress{}).
				Where("user_id = ? AND is_default = true", userID).
				Update("is_default", false).Error; err != nil {
				return err
			}
			row.IsDefault = true
		}
		return tx.Save(&row).Error
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *UserAddressService) Delete(userID, id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.UserAddress
		if err := tx.First(&row, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddressNotFound
			}
			return err
		}
		if row.UserID != userID {
			return ErrAddressForbid
		}
		if err := tx.Delete(&row).Error; err != nil {
			return err
		}
		// 若删的是默认，自动把最近用过的一条置为默认
		if row.IsDefault {
			var next model.UserAddress
			if err := tx.Where("user_id = ?", userID).
				Order("used_at DESC NULLS LAST, id DESC").First(&next).Error; err == nil {
				return tx.Model(&next).Update("is_default", true).Error
			}
		}
		return nil
	})
}

func (s *UserAddressService) SetDefault(userID, id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.UserAddress
		if err := tx.First(&row, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAddressNotFound
			}
			return err
		}
		if row.UserID != userID {
			return ErrAddressForbid
		}
		if err := tx.Model(&model.UserAddress{}).
			Where("user_id = ? AND is_default = true", userID).
			Update("is_default", false).Error; err != nil {
			return err
		}
		return tx.Model(&row).Update("is_default", true).Error
	})
}

// MarkUsed 在下单时把地址 used_at 更新为当前时间，便于前端按"最近使用"排序。
func (s *UserAddressService) MarkUsed(addressID uint) {
	now := time.Now()
	_ = s.db.Model(&model.UserAddress{}).
		Where("id = ?", addressID).
		Update("used_at", &now).Error
}

// ===== 标签 =====

type LabelInput struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

func (in LabelInput) validate() error {
	if n := strings.TrimSpace(in.Name); n == "" || len([]rune(n)) > 20 {
		return errors.New("标签名 1-20 字")
	}
	if !strings.HasPrefix(in.Color, "#") || (len(in.Color) != 4 && len(in.Color) != 7) {
		return errors.New("颜色需为 hex（#RGB 或 #RRGGBB）")
	}
	return nil
}

func (s *UserAddressService) ListLabels(userID uint) ([]model.UserAddressLabel, error) {
	var rows []model.UserAddressLabel
	err := s.db.Where("user_id = ?", userID).Order("id ASC").Find(&rows).Error
	return rows, err
}

func (s *UserAddressService) CreateLabel(userID uint, in LabelInput) (*model.UserAddressLabel, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	row := &model.UserAddressLabel{UserID: userID, Name: in.Name, Color: in.Color}
	if err := s.db.Create(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

func (s *UserAddressService) UpdateLabel(userID, id uint, in LabelInput) (*model.UserAddressLabel, error) {
	if err := in.validate(); err != nil {
		return nil, err
	}
	var row model.UserAddressLabel
	if err := s.db.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrLabelNotFound
		}
		return nil, err
	}
	if row.UserID != userID {
		return nil, ErrAddressForbid
	}
	row.Name = in.Name
	row.Color = in.Color
	if err := s.db.Save(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *UserAddressService) DeleteLabel(userID, id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		var row model.UserAddressLabel
		if err := tx.First(&row, "id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrLabelNotFound
			}
			return err
		}
		if row.UserID != userID {
			return ErrAddressForbid
		}
		// 解除引用
		if err := tx.Model(&model.UserAddress{}).
			Where("user_id = ? AND label_id = ?", userID, id).
			Update("label_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(&row).Error
	})
}

func (s *UserAddressService) assertLabelOwned(tx *gorm.DB, userID, labelID uint) error {
	var label model.UserAddressLabel
	if err := tx.First(&label, "id = ?", labelID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrLabelNotFound
		}
		return err
	}
	if label.UserID != userID {
		return ErrAddressForbid
	}
	return nil
}

// Parse 调用阿里云解析接口；返回结构化数据但不持久化。每用户 / 全站按天的额度见 AddressParser.Parse。
func (s *UserAddressService) Parse(ctx context.Context, userID uint, raw string) (*ParsedAddress, error) {
	if s.parser == nil {
		return nil, ErrAddressParserNotConfigured
	}
	return s.parser.Parse(ctx, userID, raw)
}

// CheckParseRate 在 handler 调用前进行速率限制（每用户 30 次/分钟）。
func (s *UserAddressService) CheckParseRate(userID uint) error {
	if s.parser == nil {
		return errors.New("地址解析器未配置")
	}
	return s.parser.CheckRateLimit(userID)
}
