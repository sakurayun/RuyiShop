package service

import (
	"context"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// OAuthScopeAppLicense 个人数据 scope：读取当前用户已购应用程序的授权期限。
// 不含 psapp_ 许可证明文；与 RBAC mall:product:read 不是同一套。
const OAuthScopeAppLicense = "mall:app-license"

const (
	AppLicenseStatusNone    = "none"
	AppLicenseStatusActive  = "active"
	AppLicenseStatusExpired = "expired"
	// AppLicenseStatusRevoked 订单页专用：管理员在「授权发放」里撤销了这笔订单的授权（可恢复）。
	AppLicenseStatusRevoked = "revoked"
)

// AppLicenseView 当前用户对某一应用程序商品的购买授权期限。
// 由订单项下单快照计算，不是 OAuth grant 的 ExpiresAt。
type AppLicenseView struct {
	ProductID   uint       `json:"product_id"`
	ProductCode string     `json:"product_code"`
	ProductName string     `json:"product_name"`
	Purchased   bool       `json:"purchased"`
	Active      bool       `json:"active"`
	Permanent   bool       `json:"permanent"`
	Status      string     `json:"status"`
	StartsAt    *time.Time `json:"starts_at,omitempty"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	// ValiditySeconds 最大的单笔贡献时长。语义保持不变，避免已发布桌面端的静默契约变更。
	ValiditySeconds int64 `json:"validity_seconds,omitempty"`
	// CumulativeSeconds 跨订单累计授予的总时长。有效期以 ExpiresAt 为准。
	CumulativeSeconds int64  `json:"cumulative_seconds,omitempty"`
	OrderCode         string `json:"order_code,omitempty"`
	UpdateEndpoint    string `json:"update_endpoint,omitempty"`
	// Identity 非购买来源的授权身份：partner_creator = 合作创作者（商家成员，合作期内无期限，见 partner_creator.go）。
	Identity     string `json:"identity,omitempty"`
	IdentityName string `json:"identity_name,omitempty"`
	// 正式授权有效时也返回，客户端可在到期瞬间切换 Lite 而不中断使用。
	RetainedShares bool `json:"retained_shares"`
}

type appLicenseSnap struct {
	OrderCode        string
	PaidAt           *time.Time
	PlacedAt         time.Time
	LicensePermanent bool
	ValiditySeconds  int64
}

func appPaidStatuses() []string {
	return []string{
		model.OrderStatusInProgress,
		model.OrderStatusPendingAccept,
		model.OrderStatusCompleted,
	}
}

// OAuthAppLicense 按商品 code 返回当前用户对该应用程序的授权期限。
// 只认 buyer_user_id = userID；未购返回 purchased=false，不 404。
func (s *AppService) OAuthAppLicense(ctx context.Context, userID uint, productCode, publicBase string) (*AppLicenseView, error) {
	if userID == 0 {
		return nil, ErrAppLicenseRequired
	}
	prod, err := s.resolveApplicationProduct(productCode)
	if err != nil {
		return nil, err
	}
	view, err := s.appLicenseForProduct(ctx, userID, *prod)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(publicBase), "/")
	if base != "" && prod.Code != "" {
		view.UpdateEndpoint = base + "/api/v1/mall/apps/" + prod.Code +
			"/updates/{{target}}/{{arch}}/{{current_version}}"
	}
	return view, nil
}

// LicenseStatus 按商品 code 返回授权期限，鉴权可以是 psapp_ 许可证或用户身份。
//
// 桌面端有两条激活路径：商城账号登录（OAuth）与兑换码（psapp_ 许可证 token）。
// 前者走 OAuthAppLicense；后者没有用户上下文，这里先用 token 解析出 user/product，
// 再复用同一套订单快照汇总（与 CheckUpdate 的许可证解析逻辑一致）。
// 与 CheckUpdate 不同：未购 / 过期不报错，而是照实返回，让客户端自己决定怎么提示。
func (s *AppService) LicenseStatus(
	ctx context.Context,
	productCode string,
	userID uint,
	licenseToken string,
	publicBase string,
) (*AppLicenseView, error) {
	prod, err := s.resolveApplicationProduct(productCode)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(licenseToken) != "" {
		lic, lerr := s.lookupLicense(ctx, licenseToken)
		if lerr != nil {
			return nil, lerr
		}
		if lic.ProductID != prod.ID {
			return nil, ErrAppNotPurchased
		}
		userID = lic.UserID
	}
	if userID == 0 {
		return nil, ErrAppLicenseRequired
	}
	view, err := s.appLicenseForProduct(ctx, userID, *prod)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(publicBase), "/")
	if base != "" && prod.Code != "" {
		view.UpdateEndpoint = base + "/api/v1/mall/apps/" + prod.Code +
			"/updates/{{target}}/{{arch}}/{{current_version}}"
	}
	return view, nil
}

// appLicenseForProduct 当前用户对某商品的累计授权期限（跨订单叠加）。
//
// 读的是物化的累计行；没有行就地从历史订单重放（loadAppEntitlement）。
// 注意与 summarizeAppLicense 的分工：后者算的是「某一笔订单给了多少」，
// 供订单详情页展示，语义保持不变。
func (s *AppService) appLicenseForProduct(ctx context.Context, userID uint, prod model.Product) (*AppLicenseView, error) {
	ent, err := s.loadAppEntitlement(ctx, userID, prod.ID)
	if err != nil {
		return nil, err
	}
	view := viewFromAppEntitlement(prod, ent, time.Now())
	if err := s.applyPartnerCreator(ctx, userID, prod.Code, &view); err != nil {
		return nil, err
	}
	if ent != nil && ent.GrantCount > 0 {
		// order_code 在叠加语义下已无单一来源，仍按最近一笔填充供排障用。
		if snaps, err := s.listAppLicenseSnaps(ctx, userID, prod.ID); err == nil {
			legacy := summarizeAppLicense(prod, snaps, time.Now())
			view.OrderCode = legacy.OrderCode
			view.ValiditySeconds = legacy.ValiditySeconds
		}
	}
	return &view, nil
}

// viewFromAppEntitlement 把累计期限物化行转成对外视图。
func viewFromAppEntitlement(prod model.Product, ent *model.ProductAppEntitlement, now time.Time) AppLicenseView {
	view := AppLicenseView{
		ProductID:   prod.ID,
		ProductCode: prod.Code,
		ProductName: prod.Name,
		Status:      AppLicenseStatusNone,
	}
	if ent == nil || ent.GrantCount == 0 {
		return view
	}
	view.Purchased = true
	view.Permanent = ent.Permanent
	view.StartsAt = ent.StartsAt
	view.ExpiresAt = ent.ExpiresAt
	view.CumulativeSeconds = ent.TotalSeconds
	if model.AppEntitlementActive(ent.Permanent, ent.ExpiresAt, now) {
		view.Active = true
		view.Status = AppLicenseStatusActive
	} else {
		view.Status = AppLicenseStatusExpired
	}
	return view
}

func (s *AppService) listAppLicenseSnaps(ctx context.Context, userID, productID uint) ([]appLicenseSnap, error) {
	if userID == 0 || productID == 0 {
		return nil, nil
	}
	var rows []appLicenseSnap
	paid := appPaidStatuses()
	// 必须把 OR 包进括号，否则会变成 (buyer AND product AND status) OR paid_at，泄露他人订单。
	err := s.db.WithContext(ctx).Raw(`
SELECT o.code AS order_code, o.paid_at AS paid_at, o.placed_at AS placed_at,
       oi.plugin_license_permanent AS license_permanent,
       oi.plugin_validity_seconds AS validity_seconds
FROM orders o
JOIN order_items oi ON oi.order_id = o.id
JOIN skus sk ON sk.id = oi.sku_id
WHERE o.buyer_user_id = ?
  AND `+legacyCodeOrderExcludeSQL+`
  AND sk.product_id = ?
  AND o.status <> ?
  AND (o.paid_at IS NOT NULL OR o.status IN ?)
UNION ALL
SELECT o.code AS order_code, o.paid_at AS paid_at, o.placed_at AS placed_at,
       TRUE AS license_permanent, 0 AS validity_seconds
FROM orders o
WHERE o.buyer_user_id = ?
  AND `+legacyCodeOrderExcludeSQL+`
  AND o.product_id = ?
  AND o.status <> ?
  AND (o.paid_at IS NOT NULL OR o.status IN ?)
  AND NOT EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id)
UNION ALL
SELECT '' AS order_code, l.created_at AS paid_at, l.created_at AS placed_at,
       TRUE AS license_permanent, 0 AS validity_seconds
FROM product_app_licenses l
WHERE l.user_id = ?
  AND l.product_id = ?
  AND l.order_id = 0
  AND l.revoked_at IS NULL
`, userID, productID, model.OrderStatusClosed, paid,
		userID, productID, model.OrderStatusClosed, paid,
		userID, productID).Scan(&rows).Error
	return rows, err
}

func summarizeAppLicense(prod model.Product, snaps []appLicenseSnap, now time.Time) AppLicenseView {
	view := AppLicenseView{
		ProductID:   prod.ID,
		ProductCode: prod.Code,
		ProductName: prod.Name,
		Status:      AppLicenseStatusNone,
	}
	if len(snaps) == 0 {
		return view
	}
	view.Purchased = true
	var bestActive, bestExpired *appLicenseSnap
	for i := range snaps {
		snap := &snaps[i]
		if model.PluginLicenseSnapshotActive(snap.LicensePermanent, snap.ValiditySeconds, snap.PaidAt, snap.PlacedAt, now) {
			if bestActive == nil || appLicenseSnapBetter(snap, bestActive) {
				bestActive = snap
			}
			continue
		}
		if bestExpired == nil || appLicenseSnapBetter(snap, bestExpired) {
			bestExpired = snap
		}
	}
	chosen := bestExpired
	if bestActive != nil {
		chosen = bestActive
		view.Active = true
		view.Status = AppLicenseStatusActive
	} else {
		view.Status = AppLicenseStatusExpired
	}
	if chosen == nil {
		return view
	}
	start := model.SpecLicenseStart(chosen.PaidAt, chosen.PlacedAt)
	view.Permanent = chosen.LicensePermanent
	view.ValiditySeconds = chosen.ValiditySeconds
	view.StartsAt = &start
	view.ExpiresAt = model.SpecLicenseExpiresAt(start, chosen.LicensePermanent, chosen.ValiditySeconds)
	view.OrderCode = chosen.OrderCode
	return view
}

func appLicenseSnapBetter(next, prev *appLicenseSnap) bool {
	if next.LicensePermanent && !prev.LicensePermanent {
		return true
	}
	if !next.LicensePermanent && prev.LicensePermanent {
		return false
	}
	nStart := model.SpecLicenseStart(next.PaidAt, next.PlacedAt)
	pStart := model.SpecLicenseStart(prev.PaidAt, prev.PlacedAt)
	nExp := model.SpecLicenseExpiresAt(nStart, next.LicensePermanent, next.ValiditySeconds)
	pExp := model.SpecLicenseExpiresAt(pStart, prev.LicensePermanent, prev.ValiditySeconds)
	if nExp != nil && pExp != nil {
		return nExp.After(*pExp)
	}
	if next.PaidAt != nil && prev.PaidAt != nil {
		return next.PaidAt.After(*prev.PaidAt)
	}
	return next.PlacedAt.After(prev.PlacedAt)
}

func (s *AppService) resolveApplicationProduct(productCode string) (*model.Product, error) {
	code := strings.TrimSpace(productCode)
	if code == "" {
		return nil, ErrProductNotFound
	}
	var rows []model.Product
	if err := s.db.Where("code = ?", code).Limit(2).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrProductNotFound
	}
	if len(rows) > 1 {
		return nil, ErrProductCodeAmbiguous
	}
	prod := rows[0]
	// 授权期限查询（/oauth/apps/:code/license、psapp_ 许可证）只对发累计授权的应用程序商品有效。
	ok, err := ProductHasAppEntitlement(s.db, prod.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrProductNotFound
	}
	return &prod, nil
}

// GrantRegisteredAppLicenses 为 userID 补发所有 grant_to_all_registered 应用程序商品的
// order_id=0 许可证。已存在未吊销行则跳过。关闭开关不会收回已发许可证。
func GrantRegisteredAppLicenses(tx *gorm.DB, userID uint) error {
	if tx == nil || userID == 0 {
		return nil
	}
	set, err := AppEntitlementCategoryIDSet(tx)
	if err != nil {
		return err
	}
	if len(set) == 0 {
		return nil
	}
	catIDs := make([]uint, 0, len(set))
	for id := range set {
		catIDs = append(catIDs, id)
	}
	var products []model.Product
	if err := tx.Where("grant_to_all_registered = ? AND category_id IN ?", true, catIDs).
		Find(&products).Error; err != nil {
		return err
	}
	for i := range products {
		if err := insertAutoAppLicense(tx, userID, products[i].ID); err != nil {
			return err
		}
	}
	return nil
}

// BackfillGrantToAllLicenses 给全部用户补发默认发放许可证（开启开关或启动 seed 后）。
func BackfillGrantToAllLicenses(tx *gorm.DB) error {
	if tx == nil {
		return nil
	}
	var userIDs []uint
	if err := tx.Model(&model.User{}).Pluck("id", &userIDs).Error; err != nil {
		return err
	}
	for _, uid := range userIDs {
		if err := GrantRegisteredAppLicenses(tx, uid); err != nil {
			return err
		}
	}
	return nil
}

func insertAutoAppLicense(tx *gorm.DB, userID, productID uint) error {
	var n int64
	if err := tx.Model(&model.ProductAppLicense{}).
		Where("user_id = ? AND product_id = ? AND order_id = ? AND revoked_at IS NULL",
			userID, productID, 0).
		Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	token, err := newAppLicenseToken()
	if err != nil {
		return err
	}
	row := model.ProductAppLicense{
		ProductID: productID,
		UserID:    userID,
		OrderID:   0,
		Token:     token,
	}
	if err := tx.Create(&row).Error; err != nil {
		if isUniqueViolation(err) {
			return nil
		}
		return err
	}
	// 全员发放同时入一笔永久账；fold 的永久短路会让整个授权变永久。
	return grantAppEntitlementPermanent(tx, userID, productID,
		model.AppGrantRefGrantAll, "", time.Now(), 0)
}
