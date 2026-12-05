package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// legacyCodeOrderExcludeSQL 历史数据保护：已移除的兑换码采购功能留下的订单（source=owl_codes，别名 o）
// 交付物是兑换码本身，购买人不因此获得应用授权；从历史订单重算授权时一律排除。
const legacyCodeOrderExcludeSQL = "COALESCE(o.source, '') <> 'owl_codes'"

// 累计授权的落库层。写入只有两种形状：
//   - 往流水表追加一行（ON CONFLICT DO NOTHING）
//   - 对某个 (user, product) 整表重算物化行
// 绝不存在 expires_at += N 这种增量写法。

// recomputeAppEntitlement 按流水重算并物化某个 (user, product) 的累计期限。
// 只计入生效的入账：没有随关单吊销（revoked_at），也没有被管理员撤销（suspended_at）。
//
// 重算是 fold 不是自增，所以并发/重复执行都收敛到同一个值；
// 取行锁只是避免两个事务互相覆盖出一个短暂的陈旧值。
func recomputeAppEntitlement(db *gorm.DB, userID, productID uint) error {
	if db == nil || userID == 0 || productID == 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []appGrantRow
		if err := tx.Model(&model.ProductAppEntitlementGrant{}).
			Select("id", "permanent", "seconds", "effective_at").
			Where("user_id = ? AND product_id = ? AND revoked_at IS NULL AND suspended_at IS NULL", userID, productID).
			Order("effective_at asc, id asc").
			Scan(&rows).Error; err != nil {
			return err
		}
		res := FoldAppEntitlement(rows)
		next := appEntitlementFromResult(userID, productID, res, time.Now())
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "user_id"}, {Name: "product_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"permanent", "starts_at", "expires_at",
				"total_seconds", "grant_count", "recomputed_at", "updated_at",
			}),
		}).Create(&next).Error
	})
}

// appendAppGrant 追加一笔入账。返回是否真的新增了一行。
//
// 幂等靠 uk_app_grant_ref 唯一索引，不靠调用点节制：
// BuyerBundle 每次打开订单详情都会走到这里，一天几百次也只会有一行。
// 冲突时绝不 DoUpdates —— 那正是期限无限膨胀的唯一入口。
func appendAppGrant(db *gorm.DB, g *model.ProductAppEntitlementGrant) (bool, error) {
	res := db.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "user_id"}, {Name: "product_id"}, {Name: "ref_type"}, {Name: "ref_id"},
		},
		DoNothing: true,
	}).Create(g)
	if res.Error != nil {
		if isUniqueViolation(res.Error) {
			return false, nil
		}
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// orderAppGrantTerm 计算一笔订单为某商品贡献的时长。
//
// 按数量乘：一单内该商品所有订单项的 seconds × qty 求和；任一项永久则整单永久。
func orderAppGrantTerm(db *gorm.DB, orderID, productID uint) (permanent bool, seconds int64, err error) {
	type itemRow struct {
		Permanent bool  `gorm:"column:plugin_license_permanent"`
		Seconds   int64 `gorm:"column:plugin_validity_seconds"`
		Qty       int   `gorm:"column:qty"`
	}
	var rows []itemRow
	err = db.Table("order_items oi").
		Select("oi.plugin_license_permanent, oi.plugin_validity_seconds, oi.qty").
		Joins("JOIN skus sk ON sk.id = oi.sku_id").
		Where("oi.order_id = ? AND sk.product_id = ?", orderID, productID).
		Scan(&rows).Error
	if err != nil {
		return false, 0, err
	}
	for _, r := range rows {
		if r.Permanent {
			return true, 0, nil
		}
		qty := r.Qty
		if qty < 1 {
			qty = 1
		}
		if r.Seconds > 0 {
			seconds += r.Seconds * int64(qty)
		}
	}
	return false, seconds, nil
}

// grantAppEntitlementForOrder 为「订单 × 应用程序商品」入一笔账（幂等）。
func grantAppEntitlementForOrder(db *gorm.DB, order *model.Order, productID uint) error {
	if db == nil || order == nil || order.ID == 0 || order.BuyerUserID == 0 || productID == 0 {
		return nil
	}
	permanent, seconds, err := orderAppGrantTerm(db, order.ID, productID)
	if err != nil {
		return err
	}
	effective := model.SpecLicenseStart(order.PaidAt, order.PlacedAt)
	row := model.ProductAppEntitlementGrant{
		UserID:      order.BuyerUserID,
		ProductID:   productID,
		RefType:     model.AppGrantRefOrder,
		RefID:       order.Code,
		OrderID:     order.ID,
		Permanent:   permanent,
		Seconds:     seconds,
		EffectiveAt: effective,
	}
	created, err := appendAppGrant(db, &row)
	if err != nil {
		return err
	}
	if created {
		return recomputeAppEntitlement(db, order.BuyerUserID, productID)
	}

	// 已存在：可能是订单重开（需解除吊销），也可能只是 BuyerBundle 的又一次惰性调用。
	// 只解除关单吊销（revoked_at）；管理员的撤销（suspended_at）只能在后台「恢复」。
	res := db.Model(&model.ProductAppEntitlementGrant{}).
		Where("user_id = ? AND product_id = ? AND ref_type = ? AND ref_id = ? AND revoked_at IS NOT NULL",
			order.BuyerUserID, productID, model.AppGrantRefOrder, order.Code).
		Update("revoked_at", nil)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		// 注意：恢复的是原始 EffectiveAt，不是 now —— 误关再开不白送也不克扣时间。
		return recomputeAppEntitlement(db, order.BuyerUserID, productID)
	}

	// 时长漂移检测：礼物批量单会 DELETE 再重建 order_items（batch_order.go），
	// 改批次时长后重新发放会走到这里。刻意不自动改写已入账的值——
	// 「冲突即更新」正是期限无限膨胀的入口。记一条告警，由管理员补偿入账处理。
	var cur model.ProductAppEntitlementGrant
	if err := db.Where("user_id = ? AND product_id = ? AND ref_type = ? AND ref_id = ?",
		order.BuyerUserID, productID, model.AppGrantRefOrder, order.Code).First(&cur).Error; err == nil {
		if cur.Permanent != permanent || cur.Seconds != seconds {
			logger.L.Warn("app entitlement grant term drift (frozen at first value)",
				"order", order.Code, "product_id", productID,
				"stored_seconds", cur.Seconds, "recomputed_seconds", seconds,
				"stored_permanent", cur.Permanent, "recomputed_permanent", permanent)
		}
	}
	// 物化行可能缺失（历史数据/手工建单），补一次重算兜底。
	return ensureAppEntitlementRow(db, order.BuyerUserID, productID)
}

// grantAppEntitlementPermanent 入一笔永久账（全员发放 / 无订单项的历史订单）。
func grantAppEntitlementPermanent(db *gorm.DB, userID, productID uint, refType, refID string, effective time.Time, orderID uint) error {
	row := model.ProductAppEntitlementGrant{
		UserID:      userID,
		ProductID:   productID,
		RefType:     refType,
		RefID:       refID,
		OrderID:     orderID,
		Permanent:   true,
		EffectiveAt: effective,
	}
	created, err := appendAppGrant(db, &row)
	if err != nil {
		return err
	}
	if created {
		return recomputeAppEntitlement(db, userID, productID)
	}
	return ensureAppEntitlementRow(db, userID, productID)
}

// GrantAppEntitlementManually 管理员补偿入账。
// 这是「流水不自动改写」与「关单精确扣回」能成立的配套出口：
// 出了问题由人显式补时长，而不是让系统去猜。
func GrantAppEntitlementManually(db *gorm.DB, userID, productID uint, permanent bool, seconds int64, note string, operatorID uint) error {
	if userID == 0 || productID == 0 {
		return errors.New("用户与商品不能为空")
	}
	if !permanent && seconds <= 0 {
		return errors.New("补偿时长必须为正数；要收回时长请吊销对应入账")
	}
	row := model.ProductAppEntitlementGrant{
		UserID:      userID,
		ProductID:   productID,
		RefType:     model.AppGrantRefManual,
		RefID:       fmt.Sprintf("%d-%d", operatorID, time.Now().UnixNano()),
		Permanent:   permanent,
		Seconds:     seconds,
		EffectiveAt: time.Now(),
		Note:        note,
		OperatorID:  operatorID,
	}
	if _, err := appendAppGrant(db, &row); err != nil {
		return err
	}
	return recomputeAppEntitlement(db, userID, productID)
}

// revokeAppGrantsForOrder 关单时吊销该订单的全部入账并重算。
// 与 revokeAppLicensesForOrder 成对调用。
func revokeAppGrantsForOrder(db *gorm.DB, orderID uint) error {
	if db == nil || orderID == 0 {
		return nil
	}
	type pair struct {
		UserID    uint
		ProductID uint
	}
	var pairs []pair
	if err := db.Model(&model.ProductAppEntitlementGrant{}).
		Select("DISTINCT user_id, product_id").
		Where("order_id = ? AND revoked_at IS NULL", orderID).
		Scan(&pairs).Error; err != nil {
		return err
	}
	if len(pairs) == 0 {
		return nil
	}
	now := time.Now()
	if err := db.Model(&model.ProductAppEntitlementGrant{}).
		Where("order_id = ? AND revoked_at IS NULL", orderID).
		Update("revoked_at", &now).Error; err != nil {
		return err
	}
	for _, p := range pairs {
		if err := recomputeAppEntitlement(db, p.UserID, p.ProductID); err != nil {
			return err
		}
	}
	return nil
}

// ensureAppEntitlementRow 物化行缺失时就地补算一次。
func ensureAppEntitlementRow(db *gorm.DB, userID, productID uint) error {
	var n int64
	if err := db.Model(&model.ProductAppEntitlement{}).
		Where("user_id = ? AND product_id = ?", userID, productID).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return recomputeAppEntitlement(db, userID, productID)
}

// MaterializeAppEntitlementFromHistory 从历史订单重放出累计期限。
//
// 这是整套设计能兼容「后台直接写库 / 迁移漏网 / 测试手搓订单」的关键：
// 物化行只是缓存，历史订单才是真相。枚举口径与 listAppLicenseSnaps 的三个
// UNION 分支保持一致，任何一支漏掉都会让老用户的权益凭空消失。
func MaterializeAppEntitlementFromHistory(db *gorm.DB, userID, productID uint) error {
	if db == nil || userID == 0 || productID == 0 {
		return nil
	}
	paid := appPaidStatuses()

	// 分支一：有订单项的正常订单。
	type ordRow struct {
		ID       uint
		Code     string
		PaidAt   *time.Time
		PlacedAt time.Time
	}
	var orders []ordRow
	if err := db.Raw(`
SELECT DISTINCT o.id, o.code, o.paid_at, o.placed_at
FROM orders o
JOIN order_items oi ON oi.order_id = o.id
JOIN skus sk ON sk.id = oi.sku_id
WHERE o.buyer_user_id = ? AND sk.product_id = ?
  AND `+legacyCodeOrderExcludeSQL+`
  AND o.status <> ? AND (o.paid_at IS NOT NULL OR o.status IN ?)`,
		userID, productID, model.OrderStatusClosed, paid).Scan(&orders).Error; err != nil {
		return err
	}
	for _, o := range orders {
		permanent, seconds, err := orderAppGrantTerm(db, o.ID, productID)
		if err != nil {
			return err
		}
		row := model.ProductAppEntitlementGrant{
			UserID: userID, ProductID: productID,
			RefType: model.AppGrantRefOrder, RefID: o.Code, OrderID: o.ID,
			Permanent: permanent, Seconds: seconds,
			EffectiveAt: model.SpecLicenseStart(o.PaidAt, o.PlacedAt),
		}
		if _, err := appendAppGrant(db, &row); err != nil {
			return err
		}
	}

	// 分支二：没有订单项的历史订单，按永久处理（与 listAppLicenseSnaps 一致）。
	var legacy []ordRow
	if err := db.Raw(`
SELECT o.id, o.code, o.paid_at, o.placed_at
FROM orders o
WHERE o.buyer_user_id = ? AND o.product_id = ?
  AND `+legacyCodeOrderExcludeSQL+`
  AND o.status <> ? AND (o.paid_at IS NOT NULL OR o.status IN ?)
  AND NOT EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = o.id)`,
		userID, productID, model.OrderStatusClosed, paid).Scan(&legacy).Error; err != nil {
		return err
	}
	for _, o := range legacy {
		if err := grantAppEntitlementPermanent(db, userID, productID,
			model.AppGrantRefLegacy, o.Code, model.SpecLicenseStart(o.PaidAt, o.PlacedAt), o.ID); err != nil {
			return err
		}
	}

	// 分支三：order_id=0 的全员发放，永久。
	var autoAt []time.Time
	if err := db.Model(&model.ProductAppLicense{}).
		Select("created_at").
		Where("user_id = ? AND product_id = ? AND order_id = 0 AND revoked_at IS NULL", userID, productID).
		Scan(&autoAt).Error; err != nil {
		return err
	}
	for _, at := range autoAt {
		if err := grantAppEntitlementPermanent(db, userID, productID,
			model.AppGrantRefGrantAll, "", at, 0); err != nil {
			return err
		}
	}

	return recomputeAppEntitlement(db, userID, productID)
}

// loadAppEntitlement 读累计期限；没有物化行就地从历史订单重放一次。
func (s *AppService) loadAppEntitlement(ctx context.Context, userID, productID uint) (*model.ProductAppEntitlement, error) {
	db := s.db.WithContext(ctx)
	var row model.ProductAppEntitlement
	err := db.Where("user_id = ? AND product_id = ?", userID, productID).First(&row).Error
	if err == nil {
		return &row, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if err := MaterializeAppEntitlementFromHistory(db, userID, productID); err != nil {
		return nil, err
	}
	if err := db.Where("user_id = ? AND product_id = ?", userID, productID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}
