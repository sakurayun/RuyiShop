package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 批量派发礼物订单服务。
//
// 管理员把一批用户（按 B 站 UID）组织成「派单任务」，给他们赠送虚拟/实体商品。
// 礼物订单无支付、金额记 0、不扣余额、不预占库存。
//
// 设计要点：
//   - BatchOrderRecipient + BatchOrderItem 始终是「期望状态」的真实来源；
//     每个 recipient 有商品时对应恰好一个 Order（source=gift_batch）。
//   - 草稿期：增删名单/商品只改草稿表。
//   - 已发布：增删立即生效——syncRecipientOrder 把该 recipient 的 Order 重建为
//     与其 BatchOrderItem 一致（全量删旧建新 OrderItem；礼物订单无价格/库存副作用，安全）。

var (
	ErrBatchTaskNotFound         = errors.New("派单任务不存在")
	ErrBatchTaskNotDraft         = errors.New("任务不在草稿状态，无法执行该操作")
	ErrBatchTaskAlreadyPublished = errors.New("任务已发布，请勿重复发布")
	ErrBatchRecipientNotFound    = errors.New("名单成员不存在")
	ErrBatchItemNotFound         = errors.New("待派发商品不存在")
	ErrBatchSkuNotFound          = errors.New("商品 SKU 不存在")
	ErrGiftAddrNotAllowed        = errors.New("该礼物订单不允许修改收货地址")
	ErrGiftAddrDeadline          = errors.New("收货地址修改截止时间已过")
)

type BatchOrderService struct {
	db     *gorm.DB
	notify *NotificationService
}

func NewBatchOrder(db *gorm.DB, notify *NotificationService) *BatchOrderService {
	return &BatchOrderService{db: db, notify: notify}
}

// === 任务 CRUD ===

type CreateTaskInput struct {
	Name                  string     `json:"name"`
	Note                  string     `json:"note"`
	MerchantID            uint       `json:"merchant_id"`
	AllowAddressChange    bool       `json:"allow_address_change"`
	AddressChangeDeadline *time.Time `json:"address_change_deadline"`
}

// TaskRow 列表行，附商家名。
type TaskRow struct {
	model.BatchOrderTask
	MerchantName string `json:"merchant_name"`
}

// TaskDetail 任务详情：任务 + 名单（每个成员含其待派发商品）。
type TaskDetail struct {
	Task       model.BatchOrderTask `json:"task"`
	Recipients []RecipientDetail    `json:"recipients"`
}

type RecipientDetail struct {
	model.BatchOrderRecipient
	Items []model.BatchOrderItem `json:"items"`
}

type TaskListInput struct {
	Status     string
	MerchantID uint
	Page, Size int
}

func (s *BatchOrderService) CreateTask(creatorUserID uint, in CreateTaskInput) (*model.BatchOrderTask, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("任务名称不能为空")
	}
	if in.MerchantID == 0 {
		return nil, errors.New("请选择礼物归属商家")
	}
	ok, err := CanAccessMerchant(s.db, creatorUserID, in.MerchantID, MerchantActionWrite)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBatchTaskNotFound
	}
	task := &model.BatchOrderTask{
		Name:                  name,
		Note:                  strings.TrimSpace(in.Note),
		MerchantID:            in.MerchantID,
		Status:                model.BatchTaskStatusDraft,
		AllowAddressChange:    in.AllowAddressChange,
		AddressChangeDeadline: in.AddressChangeDeadline,
		CreatedByUserID:       creatorUserID,
	}
	if err := s.db.Create(task).Error; err != nil {
		return nil, err
	}
	return task, nil
}

// UpdateTask 改名称/备注/改址策略。改址策略对所有订单动态生效，无需改订单。
func (s *BatchOrderService) UpdateTask(taskID uint, in CreateTaskInput) (*model.BatchOrderTask, error) {
	task, err := s.getTask(taskID)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("任务名称不能为空")
	}
	updates := map[string]any{
		"name":                    name,
		"note":                    strings.TrimSpace(in.Note),
		"allow_address_change":    in.AllowAddressChange,
		"address_change_deadline": in.AddressChangeDeadline,
	}
	if err := s.db.Model(task).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.getTask(taskID)
}

func (s *BatchOrderService) ListTasks(userID uint, in TaskListInput) ([]TaskRow, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Table("batch_order_tasks AS t").
		Joins("LEFT JOIN merchants AS m ON m.id = t.merchant_id")
	scope, err := MerchantScopeForUser(s.db, userID, MerchantActionRead)
	if err != nil {
		return nil, 0, err
	}
	if !scope.Super {
		if len(scope.MerchantIDs) == 0 {
			return []TaskRow{}, 0, nil
		}
		q = q.Where("t.merchant_id IN ?", scope.MerchantIDs)
	}
	if in.MerchantID > 0 {
		q = q.Where("t.merchant_id = ?", in.MerchantID)
	}
	if in.Status != "" {
		q = q.Where("t.status = ?", in.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []TaskRow
	err = q.Select("t.*, m.name AS merchant_name").
		Order("t.id DESC").
		Offset((in.Page - 1) * in.Size).Limit(in.Size).
		Scan(&rows).Error
	return rows, total, err
}

func (s *BatchOrderService) CanAccessTask(userID, taskID uint, action string) error {
	task, err := s.getTask(taskID)
	if err != nil {
		return err
	}
	ok, err := CanAccessMerchant(s.db, userID, task.MerchantID, action)
	if err != nil {
		return err
	}
	if !ok {
		return ErrBatchTaskNotFound
	}
	return nil
}

func (s *BatchOrderService) GetTask(taskID uint) (*TaskDetail, error) {
	task, err := s.getTask(taskID)
	if err != nil {
		return nil, err
	}
	var recipients []model.BatchOrderRecipient
	if err := s.db.Where("task_id = ?", taskID).Order("id ASC").Find(&recipients).Error; err != nil {
		return nil, err
	}
	var items []model.BatchOrderItem
	if err := s.db.Where("task_id = ?", taskID).Order("id ASC").Find(&items).Error; err != nil {
		return nil, err
	}
	itemsByRecipient := make(map[uint][]model.BatchOrderItem, len(recipients))
	for _, it := range items {
		itemsByRecipient[it.RecipientID] = append(itemsByRecipient[it.RecipientID], it)
	}
	detail := &TaskDetail{Task: *task, Recipients: make([]RecipientDetail, 0, len(recipients))}
	for _, r := range recipients {
		list := itemsByRecipient[r.ID]
		if list == nil {
			list = []model.BatchOrderItem{}
		}
		detail.Recipients = append(detail.Recipients, RecipientDetail{BatchOrderRecipient: r, Items: list})
	}
	return detail, nil
}

// DeleteTask 删除任务（仅草稿）。级联删名单与商品行。
func (s *BatchOrderService) DeleteTask(taskID uint) error {
	task, err := s.getTask(taskID)
	if err != nil {
		return err
	}
	if task.Status != model.BatchTaskStatusDraft {
		return ErrBatchTaskNotDraft
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("task_id = ?", taskID).Delete(&model.BatchOrderItem{}).Error; err != nil {
			return err
		}
		if err := tx.Where("task_id = ?", taskID).Delete(&model.BatchOrderRecipient{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.BatchOrderTask{}, taskID).Error
	})
}

// === 名单导入 ===

type RecipientInput struct {
	// UserID 与 BiliUID 二选一。给 UserID 时直接以该平台用户为收件人（昵称 / 头像没填时取账号的），
	// 用于"从平台用户列表选取"入口；BiliUID 入口仍可手填全部字段。
	// UserID 行只对有 user:read 的调用者（或超管）开放，否则只能选在本店下过已付款订单的买家（NV-17）。
	UserID        uint   `json:"user_id,omitempty"`
	BiliUID       string `json:"bili_uid,omitempty"`
	Nickname      string `json:"nickname,omitempty"`
	Avatar        string `json:"avatar,omitempty"`
	RecipientName string `json:"recipient_name,omitempty"`
	Phone         string `json:"phone,omitempty"`
	Address       string `json:"address,omitempty"`
}

type RecipientImportReport struct {
	Imported int `json:"imported"`
	Skipped  int `json:"skipped"`
	// CreatedUsers 导入时不再建号（占位账号在发布 / 生成订单时创建，NV-18），恒为 0；保留字段兼容旧前端。
	CreatedUsers int      `json:"created_users"`
	Errors       []string `json:"errors"`

	// RequiresConfirm + Duplicates：当调用方未传 confirm=true，且发现有 bili_uid
	// 已在名单中时，本次**不写入任何行**，仅回填这两个字段供前端弹窗二次确认。
	// 用户确认后调用方需带 confirm=true 重新调用，重复 bili_uid 仍会被静默跳过。
	RequiresConfirm bool     `json:"requires_confirm,omitempty"`
	Duplicates      []string `json:"duplicates,omitempty"`
}

// maxRecipientImportRows 每次导入名单最多多少行（NV-17 / NV-18）。
const maxRecipientImportRows = 500

var (
	// ErrRecipientImportTooMany 一次导入的行数超过上限（400）。
	ErrRecipientImportTooMany = fmt.Errorf("每次最多导入 %d 行，请分批导入", maxRecipientImportRows)
	// ErrBatchBiliUIDInvalid 名单里的 B 站 UID 不是数字，不能据此建占位账号。
	ErrBatchBiliUIDInvalid = errors.New("名单里有不是数字的 B 站 UID，请移除后重新添加")
)

// validBiliUID B 站 UID：纯数字（int64 以内）。
func validBiliUID(uid string) bool {
	if uid == "" || len(uid) > 19 {
		return false
	}
	for _, c := range uid {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// ImportRecipients 把名单绑定到任务。可对草稿 / 已发布任务调用（已发布时新成员仅入名单，待加商品时再生成订单）。
// actorID 是操作者。
//
//   - B 站 UID 行：只记 UID（必须是数字）、昵称、头像与收货信息，不查、不建、也不改平台账号（NV-18）。
//     按 UID 找账号、找不到时建占位账号，都在生成订单时做（ensureRecipientUser）。
//   - user_id 行（NV-17）：有 user:read 的调用者或超管可以选任意平台用户；其他人只能选在本店下过已付款订单的买家。
//     用户不存在、未绑定 B 站 UID、不能选，跳过原因完全一样（不暴露账号是否存在、是否绑定）。
//     名单里只记 user_id，不把账号的 B 站 UID 写进名单（GetTask 对全店成员可见，含店员）。
//   - 昵称、头像按个人资料的同一套规则校验，只写在名单行上，不碰账号。
//   - 每次最多 maxRecipientImportRows 行。
//
// 同任务内去重：B 站 UID 行按 UID；user_id 行按 user_id，以及该账号的 UID（能选这个用户的人本来就看得到它）。
// confirm=false 时若存在重复，返回 RequiresConfirm=true + Duplicates，整批不写入；
// 前端二次确认后用 confirm=true 重新调用即可正常写入（重复项静默跳过）。
func (s *BatchOrderService) ImportRecipients(taskID uint, rows []RecipientInput, confirm bool, actorID uint) (*RecipientImportReport, error) {
	task, err := s.getTask(taskID)
	if err != nil {
		return nil, err
	}
	if len(rows) > maxRecipientImportRows {
		return nil, ErrRecipientImportTooMany
	}
	canPickAny, err := s.canPickAnyUser(actorID)
	if err != nil {
		return nil, err
	}
	rep := &RecipientImportReport{Errors: []string{}}
	skip := func(i int, format string, args ...any) {
		rep.Skipped++
		rep.Errors = append(rep.Errors, fmt.Sprintf("第 %d 行：", i+1)+fmt.Sprintf(format, args...))
	}

	// === 步骤 1：逐行校验，得到要写库的归一化字段；错误行置 nil ===
	type resolvedRow struct {
		biliUID  string // B 站 UID 行的 UID；user_id 行为空（不写进名单）
		userID   uint   // user_id 行的用户；B 站 UID 行为 0（生成订单时再定）
		linkUID  string // user_id 行账号的 B 站 UID：只用来查重，不写库
		label    string // 提示里的称呼
		nickname string
		avatar   string
	}
	resolved := make([]*resolvedRow, len(rows))
	for i, row := range rows {
		nickname := strings.TrimSpace(row.Nickname)
		avatar := httpsURL(strings.TrimSpace(row.Avatar))
		if _, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: &nickname, Avatar: &avatar}); err != nil {
			skip(i, "昵称或头像不符合要求（%s），已跳过", err.Error())
			continue
		}
		if row.UserID > 0 {
			u, ok, err := s.pickableUser(row.UserID, task.MerchantID, canPickAny)
			if err != nil {
				return nil, err
			}
			if !ok {
				skip(i, "用户 #%d 不能添加（不存在、未绑定 B 站 UID，或不是本店的买家），已跳过", row.UserID)
				continue
			}
			if nickname == "" {
				nickname = u.Nickname
			}
			if avatar == "" {
				avatar = u.Avatar
			}
			resolved[i] = &resolvedRow{userID: u.ID, linkUID: strings.TrimSpace(u.BiliUID),
				label: fmt.Sprintf("用户 #%d", u.ID), nickname: nickname, avatar: avatar}
			continue
		}
		uid := strings.TrimSpace(row.BiliUID)
		if uid == "" {
			skip(i, "uid 为空，已跳过")
			continue
		}
		if !validBiliUID(uid) {
			skip(i, "B 站 UID 只能是数字，已跳过")
			continue
		}
		resolved[i] = &resolvedRow{biliUID: uid, label: "uid " + uid, nickname: nickname, avatar: avatar}
	}

	// === 步骤 2：批量检测与名单里已有成员重复 ===
	var uids []string
	var userIDs []uint
	for _, r := range resolved {
		switch {
		case r == nil:
		case r.userID != 0:
			userIDs = append(userIDs, r.userID)
			if r.linkUID != "" {
				uids = append(uids, r.linkUID)
			}
		default:
			uids = append(uids, r.biliUID)
		}
	}
	if len(uids)+len(userIDs) > 0 {
		q := s.db.Select("bili_uid", "user_id").Where("task_id = ?", taskID)
		switch {
		case len(uids) > 0 && len(userIDs) > 0:
			q = q.Where("(bili_uid IN ? OR user_id IN ?)", uids, userIDs)
		case len(uids) > 0:
			q = q.Where("bili_uid IN ?", uids)
		default:
			q = q.Where("user_id IN ?", userIDs)
		}
		var existing []model.BatchOrderRecipient
		if err := q.Find(&existing).Error; err != nil {
			return nil, err
		}
		seenUID := map[string]bool{}
		seenUser := map[uint]bool{}
		for _, e := range existing {
			if e.BiliUID != "" {
				seenUID[e.BiliUID] = true
			}
			if e.UserID != 0 {
				seenUser[e.UserID] = true
			}
		}
		var dups []string
		for _, r := range resolved {
			switch {
			case r == nil:
			case r.userID != 0 && (seenUser[r.userID] || (r.linkUID != "" && seenUID[r.linkUID])):
				dups = append(dups, r.label)
			case r.userID == 0 && seenUID[r.biliUID]:
				dups = append(dups, r.biliUID)
			}
		}
		if len(dups) > 0 && !confirm {
			// 二次确认：本次什么也不写
			rep.RequiresConfirm = true
			rep.Duplicates = dups
			return rep, nil
		}
	}

	// === 步骤 3：实际写入（重复行静默跳过、错误行已在步骤 1 记账） ===
	err = s.db.Transaction(func(tx *gorm.DB) error {
		for i, row := range resolved {
			if row == nil {
				continue
			}
			q := tx.Model(&model.BatchOrderRecipient{}).Where("task_id = ?", taskID)
			if row.userID != 0 {
				q = q.Where("(user_id = ? OR (bili_uid <> '' AND bili_uid = ?))", row.userID, row.linkUID)
			} else {
				q = q.Where("bili_uid = ?", row.biliUID)
			}
			var cnt int64
			if err := q.Count(&cnt).Error; err != nil {
				return err
			}
			if cnt > 0 {
				skip(i, "%s 已在名单中，已跳过", row.label)
				continue
			}
			r := &model.BatchOrderRecipient{
				TaskID:        taskID,
				BiliUID:       row.biliUID,
				Nickname:      row.nickname,
				Avatar:        row.avatar,
				UserID:        row.userID,
				RecipientName: strings.TrimSpace(rows[i].RecipientName),
				Phone:         strings.TrimSpace(rows[i].Phone),
				Address:       strings.TrimSpace(rows[i].Address),
			}
			if err := tx.Create(r).Error; err != nil {
				return err
			}
			rep.Imported++
		}
		return s.refreshTaskCounts(tx, taskID)
	})
	if err != nil {
		return nil, err
	}
	return rep, nil
}

// canPickAnyUser 能否按 user_id 把任意平台用户加进名单：超管，或有平台用户管理的 user:read（NV-17）。
func (s *BatchOrderService) canPickAnyUser(actorID uint) (bool, error) {
	if actorID == 0 {
		return false, nil
	}
	super, err := IsSuperAdmin(s.db, actorID)
	if err != nil || super {
		return super, err
	}
	return HasPerm(s.db, actorID, "user:read")
}

// pickableUser user_id 行能不能用：用户存在、绑定了 B 站 UID，且调用者能选任意用户或这个用户在本店下过已付款订单。
// 三种不能用的情况对调用方一视同仁（ok=false），不区分原因。
func (s *BatchOrderService) pickableUser(userID, merchantID uint, canPickAny bool) (model.User, bool, error) {
	var u model.User
	err := s.db.Select("id", "bili_uid", "nickname", "avatar").First(&u, userID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return u, false, nil
	}
	if err != nil {
		return u, false, err
	}
	if strings.TrimSpace(u.BiliUID) == "" {
		return u, false, nil
	}
	if canPickAny {
		return u, true, nil
	}
	ok, err := hasPaidOrderInShop(s.db, u.ID, merchantID)
	return u, ok, err
}

// hasPaidOrderInShop 用户是否在这家店自己下过已付款（且未关闭）的订单；礼物订单不算。
func hasPaidOrderInShop(db *gorm.DB, userID, merchantID uint) (bool, error) {
	var n int64
	err := db.Table("orders AS o").
		Where("o.buyer_user_id = ? AND o.merchant_id = ? AND o.status <> ? AND COALESCE(o.source, '') <> ? AND "+paidOrderSQL,
			userID, merchantID, model.OrderStatusClosed, model.OrderSourceGiftBatch).
		Count(&n).Error
	return n > 0, err
}

// ensureRecipientUser 生成订单前确定 B 站 UID 行的收件账号（NV-18）：按 UID 找已有账号，不改它的任何字段；
// 找不到时建占位账号（createPlaceholderUser）。把结果写回名单行的 user_id。
func (s *BatchOrderService) ensureRecipientUser(tx *gorm.DB, r *model.BatchOrderRecipient) error {
	uid := strings.TrimSpace(r.BiliUID)
	if !validBiliUID(uid) {
		return ErrBatchBiliUIDInvalid
	}
	var u model.User
	err := tx.Select("id").Where("bili_uid = ?", uid).Order("id ASC").First(&u).Error
	switch {
	case err == nil:
		r.UserID = u.ID
	case errors.Is(err, gorm.ErrRecordNotFound):
		id, err := createPlaceholderUser(tx, uid, r.Nickname, r.Avatar)
		if err != nil {
			return err
		}
		r.UserID = id
	default:
		return err
	}
	return tx.Model(&model.BatchOrderRecipient{}).Where("id = ?", r.ID).Update("user_id", r.UserID).Error
}

// createPlaceholderUser 为礼物收件人建占位账号，按 UserService.Create 同一套校验：B 站 UID 必须是数字，
// 昵称、头像按个人资料规则（长度、不能是手机号、头像只能是 http(s) 或站内文件）——不合规的项不写。
// 占位账号 password_set=false、没有密码，等其首次 B 站登录时按 bili_uid 命中复用。
func createPlaceholderUser(tx *gorm.DB, biliUID, nickname, avatar string) (uint, error) {
	if !validBiliUID(biliUID) {
		return 0, ErrBatchBiliUIDInvalid
	}
	nickname, avatar = strings.TrimSpace(nickname), strings.TrimSpace(avatar)
	if _, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: &nickname}); err != nil {
		nickname = ""
	}
	if _, err := normalizeProfileUpdate(UpdateProfileInput{Avatar: &avatar}); err != nil {
		avatar = ""
	}
	placeholder := &model.User{
		Username:     "bili_" + biliUID,
		Email:        biliUID + "@bili.local",
		PasswordHash: "",
		PasswordSet:  false,
		Nickname:     nickname,
		Avatar:       avatar,
		BiliUID:      biliUID,
		Status:       model.UserStatusActive,
	}
	// 用户名 / 邮箱撞唯一索引时加随机后缀重试一次。在保存点里试，失败不会让外层事务作废。
	err := tx.Transaction(func(sp *gorm.DB) error { return sp.Create(placeholder).Error })
	if err != nil {
		suffix := randHex(2)
		placeholder.ID = 0
		placeholder.Username = "bili_" + biliUID + "_" + suffix
		placeholder.Email = biliUID + "_" + suffix + "@bili.local"
		if err := tx.Create(placeholder).Error; err != nil {
			return 0, err
		}
	}
	// PasswordSet=false 是 Go 零值，Create 会省略该列，数据库默认值会写成「已设密码」（同 auth_sms.go）。
	if err := tx.Model(placeholder).Update("password_set", false).Error; err != nil {
		return 0, err
	}
	return placeholder.ID, nil
}

// UpdateRecipientInput 收件人收货信息 + 改址覆盖。override 为 nil 表示跟随任务级默认。
type UpdateRecipientInput struct {
	RecipientName              string     `json:"recipient_name"`
	Phone                      string     `json:"phone"`
	Address                    string     `json:"address"`
	AllowAddressChangeOverride *bool      `json:"allow_address_change_override"`
	AddressDeadlineOverride    *time.Time `json:"address_deadline_override"`
}

// UpdateRecipient 改收件人收货信息与改址覆盖。若已生成订单，同步更新 OrderAddress。
func (s *BatchOrderService) UpdateRecipient(taskID, recipientID uint, in UpdateRecipientInput) (*model.BatchOrderRecipient, error) {
	r, err := s.getRecipient(taskID, recipientID)
	if err != nil {
		return nil, err
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"recipient_name":                strings.TrimSpace(in.RecipientName),
			"phone":                         strings.TrimSpace(in.Phone),
			"address":                       strings.TrimSpace(in.Address),
			"allow_address_change_override": in.AllowAddressChangeOverride,
			"address_deadline_override":     in.AddressDeadlineOverride,
		}
		if err := tx.Model(&model.BatchOrderRecipient{}).Where("id = ?", r.ID).Updates(updates).Error; err != nil {
			return err
		}
		if r.OrderID != 0 {
			if err := tx.Model(&model.OrderAddress{}).Where("order_id = ?", r.OrderID).
				Updates(map[string]any{
					"recipient_name": strings.TrimSpace(in.RecipientName),
					"phone":          strings.TrimSpace(in.Phone),
					"detail":         strings.TrimSpace(in.Address),
				}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.getRecipient(taskID, recipientID)
}

// RemoveRecipient 移除名单成员（仅草稿）。
func (s *BatchOrderService) RemoveRecipient(taskID, recipientID uint) error {
	task, err := s.getTask(taskID)
	if err != nil {
		return err
	}
	if task.Status != model.BatchTaskStatusDraft {
		return ErrBatchTaskNotDraft
	}
	if _, err := s.getRecipient(taskID, recipientID); err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("task_id = ? AND recipient_id = ?", taskID, recipientID).
			Delete(&model.BatchOrderItem{}).Error; err != nil {
			return err
		}
		if err := tx.Where("task_id = ? AND id = ?", taskID, recipientID).
			Delete(&model.BatchOrderRecipient{}).Error; err != nil {
			return err
		}
		return s.refreshTaskCounts(tx, taskID)
	})
}

// === 待派发商品 ===

type AddItemsInput struct {
	RecipientIDs []uint       `json:"recipient_ids"`
	Items        []AddItemSku `json:"items"`
}

type AddItemSku struct {
	SkuCode string `json:"sku_code"`
	Qty     int    `json:"qty"`
}

// resolvedSku SKU 解析结果（含商品与规格文本快照）。
type resolvedSku struct {
	sku      model.Sku
	product  model.Product
	specText string
}

func (s *BatchOrderService) resolveSku(tx *gorm.DB, code string) (*resolvedSku, error) {
	var sku model.Sku
	if err := tx.Where("code = ?", code).First(&sku).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBatchSkuNotFound
		}
		return nil, err
	}
	var product model.Product
	if err := tx.First(&product, sku.ProductID).Error; err != nil {
		return nil, err
	}
	var opts []model.SkuOption
	if err := tx.Where("sku_id = ?", sku.ID).Find(&opts).Error; err != nil {
		return nil, err
	}
	return &resolvedSku{sku: sku, product: product, specText: BuildSpecText(tx, opts)}, nil
}

// AddItems 给选中的收件人批量加商品。已发布任务即时同步到正式订单。返回新增商品行数。
//
// 商品必须属于任务所在的店铺（NV-15）：礼物订单是已付款、0 元的订单，会解锁商品的附件、应用授权等交付物，
// 店铺只能送自己的商品。SKU 编码在公开商品页上可见，别家店的 SKU 与不存在的同样返回 ErrBatchSkuNotFound。
// 超管（actorID）不受限：订单的归属店铺在 syncRecipientOrder 里按商品来定。
func (s *BatchOrderService) AddItems(taskID uint, in AddItemsInput, actorID uint) (int, error) {
	task, err := s.getTask(taskID)
	if err != nil {
		return 0, err
	}
	if len(in.RecipientIDs) == 0 {
		return 0, errors.New("请至少选择一个收件人")
	}
	if len(in.Items) == 0 {
		return 0, errors.New("请至少选择一个商品")
	}
	super, err := IsSuperAdmin(s.db, actorID)
	if err != nil {
		return 0, err
	}
	added := 0
	err = s.db.Transaction(func(tx *gorm.DB) error {
		resolved := make([]*resolvedSku, 0, len(in.Items))
		qtys := make([]int, 0, len(in.Items))
		for _, it := range in.Items {
			rs, err := s.resolveSku(tx, strings.TrimSpace(it.SkuCode))
			if err != nil {
				return err
			}
			if rs.product.MerchantID != task.MerchantID && !super {
				return ErrBatchSkuNotFound
			}
			qty := it.Qty
			if qty < 1 {
				qty = 1
			}
			resolved = append(resolved, rs)
			qtys = append(qtys, qty)
		}
		for _, rid := range in.RecipientIDs {
			var r model.BatchOrderRecipient
			if err := tx.Where("task_id = ? AND id = ?", taskID, rid).First(&r).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrBatchRecipientNotFound
				}
				return err
			}
			for i, rs := range resolved {
				item := &model.BatchOrderItem{
					TaskID:      taskID,
					RecipientID: rid,
					ProductID:   rs.product.ID,
					SkuID:       rs.sku.ID,
					Qty:         qtys[i],
					ProductName: rs.product.Name,
					SkuCode:     rs.sku.Code,
					SkuSpecText: rs.specText,
				}
				if err := tx.Create(item).Error; err != nil {
					return err
				}
				added++
			}
			if task.Status == model.BatchTaskStatusPublished {
				if err := s.syncRecipientOrder(tx, task, &r); err != nil {
					return err
				}
			}
		}
		return s.refreshTaskCounts(tx, taskID)
	})
	return added, err
}

// RemoveItem 删除一条待派发商品。已发布任务即时同步到订单。
func (s *BatchOrderService) RemoveItem(taskID, itemID uint) error {
	task, err := s.getTask(taskID)
	if err != nil {
		return err
	}
	var item model.BatchOrderItem
	if err := s.db.Where("task_id = ? AND id = ?", taskID, itemID).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrBatchItemNotFound
		}
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&model.BatchOrderItem{}, itemID).Error; err != nil {
			return err
		}
		if task.Status == model.BatchTaskStatusPublished {
			var r model.BatchOrderRecipient
			if err := tx.First(&r, item.RecipientID).Error; err != nil {
				return err
			}
			if err := s.syncRecipientOrder(tx, task, &r); err != nil {
				return err
			}
		}
		return s.refreshTaskCounts(tx, taskID)
	})
}

// UpdateItemQty 修改商品数量。已发布任务即时同步到订单。
func (s *BatchOrderService) UpdateItemQty(taskID, itemID uint, qty int) error {
	task, err := s.getTask(taskID)
	if err != nil {
		return err
	}
	if qty < 1 {
		return errors.New("数量必须大于 0")
	}
	var item model.BatchOrderItem
	if err := s.db.Where("task_id = ? AND id = ?", taskID, itemID).First(&item).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrBatchItemNotFound
		}
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.BatchOrderItem{}).Where("id = ?", itemID).
			Update("qty", qty).Error; err != nil {
			return err
		}
		if task.Status == model.BatchTaskStatusPublished {
			var r model.BatchOrderRecipient
			if err := tx.First(&r, item.RecipientID).Error; err != nil {
				return err
			}
			if err := s.syncRecipientOrder(tx, task, &r); err != nil {
				return err
			}
		}
		return nil
	})
}

// === 发布 ===

type PublishReport struct {
	RecipientCount int `json:"recipient_count"`
	OrderCount     int `json:"order_count"`
}

// Publish 发布任务：draft→published，把每个有商品的 recipient 展开为正式订单。
// 幂等：已发布任务再调返回 ErrBatchTaskAlreadyPublished。
func (s *BatchOrderService) Publish(taskID uint) (*PublishReport, error) {
	task, err := s.getTask(taskID)
	if err != nil {
		return nil, err
	}
	if task.Status != model.BatchTaskStatusDraft {
		return nil, ErrBatchTaskAlreadyPublished
	}
	var recipients []model.BatchOrderRecipient
	if err := s.db.Where("task_id = ?", taskID).Order("id ASC").Find(&recipients).Error; err != nil {
		return nil, err
	}
	rep := &PublishReport{RecipientCount: len(recipients)}
	type notice struct {
		userID uint
		code   string
	}
	var notices []notice
	err = s.db.Transaction(func(tx *gorm.DB) error {
		for i := range recipients {
			r := &recipients[i]
			if err := s.syncRecipientOrder(tx, task, r); err != nil {
				return err
			}
			if r.OrderID != 0 {
				rep.OrderCount++
				notices = append(notices, notice{userID: r.UserID, code: r.OrderCode})
			}
		}
		now := time.Now()
		if err := tx.Model(&model.BatchOrderTask{}).Where("id = ?", taskID).
			Updates(map[string]any{
				"status":       model.BatchTaskStatusPublished,
				"published_at": &now,
			}).Error; err != nil {
			return err
		}
		return s.refreshTaskCounts(tx, taskID)
	})
	if err != nil {
		return nil, err
	}
	// 发布通知（best-effort，不影响主流程）
	if s.notify != nil {
		for _, n := range notices {
			if n.userID == 0 {
				continue
			}
			_, _ = s.notify.SendByTemplate("gift.published",
				map[string]string{"order_code": n.code},
				RecipientTarget{UserIDs: []uint{n.userID}})
		}
	}
	return rep, nil
}

// syncRecipientOrder 把某 recipient 的正式 Order 调整为与其 BatchOrderItem 一致。
// 用于发布展开与发布后增删商品。礼物订单无价格/库存副作用，OrderItem 全量删旧建新。
func (s *BatchOrderService) syncRecipientOrder(tx *gorm.DB, task *model.BatchOrderTask, r *model.BatchOrderRecipient) error {
	var items []model.BatchOrderItem
	if err := tx.Where("recipient_id = ?", r.ID).Order("id ASC").Find(&items).Error; err != nil {
		return err
	}

	// 无商品：关闭已有订单（若有）。统一走 closeOrderTx：清掉付款时间、收回应用授权（NV-32 / NV-34）。
	if len(items) == 0 {
		if r.OrderID != 0 {
			var order model.Order
			if err := tx.First(&order, r.OrderID).Error; err != nil {
				return err
			}
			return closeOrderTx(tx, &order)
		}
		return nil
	}

	// 判断是否含实体商品
	productIDs := make([]uint, 0, len(items))
	for _, it := range items {
		productIDs = append(productIDs, it.ProductID)
	}
	var products []model.Product
	if err := tx.Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return err
	}
	typeByProduct := make(map[uint]string, len(products))
	merchantByProduct := make(map[uint]uint, len(products))
	for _, p := range products {
		typeByProduct[p.ID] = p.ProductType
		merchantByProduct[p.ID] = p.MerchantID
	}
	hasPhysical := false
	for _, it := range items {
		if typeByProduct[it.ProductID] == model.ProductTypePhysical {
			hasPhysical = true
			break
		}
	}
	// 订单归属商家取首个商品的商家；查不到时回退任务商家。
	orderMerchantID := merchantByProduct[items[0].ProductID]
	if orderMerchantID == 0 {
		orderMerchantID = task.MerchantID
	}

	now := time.Now()
	status := model.OrderStatusCompleted
	var closedAt *time.Time = &now
	if hasPhysical {
		status = model.OrderStatusInProgress
		closedAt = nil
	}

	// B 站 UID 行在这里才确定收件账号（找已有的，或建占位账号，NV-18）。
	if r.UserID == 0 {
		if err := s.ensureRecipientUser(tx, r); err != nil {
			return err
		}
	}

	// 确保订单存在
	if r.OrderID == 0 {
		code, err := newOrderCode()
		if err != nil {
			return err
		}
		order := &model.Order{
			Code:        code,
			MerchantID:  orderMerchantID,
			ProductID:   items[0].ProductID,
			BuyerUserID: r.UserID,
			Subtotal:    "0",
			AddonAmount: "0",
			TotalAmount: "0",
			Status:      status,
			Note:        "批量派单礼物：" + task.Name,
			Source:      model.OrderSourceGiftBatch,
			BatchTaskID: task.ID,
			PlacedAt:    now,
			PaidAt:      &now,
			ClosedAt:    closedAt,
		}
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		r.OrderID = order.ID
		r.OrderCode = order.Code
		if err := tx.Model(&model.BatchOrderRecipient{}).Where("id = ?", r.ID).
			Updates(map[string]any{"order_id": order.ID, "order_code": order.Code}).Error; err != nil {
			return err
		}
	} else {
		var cur model.Order
		if err := tx.First(&cur, r.OrderID).Error; err != nil {
			return err
		}
		updates := map[string]any{
			"product_id":  items[0].ProductID,
			"merchant_id": orderMerchantID,
			"status":      status,
			"closed_at":   closedAt,
		}
		// 之前因为清空而关掉的订单又加回了商品：恢复付款时间（关单时存下的原值，没有就按现在）。
		if cur.PaidAt == nil {
			if cur.PaidAtBeforeClose != nil {
				updates["paid_at"] = *cur.PaidAtBeforeClose
			} else {
				updates["paid_at"] = now
			}
		}
		if err := tx.Model(&model.Order{}).Where("id = ?", r.OrderID).Updates(updates).Error; err != nil {
			return err
		}
	}

	// 全量重建 OrderItem
	if err := tx.Where("order_id = ?", r.OrderID).Delete(&model.OrderItem{}).Error; err != nil {
		return err
	}
	for i := range items {
		oi := &model.OrderItem{
			OrderID:         r.OrderID,
			SkuID:           items[i].SkuID,
			SkuCode:         items[i].SkuCode,
			ProductName:     items[i].ProductName,
			SkuSpecText:     items[i].SkuSpecText,
			Qty:             items[i].Qty,
			UnitBasePrice:   "0",
			UnitAddonAmount: "0",
			UnitPriceFinal:  "0",
			LineTotal:       "0",
		}
		if err := stampOrderItemPluginLicense(tx, oi); err != nil {
			return err
		}
		if err := tx.Create(oi).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.BatchOrderItem{}).Where("id = ?", items[i].ID).
			Update("order_item_id", oi.ID).Error; err != nil {
			return err
		}
	}

	// 实体商品：确保订单收货地址快照存在
	if hasPhysical {
		if err := s.ensureOrderAddress(tx, r); err != nil {
			return err
		}
	}
	// 已发布批次删掉的应用商品立即失效（批次是期望状态的唯一来源）：收回这笔订单里不再包含的商品的
	// psapp_ 许可证与入账并重算期限（NV-34）；仍在的商品照常签发 / 保持。
	if err := revokeAppAccessForOrderExcept(tx, r.OrderID, productIDs); err != nil {
		return err
	}
	var paid model.Order
	if err := tx.First(&paid, r.OrderID).Error; err != nil {
		return err
	}
	return ensureAppLicensesForPaidOrder(tx, &paid)
}

// ensureOrderAddress 为礼物订单建立 / 刷新收货地址快照（来自收件人信息）。
func (s *BatchOrderService) ensureOrderAddress(tx *gorm.DB, r *model.BatchOrderRecipient) error {
	var cnt int64
	if err := tx.Model(&model.OrderAddress{}).Where("order_id = ?", r.OrderID).Count(&cnt).Error; err != nil {
		return err
	}
	if cnt > 0 {
		return tx.Model(&model.OrderAddress{}).Where("order_id = ?", r.OrderID).
			Updates(map[string]any{
				"recipient_name": r.RecipientName,
				"phone":          r.Phone,
				"detail":         r.Address,
			}).Error
	}
	oa := &model.OrderAddress{
		OrderID:       r.OrderID,
		OrderCode:     r.OrderCode,
		RecipientName: r.RecipientName,
		Phone:         r.Phone,
		Detail:        r.Address,
	}
	return tx.Create(oa).Error
}

// === 礼物订单改址策略 ===

// EffectiveAddressPolicy 计算某收件人的有效改址策略：recipient 覆盖优先于 task 默认。
func EffectiveAddressPolicy(task *model.BatchOrderTask, r *model.BatchOrderRecipient) (allow bool, deadline *time.Time) {
	allow = task.AllowAddressChange
	deadline = task.AddressChangeDeadline
	if r != nil {
		if r.AllowAddressChangeOverride != nil {
			allow = *r.AllowAddressChangeOverride
		}
		if r.AddressDeadlineOverride != nil {
			deadline = r.AddressDeadlineOverride
		}
	}
	return allow, deadline
}

// GiftAddressStatus 某礼物订单当前是否可改址（供订单详情接口附带）。
type GiftAddressStatus struct {
	Editable bool       `json:"editable"`
	Deadline *time.Time `json:"deadline,omitempty"`
}

// GiftAddressStatusForOrder 查某订单的礼物改址状态；非礼物订单返回 nil。
func (s *BatchOrderService) GiftAddressStatusForOrder(order *model.Order) *GiftAddressStatus {
	if order == nil || order.Source != model.OrderSourceGiftBatch || order.BatchTaskID == 0 {
		return nil
	}
	var task model.BatchOrderTask
	if err := s.db.First(&task, order.BatchTaskID).Error; err != nil {
		return nil
	}
	var r model.BatchOrderRecipient
	var rp *model.BatchOrderRecipient
	if err := s.db.Where("order_id = ?", order.ID).First(&r).Error; err == nil {
		rp = &r
	}
	allow, deadline := EffectiveAddressPolicy(&task, rp)
	editable := allow
	if editable && deadline != nil && time.Now().After(*deadline) {
		editable = false
	}
	return &GiftAddressStatus{Editable: editable, Deadline: deadline}
}

// === 工具 ===

func (s *BatchOrderService) getTask(id uint) (*model.BatchOrderTask, error) {
	var t model.BatchOrderTask
	if err := s.db.First(&t, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBatchTaskNotFound
		}
		return nil, err
	}
	return &t, nil
}

func (s *BatchOrderService) getRecipient(taskID, id uint) (*model.BatchOrderRecipient, error) {
	var r model.BatchOrderRecipient
	if err := s.db.Where("task_id = ? AND id = ?", taskID, id).First(&r).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrBatchRecipientNotFound
		}
		return nil, err
	}
	return &r, nil
}

func (s *BatchOrderService) refreshTaskCounts(tx *gorm.DB, taskID uint) error {
	var recipientCount, orderCount int64
	if err := tx.Model(&model.BatchOrderRecipient{}).
		Where("task_id = ?", taskID).Count(&recipientCount).Error; err != nil {
		return err
	}
	if err := tx.Model(&model.BatchOrderRecipient{}).
		Where("task_id = ? AND order_id <> 0", taskID).Count(&orderCount).Error; err != nil {
		return err
	}
	return tx.Model(&model.BatchOrderTask{}).Where("id = ?", taskID).
		Updates(map[string]any{
			"recipient_count": recipientCount,
			"order_count":     orderCount,
		}).Error
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "x"
	}
	return hex.EncodeToString(b)
}
