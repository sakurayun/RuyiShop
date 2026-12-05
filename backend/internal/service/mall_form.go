package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// FormSchemaService 管理 SKU / 增项选项的"交付表单"模板。

var (
	ErrFormSchemaNotFound      = errors.New("表单模板不存在")
	ErrFormFieldInvalid        = errors.New("表单字段无效")
	ErrFormSubjectNotInProduct = errors.New("表单主体不属于该商品")
)

type FormSchemaService struct {
	db *gorm.DB
}

func NewFormSchema(db *gorm.DB) *FormSchemaService {
	return &FormSchemaService{db: db}
}

// === Schema CRUD ===

type FormFieldInput struct {
	ID          uint              `json:"id,omitempty"`
	Code        string            `json:"code"`
	Label       string            `json:"label"`
	Type        string            `json:"type"`
	Placeholder string            `json:"placeholder,omitempty"`
	HelpText    string            `json:"help_text,omitempty"`
	HelpRich    string            `json:"help_rich,omitempty"` // 题目备注富文本 / section 正文
	IsRequired  bool              `json:"is_required"`
	Options     []FormFieldOption `json:"options,omitempty"`
	Config      json.RawMessage   `json:"config,omitempty"` // 题型专属参数 JSON
	MaxLen      int               `json:"max_len,omitempty"`
	AcceptMime  string            `json:"accept_mime,omitempty"`
	MaxSizeKB   int               `json:"max_size_kb,omitempty"`
	SortOrder   int               `json:"sort_order"`
}

type FormFieldOption struct {
	Value     string `json:"value"`
	Label     string `json:"label"`
	LabelRich string `json:"label_rich,omitempty"` // 选项富文本（可含图片）
}

type FormSchemaInput struct {
	Title           string           `json:"title"`
	Description     string           `json:"description"`
	DescriptionRich string           `json:"description_rich,omitempty"` // 表单说明富文本
	IsRequired      bool             `json:"is_required"`
	IsEnabled       bool             `json:"is_enabled"`
	SortOrder       int              `json:"sort_order"`
	Fields          []FormFieldInput `json:"fields"`
	Attachments     []uint           `json:"attachments"` // ProductAttachment.id 列表
}

// buildOptionsJSON 归一化并净化选项（含 label_rich 富文本）为存库 JSON。
func buildOptionsJSON(opts []FormFieldOption) string {
	if len(opts) == 0 {
		return "[]"
	}
	clean := make([]FormFieldOption, len(opts))
	for i, o := range opts {
		clean[i] = FormFieldOption{
			Value:     o.Value,
			Label:     o.Label,
			LabelRich: SanitizeHTML(o.LabelRich),
		}
	}
	b, _ := json.Marshal(clean)
	return string(b)
}

// normalizeConfigJSON 校验 Config 为合法 JSON 对象，非法则回退 "{}"。
func normalizeConfigJSON(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	var probe map[string]any
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "{}"
	}
	b, _ := json.Marshal(probe)
	return string(b)
}

// FormSchemaView 给前端展示的 Schema（含字段/附件）。
type FormSchemaView struct {
	model.FormSchema
	Fields      []model.FormField          `json:"fields"`
	Attachments []FormSchemaAttachmentView `json:"attachments"`
}

type FormSchemaAttachmentView struct {
	model.FormAttachment
	Name        string `json:"name"`
	URL         string `json:"url"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type"`
}

// assertSubjectInProduct 校验表单主体（sku / addon-option）归属路由 :id 商品，
// 防止「自有商品 id + 他商品 skuId/optionId」的跨商品/跨租户越权读写删表单 schema。
// productID==0 表示调用方已在上游限定 product（如公开预览），跳过校验。
func (s *FormSchemaService) assertSubjectInProduct(ctx context.Context, productID uint, subjectType string, subjectID uint) error {
	if productID == 0 {
		return nil
	}
	var cnt int64
	switch subjectType {
	case model.FormSubjectSku:
		if err := s.db.WithContext(ctx).Model(&model.Sku{}).
			Where("id = ? AND product_id = ?", subjectID, productID).Count(&cnt).Error; err != nil {
			return err
		}
	case model.FormSubjectAddon:
		if err := s.db.WithContext(ctx).Table("product_addon_options AS o").
			Joins("JOIN product_addons AS a ON a.id = o.addon_id").
			Where("o.id = ? AND a.product_id = ?", subjectID, productID).Count(&cnt).Error; err != nil {
			return err
		}
	default:
		return fmt.Errorf("无效的主体类型")
	}
	if cnt == 0 {
		return ErrFormSubjectNotInProduct
	}
	return nil
}

// GetBySubject 取整个 Schema（含 fields + attachments）；不存在返回 nil, nil。
// productID>0 时先校验主体归属该商品（管理端嵌套路由防越权）；0 用于公开预览（已在上游限定）。
func (s *FormSchemaService) GetBySubject(ctx context.Context, productID uint, subjectType string, subjectID uint) (*FormSchemaView, error) {
	if !validSubject(subjectType) {
		return nil, fmt.Errorf("无效的主体类型")
	}
	if err := s.assertSubjectInProduct(ctx, productID, subjectType, subjectID); err != nil {
		return nil, err
	}
	var schema model.FormSchema
	err := s.db.WithContext(ctx).
		Where("subject_type = ? AND subject_id = ?", subjectType, subjectID).
		First(&schema).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return s.expand(ctx, &schema)
}

// expand 把 schema 展开为含 fields/attachments 的视图。
func (s *FormSchemaService) expand(ctx context.Context, schema *model.FormSchema) (*FormSchemaView, error) {
	var fields []model.FormField
	if err := s.db.WithContext(ctx).Where("schema_id = ?", schema.ID).
		Order("sort_order ASC, id ASC").Find(&fields).Error; err != nil {
		return nil, err
	}
	productID, err := formSubjectProductID(s.db.WithContext(ctx), schema.SubjectType, schema.SubjectID)
	if err != nil {
		return nil, err
	}
	atts, err := loadFormAttachmentViews(s.db.WithContext(ctx), schema.ID, productID)
	if err != nil {
		return nil, err
	}
	return &FormSchemaView{FormSchema: *schema, Fields: fields, Attachments: atts}, nil
}

// formSubjectProductID 表单主体（SKU / 增项选项）所属商品；主体已不存在时返回 0。
func formSubjectProductID(db *gorm.DB, subjectType string, subjectID uint) (uint, error) {
	var ids []uint
	var err error
	switch subjectType {
	case model.FormSubjectSku:
		err = db.Model(&model.Sku{}).Where("id = ?", subjectID).Pluck("product_id", &ids).Error
	case model.FormSubjectAddon:
		err = db.Table("product_addon_options AS o").
			Joins("JOIN product_addons AS a ON a.id = o.addon_id").
			Where("o.id = ?", subjectID).Pluck("a.product_id", &ids).Error
	default:
		return 0, fmt.Errorf("无效的主体类型")
	}
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}

// assertFormAttachmentsInProduct NV-24：交付表单只能挂主体所在商品自己的附件（product_attachments.product_id）。
// 别的商品（包括别家店）的附件 id 与不存在同样按 ErrAttachmentNotFound 拒绝。
func assertFormAttachmentsInProduct(db *gorm.DB, productID uint, ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	if productID == 0 {
		return ErrAttachmentNotFound
	}
	want := map[uint]struct{}{}
	for _, id := range ids {
		want[id] = struct{}{}
	}
	keys := make([]uint, 0, len(want))
	for id := range want {
		keys = append(keys, id)
	}
	var n int64
	if err := db.Model(&model.ProductAttachment{}).Where("id IN ? AND product_id = ?", keys, productID).Count(&n).Error; err != nil {
		return err
	}
	if int(n) != len(keys) {
		return ErrAttachmentNotFound
	}
	return nil
}

// loadFormAttachmentViews 取该 schema 关联的附件 + product_attachments 详情（管理端、公开预览、订单表单快照共用）。
// 只展开主体所在商品 productID 自己的附件（NV-24）：历史数据里指向别的商品附件的关联跳过并记日志（不写附件地址），
// 不会把别家店附件的名字和文件地址带进管理端、匿名预览和买家的订单表单快照。
func loadFormAttachmentViews(db *gorm.DB, schemaID, productID uint) ([]FormSchemaAttachmentView, error) {
	type row struct {
		ID                uint
		SchemaID          uint
		AttachmentID      uint
		SortOrder         int
		AttachmentProduct *uint
		Name              string
		URL               string
		SizeBytes         int64
		ContentType       string
	}
	var rows []row
	err := db.Table("form_attachments AS fa").
		Joins("LEFT JOIN product_attachments AS pa ON pa.id = fa.attachment_id").
		Where("fa.schema_id = ?", schemaID).
		Select("fa.id AS id, fa.schema_id AS schema_id, fa.attachment_id AS attachment_id, fa.sort_order AS sort_order, pa.product_id AS attachment_product, pa.name AS name, pa.url AS url, pa.size_bytes AS size_bytes, pa.content_type AS content_type").
		Order("fa.sort_order ASC, fa.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]FormSchemaAttachmentView, 0, len(rows))
	for _, r := range rows {
		if r.AttachmentProduct != nil && *r.AttachmentProduct != productID {
			logger.L.Warn("form schema: skip attachment of another product",
				"schema_id", r.SchemaID, "attachment_id", r.AttachmentID, "subject_product_id", productID)
			continue
		}
		out = append(out, FormSchemaAttachmentView{
			FormAttachment: model.FormAttachment{
				Base:         model.Base{ID: r.ID},
				SchemaID:     r.SchemaID,
				AttachmentID: r.AttachmentID,
				SortOrder:    r.SortOrder,
			},
			Name:        r.Name,
			URL:         r.URL,
			SizeBytes:   r.SizeBytes,
			ContentType: r.ContentType,
		})
	}
	return out, nil
}

// Upsert 创建或更新 schema：fields 整体替换，attachments 整体替换。
func (s *FormSchemaService) Upsert(ctx context.Context, productID uint, subjectType string, subjectID uint, in FormSchemaInput) (*FormSchemaView, error) {
	if !validSubject(subjectType) {
		return nil, fmt.Errorf("无效的主体类型")
	}
	if err := s.assertSubjectInProduct(ctx, productID, subjectType, subjectID); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Title) == "" {
		return nil, fmt.Errorf("标题不能为空")
	}
	if err := validateFields(in.Fields); err != nil {
		return nil, err
	}
	subjectProduct := productID
	if subjectProduct == 0 {
		p, err := formSubjectProductID(s.db.WithContext(ctx), subjectType, subjectID)
		if err != nil {
			return nil, err
		}
		subjectProduct = p
	}
	if err := assertFormAttachmentsInProduct(s.db.WithContext(ctx), subjectProduct, in.Attachments); err != nil {
		return nil, err
	}

	var schema model.FormSchema
	err := s.db.WithContext(ctx).
		Where("subject_type = ? AND subject_id = ?", subjectType, subjectID).
		First(&schema).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	creating := errors.Is(err, gorm.ErrRecordNotFound)

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if creating {
			schema = model.FormSchema{
				SubjectType:     subjectType,
				SubjectID:       subjectID,
				Title:           in.Title,
				Description:     in.Description,
				DescriptionRich: SanitizeHTML(in.DescriptionRich),
				IsRequired:      in.IsRequired,
				SortOrder:       in.SortOrder,
				IsEnabled:       true,
			}
			if err := tx.Create(&schema).Error; err != nil {
				return err
			}
		} else {
			schema.Title = in.Title
			schema.Description = in.Description
			schema.DescriptionRich = SanitizeHTML(in.DescriptionRich)
			schema.IsRequired = in.IsRequired
			schema.SortOrder = in.SortOrder
			schema.IsEnabled = in.IsEnabled || schema.IsEnabled
			if err := tx.Save(&schema).Error; err != nil {
				return err
			}
		}

		// fields 整体替换
		if err := tx.Where("schema_id = ?", schema.ID).Delete(&model.FormField{}).Error; err != nil {
			return err
		}
		for i := range in.Fields {
			f := in.Fields[i]
			row := model.FormField{
				SchemaID:    schema.ID,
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

		// attachments 整体替换
		if err := tx.Where("schema_id = ?", schema.ID).Delete(&model.FormAttachment{}).Error; err != nil {
			return err
		}
		for i, attID := range in.Attachments {
			row := model.FormAttachment{
				SchemaID:     schema.ID,
				AttachmentID: attID,
				SortOrder:    i + 1,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.expand(ctx, &schema)
}

// Delete 删除整个 schema 及其字段、附件关联。
func (s *FormSchemaService) Delete(ctx context.Context, productID uint, subjectType string, subjectID uint) error {
	if !validSubject(subjectType) {
		return fmt.Errorf("无效的主体类型")
	}
	if err := s.assertSubjectInProduct(ctx, productID, subjectType, subjectID); err != nil {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var schema model.FormSchema
		err := tx.Where("subject_type = ? AND subject_id = ?", subjectType, subjectID).
			First(&schema).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if err := tx.Where("schema_id = ?", schema.ID).Delete(&model.FormField{}).Error; err != nil {
			return err
		}
		if err := tx.Where("schema_id = ?", schema.ID).Delete(&model.FormAttachment{}).Error; err != nil {
			return err
		}
		return tx.Delete(&schema).Error
	})
}

// === 公共预览 ===

// PreviewByCodes 根据 sku_code + addon_option_codes 收集将要填写的 schemas。
func (s *FormSchemaService) PreviewByCodes(ctx context.Context, merchantCode, productCode, skuCode string, addonOptionCodes []string) ([]FormSchemaView, error) {
	var product model.Product
	q := s.db.WithContext(ctx).Model(&model.Product{})
	if strings.TrimSpace(merchantCode) != "" {
		q = q.Joins("JOIN merchants ON merchants.id = products.merchant_id").
			Where("merchants.code = ? AND products.code = ?", merchantCode, productCode)
	} else {
		q = q.Where("products.code = ?", productCode)
	}
	if err := q.First(&product).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("商品不存在")
		}
		return nil, err
	}

	views := make([]FormSchemaView, 0)

	// SKU schema
	if skuCode != "" {
		var sku model.Sku
		if err := s.db.WithContext(ctx).Where("code = ? AND product_id = ?", skuCode, product.ID).
			First(&sku).Error; err == nil {
			view, err := s.GetBySubject(ctx, 0, model.FormSubjectSku, sku.ID)
			if err != nil {
				return nil, err
			}
			if view != nil && view.IsEnabled {
				views = append(views, *view)
			}
		}
	}

	// Addon options schema
	if len(addonOptionCodes) > 0 {
		var optIDs []uint
		err := s.db.WithContext(ctx).Table("product_addon_options AS o").
			Joins("JOIN product_addons AS a ON a.id = o.addon_id").
			Where("a.product_id = ? AND o.code IN ?", product.ID, addonOptionCodes).
			Pluck("o.id", &optIDs).Error
		if err != nil {
			return nil, err
		}
		for _, oid := range optIDs {
			view, err := s.GetBySubject(ctx, 0, model.FormSubjectAddon, oid)
			if err != nil {
				return nil, err
			}
			if view != nil && view.IsEnabled {
				views = append(views, *view)
			}
		}
	}

	sort.SliceStable(views, func(i, j int) bool {
		// SKU 在前，addon 在后；同类型按 sort_order
		if views[i].SubjectType != views[j].SubjectType {
			return views[i].SubjectType == model.FormSubjectSku
		}
		return views[i].SortOrder < views[j].SortOrder
	})
	return views, nil
}

// === 工具 ===

func validSubject(t string) bool {
	return t == model.FormSubjectSku || t == model.FormSubjectAddon
}

func validFieldType(t string) bool {
	return model.FormFieldTypes[t]
}

func validateFields(fields []FormFieldInput) error {
	seen := make(map[string]struct{}, len(fields))
	for i, f := range fields {
		code := strings.TrimSpace(f.Code)
		if code == "" {
			return fmt.Errorf("字段[%d]：编码不能为空", i)
		}
		if _, dup := seen[code]; dup {
			return fmt.Errorf("字段[%d]：编码 %q 重复", i, code)
		}
		seen[code] = struct{}{}
		// 展示型（section/divider）允许空标签（内容在富文本正文里）。
		if strings.TrimSpace(f.Label) == "" && !model.FormFieldDisplayOnly(f.Type) {
			return fmt.Errorf("字段[%d]：标签不能为空", i)
		}
		if !validFieldType(f.Type) {
			return fmt.Errorf("字段[%d]：无效的类型 %q", i, f.Type)
		}
		if model.FormFieldUsesOptions(f.Type) && len(f.Options) == 0 {
			return fmt.Errorf("字段[%d]：%s 类型必须提供选项", i, f.Type)
		}
	}
	return nil
}
