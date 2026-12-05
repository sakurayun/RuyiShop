package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 后台「授权发放」：管理员给指定用户手动补发 / 收回应用程序授权时长，以及撤销 / 恢复订单授权。
//
// 入账统一走 GrantAppEntitlementManually（ref_type=manual），与订单入账共用同一套
// fold 叠加，所以手动发放的时长会接在订单时长后面累加，而不是覆盖。
// 「收回」只针对 manual 入账（写 revoked_at）。下单得到的授权（order / legacy）用「撤销」：
// 写 suspended_at，可以随时「恢复」；它与订单关闭 / 重开驱动的 revoked_at 互不干扰。
// 默认发放随商品开关，不在这里改。

var (
	ErrAppGrantNotFound     = errors.New("授权入账不存在")
	ErrAppGrantNotManual    = errors.New("只能收回手动发放的授权：订单授权请用「撤销」（可恢复），默认发放随商品开关")
	ErrAppGrantNotOrder     = errors.New("只能撤销通过下单获得的授权；手动发放的请用「收回」，默认发放随商品开关")
	ErrAppGrantSuspended    = errors.New("这笔授权已经撤销")
	ErrAppGrantNotSuspended = errors.New("这笔授权没有被撤销，无需恢复")
	ErrAppGrantWrongProduct = errors.New("仅应用程序商品可以发放授权")
	ErrAppGrantRevoked      = errors.New("该授权已收回")
	ErrAppGrantUserNotFound = errors.New("用户不存在")
	ErrAppGrantDuration     = errors.New("请填写发放时长（天或小时），或选择永久")
	ErrAppGrantTooLong      = errors.New("单次发放最长 100 年")
	ErrAppGrantNoteTooLong  = errors.New("备注最多 200 字")
)

const appManualGrantMaxDays = 36500

// AppGrantUser 后台展示用的最小用户信息（不含手机号 / 邮箱）。
type AppGrantUser struct {
	ID       uint   `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

// AppEntitlementAdminRow 某用户对本商品的累计授权。
type AppEntitlementAdminRow struct {
	User         AppGrantUser `json:"user"`
	Permanent    bool         `json:"permanent"`
	Active       bool         `json:"active"`
	StartsAt     *time.Time   `json:"starts_at,omitempty"`
	ExpiresAt    *time.Time   `json:"expires_at,omitempty"`
	TotalSeconds int64        `json:"total_seconds"`
	GrantCount   int          `json:"grant_count"`
	// SuspendedCount 被管理员撤销、可以恢复的订单授权笔数（不计入 GrantCount）。
	SuspendedCount int       `json:"suspended_count"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// AppGrantAdminRow 一笔入账流水。
type AppGrantAdminRow struct {
	ID          uint          `json:"id"`
	RefType     string        `json:"ref_type"`
	OrderID     uint          `json:"order_id,omitempty"`
	OrderCode   string        `json:"order_code,omitempty"`
	Permanent   bool          `json:"permanent"`
	Seconds     int64         `json:"seconds"`
	EffectiveAt time.Time     `json:"effective_at"`
	RevokedAt   *time.Time    `json:"revoked_at,omitempty"`
	Note        string        `json:"note,omitempty"`
	Operator    *AppGrantUser `json:"operator,omitempty"`
	CreatedAt   time.Time     `json:"created_at"`
	// SuspendedAt 管理员撤销了这笔订单授权（可恢复）；SuspendedBy / SuspendNote 是操作人与原因。
	SuspendedAt *time.Time    `json:"suspended_at,omitempty"`
	SuspendedBy *AppGrantUser `json:"suspended_by,omitempty"`
	SuspendNote string        `json:"suspend_note,omitempty"`
}

// AppGrantSuspendInput 撤销订单授权时填写的原因（可选）。
type AppGrantSuspendInput struct {
	Note string `json:"note"`
}

// AppManualGrantInput 手动发放。时长 = Days 天 + Hours 小时；Permanent 时忽略时长。
type AppManualGrantInput struct {
	UserID    uint   `json:"user_id" binding:"required"`
	Permanent bool   `json:"permanent"`
	Days      int64  `json:"days"`
	Hours     int64  `json:"hours"`
	Note      string `json:"note"`
}

// ListAppEntitlements 授权发放列表，按最近变动倒序。
//   - 不带关键字：只列出对本商品有生效入账、或有被撤销（可恢复）订单授权的用户。
//   - 带关键字：在全部用户中搜索（ID / 用户名 / 昵称 / 手机号），没有授权的用户也会列出
//     （GrantCount=0），方便直接给任意用户发放。
func (s *AppService) ListAppEntitlements(ctx context.Context, productID uint, keyword string, page, size int) ([]AppEntitlementAdminRow, int64, error) {
	if err := s.requireGrantProduct(productID); err != nil {
		return nil, 0, err
	}
	page, size = normalizeGrantPage(page, size)
	q := s.db.WithContext(ctx).Table("users u").
		Joins("LEFT JOIN product_app_entitlements e ON e.user_id = u.id AND e.product_id = ?", productID).
		Joins(`LEFT JOIN (SELECT user_id, COUNT(*) AS n FROM product_app_entitlement_grants
			WHERE product_id = ? AND suspended_at IS NOT NULL GROUP BY user_id) sg ON sg.user_id = u.id`, productID)
	if kw := strings.TrimSpace(keyword); kw != "" {
		q = grantUserMatch(q, "u.", kw, true)
	} else {
		q = q.Where("(e.grant_count > 0 OR sg.n > 0)")
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	type row struct {
		UserID         uint
		Username       string
		Nickname       string
		Avatar         string
		Permanent      bool
		StartsAt       *time.Time
		ExpiresAt      *time.Time
		TotalSeconds   int64
		GrantCount     int
		SuspendedCount int
		UpdatedAt      time.Time
	}
	var rows []row
	// 有入账（含被撤销的）的排前面（最近变动在前），其余按用户 ID 倒序。
	if err := q.Select("u.id AS user_id, u.username, u.nickname, u.avatar, " +
		"COALESCE(e.permanent, false) AS permanent, e.starts_at, e.expires_at, " +
		"COALESCE(e.total_seconds, 0) AS total_seconds, COALESCE(e.grant_count, 0) AS grant_count, " +
		"COALESCE(sg.n, 0) AS suspended_count, COALESCE(e.updated_at, u.created_at) AS updated_at").
		Order("(COALESCE(e.grant_count, 0) > 0 OR COALESCE(sg.n, 0) > 0) DESC, e.updated_at DESC NULLS LAST, u.id DESC").
		Offset((page - 1) * size).Limit(size).
		Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	now := time.Now()
	out := make([]AppEntitlementAdminRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, AppEntitlementAdminRow{
			User:           AppGrantUser{ID: r.UserID, Username: r.Username, Nickname: r.Nickname, Avatar: r.Avatar},
			Permanent:      r.Permanent,
			Active:         model.AppEntitlementActive(r.Permanent, r.ExpiresAt, now),
			StartsAt:       r.StartsAt,
			ExpiresAt:      r.ExpiresAt,
			TotalSeconds:   r.TotalSeconds,
			GrantCount:     r.GrantCount,
			SuspendedCount: r.SuspendedCount,
			UpdatedAt:      r.UpdatedAt,
		})
	}
	return out, total, nil
}

// ListAppGrants 某用户在本商品下的全部入账流水（含已收回），按生效时间倒序。
func (s *AppService) ListAppGrants(ctx context.Context, productID, userID uint) ([]AppGrantAdminRow, error) {
	if err := s.requireGrantProduct(productID); err != nil {
		return nil, err
	}
	var grants []model.ProductAppEntitlementGrant
	if err := s.db.WithContext(ctx).
		Where("product_id = ? AND user_id = ?", productID, userID).
		Order("effective_at DESC, id DESC").
		Find(&grants).Error; err != nil {
		return nil, err
	}
	orderCodes := map[uint]string{}
	operators := map[uint]*AppGrantUser{}
	var orderIDs, operatorIDs []uint
	for _, g := range grants {
		if g.OrderID != 0 {
			orderIDs = append(orderIDs, g.OrderID)
		}
		if g.OperatorID != 0 {
			operatorIDs = append(operatorIDs, g.OperatorID)
		}
		if g.SuspendedBy != 0 {
			operatorIDs = append(operatorIDs, g.SuspendedBy)
		}
	}
	if len(orderIDs) > 0 {
		var orders []model.Order
		if err := s.db.WithContext(ctx).Select("id", "code").Where("id IN ?", orderIDs).Find(&orders).Error; err != nil {
			return nil, err
		}
		for _, o := range orders {
			orderCodes[o.ID] = o.Code
		}
	}
	if len(operatorIDs) > 0 {
		users, err := s.grantUsers(ctx, operatorIDs)
		if err != nil {
			return nil, err
		}
		for i := range users {
			operators[users[i].ID] = &users[i]
		}
	}
	out := make([]AppGrantAdminRow, 0, len(grants))
	for _, g := range grants {
		out = append(out, AppGrantAdminRow{
			ID:          g.ID,
			RefType:     g.RefType,
			OrderID:     g.OrderID,
			OrderCode:   orderCodes[g.OrderID],
			Permanent:   g.Permanent,
			Seconds:     g.Seconds,
			EffectiveAt: g.EffectiveAt,
			RevokedAt:   g.RevokedAt,
			Note:        g.Note,
			Operator:    operators[g.OperatorID],
			CreatedAt:   g.CreatedAt,
			SuspendedAt: g.SuspendedAt,
			SuspendedBy: operators[g.SuspendedBy],
			SuspendNote: g.SuspendNote,
		})
	}
	return out, nil
}

// ManualAppGrant 给用户手动发放授权时长，返回发放后的累计授权。
func (s *AppService) ManualAppGrant(ctx context.Context, productID, operatorID uint, in AppManualGrantInput) (*AppEntitlementAdminRow, error) {
	if err := s.requireGrantProduct(productID); err != nil {
		return nil, err
	}
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > 200 {
		return nil, ErrAppGrantNoteTooLong
	}
	var seconds int64
	if !in.Permanent {
		if in.Days < 0 || in.Hours < 0 {
			return nil, ErrAppGrantDuration
		}
		if in.Days > appManualGrantMaxDays || in.Hours > appManualGrantMaxDays*24 ||
			in.Days*24+in.Hours > appManualGrantMaxDays*24 {
			return nil, ErrAppGrantTooLong
		}
		seconds = in.Days*86400 + in.Hours*3600
		if seconds <= 0 {
			return nil, ErrAppGrantDuration
		}
	}
	users, err := s.grantUsers(ctx, []uint{in.UserID})
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, ErrAppGrantUserNotFound
	}
	if err := GrantAppEntitlementManually(s.db.WithContext(ctx), in.UserID, productID, in.Permanent, seconds, note, operatorID); err != nil {
		return nil, err
	}
	return s.appEntitlementAdminRow(ctx, productID, users[0])
}

// RevokeManualAppGrant 收回一笔手动发放（C1：入账必须属于路由商品）。
func (s *AppService) RevokeManualAppGrant(ctx context.Context, productID, grantID uint) (*AppEntitlementAdminRow, error) {
	if err := s.requireGrantProduct(productID); err != nil {
		return nil, err
	}
	var g model.ProductAppEntitlementGrant
	if err := s.db.WithContext(ctx).Where("id = ? AND product_id = ?", grantID, productID).First(&g).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAppGrantNotFound
		}
		return nil, err
	}
	if g.RefType != model.AppGrantRefManual {
		return nil, ErrAppGrantNotManual
	}
	if g.RevokedAt != nil {
		return nil, ErrAppGrantRevoked
	}
	now := time.Now()
	res := s.db.WithContext(ctx).Model(&model.ProductAppEntitlementGrant{}).
		Where("id = ? AND revoked_at IS NULL", g.ID).
		Update("revoked_at", &now)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrAppGrantRevoked
	}
	if err := recomputeAppEntitlement(s.db.WithContext(ctx), g.UserID, productID); err != nil {
		return nil, err
	}
	users, err := s.grantUsers(ctx, []uint{g.UserID})
	if err != nil {
		return nil, err
	}
	u := AppGrantUser{ID: g.UserID}
	if len(users) > 0 {
		u = users[0]
	}
	return s.appEntitlementAdminRow(ctx, productID, u)
}

// SuspendOrderAppGrant 撤销一笔通过下单获得的授权（order / legacy 入账），可用 RestoreOrderAppGrant 恢复。
// 订单本身不受影响（不关单、不退款）；客户端下次同步授权时生效。
func (s *AppService) SuspendOrderAppGrant(ctx context.Context, productID, grantID, operatorID uint, in AppGrantSuspendInput) (*AppEntitlementAdminRow, error) {
	note := strings.TrimSpace(in.Note)
	if utf8.RuneCountInString(note) > 200 {
		return nil, ErrAppGrantNoteTooLong
	}
	g, err := s.loadOrderAppGrant(ctx, productID, grantID)
	if err != nil {
		return nil, err
	}
	if g.SuspendedAt != nil {
		return nil, ErrAppGrantSuspended
	}
	now := time.Now()
	res := s.db.WithContext(ctx).Model(&model.ProductAppEntitlementGrant{}).
		Where("id = ? AND suspended_at IS NULL", g.ID).
		Updates(map[string]any{"suspended_at": &now, "suspended_by": operatorID, "suspend_note": note})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrAppGrantSuspended
	}
	return s.afterGrantChange(ctx, productID, g.UserID)
}

// RestoreOrderAppGrant 恢复一笔被撤销的订单授权：按原来的生效时间重新计入累计期限。
// 订单若已关闭（revoked_at），恢复后这笔仍不生效，直到订单重开。
func (s *AppService) RestoreOrderAppGrant(ctx context.Context, productID, grantID uint) (*AppEntitlementAdminRow, error) {
	g, err := s.loadOrderAppGrant(ctx, productID, grantID)
	if err != nil {
		return nil, err
	}
	if g.SuspendedAt == nil {
		return nil, ErrAppGrantNotSuspended
	}
	res := s.db.WithContext(ctx).Model(&model.ProductAppEntitlementGrant{}).
		Where("id = ? AND suspended_at IS NOT NULL", g.ID).
		Updates(map[string]any{"suspended_at": nil, "suspended_by": 0, "suspend_note": ""})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrAppGrantNotSuspended
	}
	return s.afterGrantChange(ctx, productID, g.UserID)
}

// loadOrderAppGrant 取属于路由商品（C1）的一笔下单所得入账。
func (s *AppService) loadOrderAppGrant(ctx context.Context, productID, grantID uint) (*model.ProductAppEntitlementGrant, error) {
	if err := s.requireGrantProduct(productID); err != nil {
		return nil, err
	}
	var g model.ProductAppEntitlementGrant
	if err := s.db.WithContext(ctx).Where("id = ? AND product_id = ?", grantID, productID).First(&g).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrAppGrantNotFound
		}
		return nil, err
	}
	if g.RefType != model.AppGrantRefOrder && g.RefType != model.AppGrantRefLegacy {
		return nil, ErrAppGrantNotOrder
	}
	return &g, nil
}

// afterGrantChange 入账变动后重算累计期限，返回该用户的最新一行。
func (s *AppService) afterGrantChange(ctx context.Context, productID, userID uint) (*AppEntitlementAdminRow, error) {
	if err := recomputeAppEntitlement(s.db.WithContext(ctx), userID, productID); err != nil {
		return nil, err
	}
	users, err := s.grantUsers(ctx, []uint{userID})
	if err != nil {
		return nil, err
	}
	u := AppGrantUser{ID: userID}
	if len(users) > 0 {
		u = users[0]
	}
	return s.appEntitlementAdminRow(ctx, productID, u)
}

// SearchAppGrantUsers 发放对象搜索：在全部用户中查找，不要求用户已有授权。
// 纯数字同时匹配用户 ID、用户名前缀与完整手机号；其余按用户名 / 昵称模糊匹配。
func (s *AppService) SearchAppGrantUsers(ctx context.Context, productID uint, keyword string) ([]AppGrantUser, error) {
	if err := s.requireGrantProduct(productID); err != nil {
		return nil, err
	}
	kw := strings.TrimSpace(keyword)
	if kw == "" {
		return []AppGrantUser{}, nil
	}
	q := grantUserMatch(s.db.WithContext(ctx).Model(&model.User{}).Select("id", "username", "nickname", "avatar"), "", kw, false)
	var users []model.User
	if err := q.Order("id ASC").Limit(20).Find(&users).Error; err != nil {
		return nil, err
	}
	out := make([]AppGrantUser, 0, len(users))
	for _, u := range users {
		out = append(out, AppGrantUser{ID: u.ID, Username: u.Username, Nickname: u.Nickname, Avatar: u.Avatar})
	}
	return out, nil
}

// grantUserMatch 按关键字匹配用户：纯数字匹配 ID / 完整手机号 / 用户名（列表模式模糊，
// 搜索模式前缀）；其余按用户名 / 昵称模糊匹配。prefix 为表别名前缀（如 "u."）。
func grantUserMatch(q *gorm.DB, prefix, kw string, fuzzyDigits bool) *gorm.DB {
	like := "%" + escapeGrantLike(kw) + "%"
	if id, err := strconv.ParseUint(kw, 10, 64); err == nil {
		userLike := escapeGrantLike(kw) + "%"
		if fuzzyDigits {
			userLike = like
		}
		return q.Where("("+prefix+"id = ? OR "+prefix+"phone_hash = ? OR "+prefix+"username ILIKE ? OR "+prefix+"nickname ILIKE ?)",
			id, phoneSearchDigest(q, kw), userLike, like)
	}
	return q.Where("("+prefix+"username ILIKE ? OR "+prefix+"nickname ILIKE ?)", like, like)
}

func (s *AppService) grantUsers(ctx context.Context, ids []uint) ([]AppGrantUser, error) {
	var users []model.User
	if err := s.db.WithContext(ctx).Select("id", "username", "nickname", "avatar").
		Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, err
	}
	out := make([]AppGrantUser, 0, len(users))
	for _, u := range users {
		out = append(out, AppGrantUser{ID: u.ID, Username: u.Username, Nickname: u.Nickname, Avatar: u.Avatar})
	}
	return out, nil
}

func (s *AppService) appEntitlementAdminRow(ctx context.Context, productID uint, u AppGrantUser) (*AppEntitlementAdminRow, error) {
	var e model.ProductAppEntitlement
	err := s.db.WithContext(ctx).Where("user_id = ? AND product_id = ?", u.ID, productID).First(&e).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	var suspended int64
	if err := s.db.WithContext(ctx).Model(&model.ProductAppEntitlementGrant{}).
		Where("user_id = ? AND product_id = ? AND suspended_at IS NOT NULL", u.ID, productID).
		Count(&suspended).Error; err != nil {
		return nil, err
	}
	return &AppEntitlementAdminRow{
		User:           u,
		Permanent:      e.Permanent,
		Active:         model.AppEntitlementActive(e.Permanent, e.ExpiresAt, time.Now()),
		StartsAt:       e.StartsAt,
		ExpiresAt:      e.ExpiresAt,
		TotalSeconds:   e.TotalSeconds,
		GrantCount:     e.GrantCount,
		SuspendedCount: int(suspended),
		UpdatedAt:      e.UpdatedAt,
	}, nil
}

func normalizeGrantPage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size <= 0 || size > 100 {
		size = 20
	}
	return page, size
}

// escapeGrantLike 转义 LIKE 通配符，让用户输入的 % / _ 按字面匹配。
func escapeGrantLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// requireGrantProduct 授权发放只对发累计授权的商品可用：应用程序。
func (s *AppService) requireGrantProduct(productID uint) error {
	ok, err := ProductHasAppEntitlement(s.db, productID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrAppGrantWrongProduct
	}
	return nil
}
