package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// QuestionnaireTemplateService 管理全局问卷模板库（预制题目集合），
// 供编辑商品问卷时「从模板导入」。字段结构复用 FormFieldInput/FormFieldOption。

var ErrQTemplateNotFound = errors.New("问卷模板不存在")

type QuestionnaireTemplateService struct {
	db *gorm.DB
}

func NewQuestionnaireTemplate(db *gorm.DB) *QuestionnaireTemplateService {
	return &QuestionnaireTemplateService{db: db}
}

type QTemplateInput struct {
	Title           string           `json:"title"`
	Description     string           `json:"description"`
	DescriptionRich string           `json:"description_rich,omitempty"`
	Category        string           `json:"category"`
	IsEnabled       *bool            `json:"is_enabled"`
	SortOrder       int              `json:"sort_order"`
	Fields          []FormFieldInput `json:"fields"`
}

// QTemplateListItem 列表项：模板元信息 + 题目数量（不含完整字段，减轻列表体积）。
type QTemplateListItem struct {
	model.QuestionnaireTemplate
	FieldCount int `json:"field_count"`
}

// QTemplateView 详情：模板元信息 + 完整题目（导入/编辑用）。
type QTemplateView struct {
	model.QuestionnaireTemplate
	Fields []model.QuestionnaireTemplateField `json:"fields"`
}

// List 支持关键字（标题/说明）+ 分类过滤 + 分页。
func (s *QuestionnaireTemplateService) List(ctx context.Context, keyword, category string, page, size int) ([]QTemplateListItem, int64, error) {
	if page < 1 {
		page = 1
	}
	if size <= 0 || size > 200 {
		size = 20
	}
	q := s.db.WithContext(ctx).Model(&model.QuestionnaireTemplate{})
	if keyword != "" {
		like := "%" + keyword + "%"
		q = q.Where("title ILIKE ? OR description ILIKE ?", like, like)
	}
	if category != "" {
		q = q.Where("category = ?", category)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.QuestionnaireTemplate
	if err := q.Order("sort_order ASC, id DESC").
		Offset((page - 1) * size).Limit(size).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	// 一次聚合取本页所有模板的题目数，避免逐行 Count 的 N+1。
	ids := make([]uint, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	counts := map[uint]int{}
	if len(ids) > 0 {
		var cs []struct {
			TemplateID uint
			N          int
		}
		if err := s.db.WithContext(ctx).Model(&model.QuestionnaireTemplateField{}).
			Select("template_id, COUNT(*) AS n").
			Where("template_id IN ?", ids).
			Group("template_id").Scan(&cs).Error; err != nil {
			return nil, 0, err
		}
		for _, c := range cs {
			counts[c.TemplateID] = c.N
		}
	}
	items := make([]QTemplateListItem, len(rows))
	for i, r := range rows {
		items[i] = QTemplateListItem{QuestionnaireTemplate: r, FieldCount: counts[r.ID]}
	}
	return items, total, nil
}

// Get 取模板详情（含题目，按 sort_order 排序）。
func (s *QuestionnaireTemplateService) Get(ctx context.Context, id uint) (*QTemplateView, error) {
	var tpl model.QuestionnaireTemplate
	if err := s.db.WithContext(ctx).First(&tpl, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrQTemplateNotFound
		}
		return nil, err
	}
	var fields []model.QuestionnaireTemplateField
	if err := s.db.WithContext(ctx).Where("template_id = ?", id).
		Order("sort_order ASC, id ASC").Find(&fields).Error; err != nil {
		return nil, err
	}
	return &QTemplateView{QuestionnaireTemplate: tpl, Fields: fields}, nil
}

// Create 新建模板 + 题目。
func (s *QuestionnaireTemplateService) Create(ctx context.Context, in QTemplateInput) (*QTemplateView, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("标题不能为空")
	}
	if err := validateFields(in.Fields); err != nil {
		return nil, err
	}
	cat := strings.TrimSpace(in.Category)
	if cat == "" {
		cat = "general"
	}
	enabled := true
	if in.IsEnabled != nil {
		enabled = *in.IsEnabled
	}
	tpl := model.QuestionnaireTemplate{
		Title:           in.Title,
		Description:     in.Description,
		DescriptionRich: SanitizeHTML(in.DescriptionRich),
		Category:        cat,
		IsEnabled:       enabled,
		SortOrder:       in.SortOrder,
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&tpl).Error; err != nil {
			return err
		}
		return s.writeFields(tx, tpl.ID, in.Fields)
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, tpl.ID)
}

// Update 更新模板元信息 + 整体替换题目。
func (s *QuestionnaireTemplateService) Update(ctx context.Context, id uint, in QTemplateInput) (*QTemplateView, error) {
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("标题不能为空")
	}
	if err := validateFields(in.Fields); err != nil {
		return nil, err
	}
	var tpl model.QuestionnaireTemplate
	if err := s.db.WithContext(ctx).First(&tpl, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrQTemplateNotFound
		}
		return nil, err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"title":            in.Title,
			"description":      in.Description,
			"description_rich": SanitizeHTML(in.DescriptionRich),
			"sort_order":       in.SortOrder,
		}
		if strings.TrimSpace(in.Category) != "" {
			updates["category"] = strings.TrimSpace(in.Category)
		}
		if in.IsEnabled != nil {
			updates["is_enabled"] = *in.IsEnabled
		}
		if err := tx.Model(&tpl).Updates(updates).Error; err != nil {
			return err
		}
		return s.writeFields(tx, tpl.ID, in.Fields)
	})
	if err != nil {
		return nil, err
	}
	return s.Get(ctx, id)
}

// Delete 删除模板及其题目。
func (s *QuestionnaireTemplateService) Delete(ctx context.Context, id uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("template_id = ?", id).
			Delete(&model.QuestionnaireTemplateField{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.QuestionnaireTemplate{}, id).Error
	})
}

// writeFields 整体替换模板题目；复用表单字段的选项/Config/富文本净化逻辑。
func (s *QuestionnaireTemplateService) writeFields(tx *gorm.DB, templateID uint, fields []FormFieldInput) error {
	if err := tx.Where("template_id = ?", templateID).
		Delete(&model.QuestionnaireTemplateField{}).Error; err != nil {
		return err
	}
	for i := range fields {
		f := fields[i]
		row := model.QuestionnaireTemplateField{
			TemplateID:  templateID,
			Code:        strings.TrimSpace(f.Code),
			Label:       f.Label,
			Type:        f.Type,
			Placeholder: f.Placeholder,
			HelpText:    f.HelpText,
			HelpRich:    SanitizeHTML(f.HelpRich),
			IsRequired:  f.IsRequired,
			Options:     buildOptionsJSON(f.Options),
			Config:      normalizeConfigJSON(f.Config),
			MaxLen:      f.MaxLen,
			AcceptMime:  f.AcceptMime,
			MaxSizeKB:   f.MaxSizeKB,
			SortOrder:   f.SortOrder,
		}
		if row.SortOrder == 0 {
			row.SortOrder = i + 1
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}
