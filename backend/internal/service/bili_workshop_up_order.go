package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// 工坊订单查询走 mall.bilibili.com/mall-up-c/order/list（orderListType=2 即卖家视角，
// 响应落在 data.sellerOrderPage）。与旧的 shop.bilibili.com 商家订单接口相比有两处硬差异：
//
//   - orderSku 是单个对象而不是数组，一个订单只有一件商品；
//   - orderSku 里没有 skuId，只有 specDesc 文案；skuId 仅在命中优惠时出现在 discountList。
//
// 绑定表是按 (item_id, external_sku_id) 建的，所以缺 skuId 时必须回到商品详情用
// specDesc 反查，见 matchWorkshopSpecDesc。

// workshopRedeemSKU 归一后的订单商品行，屏蔽新旧两套订单接口的差异。
type workshopRedeemSKU struct {
	ItemID   string
	SkuID    string // 新接口无优惠时为空，需用 SpecDesc 反查补齐
	SpecDesc string
	Qty      int
	// Ineligible 该行自身不可兑换的原因（如单独退款）。订单级的问题在取单时就返回了，
	// 这里只在匹配到这一行之后才报，避免同单其它商品的售后状态影响本次兑换。
	Ineligible error
}

type workshopRedeemOrder struct {
	ID     string
	Source string
	SKUs   []workshopRedeemSKU
	// B站买家（两套订单接口都返回 mid / 昵称）；取不到时为空，不影响兑换。
	BuyerMid    string
	BuyerName   string
	PurchasedAt *time.Time
}

// biliMid 宽松解析买家 mid：数字或数字字符串才算数，null / 0 / 缺失一律当作没有。
// 不能用 workshopID——它遇到非法值会让整个订单解析失败，买家信息缺失不该挡住兑换。
func biliMid(raw json.RawMessage) string {
	v := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if v == "" || v == "0" || !workshopIDPattern.MatchString(v) {
		return ""
	}
	return v
}

type workshopUpOrderSku struct {
	ItemID   workshopID  `json:"itemsId"`
	Name     string      `json:"itemsName"`
	Img      string      `json:"itemsImg"`
	Price    json.Number `json:"price"`
	Qty      int         `json:"skuNum"`
	SpecDesc string      `json:"specDesc"`
}

type workshopUpOrder struct {
	ID           workshopID         `json:"orderId"`
	PayedPrice   json.Number        `json:"payedPrice"`
	Status       int                `json:"status"`
	SubStatus    int                `json:"subStatus"`
	RefundStatus *int               `json:"refundStatus"`
	PayTime      json.RawMessage    `json:"payTime"`
	ReceiveTime  int64              `json:"receiveTime"`
	NickName     string             `json:"nickName"`
	Mid          json.RawMessage    `json:"mid"`
	OrderSku     workshopUpOrderSku `json:"orderSku"`
	Discounts    []struct {
		SkuID workshopID `json:"skuId"`
	} `json:"discountList"`
	RefundDetail struct {
		RefundID          json.RawMessage `json:"refundId"`
		RefundStatus      *int            `json:"refundStatus"`
		ArbitrationStatus *int            `json:"arbitrationStatus"`
	} `json:"orderRefundDetail"`
}

func parseWorkshopUpOrder(raw []byte, wanted string) (*workshopUpOrder, error) {
	var res struct {
		Code *int `json:"code"`
		Data struct {
			Page *struct {
				Total int               `json:"total"`
				List  []workshopUpOrder `json:"list"`
			} `json:"sellerOrderPage"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil {
		return nil, errors.New("B站工坊订单响应格式变化，请联系店主")
	}
	if *res.Code != 0 || res.Data.Page == nil {
		return nil, errors.New("B站工坊登录已失效或订单接口不可用，请店主重新登录")
	}
	if len(res.Data.Page.List) != 1 || string(res.Data.Page.List[0].ID) != wanted {
		return nil, errWorkshopOrderNotFound
	}
	return &res.Data.Page.List[0], nil
}

// 工坊官方前端 ORDER_STATUS.DONE=7；4 是已发货，不能兑换。
const workshopUpOrderStatusDone = 7

// eligibleWorkshopUpOrder 必须等工坊订单完成，不能只看 receiveTime：
// 已发货订单也会带自动收货截止时间；即使截止已过，仍以 B 站完成状态为准。
// subStatus 的 71~74 是完成后的评价进度，不限制为某一种评价状态。
// 售后相关字段一律要求显式存在且为 0——读不到就当不可兑换，宁可拦错不可放过。
//
// 售后检查排在收货检查之前：已退款的订单往往也没有收货时间，先报「未收货」会让用户
// 以为等一等就能兑换，实际上这笔订单永远不能兑换。
func eligibleWorkshopUpOrder(o *workshopUpOrder) error {
	if o.RefundStatus == nil || o.RefundDetail.RefundStatus == nil || o.RefundDetail.ArbitrationStatus == nil {
		return errors.New("暂时无法确认这笔B站订单的售后状态，请稍后再试")
	}
	refundID := strings.TrimSpace(string(o.RefundDetail.RefundID))
	hasRefundBill := refundID != "" && refundID != "null"
	if *o.RefundStatus != 0 || *o.RefundDetail.RefundStatus != 0 || hasRefundBill {
		return errors.New("B站订单已申请退款或已退款，不能兑换")
	}
	if *o.RefundDetail.ArbitrationStatus != 0 {
		return errors.New("B站订单处于仲裁中，不能兑换")
	}
	if o.Status != workshopUpOrderStatusDone || o.ReceiveTime <= 0 {
		return errors.New("B站订单尚未确认收货，确认收货后再来兑换")
	}
	paid, err := decimal.NewFromString(strings.TrimSpace(string(o.PayedPrice)))
	if err != nil || !paid.IsPositive() {
		return errors.New("B站订单实付款无效")
	}
	sku := o.OrderSku
	if sku.Qty <= 0 || sku.Qty > 10000 || !workshopIDPattern.MatchString(string(sku.ItemID)) {
		return errors.New("B站订单商品或数量无效")
	}
	return nil
}

func (o *workshopUpOrder) normalize() *workshopRedeemOrder {
	row := workshopRedeemSKU{
		ItemID:   string(o.OrderSku.ItemID),
		SpecDesc: strings.TrimSpace(o.OrderSku.SpecDesc),
		Qty:      o.OrderSku.Qty,
	}
	// discountList 里的 skuId 是唯一能直接拿到规格ID的地方；
	// 出现多个不同 skuId 时无法判断属于哪一行，宁可留空走 specDesc 反查。
	for _, d := range o.Discounts {
		id := string(d.SkuID)
		if !workshopIDPattern.MatchString(id) {
			continue
		}
		if row.SkuID == "" {
			row.SkuID = id
		} else if row.SkuID != id {
			row.SkuID = ""
			break
		}
	}
	return &workshopRedeemOrder{ID: string(o.ID), Source: WorkshopSourceWorkshop, SKUs: []workshopRedeemSKU{row},
		BuyerMid: biliMid(o.Mid), BuyerName: truncateRunes(strings.TrimSpace(o.NickName), 100), PurchasedAt: workshopPurchaseTime(o.PayTime)}
}

func (o *workshopOrder) normalize() *workshopRedeemOrder {
	out := &workshopRedeemOrder{ID: string(o.ID), Source: WorkshopSourceShop, SKUs: []workshopRedeemSKU{},
		BuyerMid: biliMid(o.Mid), BuyerName: truncateRunes(strings.TrimSpace(o.Nick), 100), PurchasedAt: workshopPurchaseTime(o.PayTime)}
	for _, s := range o.SKUs {
		out.SKUs = append(out.SKUs, workshopRedeemSKU{
			ItemID:     string(s.ItemID),
			SkuID:      string(s.SkuID),
			SpecDesc:   strings.TrimSpace(s.SkuSpec),
			Qty:        s.Qty,
			Ineligible: eligibleWorkshopOrderSKU(s),
		})
	}
	return out
}

// workshopPurchaseTime 仅解析上游付款字段；字段缺失/格式异常不影响兑换资格。
func workshopPurchaseTime(raw json.RawMessage) *time.Time {
	value := strings.TrimSpace(string(raw))
	if strings.HasPrefix(value, `"`) {
		if json.Unmarshal(raw, &value) != nil {
			return nil
		}
		value = strings.TrimSpace(value)
	}
	var at time.Time
	if stamp, err := strconv.ParseInt(value, 10, 64); err == nil {
		if stamp <= 0 {
			return nil
		}
		if stamp >= 1_000_000_000_000 {
			at = time.UnixMilli(stamp)
		} else {
			at = time.Unix(stamp, 0)
		}
	} else if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		at = parsed
	} else {
		// 无时区的B站后台日期按北京时间解释，不能依赖服务部署时区。
		parsed, err := time.ParseInLocation("2006-01-02 15:04:05", value, time.FixedZone("CST", 8*60*60))
		if err != nil {
			return nil
		}
		at = parsed
	}
	if at.Year() < 2009 || at.Year() > 9999 {
		return nil
	}
	at = at.UTC()
	return &at
}

var workshopSpecSplit = regexp.MustCompile(`[;；,，、/|\s]+`)

// matchWorkshopSpecDesc 用订单的 specDesc 反查B站规格ID。
// 匹配不唯一时必须失败：猜错会把订单兑换成另一个规格，属于不可逆的错发。
func matchWorkshopSpecDesc(skus []WorkshopItemSKU, specDesc string) (string, error) {
	if len(skus) == 1 {
		return skus[0].SkuID, nil
	}
	desc := strings.TrimSpace(specDesc)
	if desc == "" {
		return "", errors.New("B站订单未返回规格信息，无法确定兑换的规格，请联系店主")
	}
	want := map[string]bool{}
	for _, part := range workshopSpecSplit.Split(desc, -1) {
		if part = strings.TrimSpace(part); part != "" {
			want[part] = true
		}
	}
	exact, contains := []string{}, []string{}
	for _, sku := range skus {
		values := []string{}
		for _, spec := range sku.Specs {
			if v := strings.TrimSpace(spec.ValueName); v != "" {
				values = append(values, v)
			}
		}
		if len(values) == 0 {
			continue
		}
		allWanted, allContained := len(values) == len(want), true
		for _, v := range values {
			if !want[v] {
				allWanted = false
			}
			if !strings.Contains(desc, v) {
				allContained = false
			}
		}
		if allWanted {
			exact = append(exact, sku.SkuID)
		}
		if allContained {
			contains = append(contains, sku.SkuID)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) == 0 && len(contains) == 1 {
		return contains[0], nil
	}
	return "", fmt.Errorf("无法从订单规格「%s」唯一确定B站规格，请联系店主核对工坊商品绑定", desc)
}

// workshopUpOrderQuery 与B站前端请求体保持一致；数组字段必须是 [] 而不是 null。
type workshopUpOrderQuery struct {
	OrderCtime      []string `json:"orderCtime"`
	OrderID         string   `json:"orderId"`
	PageNum         int      `json:"pageNum"`
	PageSize        int      `json:"pageSize"`
	OrderListType   int      `json:"orderListType"`
	Source          string   `json:"source"`
	PrePageOrderIDs []string `json:"prePageOrderIds"`
}

func newWorkshopUpOrderQuery(orderID string, pageSize int) workshopUpOrderQuery {
	return workshopUpOrderQuery{
		OrderCtime:      []string{},
		OrderID:         orderID,
		PageNum:         1,
		PageSize:        pageSize,
		OrderListType:   2,
		Source:          "pc",
		PrePageOrderIDs: []string{},
	}
}

func (c *workshopClient) upOrder(ctx context.Context, cookie, id string) (*workshopUpOrder, error) {
	raw, _, err := c.request(ctx, c.cookieClient(cookie, c.mallURL), c.mallURL, "POST", c.mallURL+"/mall-up-c/order/list", newWorkshopUpOrderQuery(id, 10))
	if err != nil {
		return nil, err
	}
	return parseWorkshopUpOrder(raw, id)
}

// workshopIneligibleError 标记「订单查到了但不满足兑换条件」。
// 这类错误不触发回退——换一套接口查同一笔订单，只会给出更迷惑的错误。
type workshopIneligibleError struct{ err error }

func (e workshopIneligibleError) Error() string { return e.err.Error() }
func (e workshopIneligibleError) Unwrap() error { return e.err }

func (c *workshopClient) fetchWorkshopOrder(ctx context.Context, cookie, id string) (*workshopRedeemOrder, error) {
	up, err := c.upOrder(ctx, cookie, id)
	if err != nil {
		return nil, err
	}
	if err := eligibleWorkshopUpOrder(up); err != nil {
		return nil, workshopIneligibleError{err}
	}
	return up.normalize(), nil
}

// redeemOrder 不带账号上下文的取单（小店会话失效时不会重新选店）。
func (c *workshopClient) redeemOrder(ctx context.Context, cookie, id, preferred string) (*workshopRedeemOrder, error) {
	return c.redeemOrderS(ctx, &shopSession{Cookie: cookie, refreshed: true}, id, preferred)
}

// redeemOrderS 取兑换用的B站订单。preferred 来自商品已有绑定的来源：
// 两套后台指向同一个店铺，同一笔订单一般两边都查得到，所以首选接口不可用时仍回退另一套。
// 小店接口会话失效时会先重新选店（sess.Cookie 随之更新），工坊接口用的也是更新后的 Cookie。
func (c *workshopClient) redeemOrderS(ctx context.Context, sess *shopSession, id, preferred string) (*workshopRedeemOrder, error) {
	shop := func() (*workshopRedeemOrder, error) { return c.fetchShopOrderS(ctx, sess, id) }
	workshop := func() (*workshopRedeemOrder, error) { return c.fetchWorkshopOrder(ctx, sess.Cookie, id) }
	primary, secondary := workshop, shop
	if normalizeWorkshopSource(preferred) == WorkshopSourceShop {
		primary, secondary = shop, workshop
	}
	order, err := primary()
	if err == nil {
		return order, nil
	}
	var ineligible workshopIneligibleError
	if errors.As(err, &ineligible) {
		return nil, err
	}
	fallback, ferr := secondary()
	if ferr == nil {
		return fallback, nil
	}
	// 一套接口故障、另一套明确答复「查无此单」时报后者：它说明了订单本身的情况。
	if errors.Is(ferr, errWorkshopOrderNotFound) && !errors.Is(err, errWorkshopOrderNotFound) {
		return nil, ferr
	}
	return nil, err
}

// probeUp 用工坊订单接口探活；粘贴的 Cookie 未必走过小店选店流程，这条路更通用。
func (c *workshopClient) probeUp(ctx context.Context, cookie string) error {
	raw, _, err := c.request(ctx, c.cookieClient(cookie, c.mallURL), c.mallURL, "POST", c.mallURL+"/mall-up-c/order/list", newWorkshopUpOrderQuery("", 1))
	if err != nil {
		return err
	}
	var res struct {
		Code *int `json:"code"`
		Data struct {
			Page *struct {
				List json.RawMessage `json:"list"`
			} `json:"sellerOrderPage"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil || *res.Code != 0 || res.Data.Page == nil || len(res.Data.Page.List) == 0 || res.Data.Page.List[0] != '[' {
		return errors.New("B站工坊订单接口不可用，请重新登录并确认店铺权限")
	}
	return nil
}
