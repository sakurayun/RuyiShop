package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/pointshop/backend/internal/pkg/httpx"
)

var workshopIDPattern = regexp.MustCompile(`^[1-9][0-9]{0,24}$`)

// errWorkshopOrderNotFound 店铺明确答复「没有这张订单」（区别于接口故障、登录失效）。
// 全局兑换据此判断失败是否计入用户的连续失败次数。
var errWorkshopOrderNotFound = errors.New("未找到唯一匹配的B站订单，请核对订单号与店铺")

// workshopID 直接解析原始数字，避免长订单号经过浮点数丢失精度。
type workshopID string

func (id *workshopID) UnmarshalJSON(raw []byte) error {
	value := string(raw)
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
	}
	if !workshopIDPattern.MatchString(value) {
		return errors.New("B站返回无效的标识")
	}
	*id = workshopID(value)
	return nil
}

type workshopSKU struct {
	ItemID       workshopID      `json:"itemsId"`
	SkuID        workshopID      `json:"skuId"`
	Name         string          `json:"itemsName"`
	SkuSpec      string          `json:"skuSpec"` // 「开售首发:一天体验」
	Qty          int             `json:"skuNum"`
	RefundCode   *int            `json:"refundStatusCode"`
	RefundStatus string          `json:"refundStatus"`
	RefundID     json.RawMessage `json:"refundId"`
}
type workshopOrder struct {
	ID         workshopID      `json:"orderId"`
	RealPay    json.Number     `json:"realPay"`
	StatusCode int             `json:"statusCode"`
	Status     string          `json:"status"`
	PayTime    json.RawMessage `json:"payTime"`
	SKUs       []workshopSKU   `json:"orderSkus"`
	// B站买家（小店订单接口也返回 mid / nick）；取不到时为空，不影响兑换。
	Mid  json.RawMessage `json:"mid"`
	Nick string          `json:"nick"`
}

func parseWorkshopOrder(raw []byte, wanted string) (*workshopOrder, error) {
	var res struct {
		Success bool `json:"success"`
		Code    *int `json:"code"`
		Data    struct {
			Rows []workshopOrder `json:"orderBasicVOList"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, errors.New("B站订单响应格式变化，请联系店主")
	}
	if res.Code != nil && shopSessionCodes[*res.Code] {
		return nil, errShopSession
	}
	if !res.Success || res.Code == nil || *res.Code != 0 || res.Data.Rows == nil {
		return nil, errors.New("B站商家登录已失效或订单接口不可用，请店主重新扫码")
	}
	if len(res.Data.Rows) != 1 || string(res.Data.Rows[0].ID) != wanted {
		return nil, errWorkshopOrderNotFound
	}
	row := res.Data.Rows[0]
	if len(row.SKUs) == 0 {
		return nil, errors.New("B站订单缺少商品信息")
	}
	return &row, nil
}

// eligibleWorkshopOrder 旧商家接口的订单级判定。
func eligibleWorkshopOrder(order *workshopOrder) error {
	if order.StatusCode != 5 || order.Status != "已完成" {
		return errors.New("B站订单尚未完成，暂不能兑换")
	}
	paid, err := decimal.NewFromString(string(order.RealPay))
	if err != nil || !paid.IsPositive() {
		return errors.New("B站订单实付款无效")
	}
	return nil
}

// eligibleWorkshopOrderSKU 旧商家接口的单行判定；同单其它商品的售后不影响本行。
func eligibleWorkshopOrderSKU(sku workshopSKU) error {
	if sku.RefundCode == nil || *sku.RefundCode != 0 || sku.RefundStatus != "-" || string(sku.RefundID) != "null" {
		return errors.New("B站订单存在售后或售后状态未确认，不能兑换")
	}
	if sku.Qty <= 0 || sku.Qty > 10000 || !workshopIDPattern.MatchString(string(sku.ItemID)) || !workshopIDPattern.MatchString(string(sku.SkuID)) {
		return errors.New("B站订单商品或数量无效")
	}
	return nil
}

// eligibleWorkshopSKU 订单级 + 单行的合并判定，保留原签名供既有调用与契约测试使用。
func eligibleWorkshopSKU(order *workshopOrder, sku workshopSKU) error {
	if err := eligibleWorkshopOrder(order); err != nil {
		return err
	}
	return eligibleWorkshopOrderSKU(sku)
}

type WorkshopShop struct {
	ID   workshopID `json:"merchantId"`
	Name string     `json:"shopName"`
}
type workshopIdentity struct {
	UID   workshopID     `json:"uid"`
	Shops []WorkshopShop `json:"merchants"`
}
type WorkshopQRView struct {
	Key       string `json:"key"`
	Image     string `json:"image"`
	ExpiresAt int64  `json:"expires_at"`
}
type workshopPoll struct {
	Status string
	Cookie string
}

// 客户端使用独立CookieJar；不使用music-lib的全局登录实例，避免不同店铺互相覆盖。
// 商家订单在 shop.bilibili.com，工坊商品列表/详情在 mall.bilibili.com，两者同源策略不同，站点分开保存。
type workshopClient struct {
	http                          *http.Client
	shopURL, mallURL, passportURL string
	// apiURL 主站公开接口（用户名片等）。
	apiURL string
	// imageHTTP 转存商品图片专用：只连公网地址（每一跳在拨号时校验），每次重定向都重新校验图片主机白名单。
	imageHTTP *http.Client
}

func newWorkshopClient() *workshopClient {
	return &workshopClient{http: &http.Client{Timeout: 20 * time.Second}, shopURL: "https://shop.bilibili.com", mallURL: "https://mall.bilibili.com", passportURL: "https://passport.bilibili.com", apiURL: "https://api.bilibili.com",
		imageHTTP: newWorkshopImageClient()}
}

// newWorkshopImageClient 下载 B 站商品图片的客户端：httpx.NewSafeClient（拒绝环回 / 内网 / 链路本地等地址，
// 对每一跳和 DNS 重绑定都生效），重定向改用 workshopImageRedirect。
func newWorkshopImageClient() *http.Client {
	cl := httpx.NewSafeClient(20 * time.Second)
	cl.CheckRedirect = workshopImageRedirect
	return cl
}

var errWorkshopImageRedirect = errors.New("B站图片重定向到了不允许的地址")

// workshopImageRedirect 重定向的每一跳都必须仍是 https 的 B 站图片主机（workshopImage 白名单），不允许降级到 http，最多 3 跳。
func workshopImageRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 3 {
		return errors.New("B站图片重定向次数过多")
	}
	if req.URL == nil || req.URL.Scheme != "https" || workshopImage(req.URL.String()) == "" {
		return errWorkshopImageRedirect
	}
	return nil
}
func (c *workshopClient) request(ctx context.Context, client *http.Client, site, method, endpoint string, body any) ([]byte, *http.Response, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", site+"/")
	req.Header.Set("Origin", site)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, errors.New("B站连接失败，请稍后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, resp, fmt.Errorf("B站接口暂不可用（HTTP %d）", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return raw, resp, err
}
func (c *workshopClient) cookieClient(cookie, site string) *http.Client {
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(site)
	req := &http.Request{Header: http.Header{"Cookie": []string{cookie}}}
	jar.SetCookies(u, req.Cookies())
	return &http.Client{Timeout: 20 * time.Second, Transport: c.http.Transport, Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
}
func (c *workshopClient) createQR(ctx context.Context) (*WorkshopQRView, error) {
	raw, _, err := c.request(ctx, c.http, c.shopURL, "GET", c.passportURL+"/x/passport-login/web/qrcode/generate", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Code *int `json:"code"`
		Data struct {
			URL string `json:"url"`
			Key string `json:"qrcode_key"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil || *res.Code != 0 || res.Data.Key == "" || res.Data.URL == "" {
		return nil, errors.New("获取B站二维码失败")
	}
	png, err := qrcode.Encode(res.Data.URL, qrcode.Medium, 280)
	if err != nil {
		return nil, err
	}
	return &WorkshopQRView{Key: res.Data.Key, Image: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), ExpiresAt: time.Now().Add(3 * time.Minute).Unix()}, nil
}
func (c *workshopClient) pollQR(ctx context.Context, key string) (*workshopPoll, error) {
	raw, resp, err := c.request(ctx, c.http, c.shopURL, "GET", c.passportURL+"/x/passport-login/web/qrcode/poll?qrcode_key="+url.QueryEscape(key), nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Code *int `json:"code"`
		Data struct {
			Code *int `json:"code"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil || *res.Code != 0 || res.Data.Code == nil {
		return nil, errors.New("B站扫码接口响应无效")
	}
	result := &workshopPoll{}
	switch *res.Data.Code {
	case 86101:
		result.Status = "waiting"
	case 86090:
		result.Status = "scanned"
	case 86038:
		result.Status = "expired"
	case 0:
		result.Status = "success"
		parts := []string{}
		for _, cookie := range resp.Cookies() {
			parts = append(parts, cookie.Name+"="+cookie.Value)
		}
		result.Cookie = strings.Join(parts, "; ")
		if result.Cookie == "" {
			return nil, errors.New("扫码成功但未返回登录会话，请重新扫码")
		}
	default:
		return nil, errors.New("B站扫码失败，请刷新二维码")
	}
	return result, nil
}
func (c *workshopClient) identity(ctx context.Context, cookie string) (*workshopIdentity, error) {
	raw, _, err := c.request(ctx, c.cookieClient(cookie, c.shopURL), c.shopURL, "GET", c.shopURL+"/mall-merchant-portal/user/info", nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Code *int             `json:"code"`
		Data workshopIdentity `json:"data"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil || *res.Code != 0 || res.Data.UID == "" {
		return nil, errors.New("无法读取B站商家账号，请重新扫码并确认已开通小店")
	}
	return &res.Data, nil
}
func (c *workshopClient) selectShop(ctx context.Context, cookie, shopID string) (string, error) {
	client := c.cookieClient(cookie, c.shopURL)
	raw, _, err := c.request(ctx, client, c.shopURL, "POST", c.shopURL+"/mall-merchant-items/user/shop/login", map[string]string{"bindShopId": shopID})
	if err != nil {
		return "", err
	}
	var res struct {
		Code *int `json:"code"`
	}
	if json.Unmarshal(raw, &res) != nil || res.Code == nil || *res.Code != 0 {
		return "", errors.New("登录B站店铺失败，请确认商家资格")
	}
	u, _ := url.Parse(c.shopURL)
	parts := []string{}
	for _, v := range client.Jar.Cookies(u) {
		parts = append(parts, v.Name+"="+v.Value)
	}
	return strings.Join(parts, "; "), nil
}

// order 不带重新选店的小店查单（只有 Cookie、没有账号上下文时用）。
func (c *workshopClient) order(ctx context.Context, cookie, id string) (*workshopOrder, error) {
	return c.orderS(ctx, &shopSession{Cookie: cookie, refreshed: true}, id)
}

// probe 核查订单接口是否可用，而不只检查B站账号是否登录。
// 优先工坊新接口，失败再回退旧的商家订单接口——粘贴的 Cookie 未必走过小店选店流程。
func (c *workshopClient) probe(ctx context.Context, cookie string) error {
	if err := c.probeUp(ctx, cookie); err == nil {
		return nil
	}
	return c.probeMerchant(ctx, cookie)
}

// probeMerchant 小店订单接口探活（不带重新选店）。
func (c *workshopClient) probeMerchant(ctx context.Context, cookie string) error {
	return c.probeMerchantS(ctx, &shopSession{Cookie: cookie, refreshed: true})
}
