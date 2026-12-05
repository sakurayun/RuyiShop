package service

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// 后台「概览」：店铺成员看自己店铺的数据，超管看全局（也可以切到某个店铺）。
// 只做计数与排行，不涉及金额（订单跨币种，加总没有意义）。

var ErrDashboardForbidden = errors.New("没有查看该数据的权限")

type DashboardService struct{ db *gorm.DB }

func NewDashboard(db *gorm.DB) *DashboardService { return &DashboardService{db: db} }

// dashboardZone 统计按北京时间切日。
var dashboardZone = time.FixedZone("CST", 8*3600)

type DashboardPlatform struct {
	Users             int64 `json:"users"`
	UsersNew          int64 `json:"users_new"`
	Merchants         int64 `json:"merchants"`
	MerchantsEnabled  int64 `json:"merchants_enabled"`
	Accounts          int64 `json:"accounts"`
	AccountsConnected int64 `json:"accounts_connected"`
}

type DashboardProducts struct {
	Total         int64 `json:"total"`
	Listed        int64 `json:"listed"`
	Draft         int64 `json:"draft"`
	PendingReview int64 `json:"pending_review"`
	Delisted      int64 `json:"delisted"`
}

type DashboardOrders struct {
	Paid      int64            `json:"paid"`
	PaidToday int64            `json:"paid_today"`
	Period    int64            `json:"period"`
	Pending   int64            `json:"pending"`
	ByStatus  map[string]int64 `json:"by_status"`
}

type DashboardRedemptions struct {
	Total     int64 `json:"total"`
	Today     int64 `json:"today"`
	Period    int64 `json:"period"`
	PeriodQty int64 `json:"period_qty"`
	Revoked   int64 `json:"revoked"`
	Buyers    int64 `json:"buyers"`
	Shop      int64 `json:"shop"`
	Workshop  int64 `json:"workshop"`
}

type DashboardAttempts struct {
	Today        int64 `json:"today"`
	TodaySuccess int64 `json:"today_success"`
	TodayFailed  int64 `json:"today_failed"`
	Blocked      int64 `json:"blocked"`
}

type DashboardDay struct {
	Date        string `json:"date"`
	Redemptions int64  `json:"redemptions"`
	Orders      int64  `json:"orders"`
}

type DashboardRankProduct struct {
	ProductID    uint   `json:"product_id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	CoverURL     string `json:"cover_url"`
	MerchantName string `json:"merchant_name"`
	Redemptions  int64  `json:"redemptions"`
	Qty          int64  `json:"qty"`
}

type DashboardRankMerchant struct {
	MerchantID  uint   `json:"merchant_id"`
	Name        string `json:"name"`
	Redemptions int64  `json:"redemptions"`
	Orders      int64  `json:"orders"`
}

type DashboardRankShop struct {
	AccountID    uint   `json:"account_id"`
	Label        string `json:"label"`
	MerchantName string `json:"merchant_name"`
	Redemptions  int64  `json:"redemptions"`
	Qty          int64  `json:"qty"`
}

type DashboardRecent struct {
	ID              uint      `json:"id"`
	ExternalOrderID string    `json:"external_order_id"`
	CreatedAt       time.Time `json:"created_at"`
	ProductName     string    `json:"product_name"`
	MerchantName    string    `json:"merchant_name"`
	Buyer           string    `json:"buyer"`
	BiliName        string    `json:"bili_name"`
	Source          string    `json:"source"`
	Qty             int       `json:"qty"`
	Revoked         bool      `json:"revoked"`
}

type DashboardView struct {
	Scope        string               `json:"scope"` // global / merchant
	MerchantID   uint                 `json:"merchant_id,omitempty"`
	MerchantName string               `json:"merchant_name,omitempty"`
	Days         int                  `json:"days"` // 排行与「本期」的统计天数；0 = 全部
	GeneratedAt  time.Time            `json:"generated_at"`
	Platform     *DashboardPlatform   `json:"platform,omitempty"`
	Products     DashboardProducts    `json:"products"`
	Orders       DashboardOrders      `json:"orders"`
	Redemptions  DashboardRedemptions `json:"redemptions"`
	Attempts     DashboardAttempts       `json:"attempts"`
	Trend        []DashboardDay          `json:"trend"`
	TopProducts  []DashboardRankProduct  `json:"top_products"`
	TopMerchants []DashboardRankMerchant `json:"top_merchants,omitempty"`
	TopShops     []DashboardRankShop     `json:"top_shops"`
	Recent       []DashboardRecent       `json:"recent"`
}

// dashScope 拼按店铺过滤的条件：merchantID 为 0 时不过滤。
type dashScope struct {
	merchantID uint
}

func (sc dashScope) where(q *gorm.DB, col string) *gorm.DB {
	if sc.merchantID > 0 {
		return q.Where(col+" = ?", sc.merchantID)
	}
	return q
}

// Dashboard 概览数据。merchantID > 0 看该店铺（调用方需已校验成员身份），0 看全局（仅超管）。
func (s *DashboardService) Dashboard(userID, merchantID uint, days int) (*DashboardView, error) {
	if merchantID > 0 {
		ok, err := CanAccessMerchant(s.db, userID, merchantID, MerchantActionRead)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrDashboardForbidden
		}
	} else {
		super, err := IsSuperAdmin(s.db, userID)
		if err != nil {
			return nil, err
		}
		if !super {
			return nil, ErrDashboardForbidden
		}
	}
	switch days {
	case 0, 7, 30, 90:
	default:
		days = 30
	}
	sc := dashScope{merchantID: merchantID}
	now := time.Now().In(dashboardZone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, dashboardZone)
	since := time.Date(2000, 1, 1, 0, 0, 0, 0, dashboardZone)
	if days > 0 {
		since = today.AddDate(0, 0, -(days - 1))
	}
	out := &DashboardView{Scope: "global", Days: days, GeneratedAt: time.Now(), Trend: []DashboardDay{},
		TopProducts: []DashboardRankProduct{}, TopShops: []DashboardRankShop{}, Recent: []DashboardRecent{}}
	if merchantID > 0 {
		out.Scope, out.MerchantID = "merchant", merchantID
		s.db.Table("merchants").Where("id = ?", merchantID).Pluck("name", &out.MerchantName)
	} else {
		out.TopMerchants = []DashboardRankMerchant{}
		out.Platform = &DashboardPlatform{}
		if err := s.platform(out.Platform, since); err != nil {
			return nil, err
		}
	}
	steps := []func() error{
		func() error { return s.products(sc, &out.Products) },
		func() error { return s.orders(sc, today, since, &out.Orders) },
		func() error { return s.redemptions(sc, today, since, &out.Redemptions) },
		func() error { return s.attempts(sc, today, &out.Attempts) },
		func() error { return s.trend(sc, today, days, &out.Trend) },
		func() error { return s.topProducts(sc, since, &out.TopProducts) },
		func() error { return s.topShops(sc, since, &out.TopShops) },
		func() error { return s.recent(sc, &out.Recent) },
	}
	if merchantID == 0 {
		steps = append(steps, func() error { return s.topMerchants(sc, since, &out.TopMerchants) })
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *DashboardService) platform(p *DashboardPlatform, since time.Time) error {
	return s.db.Raw(`SELECT
  (SELECT COUNT(*) FROM users) AS users,
  (SELECT COUNT(*) FROM users WHERE created_at >= ?) AS users_new,
  (SELECT COUNT(*) FROM merchants) AS merchants,
  (SELECT COUNT(*) FROM merchants WHERE is_enabled) AS merchants_enabled,
  (SELECT COUNT(*) FROM bili_workshop_accounts) AS accounts,
  (SELECT COUNT(*) FROM bili_workshop_accounts WHERE cookie <> '' AND shop_id <> '' AND is_enabled) AS accounts_connected`, since).
		Scan(p).Error
}

func (s *DashboardService) products(sc dashScope, out *DashboardProducts) error {
	q := sc.where(s.db.Table("products p"), "p.merchant_id")
	return q.Select(`COUNT(*) AS total,
  COUNT(*) FILTER (WHERE p.status = 'listed') AS listed,
  COUNT(*) FILTER (WHERE p.status = 'draft') AS draft,
  COUNT(*) FILTER (WHERE p.status = 'pending_review') AS pending_review,
  COUNT(*) FILTER (WHERE p.status = 'delisted') AS delisted`).Scan(out).Error
}

func (s *DashboardService) orders(sc dashScope, today, since time.Time, out *DashboardOrders) error {
	q := sc.where(s.db.Table("orders o"), "o.merchant_id")
	// 计数先扫进不带 map 的结构：GORM 解析 Scan 目标时不支持 map 字段。
	var counts struct{ Paid, PaidToday, Period, Pending int64 }
	if err := q.Session(&gorm.Session{}).Select(`COUNT(*) FILTER (WHERE `+paidOrderSQL+`) AS paid,
  COUNT(*) FILTER (WHERE `+paidOrderSQL+` AND o.placed_at >= ?) AS paid_today,
  COUNT(*) FILTER (WHERE `+paidOrderSQL+` AND o.placed_at >= ?) AS period,
  COUNT(*) FILTER (WHERE o.status IN ('pending_ops','quoted','pending_pay','pending_form','in_progress','pending_accept')) AS pending`,
		today, since).Scan(&counts).Error; err != nil {
		return err
	}
	out.Paid, out.PaidToday, out.Period, out.Pending = counts.Paid, counts.PaidToday, counts.Period, counts.Pending
	var rows []struct {
		Status string
		N      int64
	}
	if err := q.Session(&gorm.Session{}).Select("o.status AS status, COUNT(*) AS n").Group("o.status").Scan(&rows).Error; err != nil {
		return err
	}
	out.ByStatus = map[string]int64{}
	for _, r := range rows {
		out.ByStatus[r.Status] = r.N
	}
	return nil
}

func (s *DashboardService) redemptions(sc dashScope, today, since time.Time, out *DashboardRedemptions) error {
	q := sc.where(s.db.Table("bili_workshop_redemptions r"), "r.merchant_id")
	return q.Select(`COUNT(*) FILTER (WHERE r.revoked_at IS NULL) AS total,
  COUNT(*) FILTER (WHERE r.revoked_at IS NULL AND r.created_at >= ?) AS today,
  COUNT(*) FILTER (WHERE r.revoked_at IS NULL AND r.created_at >= ?) AS period,
  COALESCE(SUM(r.qty) FILTER (WHERE r.revoked_at IS NULL AND r.created_at >= ?), 0) AS period_qty,
  COUNT(*) FILTER (WHERE r.revoked_at IS NOT NULL) AS revoked,
  COUNT(DISTINCT r.buyer_user_id) FILTER (WHERE r.revoked_at IS NULL) AS buyers,
  COUNT(*) FILTER (WHERE r.revoked_at IS NULL AND r.source = 'shop' AND r.created_at >= ?) AS shop,
  COUNT(*) FILTER (WHERE r.revoked_at IS NULL AND r.source <> 'shop' AND r.created_at >= ?) AS workshop`,
		today, since, since, since, since).Scan(out).Error
}

func (s *DashboardService) attempts(sc dashScope, today time.Time, out *DashboardAttempts) error {
	q := s.db.Table("workshop_redeem_attempts t").Where("t.entry <> 'admin' AND t.created_at >= ?", today)
	if sc.merchantID > 0 {
		q = q.Where("t.product_id IN (SELECT id FROM products WHERE merchant_id = ?)", sc.merchantID)
	}
	if err := q.Select(`COUNT(*) AS today,
  COUNT(*) FILTER (WHERE t.result = 'success') AS today_success,
  COUNT(*) FILTER (WHERE t.result IN ('failed','error','blocked')) AS today_failed`).Scan(out).Error; err != nil {
		return err
	}
	if sc.merchantID == 0 {
		return s.db.Table("workshop_redeem_guards").Where("blocked").Count(&out.Blocked).Error
	}
	return nil
}

// trend 按天的兑换数、已支付订单数。全部时间的统计只画最近 90 天。
func (s *DashboardService) trend(sc dashScope, today time.Time, days int, out *[]DashboardDay) error {
	n := days
	if n <= 0 || n > 90 {
		n = 90
	}
	start := today.AddDate(0, 0, -(n - 1))
	type dayCount struct {
		Day string
		N   int64
	}
	collect := func(q *gorm.DB, col string) (map[string]int64, error) {
		var rows []dayCount
		err := q.Where(col+" >= ?", start).
			Select("to_char(" + col + " AT TIME ZONE 'Asia/Shanghai', 'YYYY-MM-DD') AS day, COUNT(*) AS n").
			Group("day").Scan(&rows).Error
		m := map[string]int64{}
		for _, r := range rows {
			m[r.Day] = r.N
		}
		return m, err
	}
	red, err := collect(sc.where(s.db.Table("bili_workshop_redemptions r"), "r.merchant_id").Where("r.revoked_at IS NULL"), "r.created_at")
	if err != nil {
		return err
	}
	ord, err := collect(sc.where(s.db.Table("orders o"), "o.merchant_id").Where(paidOrderSQL), "o.placed_at")
	if err != nil {
		return err
	}
	days2 := make([]DashboardDay, 0, n)
	for i := 0; i < n; i++ {
		d := start.AddDate(0, 0, i).Format("2006-01-02")
		days2 = append(days2, DashboardDay{Date: d, Redemptions: red[d], Orders: ord[d]})
	}
	*out = days2
	return nil
}

func (s *DashboardService) topProducts(sc dashScope, since time.Time, out *[]DashboardRankProduct) error {
	q := sc.where(s.db.Table("bili_workshop_redemptions r"), "r.merchant_id").
		Joins("JOIN products p ON p.id = r.product_id").
		Joins("LEFT JOIN merchants m ON m.id = p.merchant_id").
		Where("r.revoked_at IS NULL AND r.created_at >= ?", since)
	return q.Select(`r.product_id, p.code, p.name, p.cover_url, COALESCE(m.name, '') AS merchant_name,
  COUNT(*) AS redemptions, COALESCE(SUM(r.qty), 0) AS qty`).
		Group("r.product_id, p.code, p.name, p.cover_url, m.name").
		Order("redemptions DESC, qty DESC, r.product_id").Limit(10).Scan(out).Error
}

func (s *DashboardService) topShops(sc dashScope, since time.Time, out *[]DashboardRankShop) error {
	q := sc.where(s.db.Table("bili_workshop_redemptions r"), "r.merchant_id").
		Joins("LEFT JOIN bili_workshop_accounts a ON a.id = r.account_id").
		Joins("LEFT JOIN merchants m ON m.id = a.merchant_id").
		Where("r.revoked_at IS NULL AND r.created_at >= ?", since)
	return q.Select(`r.account_id, COALESCE(NULLIF(a.label, ''), NULLIF(a.shop_name, ''), MAX(r.shop_id)) AS label,
  COALESCE(m.name, '') AS merchant_name, COUNT(*) AS redemptions, COALESCE(SUM(r.qty), 0) AS qty`).
		Group("r.account_id, a.label, a.shop_name, m.name").
		Order("redemptions DESC, r.account_id").Limit(10).Scan(out).Error
}

func (s *DashboardService) topMerchants(sc dashScope, since time.Time, out *[]DashboardRankMerchant) error {
	var rows []DashboardRankMerchant
	err := s.db.Raw(`SELECT m.id AS merchant_id, m.name,
  (SELECT COUNT(*) FROM bili_workshop_redemptions r WHERE r.merchant_id = m.id AND r.revoked_at IS NULL AND r.created_at >= ?) AS redemptions,
  (SELECT COUNT(*) FROM orders o WHERE o.merchant_id = m.id AND `+paidOrderSQL+` AND o.placed_at >= ?) AS orders
FROM merchants m`, since, since).Scan(&rows).Error
	if err != nil {
		return err
	}
	ranked := make([]DashboardRankMerchant, 0, len(rows))
	for _, r := range rows {
		if r.Redemptions+r.Orders > 0 {
			ranked = append(ranked, r)
		}
	}
	// 兑换数优先，其次订单数。
	for i := 1; i < len(ranked); i++ {
		for j := i; j > 0; j-- {
			a, b := ranked[j-1], ranked[j]
			if a.Redemptions > b.Redemptions || (a.Redemptions == b.Redemptions && a.Orders >= b.Orders) {
				break
			}
			ranked[j-1], ranked[j] = b, a
		}
	}
	if len(ranked) > 10 {
		ranked = ranked[:10]
	}
	*out = ranked
	return nil
}

func (s *DashboardService) recent(sc dashScope, out *[]DashboardRecent) error {
	q := sc.where(s.db.Table("bili_workshop_redemptions r"), "r.merchant_id").
		Joins("LEFT JOIN products p ON p.id = r.product_id").
		Joins("LEFT JOIN users u ON u.id = r.buyer_user_id").
		Joins("LEFT JOIN merchants m ON m.id = r.merchant_id")
	return q.Select(`r.id, r.external_order_id, r.created_at, COALESCE(p.name, '') AS product_name, COALESCE(m.name, '') AS merchant_name,
  COALESCE(NULLIF(u.nickname, ''), u.username, '') AS buyer, r.buyer_name AS bili_name, r.source, r.qty,
  r.revoked_at IS NOT NULL AS revoked`).
		Order("r.created_at DESC, r.id DESC").Limit(10).Scan(out).Error
}
