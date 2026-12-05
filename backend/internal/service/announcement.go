package service

import (
	"errors"
	"time"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

type AnnouncementService struct{ db *gorm.DB }

func NewAnnouncement(db *gorm.DB) *AnnouncementService { return &AnnouncementService{db: db} }

type AnnouncementInput struct {
	Title      string          `json:"title" binding:"required"`
	Content    string          `json:"content" binding:"required"`
	Priority   int8            `json:"priority"`
	Pinned     bool            `json:"pinned"`
	ForcePopup bool            `json:"force_popup"`
	PublishAt  *time.Time      `json:"publish_at"`
	ExpireAt   *time.Time      `json:"expire_at"`
	Status     int8            `json:"status"` // 0 草稿 / 1 已发布；缺省 1
	Target     RecipientTarget `json:"target"`
}

// MineItem 是 ListMine / Popups 返回行：原始公告 + is_read / read_at。
type MineItem struct {
	model.Announcement
	IsRead bool       `json:"is_read"`
	ReadAt *time.Time `json:"read_at,omitempty"`
}

var ErrAnnouncementTargetEmpty = errors.New("公告：至少需要选择一个接收目标")

func (s *AnnouncementService) Create(operatorID uint, in AnnouncementInput) (*model.Announcement, error) {
	if !in.Target.HasAny() {
		return nil, ErrAnnouncementTargetEmpty
	}
	now := time.Now()
	publishAt := now
	if in.PublishAt != nil {
		publishAt = *in.PublishAt
	}
	status := in.Status
	if status == 0 && in.Target.HasAny() {
		// 默认直接发布（草稿需显式传 0 + 通过 endpoint 区分；当前 API 默认 1）
		status = model.AnnouncementStatusPublished
	}
	a := &model.Announcement{
		Title:      in.Title,
		Content:    SanitizeHTML(in.Content),
		Priority:   in.Priority,
		Pinned:     in.Pinned,
		ForcePopup: in.ForcePopup,
		PublishAt:  publishAt,
		ExpireAt:   in.ExpireAt,
		Status:     status,
		TargetAll:  in.Target.All,
		CreatedBy:  operatorID,
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(a).Error; err != nil {
			return err
		}
		return s.replaceTargets(tx, a, in.Target)
	})
	if err != nil {
		return nil, err
	}
	if a.Status == model.AnnouncementStatusPublished {
		s.pushNew(a, in.Target)
	}
	return s.Get(a.ID)
}

func (s *AnnouncementService) Update(id uint, in AnnouncementInput) (*model.Announcement, error) {
	if !in.Target.HasAny() {
		return nil, ErrAnnouncementTargetEmpty
	}
	var a model.Announcement
	if err := s.db.First(&a, id).Error; err != nil {
		return nil, err
	}
	updates := map[string]any{
		"title":       in.Title,
		"content":     SanitizeHTML(in.Content),
		"priority":    in.Priority,
		"pinned":      in.Pinned,
		"force_popup": in.ForcePopup,
		"target_all":  in.Target.All,
	}
	if in.PublishAt != nil {
		updates["publish_at"] = *in.PublishAt
	}
	updates["expire_at"] = in.ExpireAt // 允许置 null
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&a).Updates(updates).Error; err != nil {
			return err
		}
		return s.replaceTargets(tx, &a, in.Target)
	})
	if err != nil {
		return nil, err
	}
	return s.Get(id)
}

func (s *AnnouncementService) replaceTargets(tx *gorm.DB, a *model.Announcement, t RecipientTarget) error {
	users := make([]model.User, 0, len(t.UserIDs))
	for _, id := range t.UserIDs {
		users = append(users, model.User{Base: model.Base{ID: id}})
	}
	if err := tx.Model(a).Association("TargetUsers").Replace(users); err != nil {
		return err
	}
	roles := make([]model.Role, 0, len(t.RoleIDs))
	for _, id := range t.RoleIDs {
		roles = append(roles, model.Role{Base: model.Base{ID: id}})
	}
	if err := tx.Model(a).Association("TargetRoles").Replace(roles); err != nil {
		return err
	}
	groups := make([]model.UserGroup, 0, len(t.GroupIDs))
	for _, id := range t.GroupIDs {
		groups = append(groups, model.UserGroup{Base: model.Base{ID: id}})
	}
	if err := tx.Model(a).Association("TargetGroups").Replace(groups); err != nil {
		return err
	}
	return nil
}

func (s *AnnouncementService) Publish(id uint) error {
	var a model.Announcement
	if err := s.db.Preload("TargetUsers").Preload("TargetRoles").Preload("TargetGroups").First(&a, id).Error; err != nil {
		return err
	}
	updates := map[string]any{"status": model.AnnouncementStatusPublished}
	if a.PublishAt.IsZero() {
		updates["publish_at"] = time.Now()
	}
	if err := s.db.Model(&a).Updates(updates).Error; err != nil {
		return err
	}
	target := targetFromAnnouncement(&a)
	a.Status = model.AnnouncementStatusPublished
	s.pushNew(&a, target)
	return nil
}

func (s *AnnouncementService) Withdraw(id uint) error {
	return s.db.Model(&model.Announcement{}).
		Where("id = ?", id).
		Update("status", model.AnnouncementStatusWithdrawn).Error
}

func (s *AnnouncementService) Delete(id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("announcement_id = ?", id).Delete(&model.AnnouncementRead{}).Error; err != nil {
			return err
		}
		// 清理多对多
		if err := tx.Exec("DELETE FROM announcement_target_users WHERE announcement_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM announcement_target_roles WHERE announcement_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Exec("DELETE FROM announcement_target_groups WHERE announcement_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Delete(&model.Announcement{}, id).Error
	})
}

func (s *AnnouncementService) Get(id uint) (*model.Announcement, error) {
	var a model.Announcement
	if err := s.db.
		Preload("TargetUsers").
		Preload("TargetRoles").
		Preload("TargetGroups").
		First(&a, id).Error; err != nil {
		return nil, err
	}
	return &a, nil
}

type AnnouncementListFilter struct {
	Page    int
	Size    int
	Keyword string
	Status  *int8
}

func (s *AnnouncementService) ListAdmin(f AnnouncementListFilter) ([]model.Announcement, int64, error) {
	page, size := f.Page, f.Size
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 20
	}
	q := s.db.Model(&model.Announcement{})
	if f.Keyword != "" {
		q = q.Where("title ILIKE ?", "%"+f.Keyword+"%")
	}
	if f.Status != nil {
		q = q.Where("status = ?", *f.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var items []model.Announcement
	if err := q.
		Preload("TargetUsers").
		Preload("TargetRoles").
		Preload("TargetGroups").
		Order("pinned DESC, id DESC").
		Offset((page - 1) * size).Limit(size).
		Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListMine 当前用户可见公告（含 is_read 标记）。
// 可见条件：status=published AND publish_at<=now AND (expire_at IS NULL OR expire_at>now)
//
//	AND ( target_all=true OR id ∈ 用户/角色/组并集 )
func (s *AnnouncementService) ListMine(userID uint, page, size int, onlyUnread bool) ([]MineItem, int64, error) {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 200 {
		size = 20
	}
	q := s.visibleQuery(userID)
	if onlyUnread {
		q = q.Where("ar.read_at IS NULL")
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []struct {
		model.Announcement
		ReadAt *time.Time `gorm:"column:read_at"`
	}
	if err := q.
		Order("announcements.pinned DESC, announcements.priority DESC, announcements.publish_at DESC, announcements.id DESC").
		Offset((page - 1) * size).Limit(size).
		Select("announcements.*, ar.read_at AS read_at").
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]MineItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, MineItem{Announcement: r.Announcement, IsRead: r.ReadAt != nil, ReadAt: r.ReadAt})
	}
	return items, total, nil
}

// PendingPopups 当前用户尚未读的强制弹窗公告（force_popup=true）。
func (s *AnnouncementService) PendingPopups(userID uint) ([]MineItem, error) {
	q := s.visibleQuery(userID).
		Where("announcements.force_popup = ?", true).
		Where("ar.read_at IS NULL")
	var rows []struct {
		model.Announcement
		ReadAt *time.Time `gorm:"column:read_at"`
	}
	if err := q.
		Order("announcements.priority DESC, announcements.publish_at DESC").
		Select("announcements.*, ar.read_at AS read_at").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]MineItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, MineItem{Announcement: r.Announcement, IsRead: false, ReadAt: nil})
	}
	return items, nil
}

func (s *AnnouncementService) UnreadCount(userID uint) (int64, error) {
	var n int64
	if err := s.visibleQuery(userID).
		Where("ar.read_at IS NULL").
		Count(&n).Error; err != nil {
		return 0, err
	}
	return n, nil
}

// MarkRead 写入首次已读时间；幂等：重复调用不会覆盖最早 ReadAt（PG ON CONFLICT DO NOTHING）。
func (s *AnnouncementService) MarkRead(userID, announcementID uint) error {
	// 校验该用户对该公告确实可见，避免任意 ID 都能写记录污染表
	var visible int64
	if err := s.visibleQuery(userID).
		Where("announcements.id = ?", announcementID).
		Count(&visible).Error; err != nil {
		return err
	}
	if visible == 0 {
		return gorm.ErrRecordNotFound
	}
	return s.db.Exec(`
		INSERT INTO announcement_reads (announcement_id, user_id, read_at)
		VALUES (?, ?, ?)
		ON CONFLICT (announcement_id, user_id) DO NOTHING
	`, announcementID, userID, time.Now()).Error
}

// visibleQuery 返回带 LEFT JOIN announcement_reads 的查询，
// 调用方可继续 Where / Order / Count / Find；查询结果含 ar.read_at 列。
func (s *AnnouncementService) visibleQuery(userID uint) *gorm.DB {
	now := time.Now()
	visibilityCond := `
		announcements.target_all = TRUE
		OR EXISTS (SELECT 1 FROM announcement_target_users tu
			WHERE tu.announcement_id = announcements.id AND tu.user_id = ?)
		OR EXISTS (SELECT 1 FROM announcement_target_roles tr
			JOIN user_roles ur ON ur.role_id = tr.role_id
			WHERE tr.announcement_id = announcements.id AND ur.user_id = ?)
		OR EXISTS (SELECT 1 FROM announcement_target_groups tg
			JOIN user_group_users ug ON ug.user_group_id = tg.user_group_id
			WHERE tg.announcement_id = announcements.id AND ug.user_id = ?)
	`
	return s.db.Table("announcements").
		Joins("LEFT JOIN announcement_reads ar ON ar.announcement_id = announcements.id AND ar.user_id = ?", userID).
		Where("announcements.status = ?", model.AnnouncementStatusPublished).
		Where("announcements.publish_at <= ?", now).
		Where("announcements.expire_at IS NULL OR announcements.expire_at > ?", now).
		Where("("+visibilityCond+")", userID, userID, userID)
}

func (s *AnnouncementService) pushNew(a *model.Announcement, t RecipientTarget) {
	ids, err := ResolveUserIDs(s.db, t)
	if err != nil || len(ids) == 0 {
		return
	}
	ws.H.NotifyUsers(ids, ws.EventAnnouncementNew, map[string]any{
		"id":          a.ID,
		"title":       a.Title,
		"priority":    a.Priority,
		"force_popup": a.ForcePopup,
	})
}

func targetFromAnnouncement(a *model.Announcement) RecipientTarget {
	t := RecipientTarget{All: a.TargetAll}
	for _, u := range a.TargetUsers {
		t.UserIDs = append(t.UserIDs, u.ID)
	}
	for _, r := range a.TargetRoles {
		t.RoleIDs = append(t.RoleIDs, r.ID)
	}
	for _, g := range a.TargetGroups {
		t.GroupIDs = append(t.GroupIDs, g.ID)
	}
	return t
}
