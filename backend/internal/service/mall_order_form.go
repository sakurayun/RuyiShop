package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// OrderFormService 把订单与表单连起来：
//   - Materialize：下单时把命中的 FormSchema 展开为 OrderFormEntry 并初始化 OrderFormSubmission
//   - SubmitEntry：用户提交一份表单，更新进度，必填全填后推动订单状态
//   - Summary / List：用户填表 UI 用

var (
	ErrFormEntryNotFound         = errors.New("表单提交记录不存在")
	ErrFormEntryAlreadySubmitted = errors.New("该表单已提交，请勿重复提交")
	ErrFormResponseInvalid       = errors.New("表单填写无效")
	ErrOrderFormUnfilled         = errors.New("订单存在未填写的必填表单")
)

type OrderFormService struct {
	db        *gorm.DB
	notifySvc *NotificationService
	formSvc   *FormSchemaService
}

func NewOrderForm(db *gorm.DB, formSvc *FormSchemaService) *OrderFormService {
	return &OrderFormService{db: db, formSvc: formSvc}
}

func (s *OrderFormService) AttachNotifier(n *NotificationService) {
	s.notifySvc = n
}

// MaterializeInput 一行 OrderItem 命中的 SKU + 增项选项 ID。
type MaterializeInput struct {
	OrderID           uint
	OrderCode         string
	OrderItemID       uint
	Quantity          int // 购买件数；每件各展开一份问卷（>1 时按"第 N 件"区分）
	SkuID             uint
	SkuLabel          string // "SKU code（SKU spec text）"
	AddonOptionIDs    []uint
	AddonOptionLabels map[uint]string // option id → label
}

// Materialize 在订单创建事务内调用：
//   - 收集命中的 FormSchema（SKU + 增项选项）
//   - 写出 OrderFormEntry（含 schema_snapshot）+ OrderFormSubmission
//   - 返回 totalRequired（用于通知 + Order.Status 决策）
//
// 必须使用调用方传入的 tx：保证与 OrderItem 同事务。
func (s *OrderFormService) Materialize(ctx context.Context, tx *gorm.DB, in MaterializeInput) (totalRequired int, err error) {
	type subject struct {
		Type  string
		ID    uint
		Label string
	}
	subjects := []subject{{Type: model.FormSubjectSku, ID: in.SkuID, Label: in.SkuLabel}}
	for _, oid := range in.AddonOptionIDs {
		label := in.AddonOptionLabels[oid]
		if label == "" {
			label = fmt.Sprintf("增项选项 #%d", oid)
		}
		subjects = append(subjects, subject{Type: model.FormSubjectAddon, ID: oid, Label: label})
	}

	// 先把每个 subject 的 schema + 快照各载入一次（避免按件数重复读库）。
	type loadedSubject struct {
		sub         subject
		schema      *model.FormSchema
		snapshotRaw string
	}
	var loaded []loadedSubject
	for _, sj := range subjects {
		schema, fields, attachments, err := loadSchema(ctx, tx, sj.Type, sj.ID)
		if err != nil {
			return 0, err
		}
		if schema == nil || !schema.IsEnabled {
			continue
		}
		raw, _ := json.Marshal(buildSnapshot(schema, fields, attachments))
		loaded = append(loaded, loadedSubject{sub: sj, schema: schema, snapshotRaw: string(raw)})
	}
	if len(loaded) == 0 {
		return 0, nil
	}

	// 购买件数：每件各展开一整套问卷（SKU + 各增项），使每件都需单独填写。
	qty := in.Quantity
	if qty < 1 {
		qty = 1
	}
	sortIdx := 0
	for unit := 1; unit <= qty; unit++ {
		for _, ls := range loaded {
			label := ls.sub.Label
			if qty > 1 {
				label = fmt.Sprintf("第 %d 件 · %s", unit, ls.sub.Label)
			}
			entry := model.OrderFormEntry{
				OrderID:        in.OrderID,
				OrderItemID:    in.OrderItemID,
				SchemaID:       ls.schema.ID,
				SubjectType:    ls.sub.Type,
				SubjectID:      ls.sub.ID,
				SubjectLabel:   label,
				Title:          ls.schema.Title,
				IsRequired:     ls.schema.IsRequired,
				Status:         model.FormResponseStatusPending,
				SchemaSnapshot: ls.snapshotRaw,
				Response:       "{}",
				SortOrder:      sortIdx,
			}
			sortIdx++
			if err := tx.WithContext(ctx).Create(&entry).Error; err != nil {
				return 0, err
			}
			if ls.schema.IsRequired {
				totalRequired++
			}
		}
	}
	return totalRequired, nil
}

// FinalizeSubmission 在订单创建末尾（所有 OrderItem 已展开后）写一行 submission 聚合。
// 入参 totalRequired/totalOptional 由 Create 调用方累加。
func (s *OrderFormService) FinalizeSubmission(ctx context.Context, tx *gorm.DB, orderID uint, orderCode string) (*model.OrderFormSubmission, error) {
	// 直接从 entries 反查统计，避免调用方累加错位
	var entries []model.OrderFormEntry
	if err := tx.WithContext(ctx).Where("order_id = ?", orderID).Find(&entries).Error; err != nil {
		return nil, err
	}
	totalRequired, totalOptional := 0, 0
	for _, e := range entries {
		if e.IsRequired {
			totalRequired++
		} else {
			totalOptional++
		}
	}
	var filledAt *time.Time
	if totalRequired == 0 {
		now := time.Now()
		filledAt = &now
	}

	var existing model.OrderFormSubmission
	err := tx.WithContext(ctx).Where("order_id = ?", orderID).First(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		row := &model.OrderFormSubmission{
			OrderID:           orderID,
			OrderCode:         orderCode,
			TotalRequired:     totalRequired,
			TotalOptional:     totalOptional,
			SubmittedRequired: 0,
			SubmittedOptional: 0,
			FilledAt:          filledAt,
		}
		if err := tx.WithContext(ctx).Create(row).Error; err != nil {
			return nil, err
		}
		return row, nil
	}

	// 订单 id 复用或重复 Finalize 时，更新已有聚合行，避免 uniqueIndex 23505。
	if err := tx.WithContext(ctx).Model(&existing).Updates(map[string]any{
		"order_code":         orderCode,
		"total_required":     totalRequired,
		"total_optional":     totalOptional,
		"submitted_required": 0,
		"submitted_optional": 0,
		"filled_at":          filledAt,
	}).Error; err != nil {
		return nil, err
	}
	existing.OrderCode = orderCode
	existing.TotalRequired = totalRequired
	existing.TotalOptional = totalOptional
	existing.SubmittedRequired = 0
	existing.SubmittedOptional = 0
	existing.FilledAt = filledAt
	return &existing, nil
}

// === 用户侧 ===

// ListEntries 按 sort_order 拉取订单的所有 entry。
func (s *OrderFormService) ListEntries(ctx context.Context, orderID uint) ([]model.OrderFormEntry, error) {
	var rows []model.OrderFormEntry
	err := s.db.WithContext(ctx).Where("order_id = ?", orderID).
		Order("sort_order ASC, id ASC").Find(&rows).Error
	return rows, err
}

// GetEntry 取单条 entry。
func (s *OrderFormService) GetEntry(ctx context.Context, entryID uint) (*model.OrderFormEntry, error) {
	var row model.OrderFormEntry
	err := s.db.WithContext(ctx).Where("id = ?", entryID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrFormEntryNotFound
		}
		return nil, err
	}
	return &row, nil
}

// GetSummary 取订单的填写聚合。
func (s *OrderFormService) GetSummary(ctx context.Context, orderID uint) (*model.OrderFormSubmission, error) {
	var row model.OrderFormSubmission
	err := s.db.WithContext(ctx).Where("order_id = ?", orderID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// SubmitEntry 用户提交一份表单的响应。
//   - response 是 {field_code: any} 形式（前端按字段类型构造）
//   - 校验必填、长度
//   - 写 entry + 更新 submission；若变成"全部必填到位"则推订单状态
//   - 返回是否触发了订单状态推进
func (s *OrderFormService) SubmitEntry(
	ctx context.Context,
	order *model.Order,
	productType string,
	entryID uint,
	response map[string]any,
) (entry *model.OrderFormEntry, justFilled bool, err error) {
	var row model.OrderFormEntry
	err = s.db.WithContext(ctx).Where("id = ? AND order_id = ?", entryID, order.ID).
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, false, ErrFormEntryNotFound
		}
		return nil, false, err
	}
	if row.Status == model.FormResponseStatusSubmitted {
		return &row, false, ErrFormEntryAlreadySubmitted
	}

	// 解析 snapshot，得到字段定义
	var snap formSnapshot
	if err := json.Unmarshal([]byte(row.SchemaSnapshot), &snap); err != nil {
		return nil, false, fmt.Errorf("schema snapshot parse: %w", err)
	}
	normalized, err := validateAndNormalize(snap.Fields, response)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %s", ErrFormResponseInvalid, err.Error())
	}

	respBytes, _ := json.Marshal(normalized)
	now := time.Now()

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 写 entry
		if err := tx.Model(&model.OrderFormEntry{}).
			Where("id = ?", row.ID).
			Updates(map[string]any{
				"status":       model.FormResponseStatusSubmitted,
				"response":     string(respBytes),
				"submitted_at": &now,
			}).Error; err != nil {
			return err
		}

		// 更新 submission 计数
		field := "submitted_optional"
		if row.IsRequired {
			field = "submitted_required"
		}
		if err := tx.Model(&model.OrderFormSubmission{}).
			Where("order_id = ?", order.ID).
			UpdateColumn(field, gorm.Expr(field+" + 1")).Error; err != nil {
			return err
		}

		// 重新读取 submission 以判断是否全部必填到位
		var sub model.OrderFormSubmission
		if err := tx.Where("order_id = ?", order.ID).First(&sub).Error; err != nil {
			return err
		}
		if sub.SubmittedRequired >= sub.TotalRequired && sub.FilledAt == nil {
			if err := tx.Model(&model.OrderFormSubmission{}).
				Where("order_id = ?", order.ID).
				Update("filled_at", &now).Error; err != nil {
				return err
			}
			justFilled = true
		}

		// 推动订单状态：仅当 justFilled 且当前订单还在 pending_form 时
		if err := recordOnlineOrderStatus(tx, order, "买家已提交交付表单"); err != nil {
			return err
		}
		if justFilled && order.Status == model.OrderStatusPendingForm {
			updates := map[string]any{}
			if productType == model.ProductTypeVirtual {
				updates["status"] = model.OrderStatusCompleted
				updates["closed_at"] = &now
			} else {
				updates["status"] = model.OrderStatusInProgress
			}
			if err := tx.Model(&model.Order{}).
				Where("id = ? AND status = ?", order.ID, model.OrderStatusPendingForm).
				Updates(updates).Error; err != nil {
				return err
			}
			if err := recordOnlineOrderStatus(tx, order, "必填表单已齐全，订单进入后续交付流程"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}

	row.Status = model.FormResponseStatusSubmitted
	row.SubmittedAt = &now
	row.Response = string(respBytes)

	if justFilled {
		var latest model.Order
		if ferr := s.db.WithContext(ctx).Where("id = ?", order.ID).First(&latest).Error; ferr == nil {
			_ = ensureAppLicensesForPaidOrder(s.db.WithContext(ctx), &latest)
		}
		s.notifyFormCompleted(ctx, order)
	}
	return &row, justFilled, nil
}

func (s *OrderFormService) notifyFormCompleted(ctx context.Context, order *model.Order) {
	if s.notifySvc == nil || order.BuyerUserID == 0 {
		return
	}
	target := RecipientTarget{UserIDs: []uint{order.BuyerUserID}}
	vars := map[string]string{"order_code": order.Code}
	_, err := s.notifySvc.Send(NotificationSendInput{
		Target:   target,
		Template: "order.form_completed",
		Vars:     vars,
		LinkURL:  "/orders/" + order.Code,
		Category: "order",
	})
	if err == nil {
		return
	}
	if errors.Is(err, ErrNotificationTemplateMiss) || errors.Is(err, ErrNotificationTemplateOff) {
		_, fbErr := s.notifySvc.Send(NotificationSendInput{
			Target:   target,
			Title:    "表单已完成",
			Content:  fmt.Sprintf("订单 %s 的表单已全部填写完毕，订单进入下一步。", order.Code),
			LinkURL:  "/orders/" + order.Code,
			Category: "order",
		})
		if fbErr != nil {
			logger.L.Warn("notify form_completed fallback failed", "err", fbErr, "order", order.Code)
		}
		return
	}
	logger.L.Warn("notify form_completed failed", "err", err, "order", order.Code)
}

// NotifyFormRequired 下单后通知需填表（由 Create 调用）。
func (s *OrderFormService) NotifyFormRequired(ctx context.Context, order *model.Order, requiredCount int) {
	if s.notifySvc == nil || requiredCount <= 0 || order.BuyerUserID == 0 {
		return
	}
	target := RecipientTarget{UserIDs: []uint{order.BuyerUserID}}
	vars := map[string]string{
		"order_code": order.Code,
		"count":      fmt.Sprintf("%d", requiredCount),
	}
	_, err := s.notifySvc.Send(NotificationSendInput{
		Target:   target,
		Template: "order.form_required",
		Vars:     vars,
		LinkURL:  "/orders/" + order.Code,
		Category: "order",
	})
	if err == nil {
		return
	}
	if errors.Is(err, ErrNotificationTemplateMiss) || errors.Is(err, ErrNotificationTemplateOff) {
		_, fbErr := s.notifySvc.Send(NotificationSendInput{
			Target:   target,
			Title:    "订单需要填写表单",
			Content:  fmt.Sprintf("订单 %s 还需要您填写 %d 份表单后才能进入下一步。", order.Code, requiredCount),
			LinkURL:  "/orders/" + order.Code,
			Category: "order",
		})
		if fbErr != nil {
			logger.L.Warn("notify form_required fallback failed", "err", fbErr, "order", order.Code)
		}
		return
	}
	logger.L.Warn("notify form_required failed", "err", err, "order", order.Code)
}

// === schema snapshot 内部结构 ===

type formSnapshot struct {
	Title           string               `json:"title"`
	Description     string               `json:"description"`
	DescriptionRich string               `json:"description_rich,omitempty"`
	IsRequired      bool                 `json:"is_required"`
	Fields          []snapshotField      `json:"fields"`
	Attachments     []snapshotAttachment `json:"attachments,omitempty"`
}

// label 给买家看的字段名（表单里的名称；没有名称时才用编码）。
func (f snapshotField) label() string {
	if l := strings.TrimSpace(f.Label); l != "" {
		return l
	}
	return f.Code
}

type snapshotField struct {
	Code        string            `json:"code"`
	Label       string            `json:"label"`
	Type        string            `json:"type"`
	Placeholder string            `json:"placeholder,omitempty"`
	HelpText    string            `json:"help_text,omitempty"`
	HelpRich    string            `json:"help_rich,omitempty"`
	IsRequired  bool              `json:"is_required"`
	Options     []FormFieldOption `json:"options,omitempty"`
	Config      json.RawMessage   `json:"config,omitempty"`
	MaxLen      int               `json:"max_len,omitempty"`
	AcceptMime  string            `json:"accept_mime,omitempty"`
	MaxSizeKB   int               `json:"max_size_kb,omitempty"`
}

type snapshotAttachment struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	ContentType string `json:"content_type,omitempty"`
}

func buildSnapshot(
	schema *model.FormSchema,
	fields []model.FormField,
	attachments []FormSchemaAttachmentView,
) formSnapshot {
	out := formSnapshot{
		Title:           schema.Title,
		Description:     schema.Description,
		DescriptionRich: schema.DescriptionRich,
		IsRequired:      schema.IsRequired,
		Fields:          make([]snapshotField, 0, len(fields)),
	}
	for _, f := range fields {
		opts := []FormFieldOption{}
		if f.Options != "" {
			_ = json.Unmarshal([]byte(f.Options), &opts)
		}
		var cfg json.RawMessage
		if f.Config != "" && f.Config != "{}" {
			cfg = json.RawMessage(f.Config)
		}
		out.Fields = append(out.Fields, snapshotField{
			Code:        f.Code,
			Label:       f.Label,
			Type:        f.Type,
			Placeholder: f.Placeholder,
			HelpText:    f.HelpText,
			HelpRich:    f.HelpRich,
			IsRequired:  f.IsRequired,
			Options:     opts,
			Config:      cfg,
			MaxLen:      f.MaxLen,
			AcceptMime:  f.AcceptMime,
			MaxSizeKB:   f.MaxSizeKB,
		})
	}
	for _, a := range attachments {
		out.Attachments = append(out.Attachments, snapshotAttachment{
			ID:          a.AttachmentID,
			Name:        a.Name,
			URL:         a.URL,
			SizeBytes:   a.SizeBytes,
			ContentType: a.ContentType,
		})
	}
	return out
}

// loadSchema 直接通过 tx 读，避免事务隔离问题。
func loadSchema(
	ctx context.Context, tx *gorm.DB, subjectType string, subjectID uint,
) (*model.FormSchema, []model.FormField, []FormSchemaAttachmentView, error) {
	var schema model.FormSchema
	err := tx.WithContext(ctx).
		Where("subject_type = ? AND subject_id = ?", subjectType, subjectID).
		First(&schema).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, nil, nil
		}
		return nil, nil, nil, err
	}
	var fields []model.FormField
	if err := tx.WithContext(ctx).Where("schema_id = ?", schema.ID).
		Order("sort_order ASC, id ASC").Find(&fields).Error; err != nil {
		return nil, nil, nil, err
	}
	productID, err := formSubjectProductID(tx.WithContext(ctx), subjectType, subjectID)
	if err != nil {
		return nil, nil, nil, err
	}
	// 订单表单快照只带主体所在商品自己的附件（NV-24）。
	atts, err := loadFormAttachmentViews(tx.WithContext(ctx), schema.ID, productID)
	if err != nil {
		return nil, nil, nil, err
	}
	return &schema, fields, atts, nil
}

// === 校验 / 归一化 ===

func validateAndNormalize(fields []snapshotField, in map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(fields))
	for _, f := range fields {
		raw, present := in[f.Code]
		switch f.Type {
		case model.FormFieldText, model.FormFieldTextarea:
			s := ""
			if present {
				s, _ = raw.(string)
				s = strings.TrimSpace(s)
			}
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if f.MaxLen > 0 && len([]rune(s)) > f.MaxLen {
				return nil, fmt.Errorf("「%s」超过最大长度 %d", f.label(), f.MaxLen)
			}
			out[f.Code] = s

		case model.FormFieldRadio, model.FormFieldSelect:
			s := ""
			if present {
				s, _ = raw.(string)
				s = strings.TrimSpace(s)
			}
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if s != "" && !optionExists(f.Options, s) {
				return nil, fmt.Errorf("「%s」的值不在候选项中", f.label())
			}
			out[f.Code] = s

		case model.FormFieldCheckbox:
			values := []string{}
			if present {
				switch v := raw.(type) {
				case []any:
					for _, x := range v {
						if str, ok := x.(string); ok {
							values = append(values, strings.TrimSpace(str))
						}
					}
				case []string:
					for _, x := range v {
						values = append(values, strings.TrimSpace(x))
					}
				}
			}
			if f.IsRequired && len(values) == 0 {
				return nil, fmt.Errorf("「%s」至少需要一个选项", f.label())
			}
			for _, v := range values {
				if !optionExists(f.Options, v) {
					return nil, fmt.Errorf("「%s」的值 %q 不在候选项中", f.label(), v)
				}
			}
			out[f.Code] = values

		case model.FormFieldFile:
			s := ""
			if present {
				s, _ = raw.(string)
				s = strings.TrimSpace(s)
			}
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」必须上传文件", f.label())
			}
			if s != "" && !isFileURL(s) {
				return nil, fmt.Errorf("「%s」的文件 URL 无效", f.label())
			}
			out[f.Code] = s

		case model.FormFieldMultifile:
			urls := []string{}
			if present {
				switch v := raw.(type) {
				case []any:
					for _, x := range v {
						if str, ok := x.(string); ok {
							if s := strings.TrimSpace(str); s != "" {
								urls = append(urls, s)
							}
						}
					}
				case []string:
					for _, x := range v {
						if s := strings.TrimSpace(x); s != "" {
							urls = append(urls, s)
						}
					}
				}
			}
			if f.IsRequired && len(urls) == 0 {
				return nil, fmt.Errorf("「%s」至少需上传一个文件", f.label())
			}
			if cfg := parseFieldConfig(f.Config); cfg.MultiMax != nil && *cfg.MultiMax > 0 && len(urls) > *cfg.MultiMax {
				return nil, fmt.Errorf("「%s」最多上传 %d 个文件", f.label(), *cfg.MultiMax)
			}
			for _, u := range urls {
				if !isFileURL(u) {
					return nil, fmt.Errorf("「%s」存在无效的文件 URL", f.label())
				}
			}
			out[f.Code] = urls

		case model.FormFieldNumber, model.FormFieldSlider, model.FormFieldRating:
			// 判空：未提交 / 空字符串 → 空；rating 额外把 0 视为「未评分」。
			empty := !present
			if s, ok := raw.(string); ok && strings.TrimSpace(s) == "" {
				empty = true
			}
			num, numOK := toFloat(raw)
			if f.Type == model.FormFieldRating && (!numOK || num == 0) {
				empty = true
			}
			if f.IsRequired && empty {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if empty {
				out[f.Code] = nil
				break
			}
			if !numOK {
				return nil, fmt.Errorf("「%s」必须为数字", f.label())
			}
			cfg := parseFieldConfig(f.Config)
			minP, maxP := cfg.Min, cfg.Max
			if f.Type == model.FormFieldRating {
				lo := 1.0
				hi := 5.0
				if cfg.RatingMax != nil && *cfg.RatingMax > 0 {
					hi = float64(*cfg.RatingMax)
				}
				minP, maxP = &lo, &hi
			}
			if minP != nil && num < *minP {
				return nil, fmt.Errorf("「%s」不能小于 %v", f.label(), *minP)
			}
			if maxP != nil && num > *maxP {
				return nil, fmt.Errorf("「%s」不能大于 %v", f.label(), *maxP)
			}
			out[f.Code] = num

		case model.FormFieldEmail:
			s := stringOf(raw, present)
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if s != "" && !emailRE.MatchString(s) {
				return nil, fmt.Errorf("「%s」邮箱格式不正确", f.label())
			}
			out[f.Code] = s

		case model.FormFieldPhone:
			s := stringOf(raw, present)
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if s != "" && !phoneRE.MatchString(s) {
				return nil, fmt.Errorf("「%s」手机号/电话格式不正确", f.label())
			}
			out[f.Code] = s

		case model.FormFieldURL:
			s := stringOf(raw, present)
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if s != "" {
				u, err := url.ParseRequestURI(s)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
					return nil, fmt.Errorf("「%s」链接格式不正确（需 http/https）", f.label())
				}
			}
			out[f.Code] = s

		case model.FormFieldDate:
			s := stringOf(raw, present)
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if s != "" {
				if _, err := time.Parse("2006-01-02", s); err != nil {
					return nil, fmt.Errorf("「%s」日期格式不正确（YYYY-MM-DD）", f.label())
				}
			}
			out[f.Code] = s

		case model.FormFieldDatetime:
			s := stringOf(raw, present)
			if f.IsRequired && s == "" {
				return nil, fmt.Errorf("「%s」不能为空", f.label())
			}
			if s != "" && !parseDatetime(s) {
				return nil, fmt.Errorf("「%s」日期时间格式不正确", f.label())
			}
			out[f.Code] = s

		case model.FormFieldSection, model.FormFieldDivider:
			// 纯展示：不收集答案、不计必填，跳过。
			continue

		default:
			return nil, fmt.Errorf("「%s」不支持的类型 %q", f.label(), f.Type)
		}
	}
	return out, nil
}

func optionExists(opts []FormFieldOption, value string) bool {
	for _, o := range opts {
		if o.Value == value {
			return true
		}
	}
	return false
}

// fieldConfig 从 snapshotField.Config 解析出校验相关的题型参数。
type fieldConfig struct {
	Min       *float64 `json:"min"`
	Max       *float64 `json:"max"`
	RatingMax *int     `json:"ratingMax"`
	MultiMax  *int     `json:"multiMax"`
}

func parseFieldConfig(raw json.RawMessage) fieldConfig {
	var c fieldConfig
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &c)
	}
	return c
}

var (
	emailRE = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
	// 宽松电话/手机校验：允许 +、数字、空格、连字符与括号，长度 5-20。
	phoneRE = regexp.MustCompile(`^\+?[0-9][0-9\-\s()]{4,19}$`)
)

func stringOf(raw any, present bool) string {
	if !present {
		return ""
	}
	s, _ := raw.(string)
	return strings.TrimSpace(s)
}

func isFileURL(s string) bool {
	return strings.HasPrefix(s, "/api/v1/files/") || strings.HasPrefix(s, "http")
}

func toFloat(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

// parseDatetime 接受 RFC3339 或 HTML datetime-local（YYYY-MM-DDTHH:MM[:SS]）。
func parseDatetime(s string) bool {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if _, err := time.Parse(layout, s); err == nil {
			return true
		}
	}
	return false
}
