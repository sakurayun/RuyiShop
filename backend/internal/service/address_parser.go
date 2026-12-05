package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pointshop/backend/internal/pkg/httpx"
	rds "github.com/pointshop/backend/internal/redis"
)

// ErrAddressParserNotConfigured 后台没填 AppCode：直接拒绝，不调用上游。
var ErrAddressParserNotConfigured = errors.New("地址识别服务未配置")

// ErrAddressParseQuota 当天的识别次数（本人或全站）已用完：不调用上游。
var ErrAddressParseQuota = errors.New("今天的地址识别次数已用完，请手动填写")

// 地址识别每次都是一次付费的阿里云市场调用。每用户每分钟的窗口之外再加两道按天的额度，
// 计数在 Redis（跨重启、跨实例），无 Redis 时退回进程内计数（见 rds.WindowTake）。
const (
	addressParseUserDailyLimit = 200  // 每用户每天
	addressParseSiteDailyLimit = 2000 // 全站每天
)

// AddressParser 调用阿里云市场 smkddz "express_address/query" 接口对原始地址串做智能识别。
//
// 上游协议：
//
//	POST https://smkddz.market.alicloudapi.com/v2/express_address/query
//	Header: Authorization: APPCODE <app_code>
//	Body  : application/x-www-form-urlencoded   rawAddress=<原文>
//	Resp  : { code:200, success:true, data:{ data:{ name, phone, province, city, district, street, detail, address } } }
type AddressParser struct {
	settings *SettingService

	// 进程级简单速率限制：每用户 30 次/分钟
	mu      sync.Mutex
	buckets map[uint]*parserBucket
}

type parserBucket struct {
	winStart time.Time
	count    int
}

func NewAddressParser(settings *SettingService) *AddressParser {
	return &AddressParser{settings: settings, buckets: make(map[uint]*parserBucket)}
}

// CheckRateLimit 由 handler 在调用前检查；超限返回 error。
func (p *AddressParser) CheckRateLimit(userID uint) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, ok := p.buckets[userID]
	now := time.Now()
	if !ok || now.Sub(b.winStart) > time.Minute {
		p.buckets[userID] = &parserBucket{winStart: now, count: 1}
		return nil
	}
	if b.count >= 30 {
		return errors.New("解析过于频繁，请稍后再试")
	}
	b.count++
	return nil
}

// ParsedAddress 解析后的结构化数据。
type ParsedAddress struct {
	Name       string `json:"name"`
	Phone      string `json:"phone"`
	Province   string `json:"province"`
	City       string `json:"city"`
	District   string `json:"district"`
	Street     string `json:"street"`
	Detail     string `json:"detail"`
	Address    string `json:"address"`     // 上游拼接的完整地址（不含姓名/电话）
	RawAddress string `json:"raw_address"` // 上游回显
}

type aliResp struct {
	Code    int    `json:"code"`
	Msg     string `json:"msg"`
	Success bool   `json:"success"`
	Data    struct {
		Data struct {
			Name       string `json:"name"`
			Phone      string `json:"phone"`
			Province   string `json:"province"`
			City       string `json:"city"`
			District   string `json:"district"`
			Street     string `json:"street"`
			Detail     string `json:"detail"`
			Address    string `json:"address"`
			RawAddress string `json:"raw_address"`
		} `json:"data"`
	} `json:"data"`
}

// takeDailyQuota 占用本人与全站当天各一次额度；任何一个已满都不占用、返回 ErrAddressParseQuota。
func (p *AddressParser) takeDailyQuota(ctx context.Context, userID uint) error {
	day, ttl := rds.DayWindow(time.Now())
	ok, _ := rds.WindowTake(ctx,
		rds.Window{Key: fmt.Sprintf("pointshop:quota:addr-parse:u%d:%s", userID, day), Limit: addressParseUserDailyLimit, Window: ttl},
		rds.Window{Key: "pointshop:quota:addr-parse:all:" + day, Limit: addressParseSiteDailyLimit, Window: ttl},
	)
	if !ok {
		return ErrAddressParseQuota
	}
	return nil
}

// Parse 识别 userID 粘贴的地址。只有真正要调用上游时才占用每日额度（没配置凭据时不扣）。
func (p *AddressParser) Parse(ctx context.Context, userID uint, raw string) (*ParsedAddress, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("raw 不能为空")
	}
	cfg, err := p.settings.GetAddressParserConfig(ctx)
	if err != nil {
		return nil, err
	}
	if !cfg.Configured() {
		return nil, ErrAddressParserNotConfigured
	}
	if err := p.takeDailyQuota(ctx, userID); err != nil {
		return nil, err
	}

	form := url.Values{}
	form.Set("rawAddress", raw)
	req, err := http.NewRequestWithContext(ctx, "POST", cfg.Endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "APPCODE "+cfg.AppCode)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

	client := httpx.NewClient(time.Duration(cfg.TimeoutMS) * time.Millisecond)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("调用上游失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("上游返回 %d: %s", resp.StatusCode, string(body))
	}

	var ar aliResp
	if err := json.Unmarshal(body, &ar); err != nil {
		return nil, fmt.Errorf("解析上游响应失败: %w", err)
	}
	if !ar.Success || ar.Code != 200 {
		msg := ar.Msg
		if msg == "" {
			msg = "上游识别失败"
		}
		return nil, errors.New(msg)
	}
	d := ar.Data.Data
	return &ParsedAddress{
		Name:       d.Name,
		Phone:      d.Phone,
		Province:   d.Province,
		City:       d.City,
		District:   d.District,
		Street:     d.Street,
		Detail:     d.Detail,
		Address:    d.Address,
		RawAddress: d.RawAddress,
	}, nil
}
