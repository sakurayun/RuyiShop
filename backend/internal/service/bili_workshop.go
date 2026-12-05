package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// workshopRedeemBudget 逐店查单的总时间预算。单店超时 20s，绑很多店时串行会很久。
const workshopRedeemBudget = 60 * time.Second

type BiliWorkshopService struct {
	db     *gorm.DB
	client *workshopClient
	orders *OrderService
	files  *FileService
	// inflight 正在兑换的用户（同一用户同时只允许一次，防止并发绕过连续失败计数）。
	inflight sync.Map
}

func NewBiliWorkshop(db *gorm.DB, orders *OrderService, files *FileService) *BiliWorkshopService {
	return &BiliWorkshopService{db: db, client: newWorkshopClient(), orders: orders, files: files}
}

func (s *BiliWorkshopService) RequireOwner(userID, merchantID uint) error {
	var n int64
	if err := s.db.Model(&model.MerchantMember{}).Where("merchant_id = ? AND user_id = ? AND role = ?", merchantID, userID, model.MerchantRoleOwner).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return errors.New("只有本店 owner 可以配置B站工坊")
	}
	return nil
}

// CanReadMerchant 只读数据（如兑换记录）放宽到店铺成员，配置仍走 RequireOwner。
func (s *BiliWorkshopService) CanReadMerchant(userID, merchantID uint) (bool, error) {
	return CanAccessMerchant(s.db, userID, merchantID, MerchantActionRead)
}

// workshopAccountUpsert 登录/保存 Cookie 的写入：冲突键必须与唯一索引
// uk_workshop_account_shop (merchant_id, shop_id) 一致。同店重登只刷新凭据、保留账号 id
// （绑定按 account_id 挂靠），登录新店则新增一行。
var workshopAccountUpsert = clause.OnConflict{
	Columns:   []clause.Column{{Name: "merchant_id"}, {Name: "shop_id"}},
	DoUpdates: clause.AssignmentColumns([]string{"bili_uid", "shop_name", "cookie", "shop_merchant_id", "mall_shop_id", "updated_at"}),
}

// shopSessionFor 账号的小店会话：小店接口回「登录状态异常」时自动重新选店，新 Cookie 存回账号
// （只在库里仍是旧 Cookie 时覆盖，避免盖掉期间重新登录得到的凭据），并同步到传入的 a。
func (s *BiliWorkshopService) shopSessionFor(a *model.BiliWorkshopAccount) *shopSession {
	merchantID := a.ShopMerchantID
	return &shopSession{
		Cookie:     a.Cookie,
		MerchantID: merchantID,
		ShopIDHint: a.ShopID,
		OnRefresh: func(cookie, merchant string) {
			old := a.Cookie
			a.Cookie, a.ShopMerchantID = cookie, merchant
			if a.ID == 0 || s.db == nil {
				return
			}
			s.db.Model(&model.BiliWorkshopAccount{}).Where("id = ? AND cookie = ?", a.ID, old).
				Updates(map[string]any{"cookie": cookie, "shop_merchant_id": merchant})
		},
	}
}

// matchExistingAccount 登录 / 保存 Cookie 时认出是不是已登记的同一家店：小店 merchantId 与工坊 shopId
// 不是同一个编号，按任一编号命中都算同一家，沿用它的 shop_id，upsert 就会更新这一行而不是新建
// （绑定挂在 account_id 上，新建账号会让已有绑定继续指向失效的旧凭据）。
func (s *BiliWorkshopService) matchExistingAccount(tx *gorm.DB, merchantID uint, ids ...string) (*model.BiliWorkshopAccount, error) {
	keys := []string{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			keys = append(keys, id)
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	var a model.BiliWorkshopAccount
	err := tx.Where("merchant_id = ? AND (shop_id IN ? OR shop_merchant_id IN ? OR mall_shop_id IN ?)", merchantID, keys, keys, keys).
		Order("id asc").First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &a, err
}

// adoptExisting 把新登录的账号行对齐到已登记的同一家店：沿用 shop_id，缺的编号从旧行补上。
func adoptExisting(account *model.BiliWorkshopAccount, existing *model.BiliWorkshopAccount) {
	if existing == nil {
		return
	}
	account.ShopID = existing.ShopID
	if account.ShopMerchantID == "" {
		account.ShopMerchantID = existing.ShopMerchantID
	}
	if account.MallShopID == "" {
		account.MallShopID = existing.MallShopID
	}
	if account.ShopName == "" {
		account.ShopName = existing.ShopName
	}
}

// workshopQRUpsert 取码：每个操作者在每个商家下只有一个待确认二维码，
// 冲突键与 uk_workshop_qr_user (merchant_id, user_id) 一致；重新取码时清掉旧 Cookie。
var workshopQRUpsert = clause.OnConflict{
	Columns:   []clause.Column{{Name: "merchant_id"}, {Name: "user_id"}},
	DoUpdates: clause.AssignmentColumns([]string{"key", "cookie", "expires_at", "updated_at"}),
}

func (s *BiliWorkshopService) Account(merchantID uint) (*model.BiliWorkshopAccount, error) {
	var row model.BiliWorkshopAccount
	// 一个商家可挂多个店铺：优先已登录的，其次最近登录的。
	err := s.db.Where("merchant_id = ?", merchantID).
		Order("(cookie <> '') DESC").Order("updated_at DESC").Order("id DESC").
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &model.BiliWorkshopAccount{MerchantID: merchantID}, nil
	}
	return &row, err
}

// AccountByID 按主键取账号。跨商家绑定后，兑换要靠 account_id 定位店铺。
func (s *BiliWorkshopService) AccountByID(id uint) (*model.BiliWorkshopAccount, error) {
	var row model.BiliWorkshopAccount
	err := s.db.First(&row, id).Error
	return &row, err
}

// accountsForProduct 取该商品全部绑定所指向的、可用的B站店铺账号。
//
// 这是「多个商家代售同一商品」的查询入口：账号可能归属不同商家，
// 这里刻意不按 product.MerchantID 过滤。按 id 稳定排序，保证逐店查单顺序可预期。
func (s *BiliWorkshopService) accountsForProduct(productID uint) ([]model.BiliWorkshopAccount, error) {
	rows := []model.BiliWorkshopAccount{}
	err := s.db.Table("bili_workshop_accounts a").
		Joins("JOIN bili_workshop_bindings b ON b.account_id = a.id").
		Where("b.product_id = ? AND a.is_enabled = ? AND a.cookie <> '' AND a.shop_id <> ''", productID, true).
		Distinct().Select("a.*").Order("a.id asc").Find(&rows).Error
	return rows, err
}

// offlineAccountsForProduct 绑定了该商品、启用着，但B站登录已失效（没有 Cookie / 店铺）的店铺：查不了单。
// 兑换时把它们算作「没查成」——订单可能正好在那家店里，不能当成用户输错了订单号。
func (s *BiliWorkshopService) offlineAccountsForProduct(productID uint) ([]model.BiliWorkshopAccount, error) {
	rows := []model.BiliWorkshopAccount{}
	err := s.db.Table("bili_workshop_accounts a").
		Joins("JOIN bili_workshop_bindings b ON b.account_id = a.id").
		Where("b.product_id = ? AND a.is_enabled = ? AND (a.cookie = '' OR a.shop_id = '')", productID, true).
		Distinct().Select("a.*").Order("a.id asc").Find(&rows).Error
	return rows, err
}

// workshopRedeemHit 逐店查单命中的结果。
type workshopRedeemHit struct {
	Account model.BiliWorkshopAccount
	Order   *workshopRedeemOrder
	// index 命中账号在候选列表里的位置，用于并发下选出确定性的赢家。
	index int
}

// redeemAcrossShops 在该商品绑定的所有店铺里并发查这张订单，首个命中即停。
//
// 为什么并发：redeemOrder 内部本身带「工坊接口失败回退小店接口」，所以每家店最坏
// 要打 2 次、每次超时 20s。串行绑 5 家就是 200s，用户等不了。并发后总耗时回到单店量级。
//
// 错误优先级（并发下尤其重要，不能被先返回的结果盖掉）：
//   - workshopIneligibleError（订单找到了但不满足兑换条件，如未收货/退款中）
//     优先级最高：订单已经定位到了，报这个远比报「找不到」有用。哪怕它比某个
//     miss 晚返回，也要覆盖掉 miss。
//   - 命中优先于一切错误。
//   - 全是 miss 时汇总各店原因。
func (s *BiliWorkshopService) redeemAcrossShops(ctx context.Context, accounts, offline []model.BiliWorkshopAccount, orderID, preferred string) (*workshopRedeemHit, error) {
	if len(accounts) == 0 {
		detail := "该商品尚未绑定任何可用的B站店铺"
		if len(offline) > 0 {
			detail = "该商品绑定的B站店铺都没有登录：" + workshopAccountLabels(offline)
		}
		return nil, noCount(privateErr("这个商品暂时不能用B站订单兑换，请稍后再试", detail))
	}
	return s.scanShops(ctx, accounts, offline, orderID, func(model.BiliWorkshopAccount) string { return preferred })
}

// scanShops 是 redeemAcrossShops 的实现：preferredOf 给出每家店先查哪套订单接口（全局兑换里各店不同）。
// offline 是B站登录失效、查不了单的店铺，只算作「没查成」。
// 失败时，只要有一家店明确答复「查无此单」，错误就计入用户的连续失败次数；
// 全是接口故障 / 超时 / 店铺未登录则标记为不计入（见 noCount）——店铺或B站出问题不能把用户锁掉。
func (s *BiliWorkshopService) scanShops(ctx context.Context, accounts, offline []model.BiliWorkshopAccount, orderID string, preferredOf func(model.BiliWorkshopAccount) string) (*workshopRedeemHit, error) {
	if err := ctx.Err(); err != nil {
		return nil, noCount(errors.New("查询B站订单超时，请稍后重试"))
	}

	type shopResult struct {
		idx     int
		account model.BiliWorkshopAccount
		order   *workshopRedeemOrder
		err     error
	}
	// 命中后取消其余在途请求，避免给B站留一串无意义的查询。
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan shopResult, len(accounts))
	for i := range accounts {
		go func(idx int, acct model.BiliWorkshopAccount) {
			// 小店会话失效时会重新选店，acct.Cookie 随之更新——claim 拿它和库里的凭据比对。
			order, err := s.client.redeemOrderS(runCtx, s.shopSessionFor(&acct), orderID, preferredOf(acct))
			results <- shopResult{idx: idx, account: acct, order: order, err: err}
		}(i, accounts[i])
	}

	var hit *workshopRedeemHit
	var ineligibleErr error
	notFound := 0
	misses := make([]string, len(accounts))
	for range accounts {
		r := <-results
		switch {
		case r.err == nil:
			// 并发下可能有多家命中（同一订单号理论上只属于一家，但防御性处理）：
			// 取索引最小的那家，让结果与账号顺序一致、可复现。
			if hit == nil || r.idx < hit.index {
				hit = &workshopRedeemHit{Account: r.account, Order: r.order, index: r.idx}
			}
			cancel()
		case errors.As(r.err, new(workshopIneligibleError)):
			if ineligibleErr == nil {
				ineligibleErr = r.err
			}
			cancel()
		default:
			if errors.Is(r.err, errWorkshopOrderNotFound) {
				notFound++
			}
			misses[r.idx] = workshopAccountLabel(r.account) + "：" + r.err.Error()
		}
	}
	if hit != nil {
		return hit, nil
	}
	if ineligibleErr != nil {
		return nil, ineligibleErr
	}
	reasons := make([]string, 0, len(misses)+len(offline))
	for _, m := range misses {
		if m != "" {
			reasons = append(reasons, m)
		}
	}
	for _, a := range offline {
		reasons = append(reasons, workshopAccountLabel(a)+"：B站登录已失效，没有查询")
	}
	total := len(accounts) + len(offline)
	// 各店的具体原因（店铺号、登录失效、接口故障）只进兑换记录和日志，用户只看到能自己处理的说法。
	detail := fmt.Sprintf("已绑定的 %d 个B站店铺中均未找到该订单。%s", total, strings.Join(reasons, "；"))
	if notFound == 0 {
		if logger.L != nil {
			logger.L.Warn("workshop redeem: no shop could be queried", "order", orderID, "detail", detail)
		}
		return nil, noCount(privateErr("暂时无法查询这笔B站订单，请稍后再试；一直不行请联系店主", detail))
	}
	user := "没有找到这笔B站订单，请核对订单号（需为已完成的B站工坊 / 小店订单）"
	if notFound < total {
		// 有的店没查成：订单可能正好在那家店里
		user += "；如果确认订单号无误，可能是店铺暂时无法查询，请稍后再试"
	}
	return nil, privateErr(user, detail)
}

// workshopAccountLabels 多家店铺的可读名（兑换记录里用）。
func workshopAccountLabels(accounts []model.BiliWorkshopAccount) string {
	labels := make([]string, len(accounts))
	for i, a := range accounts {
		labels[i] = workshopAccountLabel(a)
	}
	return strings.Join(labels, "、")
}

// workshopAccountLabel 报错时用的店铺可读名。
func workshopAccountLabel(a model.BiliWorkshopAccount) string {
	if l := strings.TrimSpace(a.Label); l != "" {
		return l
	}
	if n := strings.TrimSpace(a.ShopName); n != "" {
		return n
	}
	return "店铺 " + a.ShopID
}

func (s *BiliWorkshopService) CreateQR(ctx context.Context, userID, merchantID uint) (*WorkshopQRView, error) {
	view, err := s.client.createQR(ctx)
	if err != nil {
		return nil, err
	}
	row := model.BiliWorkshopQR{MerchantID: merchantID, UserID: userID, Key: view.Key, ExpiresAt: time.Unix(view.ExpiresAt, 0)}
	err = s.db.Clauses(workshopQRUpsert).Create(&row).Error
	return view, err
}

type WorkshopPollView struct {
	Status string         `json:"status"`
	Shops  []WorkshopShop `json:"shops"` // 小店商家门户里的店铺
	// MallShopID 工坊商品接口返回的工坊店铺。只开了工坊、没有小店的账号靠它登录（与 Cookie 登录同一判断）。
	MallShopID string   `json:"mall_shop_id,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

func (s *BiliWorkshopService) PollQR(ctx context.Context, userID, merchantID uint, key string) (*WorkshopPollView, error) {
	result := &WorkshopPollView{Shops: []WorkshopShop{}}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row model.BiliWorkshopQR
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("merchant_id = ? AND user_id = ? AND key = ?", merchantID, userID, key).First(&row).Error; err != nil {
			return errors.New("二维码已失效，请重新获取")
		}
		if time.Now().After(row.ExpiresAt) {
			result.Status = "expired"
			return nil
		}
		if row.Cookie == "" {
			poll, err := s.client.pollQR(ctx, key)
			if err != nil {
				return err
			}
			result.Status = poll.Status
			if poll.Status != "success" {
				return nil
			}
			row.Cookie = poll.Cookie
			if err := tx.Model(&row).Update("cookie", row.Cookie).Error; err != nil {
				return err
			}
		}
		result.Status = "success"
		return nil
	})
	if err != nil {
		return nil, err
	}
	if result.Status == "success" {
		var row model.BiliWorkshopQR
		if err := s.db.Where("merchant_id = ? AND user_id = ? AND key = ?", merchantID, userID, key).First(&row).Error; err != nil {
			return nil, err
		}
		result.Shops, result.MallShopID, result.Notes = s.loginChoices(ctx, row.Cookie)
	}
	return result, nil
}

// loginChoices 一份登录会话能绑定的店铺：小店商家门户里的店铺，加上工坊商品接口返回的工坊店铺。
// 扫码与 Cookie 登录共用：只开了工坊的账号没有小店商家，门户读不出来不算错，靠工坊店铺登录。
func (s *BiliWorkshopService) loginChoices(ctx context.Context, cookie string) ([]WorkshopShop, string, []string) {
	shops := []WorkshopShop{}
	notes := []string{}
	if identity, err := s.client.identity(ctx, cookie); err == nil {
		if identity.Shops != nil {
			shops = identity.Shops
		}
	} else {
		notes = append(notes, "读取B站小店商家账号失败："+err.Error())
	}
	mall, err := s.client.mallShopID(ctx, cookie)
	if err != nil {
		notes = append(notes, "读取工坊商品列表失败："+err.Error())
	}
	return shops, mall, notes
}

// SelectShop 扫码成功后绑定所选店铺：小店店铺或工坊店铺都可以，与 Cookie 登录走同一套保存逻辑。
func (s *BiliWorkshopService) SelectShop(ctx context.Context, userID, merchantID uint, key, shopID string) error {
	var qr model.BiliWorkshopQR
	if err := s.db.WithContext(ctx).Where("merchant_id = ? AND user_id = ? AND key = ?", merchantID, userID, key).First(&qr).Error; err != nil {
		return errors.New("请重新扫码登录")
	}
	if time.Now().After(qr.ExpiresAt) || qr.Cookie == "" {
		return errors.New("扫码会话已过期，请重新扫码")
	}
	return s.connectCookie(ctx, merchantID, qr.Cookie, shopID)
}

// sanitizeWorkshopCookie 清洗粘贴进来的 Cookie。
// 它会被原样写进请求头，带 \r\n 就是一个请求头注入口子，所以控制字符一律拒绝。
func sanitizeWorkshopCookie(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	for _, prefix := range []string{"Cookie:", "cookie:"} {
		v = strings.TrimSpace(strings.TrimPrefix(v, prefix))
	}
	if v == "" {
		return "", errors.New("请粘贴B站 Cookie")
	}
	if len(v) > 8192 {
		return "", errors.New("Cookie 过长，请只粘贴 Cookie 请求头的内容")
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("Cookie 含换行或控制字符，请直接复制浏览器里的 Cookie 请求头")
		}
	}
	if !strings.Contains(v, "SESSDATA=") {
		return "", errors.New("Cookie 里没有 SESSDATA，请复制完整的 Cookie")
	}
	return v, nil
}

// WorkshopCookieView Cookie 体检结果：先让店主看清这份 Cookie 能做什么、会不会换店，再决定保存。
type WorkshopCookieView struct {
	BiliUID       string         `json:"bili_uid"`
	Shops         []WorkshopShop `json:"shops"`           // 小店商家门户可选店铺
	MallShopID    string         `json:"mall_shop_id"`    // 工坊商品接口返回的店铺
	CurrentShopID string         `json:"current_shop_id"` // 本店当前已绑定的店铺
	OrderAPIOK    bool           `json:"order_api_ok"`
	ItemAPIOK     bool           `json:"item_api_ok"`
	Notes         []string       `json:"notes"`
}

// InspectCookie 只读体检，不落库。
func (s *BiliWorkshopService) InspectCookie(ctx context.Context, merchantID uint, raw string) (*WorkshopCookieView, error) {
	cookie, err := sanitizeWorkshopCookie(raw)
	if err != nil {
		return nil, err
	}
	account, err := s.Account(merchantID)
	if err != nil {
		return nil, err
	}
	out := &WorkshopCookieView{Shops: []WorkshopShop{}, Notes: []string{}, CurrentShopID: account.ShopID}
	if identity, err := s.client.identity(ctx, cookie); err == nil {
		out.BiliUID = string(identity.UID)
		if identity.Shops != nil {
			out.Shops = identity.Shops
		}
	} else {
		out.Notes = append(out.Notes, "读取B站小店商家账号失败："+err.Error())
	}
	if shopID, err := s.client.mallShopID(ctx, cookie); err == nil {
		out.MallShopID, out.ItemAPIOK = shopID, true
	} else {
		out.Notes = append(out.Notes, "读取工坊商品列表失败："+err.Error())
	}
	if err := s.client.probe(ctx, cookie); err == nil {
		out.OrderAPIOK = true
	} else {
		out.Notes = append(out.Notes, "订单接口不可用，兑换会失败："+err.Error())
	}
	if len(out.Shops) == 0 && out.MallShopID == "" {
		return nil, errors.New("该 Cookie 下没有可用的B站店铺，请确认已开通小店或工坊")
	}
	if account.ShopID != "" {
		matched := account.ShopID == out.MallShopID
		for _, shop := range out.Shops {
			if string(shop.ID) == account.ShopID {
				matched = true
			}
		}
		if !matched {
			// 不同店铺会新增一个账号，已有绑定仍挂在原店铺上，需在新店铺里重新绑定。
			out.Notes = append(out.Notes, "与当前已绑定的店铺 "+account.ShopID+" 不一致；保存后将作为新店铺添加，原店铺的工坊绑定不会迁移，需要在新店铺重新绑定。")
		}
	}
	return out, nil
}

// SaveCookie 保存粘贴的 Cookie。shopID 由前端从 InspectCookie 的结果里选；
// 留空则用工坊商品接口返回的店铺，适配只有 SESSDATA、没走过小店选店的 Cookie。
func (s *BiliWorkshopService) SaveCookie(ctx context.Context, merchantID uint, raw, shopID string) error {
	cookie, err := sanitizeWorkshopCookie(raw)
	if err != nil {
		return err
	}
	return s.connectCookie(ctx, merchantID, cookie, shopID)
}

// connectCookie 用一份登录会话（扫码或粘贴的 Cookie）绑定店铺。shopID 可以是小店商家门户里的店铺，
// 也可以是工坊店铺（只开了工坊的账号没有小店商家）；留空则用工坊店铺，再不行用唯一的小店店铺。
func (s *BiliWorkshopService) connectCookie(ctx context.Context, merchantID uint, cookie, shopID string) error {
	shopID = strings.TrimSpace(shopID)
	if shopID != "" && !workshopIDPattern.MatchString(shopID) {
		return errors.New("店铺ID无效")
	}
	biliUID, shopName, shopMerchant := "", "", ""
	identityOK := false
	var portalShops []WorkshopShop
	if identity, err := s.client.identity(ctx, cookie); err == nil {
		identityOK = true
		biliUID = string(identity.UID)
		portalShops = identity.Shops
		for i := range identity.Shops {
			if string(identity.Shops[i].ID) == shopID {
				shopName, shopMerchant = identity.Shops[i].Name, shopID
				break
			}
		}
		// 选的是工坊店铺（或没选）但这个账号只有一个小店商家：同一家店，顺带把小店也选上。
		if shopMerchant == "" && len(identity.Shops) == 1 {
			shopName, shopMerchant = identity.Shops[0].Name, string(identity.Shops[0].ID)
		}
	}
	// 走一次小店选店，让 Cookie 带上商家标识，小店的商品与订单接口才可用；
	// 失败不致命——工坊接口本身不依赖它，小店接口之后也会自动重试选店。
	if shopMerchant != "" {
		if merged, err := s.client.selectShop(ctx, cookie, shopMerchant); err == nil {
			cookie = merged
		}
	}
	mallShop, mallErr := s.client.mallShopID(ctx, cookie)
	if shopID == "" {
		switch {
		case mallErr == nil:
			shopID = mallShop
		case shopMerchant != "":
			shopID = shopMerchant
		default:
			return mallErr
		}
	}
	// 读得到店铺信息时，所选店铺必须属于这个登录账号（小店店铺或工坊店铺）。
	if identityOK || mallErr == nil {
		owned := shopID == mallShop
		for _, shop := range portalShops {
			if string(shop.ID) == shopID {
				owned = true
			}
		}
		if !owned {
			return errors.New("所选B站店铺不属于当前登录的B站账号")
		}
	}
	if err := s.client.probe(ctx, cookie); err != nil {
		return err
	}
	account := model.BiliWorkshopAccount{MerchantID: merchantID, BiliUID: biliUID, ShopID: shopID, ShopName: shopName, Cookie: cookie,
		ShopMerchantID: shopMerchant, MallShopID: mallShop}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 与 SelectShop 保持二维码→账号的锁顺序。
		if err := tx.Where("merchant_id = ?", merchantID).Delete(&model.BiliWorkshopQR{}).Error; err != nil {
			return err
		}
		existing, err := s.matchExistingAccount(tx, merchantID, shopID, shopMerchant, mallShop)
		if err != nil {
			return err
		}
		adoptExisting(&account, existing)
		return tx.Clauses(workshopAccountUpsert).Create(&account).Error
	})
}

func (s *BiliWorkshopService) Disconnect(ctx context.Context, merchantID uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 与SelectShop保持二维码→账号的锁顺序，避免解绑与登录确认互相等待。
		if err := tx.Where("merchant_id = ?", merchantID).Delete(&model.BiliWorkshopQR{}).Error; err != nil {
			return err
		}
		// 只清凭据、保留 shop_id：多店商家清空 shop_id 会撞 (merchant_id, shop_id) 唯一索引，
		// 且重登同一店铺时要命中原账号行，已有绑定才不会失效。
		if err := tx.Model(&model.BiliWorkshopAccount{}).Where("merchant_id = ?", merchantID).Update("cookie", "").Error; err != nil {
			return err
		}
		return nil
	})
}

// connected 返回已完成扫码绑定的账号；所有需要调用B站接口的方法都先过这里。
func (s *BiliWorkshopService) connected(merchantID uint) (*model.BiliWorkshopAccount, error) {
	a, err := s.Account(merchantID)
	if err != nil {
		return nil, err
	}
	if a.Cookie == "" || a.ShopID == "" {
		return nil, errors.New("请先扫码绑定B站店铺")
	}
	return a, nil
}
func (s *BiliWorkshopService) Probe(ctx context.Context, merchantID uint) error {
	a, err := s.Account(merchantID)
	if err != nil {
		return err
	}
	if a.Cookie == "" {
		return errors.New("请先扫码绑定B站店铺")
	}
	return s.client.probe(ctx, a.Cookie)
}

// Items 列出当前绑定店铺的商品。工坊与小店共用同一商品目录，source 仅保留兼容。
func (s *BiliWorkshopService) Items(ctx context.Context, merchantID uint, q WorkshopAccountItemQuery) (*WorkshopItemPage, error) {
	a, err := s.connected(merchantID)
	if err != nil {
		return nil, err
	}
	return s.itemsFor(ctx, a, q)
}

// listItems 归一分页参数后拉商品列表；按商家与按账号两个入口共用。
func (s *BiliWorkshopService) listItems(ctx context.Context, cookie string, tab, subTab, page, size int) (*WorkshopItemPage, error) {
	if tab < 1 || tab > 9 {
		tab = 1
	}
	if subTab < 1 || subTab > 9 {
		subTab = 1
	}
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 50 {
		size = 20
	}
	return s.client.items(ctx, cookie, tab, subTab, page, size)
}

// ItemDetail 读取单个商品的全部规格与资料，绑定和导入共用。
func (s *BiliWorkshopService) ItemDetail(ctx context.Context, merchantID uint, source, itemID string) (*WorkshopItemDetail, error) {
	itemID = strings.TrimSpace(itemID)
	if !workshopIDPattern.MatchString(itemID) {
		return nil, errors.New("请输入有效的B站商品ID")
	}
	a, err := s.connected(merchantID)
	if err != nil {
		return nil, err
	}
	return s.itemDetailFor(ctx, a, source, itemID, s.boundSkuHints(a.ID, itemID))
}

// importDetail 导入用的商品详情。
//
// 工坊来源直接用工坊详情。小店来源以小店商品列表为准（规格、价格、粉丝价、库存都按小店），
// 同一商品在工坊也读得到时，再把工坊才有的简介、主图、详情图、发货说明补进来。
func (s *BiliWorkshopService) importDetail(ctx context.Context, merchantID uint, source, itemID string) (*WorkshopItemDetail, error) {
	itemID = strings.TrimSpace(itemID)
	if !workshopIDPattern.MatchString(itemID) {
		return nil, errors.New("请输入有效的B站商品ID")
	}
	a, err := s.connected(merchantID)
	if err != nil {
		return nil, err
	}
	if normalizeWorkshopSource(source) != WorkshopSourceShop {
		return s.client.itemDetail(ctx, a.Cookie, itemID)
	}
	shop, err := s.client.shopItemDetail(ctx, s.shopSessionFor(a), itemID, s.boundSkuHints(a.ID, itemID))
	rich, richErr := s.client.itemDetail(ctx, a.Cookie, itemID)
	switch {
	case err == nil && richErr == nil:
		return mergeShopDetail(shop, rich), nil
	case err == nil:
		return shop, nil
	case richErr == nil:
		return rich, nil // 小店列表里找不到（或小店不可用）但工坊有：同一套商品/规格ID
	}
	return nil, err
}

// mergeShopDetail 规格与价格取小店，图文资料取工坊。
func mergeShopDetail(shop, rich *WorkshopItemDetail) *WorkshopItemDetail {
	out := *shop
	if rich.ItemID != shop.ItemID {
		return &out
	}
	out.Description = rich.Description
	out.DetailImages = rich.DetailImages
	out.DeliveryNotes = rich.DeliveryNotes
	out.Tags = rich.Tags
	out.SaleNum = rich.SaleNum
	out.FavCount = rich.FavCount
	out.ShopName = rich.ShopName
	out.CommentCount = rich.CommentCount
	out.Comments = rich.Comments
	if len(rich.MainImages) > len(out.MainImages) {
		out.MainImages = rich.MainImages
	}
	if out.Cover == "" {
		out.Cover = rich.Cover
	}
	return &out
}

// boundSkuHints 某店铺账号下该商品已绑定的规格编号，小店按规格编号精确查商品时用。
func (s *BiliWorkshopService) boundSkuHints(accountID uint, itemID string) []string {
	ids := []string{}
	s.db.Model(&model.BiliWorkshopBinding{}).Where("account_id = ? AND item_id = ?", accountID, itemID).
		Distinct().Limit(50).Pluck("external_sku_id", &ids)
	return ids
}
func (s *BiliWorkshopService) Sample(ctx context.Context, merchantID uint, id string) ([]workshopSKU, error) {
	id = strings.TrimSpace(id)
	if !workshopIDPattern.MatchString(id) {
		return nil, errors.New("请输入有效的B站订单号")
	}
	a, err := s.connected(merchantID)
	if err != nil {
		return nil, err
	}
	row, err := s.client.orderS(ctx, s.shopSessionFor(a), id)
	if err != nil {
		return nil, err
	}
	return row.SKUs, nil
}
func (s *BiliWorkshopService) Product(id uint) (*model.Product, error) {
	var p model.Product
	err := s.db.First(&p, id).Error
	return &p, err
}

type WorkshopBindingInput struct {
	SkuID         uint   `json:"sku_id"`
	ItemID        string `json:"item_id"`
	ExternalSkuID string `json:"external_sku_id"`
	Label         string `json:"label"`
	Source        string `json:"source"`
	// AccountID 供货的B站店铺账号。跨商家代售时必填；留空则回落到商品所属商家的账号。
	AccountID uint `json:"account_id"`
	// 展示信息（商品名、规格名、图、价格「分」），可选。
	ItemName  string `json:"item_name"`
	SpecLabel string `json:"spec_label"`
	Image     string `json:"image"`
	Price     int64  `json:"price"`
}

func (s *BiliWorkshopService) Bind(ctx context.Context, productID uint, in WorkshopBindingInput) error {
	in.ItemID = strings.TrimSpace(in.ItemID)
	in.ExternalSkuID = strings.TrimSpace(in.ExternalSkuID)
	if !workshopIDPattern.MatchString(in.ItemID) || !workshopIDPattern.MatchString(in.ExternalSkuID) {
		return errors.New("请填写有效的工坊商品ID和规格ID")
	}
	if len([]rune(in.Label)) > 200 {
		return errors.New("备注最多200字")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var p model.Product
		if err := tx.First(&p, productID).Error; err != nil {
			return err
		}
		// 账号可以属于别的商家——这正是「多个商家代售同一商品」的关键。
		// 留空时回落到商品所属商家的账号，兼容只有一个店铺的简单场景。
		var a model.BiliWorkshopAccount
		q := tx.Clauses(clause.Locking{Strength: "UPDATE"})
		var err error
		if in.AccountID > 0 {
			err = q.Where("id = ?", in.AccountID).First(&a).Error
		} else {
			err = q.Where("merchant_id = ?", p.MerchantID).Order("id asc").First(&a).Error
		}
		if err != nil {
			return errors.New("请先登记要供货的B站店铺")
		}
		if a.Cookie == "" || a.ShopID == "" {
			return errors.New("该B站店铺尚未完成登录")
		}
		if !a.IsEnabled {
			return errors.New("该B站店铺已停用")
		}
		// 单条绑定沿用「一个商城SKU在一家店只对应一个外部规格」的旧语义：换绑即替换。
		// 多个外部规格对同一个商城SKU只能通过整商品对照表（BindItem）显式保存。
		if err := tx.Where("product_id = ? AND account_id = ? AND sku_id = ? AND NOT (item_id = ? AND external_sku_id = ?)",
			p.ID, a.ID, in.SkuID, in.ItemID, in.ExternalSkuID).Delete(&model.BiliWorkshopBinding{}).Error; err != nil {
			return err
		}
		return bindTx(tx, &p, &a, in)
	})
}

// bindTx 在已锁定账号的事务内写一条绑定；单条绑定与批量绑定共用。
func bindTx(tx *gorm.DB, p *model.Product, a *model.BiliWorkshopAccount, in WorkshopBindingInput) error {
	var sku model.Sku
	if err := tx.Where("id = ? AND product_id = ?", in.SkuID, p.ID).First(&sku).Error; err != nil {
		return errors.New("规格不属于当前商品")
	}
	// 外部规格已经绑在别的商品上：不能静默抢过来（唯一索引 uk_workshop_external 跨商品也冲突）。
	var other model.BiliWorkshopBinding
	err := tx.Where("merchant_id = ? AND shop_id = ? AND item_id = ? AND external_sku_id = ?", a.MerchantID, a.ShopID, in.ItemID, in.ExternalSkuID).
		First(&other).Error
	if err == nil && other.ProductID != p.ID {
		return fmt.Errorf("该B站规格已绑定到其它商品（商品ID %d），请先在该商品下解除", other.ProductID)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	// MerchantID/ShopID 取自账号（可能不是商品所属商家），仅作反范式副本。
	row := model.BiliWorkshopBinding{AccountID: a.ID, MerchantID: a.MerchantID, ShopID: a.ShopID, ProductID: p.ID, SkuID: sku.ID, ItemID: in.ItemID, ExternalSkuID: in.ExternalSkuID, Label: in.Label, Source: normalizeWorkshopSource(in.Source),
		ItemName: truncateRunes(strings.TrimSpace(in.ItemName), 200), SpecLabel: truncateRunes(strings.TrimSpace(in.SpecLabel), 200), Image: workshopImage(in.Image), Price: max(in.Price, 0)}
	// 冲突键是外部规格（一个外部规格只对应一个商城SKU）；同一商城SKU可以被多个外部规格共用。
	err = tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "merchant_id"}, {Name: "shop_id"}, {Name: "item_id"}, {Name: "external_sku_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"account_id", "sku_id", "label", "source", "item_name", "spec_label", "image", "price", "updated_at"}),
	}).Create(&row).Error
	if isUniqueViolation(err) {
		return errors.New("该B站规格已绑定其他商城规格，请先解除旧绑定")
	}
	return err
}

type WorkshopAvailability struct {
	Enabled    bool       `json:"enabled"`
	SkuIDs     []uint     `json:"sku_ids"`
	StartAt    *time.Time `json:"start_at"`
	ServerTime time.Time  `json:"server_time"`
}

func (s *BiliWorkshopService) Availability(code string) (*WorkshopAvailability, error) {
	result := &WorkshopAvailability{SkuIDs: []uint{}, ServerTime: time.Now()}
	var product model.Product
	if err := s.db.Select("workshop_redeem_start_at").Where("code = ?", code).First(&product).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return result, nil
		}
		return nil, err
	}
	result.StartAt = product.WorkshopRedeemStartAt
	// 账号按 account_id 关联：供货店铺可能属于别的商家，不能再按 merchant_id 配对。
	err := s.db.Table("bili_workshop_bindings b").
		Joins("JOIN products p ON p.id = b.product_id").
		Joins("JOIN merchants m ON m.id = p.merchant_id").
		Joins("JOIN bili_workshop_accounts a ON a.id = b.account_id").
		Joins("JOIN skus k ON k.id = b.sku_id").
		Where("p.code = ? AND p.status = ? AND m.is_enabled = ? AND a.is_enabled = ? AND a.cookie <> '' AND k.status = ?",
			code, model.ProductStatusListed, true, true, model.SkuStatusActive).
		Distinct().Pluck("b.sku_id", &result.SkuIDs).Error
	result.Enabled = len(result.SkuIDs) > 0
	return result, err
}

type WorkshopRedeemInput struct {
	OrderID   string `json:"order_id"`
	AddressID uint   `json:"address_id"`
}

// preferredSource 按商品已有绑定推断该先查哪套订单接口。
// 只有全部绑定都来自小店时才优先小店；混用或无绑定时保持工坊优先（它是默认来源）。
func (s *BiliWorkshopService) preferredSource(productID uint) string {
	var sources []string
	if err := s.db.Model(&model.BiliWorkshopBinding{}).Where("product_id = ?", productID).Distinct().Pluck("source", &sources).Error; err != nil {
		return WorkshopSourceWorkshop
	}
	if len(sources) == 1 && normalizeWorkshopSource(sources[0]) == WorkshopSourceShop {
		return WorkshopSourceShop
	}
	return WorkshopSourceWorkshop
}

// fillWorkshopSkuIDs 为缺少 skuId 的订单行反查B站规格。
// mall-up-c 的 orderSku 只有 specDesc 文案，而绑定是按 skuId 做的；
// 每个商品只拉一次详情，多行同商品复用。
func (s *BiliWorkshopService) fillWorkshopSkuIDs(ctx context.Context, cookie string, order *workshopRedeemOrder) error {
	cache := map[string]*WorkshopItemDetail{}
	for i := range order.SKUs {
		row := &order.SKUs[i]
		if row.SkuID != "" {
			continue
		}
		detail, ok := cache[row.ItemID]
		if !ok {
			fetched, err := s.client.itemDetail(ctx, cookie, row.ItemID)
			if err != nil {
				return err
			}
			detail, cache[row.ItemID] = fetched, fetched
		}
		skuID, err := matchWorkshopSpecDesc(detail.SKUs, row.SpecDesc)
		if err != nil {
			return err
		}
		row.SkuID = skuID
	}
	return nil
}

func (s *BiliWorkshopService) redeemed(db *gorm.DB, id string, userID, productID uint) (*model.Order, error) {
	var r model.BiliWorkshopRedemption
	if err := db.Where("external_order_id = ?", id).First(&r).Error; err != nil {
		return nil, err
	}
	if r.BuyerUserID != userID || r.ProductID != productID {
		return nil, errors.New("该B站订单已经兑换")
	}
	var order model.Order
	err := db.First(&order, r.OrderID).Error
	return &order, err
}
func (s *BiliWorkshopService) Redeem(ctx context.Context, userID uint, code string, in WorkshopRedeemInput) (*model.Order, error) {
	in.OrderID = strings.TrimSpace(in.OrderID)
	if userID == 0 {
		return nil, errors.New("请先登录")
	}
	if !workshopIDPattern.MatchString(in.OrderID) {
		return nil, errors.New("请输入有效的B站订单号")
	}
	var product model.Product
	if err := s.db.Where("code = ?", code).First(&product).Error; err != nil {
		return nil, noCount(ErrProductNotFound)
	}
	if order, err := s.redeemed(s.db, in.OrderID, userID, product.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
		return order, err
	}
	if err := workshopStartError(product.WorkshopRedeemStartAt, time.Now()); err != nil {
		return nil, err
	}
	accounts, err := s.accountsForProduct(product.ID)
	if err != nil {
		return nil, err
	}
	offline, err := s.offlineAccountsForProduct(product.ID)
	if err != nil {
		return nil, err
	}
	// 逐店查单可能要打 N 次B站接口，单次超时 20s；加总预算避免绑很多店时用户干等。
	scanCtx, cancel := context.WithTimeout(ctx, workshopRedeemBudget)
	defer cancel()
	hit, err := s.redeemAcrossShops(scanCtx, accounts, offline, in.OrderID, s.preferredSource(product.ID))
	if err != nil {
		return nil, err
	}
	return s.claim(ctx, userID, product, hit.Account, hit.Order, in)
}

// claim 把逐店查单命中的B站订单兑换成该商品的商城订单：在命中店铺的绑定里唯一匹配规格，
// 与兑换记录同事务建单。商品页兑换与全局兑换共用。不是用户输入造成的失败标记为 noCount。
func (s *BiliWorkshopService) claim(ctx context.Context, userID uint, product model.Product, account model.BiliWorkshopAccount, remote *workshopRedeemOrder, in WorkshopRedeemInput) (*model.Order, error) {
	// 反查必须在事务外完成：它会再打一次B站商品详情接口。
	if err := s.fillWorkshopSkuIDs(ctx, account.Cookie, remote); err != nil {
		return nil, noCount(privateErr("暂时无法核对这笔订单的规格，请稍后再试；一直不行请联系店主",
			workshopAccountLabel(account)+"：补订单规格失败："+err.Error()))
	}
	var order *model.Order
	created := false
	var claimID uint
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var current model.BiliWorkshopAccount
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, account.ID).Error; err != nil {
			return err
		}
		if current.Cookie != account.Cookie || current.ShopID != account.ShopID || !current.IsEnabled {
			return noCount(privateErr("兑换时遇到临时问题，请重新提交一次",
				workshopAccountLabel(account)+"：查单之后店铺的B站账号变了（重新登录 / 换店 / 停用）"))
		}
		if existing, err := s.redeemed(tx, in.OrderID, userID, product.ID); !errors.Is(err, gorm.ErrRecordNotFound) {
			order = existing
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&product, product.ID).Error; err != nil {
			return err
		}
		// 查单过程中商家可能修改时间，落单前以数据库中的最新设置再检查一次。
		if err := workshopStartError(product.WorkshopRedeemStartAt, time.Now()); err != nil {
			return err
		}
		var merchant model.Merchant
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&merchant, product.MerchantID).Error; err != nil {
			return err
		}
		if product.Status != model.ProductStatusListed || !merchant.IsEnabled {
			return noCount(errors.New("商品或店铺已下架，暂不能兑换"))
		}
		// 只在命中的那家店的绑定里匹配：同一个商品在不同店铺可能绑了不同的外部规格。
		var bindings []model.BiliWorkshopBinding
		if err := tx.Where("product_id = ? AND account_id = ?", product.ID, account.ID).Find(&bindings).Error; err != nil {
			return err
		}
		// 订单里命中本店绑定的行。多行指向同一个商城规格时数量相加（如同一规格分两行下单）；
		// 指向不同商城规格时一张订单无法兑换（只能建一个规格的商城订单），宁可报错也不猜。
		var matched *model.BiliWorkshopBinding
		qty := 0
		for _, remoteSKU := range remote.SKUs {
			for i := range bindings {
				b := &bindings[i]
				if b.ItemID != remoteSKU.ItemID || b.ExternalSkuID != remoteSKU.SkuID || b.ProductID != product.ID {
					continue
				}
				if matched != nil && matched.SkuID != b.SkuID {
					// 不是用户的错：一张订单只能建一个规格的商城订单，需要店主人工处理。
					return noCount(errors.New("这笔订单包含这个商品的多个规格，暂不能一次兑换，请联系店主处理"))
				}
				// 行级不可兑换（如该商品单独退款）在匹配到具体行之后才报；与订单级一样不计入失败次数。
				if remoteSKU.Ineligible != nil {
					return workshopIneligibleError{remoteSKU.Ineligible}
				}
				matched = b
				qty += remoteSKU.Qty
			}
		}
		if matched == nil || qty <= 0 {
			items := make([]string, 0, len(remote.SKUs))
			for _, r := range remote.SKUs {
				items = append(items, r.ItemID+"/"+r.SkuID)
			}
			return privateErr("这笔B站订单不是这个商品的订单，请到对应的商品页兑换，或直接在「订单兑换」里输入订单号",
				fmt.Sprintf("%s：订单里的B站商品/规格（%s）没有绑定到商品 #%d", workshopAccountLabel(account), strings.Join(items, "、"), product.ID))
		}
		var sku model.Sku
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND product_id = ?", matched.SkuID, product.ID).First(&sku).Error; err != nil {
			return err
		}
		if sku.Status != model.SkuStatusActive {
			return noCount(errors.New("对应商品规格暂不可兑换"))
		}
		var opts []model.SkuOption
		if err := tx.Where("sku_id = ?", sku.ID).Find(&opts).Error; err != nil {
			return err
		}
		pv := &PreviewResult{Valid: true, resolved: &resolvedPreview{Product: product, Sku: sku, SkuOpts: opts, Currency: model.Currency{Code: "BILI_WORKSHOP"}}}
		scoped := *s.orders
		scoped.db = tx
		var createErr error
		order, _, createErr = scoped.createResolved(ctx, userID, CreateOrderInput{SkuCode: sku.Code, Qty: qty, AddressID: in.AddressID}, pv, true)
		if createErr != nil {
			return noCount(createErr)
		}
		claim := model.BiliWorkshopRedemption{ExternalOrderID: in.OrderID, MerchantID: product.MerchantID, BuyerUserID: userID, ProductID: product.ID, OrderID: order.ID, AccountID: account.ID, ShopID: account.ShopID, ItemID: matched.ItemID, ExternalSkuID: matched.ExternalSkuID, Qty: qty, Source: remote.Source,
			BuyerMid: remote.BuyerMid, BuyerName: remote.BuyerName, PurchasedAt: remote.PurchasedAt, ExternalLabel: bindingDisplayLabel(*matched)}
		if err := tx.Create(&claim).Error; err != nil {
			return err
		}
		created = true
		claimID = claim.ID
		return nil
	})
	if isUniqueViolation(err) {
		return s.redeemed(s.db, in.OrderID, userID, product.ID)
	}
	if err != nil {
		return nil, err
	}
	if created && order.Status == model.OrderStatusPendingForm && s.orders.forms != nil {
		var count int64
		s.db.Model(&model.OrderFormEntry{}).Where("order_id = ? AND is_required = ?", order.ID, true).Count(&count)
		s.orders.forms.NotifyFormRequired(ctx, order, int(count))
	}
	if created && product.ProductType == model.ProductTypePhysical && s.orders.addresses != nil {
		s.orders.addresses.MarkUsed(in.AddressID)
	}
	if created {
		s.orders.syncAppLicenses(order)
	}
	// 头像只是展示用：兑换已完成，后台补查，不拖慢这次请求。
	if created && remote.BuyerMid != "" {
		go func(id uint, mid string) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			s.fillBuyerFace(ctx, id, mid)
		}(claimID, remote.BuyerMid)
	}
	return order, nil
}

// WorkshopRedemptionView 兑换记录联表视图；商品/订单被删时对应字段为空，记录本身不丢。
type WorkshopRedemptionView struct {
	ID              uint      `json:"id"`
	ExternalOrderID string    `json:"external_order_id"`
	MerchantID      uint      `json:"merchant_id"`
	BuyerUserID     uint      `json:"buyer_user_id"`
	BuyerUsername   string    `json:"buyer_username,omitempty"`
	BuyerNickname   string    `json:"buyer_nickname,omitempty"`
	ProductID       uint      `json:"product_id"`
	ProductCode     string    `json:"product_code"`
	ProductName     string    `json:"product_name"`
	OrderID         uint      `json:"order_id"`
	OrderCode       string    `json:"order_code"`
	OrderStatus     string    `json:"order_status"`
	ItemID          string    `json:"item_id"`
	ExternalSkuID   string    `json:"external_sku_id"`
	ExternalLabel   string    `json:"external_label"` // 「B站商品名 · 规格」
	Source          string    `json:"source"`
	Qty             int       `json:"qty"`
	CreatedAt       time.Time `json:"created_at"`
	// RevokedAt 非空表示B站订单已退款、商城订单已被自动关闭并撤销授权。
	RevokedAt    *time.Time `json:"revoked_at,omitempty"`
	RevokeReason string     `json:"revoke_reason,omitempty"`
	// B站买家（mid 为空表示订单接口没给 / 旧记录尚未补齐）；前端据 mid 链接到个人空间。
	BiliMid  string `json:"bili_mid,omitempty"`
	BiliName string `json:"bili_name,omitempty"`
	BiliFace string `json:"bili_face,omitempty"`
}

type WorkshopRedemptionFilter struct {
	BuyerUserID uint   // >0 仅该用户
	MerchantID  uint   // >0 仅该店铺
	Keyword     string // B站订单号 / 商城订单号 / 用户名 / 昵称
	Page, Size  int
}

// Redemptions 按兑换时间倒序分页；BuyerUserID 与 MerchantID 至少给一个，避免无范围全表查询。
func (s *BiliWorkshopService) Redemptions(f WorkshopRedemptionFilter) ([]WorkshopRedemptionView, int64, error) {
	rows := []WorkshopRedemptionView{}
	if f.BuyerUserID == 0 && f.MerchantID == 0 {
		return rows, 0, errors.New("缺少查询范围")
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Size < 1 || f.Size > 100 {
		f.Size = 20
	}
	q := s.db.Table("bili_workshop_redemptions r").
		Joins("LEFT JOIN orders o ON o.id = r.order_id").
		Joins("LEFT JOIN products p ON p.id = r.product_id").
		Joins("LEFT JOIN users u ON u.id = r.buyer_user_id")
	if f.BuyerUserID > 0 {
		q = q.Where("r.buyer_user_id = ?", f.BuyerUserID)
	}
	if f.MerchantID > 0 {
		q = q.Where("r.merchant_id = ?", f.MerchantID)
	}
	if kw := strings.TrimSpace(f.Keyword); kw != "" {
		like := "%" + kw + "%"
		if f.MerchantID > 0 {
			q = q.Where("(r.external_order_id ILIKE ? OR o.code ILIKE ? OR u.username ILIKE ? OR u.nickname ILIKE ? OR r.buyer_name ILIKE ? OR r.buyer_mid = ?)",
				like, like, like, like, like, kw)
		} else {
			q = q.Where("(r.external_order_id ILIKE ? OR o.code ILIKE ? OR p.name ILIKE ?)", like, like, like)
		}
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return rows, 0, err
	}
	err := q.Select(`r.id, r.external_order_id, r.merchant_id, r.buyer_user_id, COALESCE(u.username, '') AS buyer_username, COALESCE(u.nickname, '') AS buyer_nickname,
		r.product_id, COALESCE(p.code, '') AS product_code, COALESCE(p.name, '') AS product_name,
		r.order_id, COALESCE(o.code, '') AS order_code, COALESCE(o.status, '') AS order_status,
		r.item_id, r.external_sku_id, r.external_label, r.source, r.qty, r.created_at, r.revoked_at, r.revoke_reason,
		r.buyer_mid AS bili_mid, r.buyer_name AS bili_name, r.buyer_face AS bili_face`).
		Order("r.created_at DESC, r.id DESC").Offset((f.Page - 1) * f.Size).Limit(f.Size).Scan(&rows).Error
	if f.MerchantID == 0 {
		// 用户视角不回显自己的账号信息
		for i := range rows {
			rows[i].BuyerUsername, rows[i].BuyerNickname = "", ""
		}
	}
	return rows, total, err
}

// bindingDisplayLabel 绑定的可读名：「商品名 · 规格」，旧绑定没有展示信息时用备注。
func bindingDisplayLabel(b model.BiliWorkshopBinding) string {
	name, spec := strings.TrimSpace(b.ItemName), strings.TrimSpace(b.SpecLabel)
	switch {
	case name != "" && spec != "":
		return truncateRunes(name+" · "+spec, 400)
	case name != "" || spec != "":
		return truncateRunes(name+spec, 400)
	default:
		// 备注是店主写给自己看的（可能是内部说明），买家的兑换记录里不显示。
		return ""
	}
}
