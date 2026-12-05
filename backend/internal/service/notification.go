package service

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

type NotificationService struct{ db *gorm.DB }

func NewNotification(db *gorm.DB) *NotificationService { return &NotificationService{db: db} }

type NotificationSendInput struct {
	Target   RecipientTarget   `json:"target" binding:"required"`
	Title    string            `json:"title"`
	Content  string            `json:"content"`
	LinkURL  string            `json:"link_url"`
	Category string            `json:"category"`
	Payload  string            `json:"payload"`  // 任意 JSON 字符串
	Template string            `json:"template"` // 可选：使用模板 code，由后端渲染 Title/Content
	Vars     map[string]string `json:"vars"`     // 模板变量
}

var (
	ErrNotificationTargetEmpty  = errors.New("通知：目标为空")
	ErrNotificationContentEmpty = errors.New("通知：标题/内容不能为空")
	ErrNotificationTemplateMiss = errors.New("通知：模板不存在")
	ErrNotificationTemplateOff  = errors.New("通知：模板已被禁用")
	ErrNotificationLinkInvalid  = errors.New("通知：链接只能填写本站路径（以单个 / 开头，例如 /orders/xxx）")
)

// notificationLinkMaxLen 与 notifications.link_url 列宽一致。
const notificationLinkMaxLen = 512

// ValidateNotificationLink 只接受站内相对路径：单个 "/" 开头，不含反斜杠、控制字符、
// 空白、协议或主机。收件人点开通知时前端按这个值在站内跳转，
// 任何能指向站外或带脚本协议的值都在写库前拒绝。空串表示不带链接。
func ValidateNotificationLink(link string) error {
	if link == "" {
		return nil
	}
	if len(link) > notificationLinkMaxLen {
		return ErrNotificationLinkInvalid
	}
	if link[0] != '/' || strings.HasPrefix(link, "//") || strings.ContainsRune(link, '\\') {
		return ErrNotificationLinkInvalid
	}
	for _, r := range link {
		// 浏览器解析 URL 时会丢掉制表符和换行（"/<TAB>/evil" 会变成 "//evil"）；空白一并拒绝。
		if r <= 0x20 || r == 0x7f {
			return ErrNotificationLinkInvalid
		}
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return ErrNotificationLinkInvalid
	}
	return nil
}

// Send 给受众批量插入通知行 + WS 推送。
// 优先使用 template；若指定 template 而未找到，返回 ErrNotificationTemplateMiss。
func (s *NotificationService) Send(in NotificationSendInput) (int, error) {
	if !in.Target.HasAny() {
		return 0, ErrNotificationTargetEmpty
	}
	if err := ValidateNotificationLink(in.LinkURL); err != nil {
		return 0, err
	}
	title, content, source := in.Title, in.Content, "manual"
	category := in.Category
	if in.Template != "" {
		var tpl model.NotificationTemplate
		if err := s.db.Where("code = ?", in.Template).First(&tpl).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return 0, ErrNotificationTemplateMiss
			}
			return 0, err
		}
		if !tpl.Enabled {
			return 0, ErrNotificationTemplateOff
		}
		title = renderTemplate(tpl.Title, in.Vars)
		content = renderTemplate(tpl.Content, in.Vars)
		source = "tpl:" + tpl.Code
		if category == "" {
			category = tpl.Category
		}
	}
	if title == "" || content == "" {
		return 0, ErrNotificationContentEmpty
	}
	content = SanitizeHTML(content)
	if category == "" {
		category = "system"
	}

	userIDs, err := ResolveUserIDs(s.db, in.Target)
	if err != nil {
		return 0, err
	}
	if len(userIDs) == 0 {
		return 0, nil
	}

	rows := make([]model.Notification, 0, len(userIDs))
	for _, uid := range userIDs {
		rows = append(rows, model.Notification{
			UserID:   uid,
			Category: category,
			Title:    title,
			Content:  content,
			LinkURL:  in.LinkURL,
			Payload:  in.Payload,
			Source:   source,
		})
	}
	// CreateInBatches 避免单条 INSERT 性能差
	if err := s.db.CreateInBatches(&rows, 200).Error; err != nil {
		return 0, err
	}

	ws.H.NotifyUsers(userIDs, ws.EventNotificationNew, map[string]any{
		"category": category,
		"title":    title,
	})
	return len(rows), nil
}

// SendByTemplate 业务侧便捷调用：直接以模板 code + 变量发出通知。
func (s *NotificationService) SendByTemplate(code string, vars map[string]string, target RecipientTarget) (int, error) {
	return s.Send(NotificationSendInput{Template: code, Vars: vars, Target: target})
}

type NotificationListFilter struct {
	Page       int
	Size       int
	Category   string
	OnlyUnread bool
}

func (s *NotificationService) ListMine(userID uint, f NotificationListFilter) ([]model.Notification, int64, error) {
	page, size := f.Page, f.Size
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 20
	}
	q := s.db.Model(&model.Notification{}).Where("user_id = ?", userID)
	if f.Category != "" {
		q = q.Where("category = ?", f.Category)
	}
	if f.OnlyUnread {
		q = q.Where("read_at IS NULL")
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Notification
	if err := q.
		Order("id DESC").
		Offset((page - 1) * size).Limit(size).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func (s *NotificationService) UnreadCount(userID uint) (int64, error) {
	var n int64
	err := s.db.Model(&model.Notification{}).
		Where("user_id = ? AND read_at IS NULL", userID).Count(&n).Error
	return n, err
}

func (s *NotificationService) MarkRead(userID, id uint) error {
	now := time.Now()
	return s.db.Model(&model.Notification{}).
		Where("id = ? AND user_id = ? AND read_at IS NULL", id, userID).
		Update("read_at", now).Error
}

func (s *NotificationService) MarkAllRead(userID uint) error {
	now := time.Now()
	return s.db.Model(&model.Notification{}).
		Where("user_id = ? AND read_at IS NULL", userID).
		Update("read_at", now).Error
}

func (s *NotificationService) Delete(userID, id uint) error {
	return s.db.Where("id = ? AND user_id = ?", id, userID).
		Delete(&model.Notification{}).Error
}

// ===== 模板 CRUD =====

type TemplateInput struct {
	Code     string `json:"code" binding:"required"`
	Title    string `json:"title" binding:"required"`
	Content  string `json:"content" binding:"required"`
	Category string `json:"category"`
	Enabled  *bool  `json:"enabled"`
}

func (s *NotificationService) TemplateList(keyword string) ([]model.NotificationTemplate, error) {
	q := s.db.Model(&model.NotificationTemplate{})
	if keyword != "" {
		q = q.Where("code ILIKE ? OR title ILIKE ?", "%"+keyword+"%", "%"+keyword+"%")
	}
	var items []model.NotificationTemplate
	err := q.Order("id DESC").Find(&items).Error
	return items, err
}

func (s *NotificationService) TemplateCreate(in TemplateInput) (*model.NotificationTemplate, error) {
	cat := in.Category
	if cat == "" {
		cat = "system"
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	t := &model.NotificationTemplate{
		Code:     in.Code,
		Title:    in.Title,
		Content:  SanitizeHTML(in.Content),
		Category: cat,
		Enabled:  enabled,
	}
	if err := s.db.Create(t).Error; err != nil {
		return nil, err
	}
	return t, nil
}

func (s *NotificationService) TemplateUpdate(id uint, in TemplateInput) (*model.NotificationTemplate, error) {
	var t model.NotificationTemplate
	if err := s.db.First(&t, id).Error; err != nil {
		return nil, err
	}
	updates := map[string]any{
		"code":    in.Code,
		"title":   in.Title,
		"content": SanitizeHTML(in.Content),
	}
	if in.Category != "" {
		updates["category"] = in.Category
	}
	if in.Enabled != nil {
		updates["enabled"] = *in.Enabled
	}
	if err := s.db.Model(&t).Updates(updates).Error; err != nil {
		return nil, err
	}
	return &t, nil
}

func (s *NotificationService) TemplateDelete(id uint) error {
	return s.db.Delete(&model.NotificationTemplate{}, id).Error
}

// renderTemplate 简单 {var} 占位符替换；找不到的变量保持原样。
func renderTemplate(s string, vars map[string]string) string {
	if len(vars) == 0 {
		return s
	}
	out := s
	for k, v := range vars {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}
