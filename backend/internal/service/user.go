package service

import (
	"context"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/hash"
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

type UserService struct{ db *gorm.DB }

func NewUser(db *gorm.DB) *UserService { return &UserService{db: db} }

type UserCreateInput struct {
	Username string `json:"username" binding:"required"`
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required,min=6"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
	BiliUID  string `json:"bili_uid"`
	Status   *int   `json:"status"`
}

type UserUpdateInput struct {
	Email    *string `json:"email"`
	Nickname *string `json:"nickname"`
	Avatar   *string `json:"avatar"`
	BiliUID  *string `json:"bili_uid"`
	Status   *int    `json:"status"`
	Password *string `json:"password"`
}

func (s *UserService) List(page, size int, keyword string, status ...int) ([]model.User, int64, error) {
	return s.list(page, size, keyword, status...)
}

func (s *UserService) list(page, size int, keyword string, status ...int) ([]model.User, int64, error) {
	var (
		users []model.User
		total int64
	)
	q := s.db.Model(&model.User{})
	if len(status) > 0 {
		q = q.Where("status = ?", status[0])
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		like := "%" + strings.ToLower(keyword) + "%"
		condition := "LOWER(username) LIKE ? OR LOWER(nickname) LIKE ? OR phone_hash = ? OR LOWER(email) LIKE ?"
		args := []any{like, like, phoneSearchDigest(q, keyword), like}
		q = q.Where("("+condition+")", args...)
	}
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := q.Preload("Roles").Preload("Groups").
		Offset((page - 1) * size).Limit(size).Order("id desc").Find(&users).Error; err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

// UserListRow 列表行：个人资料、全部启用币种余额。
type UserListRow struct {
	model.User
	PointsBalance string        `json:"points_balance"`
	LastOrderAt   *string       `json:"last_order_at,omitempty"`
	Balances      []BalanceView `json:"balances"`
}

// ListEnriched 批量聚合当前页用户的全部启用币种余额及最后下单时间。
func (s *UserService) ListEnriched(ctx context.Context, _ uint, page, size int, keyword string, status ...int) ([]UserListRow, int64, error) {
	s = NewUser(s.db.WithContext(ctx))
	users, total, err := s.list(page, size, keyword, status...)
	if err != nil {
		return nil, 0, err
	}
	if len(users) == 0 {
		return []UserListRow{}, total, nil
	}
	ids := make([]uint, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	var currencies []model.Currency
	if err := s.db.Where("is_enabled = ?", true).Order("sort_order, id").Find(&currencies).Error; err != nil {
		return nil, 0, err
	}
	var balances []model.CurrencyBalance
	if err := s.db.Where("user_id IN ?", ids).Find(&balances).Error; err != nil {
		return nil, 0, err
	}
	byAccount := make(map[[2]uint]model.CurrencyBalance, len(balances))
	for _, b := range balances {
		byAccount[[2]uint{b.UserID, b.CurrencyID}] = b
	}
	// 最后下单时间：MAX(orders.placed_at) GROUP BY buyer_user_id
	type lastOrder struct {
		BuyerUserID uint
		PlacedAt    string
	}
	var lastOrders []lastOrder
	if err := s.db.Table("orders").
		Select("buyer_user_id, MAX(placed_at) AS placed_at").
		Where("buyer_user_id IN ?", ids).
		Group("buyer_user_id").Scan(&lastOrders).Error; err != nil {
		return nil, 0, err
	}
	lastByUser := make(map[uint]string, len(lastOrders))
	for _, lo := range lastOrders {
		lastByUser[lo.BuyerUserID] = lo.PlacedAt
	}
	rows := make([]UserListRow, len(users))
	for i, u := range users {
		row := UserListRow{User: u, PointsBalance: "0", Balances: make([]BalanceView, 0, len(currencies))}
		for _, c := range currencies {
			b := byAccount[[2]uint{u.ID, c.ID}]
			if b.Balance == "" {
				b.Balance = "0"
			}
			if b.Frozen == "" {
				b.Frozen = "0"
			}
			row.Balances = append(row.Balances, BalanceView{CurrencyID: c.ID, CurrencyCode: c.Code, CurrencyName: c.Name, Symbol: c.Symbol, DecimalPlaces: c.DecimalPlaces, Balance: b.Balance, Frozen: b.Frozen})
			if strings.EqualFold(c.Code, model.PointCurrencyCode) {
				row.PointsBalance = b.Balance
			}
		}
		if v, ok := lastByUser[u.ID]; ok && v != "" {
			row.LastOrderAt = &v
		}
		rows[i] = row
	}
	return rows, total, nil
}

func (s *UserService) Get(id uint) (*model.User, error) {
	var u model.User
	err := s.db.Preload("Roles.Permissions").Preload("Groups").First(&u, id).Error
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *UserService) Create(in UserCreateInput) (*model.User, error) {
	// 用户名/昵称对外展示，不允许是手机号 —— 后台创建也一样，否则等于留了个后门把号码写进去。
	if model.LooksLikePhone(in.Username) {
		return nil, ErrUsernameIsPhone
	}
	if model.LooksLikePhone(in.Nickname) {
		return nil, ErrNicknameIsPhone
	}
	hp, err := hash.Password(in.Password)
	if err != nil {
		return nil, err
	}
	u := &model.User{
		Username:     in.Username,
		Email:        in.Email,
		PasswordHash: hp,
		Nickname:     in.Nickname,
		Avatar:       in.Avatar,
		BiliUID:      in.BiliUID,
		Status:       model.UserStatusActive,
	}
	if in.Status != nil {
		u.Status = *in.Status
	}
	if err := s.db.Create(u).Error; err != nil {
		return nil, err
	}
	if err := GrantRegisteredAppLicenses(s.db, u.ID); err != nil {
		return nil, err
	}
	return u, nil
}

// Update 后台改用户资料。ctx 带着委托标记（OAuth / 个人访问令牌请求）时，操作者不算超管本人（NV-09）。
func (s *UserService) Update(ctx context.Context, operatorID, id uint, in UserUpdateInput) (*model.User, error) {
	var u model.User
	if err := s.db.First(&u, id).Error; err != nil {
		return nil, err
	}

	// 敏感字段：改密 / 改状态 / 改邮箱可导致账号接管或封禁。
	// 若【目标用户】持有敏感角色（super-admin/admin），这些字段只能由 super-admin 修改，
	// 与 AssignRoles 的保护对齐——否则拥有 user:update 的普通管理员可重置超管密码接管账号。
	// 超管授权给第三方应用 / 令牌的 user:update 也不行：必须超管本人在网页上操作（NV-09）。
	touchesSensitiveField := in.Password != nil && *in.Password != "" ||
		in.Status != nil || in.Email != nil
	if touchesSensitiveField {
		targetSensitive, err := userHoldsSensitiveRole(s.db, id)
		if err != nil {
			return nil, err
		}
		if targetSensitive {
			isSuper, err := IsSuperAdminDirect(ctx, s.db, operatorID)
			if err != nil {
				return nil, err
			}
			if !isSuper {
				return nil, ErrForbiddenSensitiveRole
			}
		}
	}

	updates := map[string]any{}
	if in.Email != nil {
		updates["email"] = *in.Email
	}
	if in.Nickname != nil {
		if model.LooksLikePhone(*in.Nickname) {
			return nil, ErrNicknameIsPhone
		}
		updates["nickname"] = *in.Nickname
	}
	if in.Avatar != nil {
		updates["avatar"] = *in.Avatar
	}
	if in.BiliUID != nil {
		updates["bili_uid"] = *in.BiliUID
	}
	if in.Status != nil {
		updates["status"] = *in.Status
	}
	if in.Password != nil && *in.Password != "" {
		hp, err := hash.Password(*in.Password)
		if err != nil {
			return nil, err
		}
		updates["password_hash"] = hp
	}
	// 改密或禁用 → 递增 token_version，使目标用户已签发的 access/refresh token 立即失效。
	if (in.Password != nil && *in.Password != "") ||
		(in.Status != nil && *in.Status != model.UserStatusActive) {
		updates["token_version"] = gorm.Expr("token_version + 1")
	}
	if err := s.db.Model(&u).Updates(updates).Error; err != nil {
		return nil, err
	}
	// 状态变化（特别是 status=disabled）→ 通知客户端
	if in.Status != nil && *in.Status != model.UserStatusActive {
		notifyUser(id, ws.EventForceLogout)
	} else {
		notifyUser(id, ws.EventPermsChanged)
	}
	// 改密 / 禁用使旧令牌失效：已建立的实时连接也随之关闭（通知帧先发出）。
	if _, bumped := updates["token_version"]; bumped {
		ws.H.RevalidateUser(id)
	}
	return &u, nil
}

// userHoldsSensitiveRole 判断【目标用户】当前是否持有任一 sensitive=true 的角色。
func userHoldsSensitiveRole(db *gorm.DB, userID uint) (bool, error) {
	var n int64
	err := db.Table("user_roles ur").
		Joins("JOIN roles r ON r.id = ur.role_id").
		Where("ur.user_id = ? AND r.sensitive = ?", userID, true).
		Count(&n).Error
	return n > 0, err
}

func (s *UserService) Delete(id uint) error {
	// 用户不允许删除，仅支持启用/禁用。保留方法以向后兼容内部调用方，但直接返回错误。
	return ErrUserDeleteForbidden
}

// AssignRoles 用 roleIDs 完整覆盖用户角色。
// 规则：若新增角色或被替换的旧角色集合中包含 sensitive=true 的角色，则操作者必须是 super-admin。
// 这样可同时阻止：① 普通管理员把 admin/super-admin 分配给别人；② 普通管理员把别人身上的敏感角色撤掉；
// ③ 超管授权出去的 OAuth 应用 / 个人访问令牌替超管改敏感角色（委托请求不算超管本人，NV-09）。
func (s *UserService) AssignRoles(ctx context.Context, operatorID, userID uint, roleIDs []uint) error {
	var u model.User
	if err := s.db.Preload("Roles").First(&u, userID).Error; err != nil {
		return err
	}

	// 收集"涉及到的"敏感角色：新分配集合 ∪ 用户当前角色集合
	involved := append([]uint{}, roleIDs...)
	for _, r := range u.Roles {
		involved = append(involved, r.ID)
	}
	hasSensitive, err := containsSensitiveRole(s.db, involved)
	if err != nil {
		return err
	}
	if hasSensitive {
		isSuper, err := IsSuperAdminDirect(ctx, s.db, operatorID)
		if err != nil {
			return err
		}
		if !isSuper {
			return ErrForbiddenSensitiveRole
		}
	}

	roles := make([]model.Role, 0, len(roleIDs))
	if len(roleIDs) > 0 {
		if err := s.db.Where("id IN ?", roleIDs).Find(&roles).Error; err != nil {
			return err
		}
	}
	if err := s.db.Model(&u).Association("Roles").Replace(&roles); err != nil {
		return err
	}
	// 通知该用户：权限/菜单已变化
	notifyUser(userID, ws.EventPermsChanged)
	return nil
}
