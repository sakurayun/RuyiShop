package service

import (
	"context"
	"errors"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 商家与成员管理。设计参见 §2.2.1 / §2.2.2 + §11.7。

var (
	ErrMerchantNotFound  = errors.New("商家不存在")
	ErrMerchantCodeTaken = errors.New("商家编码已被占用")
	ErrMemberNotFound    = errors.New("商家成员不存在")
	ErrOwnerExists       = errors.New("该商家已有所有者")
	ErrLastOwner         = errors.New("不能移除最后一名所有者")
	ErrInvalidRole       = errors.New("无效的角色")
	// ErrMemberRankForbidden 操作者的等级不够（NV-16）：店主的变更只有超管能做（否则走转让），管理员只能管理店员。
	ErrMemberRankForbidden = errors.New("没有权限变更这名成员：管理员只能管理店员，店主的变更请使用店主转让或联系系统管理员")
)

type MerchantService struct{ db *gorm.DB }

func NewMallMerchant(db *gorm.DB) *MerchantService { return &MerchantService{db: db} }

// MerchantPublicBrief 买家侧店铺身份（列表/详情/订单）。不含 contact_info。
type MerchantPublicBrief struct {
	ID          uint   `json:"id"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	LogoURL     string `json:"logo_url,omitempty"`
	Description string `json:"description,omitempty"`
}

func loadMerchantPublicBrief(db *gorm.DB, id uint) *MerchantPublicBrief {
	if id == 0 || db == nil {
		return nil
	}
	var m model.Merchant
	if err := db.Select("id", "code", "name", "logo_url", "description").First(&m, id).Error; err != nil {
		return nil
	}
	return &MerchantPublicBrief{
		ID: m.ID, Code: m.Code, Name: m.Name, LogoURL: m.LogoURL, Description: m.Description,
	}
}

type MerchantInput struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	LogoURL     string `json:"logo_url"`
	Description string `json:"description"`
	ContactInfo string `json:"contact_info"` // JSON 串；service 不解析
	IsEnabled   *bool  `json:"is_enabled"`
	SortOrder   int    `json:"sort_order"`
}

type MerchantListInput struct {
	SortSeed    string // 同次浏览复用种子，刷新后更换。
	OnlyEnabled bool
	// OnlyListed 不出前台隐藏的店铺（店铺列表 / 店铺筛选）。按 IDs 点名查的不受影响。
	OnlyListed bool
	Keyword    string
	IDs        []uint
	// CategoryCode 只要在这个分类（含子分类）下有上架商品的店铺（按分类筛选店铺用）。
	CategoryCode string
	Page, Size   int
}

func (s *MerchantService) List(in MerchantListInput) ([]model.Merchant, int64, error) {
	if in.Page < 1 {
		in.Page = 1
	}
	if in.Size < 1 || in.Size > 200 {
		in.Size = 20
	}
	q := s.db.Model(&model.Merchant{})
	if in.OnlyEnabled {
		q = q.Where("is_enabled = ?", true)
	}
	if in.OnlyListed {
		q = q.Where("is_hidden = ?", false)
	}
	if len(in.IDs) > 0 {
		q = q.Where("id IN ?", in.IDs)
	}
	if kw := strings.TrimSpace(in.Keyword); kw != "" {
		like := "%" + kw + "%"
		q = q.Where("name ILIKE ? OR code ILIKE ?", like, like)
	}
	if code := strings.TrimSpace(in.CategoryCode); code != "" {
		set, err := categoryIDSetForCode(s.db, code)
		if err != nil {
			return nil, 0, err
		}
		cats := make([]uint, 0, len(set))
		for id := range set {
			cats = append(cats, id)
		}
		if len(cats) == 0 {
			return []model.Merchant{}, 0, nil
		}
		q = q.Where("EXISTS (SELECT 1 FROM products p WHERE p.merchant_id = merchants.id AND p.status = ? AND p.category_id IN ?)",
			model.ProductStatusListed, cats)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.Merchant
	if in.SortSeed != "" {
		// 固定种子保证同次浏览及分页顺序一致。
		q = q.Order(clause.OrderBy{Expression: clause.Expr{
			SQL: "md5(merchants.id::text || ?), merchants.id", Vars: []any{in.SortSeed},
		}})
	} else {
		q = q.Order("sort_order asc, id asc")
	}
	err := q.Offset((in.Page - 1) * in.Size).Limit(in.Size).Find(&rows).Error
	return rows, total, err
}

func (s *MerchantService) Get(id uint) (*model.Merchant, error) {
	var row model.Merchant
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMerchantNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (s *MerchantService) GetByCode(code string) (*model.Merchant, error) {
	var row model.Merchant
	err := s.db.Where("code = ?", code).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrMerchantNotFound
		}
		return nil, err
	}
	return &row, nil
}

// Create 创建商家并把 ownerUserID 自动登记为 owner 成员。
func (s *MerchantService) Create(in MerchantInput, ownerUserID uint) (*model.Merchant, error) {
	if strings.TrimSpace(in.Code) == "" || strings.TrimSpace(in.Name) == "" {
		return nil, errors.New("编码和名称不能为空")
	}
	// 编码就是店铺的前台地址 /<code>：不能和系统页面撞名
	if err := ValidateShopCode(strings.TrimSpace(in.Code)); err != nil {
		return nil, err
	}
	enabled := true
	if in.IsEnabled != nil {
		enabled = *in.IsEnabled
	}
	contact := in.ContactInfo
	if strings.TrimSpace(contact) == "" {
		contact = "{}"
	}

	row := model.Merchant{
		Code:        strings.TrimSpace(in.Code),
		Name:        in.Name,
		LogoURL:     in.LogoURL,
		Description: in.Description,
		ContactInfo: contact,
		IsEnabled:   enabled,
		SortOrder:   in.SortOrder,
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&row).Error; err != nil {
			if isUniqueViolation(err) {
				return ErrMerchantCodeTaken
			}
			return err
		}
		if ownerUserID > 0 {
			m := model.MerchantMember{
				MerchantID:  row.ID,
				UserID:      ownerUserID,
				Role:        model.MerchantRoleOwner,
				Permissions: "[]",
			}
			if err := tx.Create(&m).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.syncRBAC(ownerUserID)
	return &row, nil
}

func (s *MerchantService) Update(id uint, in MerchantInput) (*model.Merchant, error) {
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = in.Name
	}
	updates["logo_url"] = in.LogoURL
	updates["description"] = in.Description
	if strings.TrimSpace(in.ContactInfo) != "" {
		updates["contact_info"] = in.ContactInfo
	}
	if in.IsEnabled != nil {
		updates["is_enabled"] = *in.IsEnabled
	}
	updates["sort_order"] = in.SortOrder
	if err := s.db.Model(row).Updates(updates).Error; err != nil {
		return nil, err
	}
	return s.Get(id)
}

// ErrMerchantEnabledSuperOnly 店铺启停只能由平台超管操作（店铺成员改资料时不能顺带改启用状态）。
var ErrMerchantEnabledSuperOnly = errors.New("店铺的启用 / 停用只能由平台超管操作")

// UpdateAs 按操作人改店铺资料：只有超管本人能改启用状态（OAuth 应用 / 个人访问令牌不算，NV-09）。店铺成员带了 is_enabled：
// 与当前值相同就忽略（前端表单回传原值），不同则拒绝——否则停用的店铺可以自己重新开张。
func (s *MerchantService) UpdateAs(ctx context.Context, actorUID, id uint, in MerchantInput) (*model.Merchant, error) {
	if in.IsEnabled != nil {
		super, err := IsSuperAdminDirect(ctx, s.db, actorUID)
		if err != nil {
			return nil, err
		}
		if !super {
			row, err := s.Get(id)
			if err != nil {
				return nil, err
			}
			if *in.IsEnabled != row.IsEnabled {
				return nil, ErrMerchantEnabledSuperOnly
			}
			in.IsEnabled = nil
		}
	}
	return s.Update(id, in)
}

// SetEnabled 单独的启停接口，避免 Update 路径误删
func (s *MerchantService) SetEnabled(id uint, enabled bool) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	return s.db.Model(&model.Merchant{}).Where("id = ?", id).
		Update("is_enabled", enabled).Error
}

// SetHidden 前台隐藏 / 显示：只改展示，不影响营业、成员与合作创作者身份。
func (s *MerchantService) SetHidden(id uint, hidden bool) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	return s.db.Model(&model.Merchant{}).Where("id = ?", id).
		Update("is_hidden", hidden).Error
}

// Delete 硬删；如有成员/商品依赖会因外键报错（业务侧应先确认）
func (s *MerchantService) Delete(id uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("merchant_id = ?", id).Delete(&model.MerchantMember{}).Error; err != nil {
			return err
		}
		return tx.Delete(&model.Merchant{}, id).Error
	})
}

// GetDefault 单商家系统：返回 code=default 的那条。如果不存在（异常）回退第一条。
func (s *MerchantService) GetDefault() (*model.Merchant, error) {
	var row model.Merchant
	err := s.db.Where("code = ?", "default").First(&row).Error
	if err == nil {
		return &row, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err := s.db.Order("id asc").First(&row).Error; err != nil {
		return nil, ErrMerchantNotFound
	}
	return &row, nil
}

// === 成员 ===

type MemberInput struct {
	UserID uint `json:"user_id"`
	// Username 不知道用户ID时按用户名添加；与 UserID 二选一。
	Username string `json:"username"`
	Role     string `json:"role"`
}

func validRole(r string) bool {
	switch r {
	case model.MerchantRoleOwner, model.MerchantRoleAdmin, model.MerchantRoleStaff:
		return true
	}
	return false
}

// MemberView 成员 + 可读的用户信息（店铺设置页展示头像与昵称，而不是光秃秃的 user #id）。
type MemberView struct {
	model.MerchantMember
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

func (s *MerchantService) ListMembers(merchantID uint) ([]MemberView, error) {
	rows := []MemberView{}
	err := s.db.Table("merchant_members AS mm").
		Select("mm.*, COALESCE(u.username, '') AS username, COALESCE(u.nickname, '') AS nickname, COALESCE(u.avatar, '') AS avatar").
		Joins("LEFT JOIN users AS u ON u.id = mm.user_id").
		Where("mm.merchant_id = ?", merchantID).
		// owner 排最前，其余按加入顺序。
		Order("CASE mm.role WHEN 'owner' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END, mm.id asc").
		Scan(&rows).Error
	return rows, err
}

// memberActor 成员管理的操作者在这家店的身份（NV-16）。
type memberActor struct {
	super bool
	role  string // 在这家店的成员角色；不是成员为空
}

// memberActorOf 超管身份只认本人操作：委托请求（OAuth / 个人访问令牌）按店铺成员角色算（NV-09）。
func (s *MerchantService) memberActorOf(ctx context.Context, merchantID, actorID uint) (memberActor, error) {
	super, err := IsSuperAdminDirect(ctx, s.db, actorID)
	if err != nil || super {
		return memberActor{super: super}, err
	}
	mb, err := s.FindMembership(merchantID, actorID)
	if err != nil || mb == nil {
		return memberActor{}, err
	}
	return memberActor{role: mb.Role}, nil
}

// mayManage 操作者能否对角色为 role 的成员行做增、删、改（role 既检查原角色，也检查目标角色）：
//   - 超管：都可以；
//   - 店主行（新增店主、改店主的角色、移除店主）：只有超管。店主变更走 Transfer；
//   - 店主：可以管理管理员和店员；
//   - 管理员：只能管理店员；
//   - 其他人（店员、非成员）：都不行。
func (a memberActor) mayManage(role string) bool {
	switch {
	case a.super:
		return true
	case role == model.MerchantRoleOwner:
		return false
	case a.role == model.MerchantRoleOwner:
		return true
	case a.role == model.MerchantRoleAdmin:
		return role == model.MerchantRoleStaff
	}
	return false
}

// AddMember 加成员；同 (merchant_id, user_id) 已存在则按新 role 更新。actorID 是操作者（handler 传当前用户）。
// 试图新增第二个 owner 时 → ErrOwnerExists（owner 必须用 Transfer 接口转让）。
// 等级规则见 memberActor.mayManage：管理员只能增删改店员，店主能管理管理员和店员，任何店主行的变更
// （含店里没有店主时补一个店主）只有超管能做；不符 → ErrMemberRankForbidden。
func (s *MerchantService) AddMember(ctx context.Context, merchantID uint, in MemberInput, actorID uint) (*model.MerchantMember, error) {
	if !validRole(in.Role) {
		return nil, ErrInvalidRole
	}
	actor, err := s.memberActorOf(ctx, merchantID, actorID)
	if err != nil {
		return nil, err
	}
	if !actor.mayManage(in.Role) {
		return nil, ErrMemberRankForbidden
	}
	if in.UserID == 0 {
		name := strings.TrimSpace(in.Username)
		if name == "" {
			return nil, errors.New("请填写用户ID或用户名")
		}
		var u model.User
		if err := s.db.Select("id").Where("username = ?", name).First(&u).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, errors.New("找不到该用户名")
			}
			return nil, err
		}
		in.UserID = u.ID
	}
	if _, err := s.Get(merchantID); err != nil {
		return nil, err
	}

	var existing model.MerchantMember
	err = s.db.Where("merchant_id = ? AND user_id = ?", merchantID, in.UserID).First(&existing).Error
	if err == nil {
		// 已是成员，更新角色：原角色也要在操作者的管理范围内（管理员不能改管理员 / 店主，非超管不能动店主行）。
		if !actor.mayManage(existing.Role) {
			return nil, ErrMemberRankForbidden
		}
		// 要升 owner：禁止——走 Transfer
		if in.Role == model.MerchantRoleOwner && existing.Role != model.MerchantRoleOwner {
			return nil, ErrOwnerExists
		}
		existing.Role = in.Role
		if err := s.db.Save(&existing).Error; err != nil {
			return nil, err
		}
		s.syncRBAC(in.UserID)
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	if in.Role == model.MerchantRoleOwner {
		// 是否已有 owner
		var c int64
		if err := s.db.Model(&model.MerchantMember{}).
			Where("merchant_id = ? AND role = ?", merchantID, model.MerchantRoleOwner).
			Count(&c).Error; err != nil {
			return nil, err
		}
		if c > 0 {
			return nil, ErrOwnerExists
		}
	}
	m := model.MerchantMember{
		MerchantID:  merchantID,
		UserID:      in.UserID,
		Role:        in.Role,
		Permissions: "[]",
	}
	if err := s.db.Create(&m).Error; err != nil {
		return nil, err
	}
	s.syncRBAC(in.UserID)
	return &m, nil
}

// RemoveMember 移除成员。actorID 是操作者；等级规则与 AddMember 相同（管理员只能移除店员，店主行只有超管能动）。
func (s *MerchantService) RemoveMember(ctx context.Context, merchantID, userID, actorID uint) error {
	var existing model.MerchantMember
	err := s.db.Where("merchant_id = ? AND user_id = ?", merchantID, userID).First(&existing).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMemberNotFound
		}
		return err
	}
	actor, err := s.memberActorOf(ctx, merchantID, actorID)
	if err != nil {
		return err
	}
	if !actor.mayManage(existing.Role) {
		return ErrMemberRankForbidden
	}
	if existing.Role == model.MerchantRoleOwner {
		// 不允许把最后一个 owner 删了
		var c int64
		s.db.Model(&model.MerchantMember{}).
			Where("merchant_id = ? AND role = ?", merchantID, model.MerchantRoleOwner).
			Count(&c)
		if c <= 1 {
			return ErrLastOwner
		}
	}
	if err := s.db.Delete(&existing).Error; err != nil {
		return err
	}
	s.syncRBAC(userID)
	return nil
}

// Transfer 把商家 owner 由 currentOwnerUserID 交接给 newOwnerUserID。
// 旧 owner 降为 admin；新 owner 必须已经是该商家成员（否则一并落库）。
func (s *MerchantService) Transfer(merchantID, currentOwnerUserID, newOwnerUserID uint) error {
	if currentOwnerUserID == newOwnerUserID {
		return errors.New("新所有者与当前所有者相同")
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var cur model.MerchantMember
		err := tx.Where("merchant_id = ? AND user_id = ? AND role = ?",
			merchantID, currentOwnerUserID, model.MerchantRoleOwner).First(&cur).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrMemberNotFound
			}
			return err
		}
		var newOne model.MerchantMember
		err = tx.Where("merchant_id = ? AND user_id = ?", merchantID, newOwnerUserID).First(&newOne).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			newOne = model.MerchantMember{
				MerchantID: merchantID, UserID: newOwnerUserID,
				Role: model.MerchantRoleOwner, Permissions: "[]",
			}
			if err := tx.Create(&newOne).Error; err != nil {
				return err
			}
		case err == nil:
			if err := tx.Model(&newOne).Update("role", model.MerchantRoleOwner).Error; err != nil {
				return err
			}
		default:
			return err
		}
		return tx.Model(&cur).Update("role", model.MerchantRoleAdmin).Error
	})
	if err != nil {
		return err
	}
	s.syncRBAC(currentOwnerUserID)
	s.syncRBAC(newOwnerUserID)
	return nil
}

// OwnerUserID 把当前 owner 的 user_id 写入 *out。
// 主要给 super-admin 穿透 Transfer 时定位"现 owner"使用。
func (s *MerchantService) OwnerUserID(merchantID uint, out *uint) error {
	var mb model.MerchantMember
	err := s.db.Where("merchant_id = ? AND role = ?", merchantID, model.MerchantRoleOwner).
		First(&mb).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrMemberNotFound
		}
		return err
	}
	*out = mb.UserID
	return nil
}

// FindMembership 查 (userID, merchantID) 的成员关系；不存在返回 nil, nil。
func (s *MerchantService) FindMembership(merchantID, userID uint) (*model.MerchantMember, error) {
	var row model.MerchantMember
	err := s.db.Where("merchant_id = ? AND user_id = ?", merchantID, userID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}
