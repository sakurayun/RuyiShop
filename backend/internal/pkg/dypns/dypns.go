package dypns

import (
	"context"
	"errors"
	"fmt"
	"strings"

	openapi "github.com/alibabacloud-go/darabonba-openapi/v2/client"
	dypnsapi "github.com/alibabacloud-go/dypnsapi-20170525/v3/client"
	"github.com/alibabacloud-go/tea/tea"

	"github.com/pointshop/backend/internal/config"
)

var (
	ErrNotConfigured = errors.New("短信服务未配置")
	ErrSendFailed    = errors.New("验证码发送失败")
	ErrCheckFailed   = errors.New("验证码校验失败")
)

// Client 短信认证客户端。生产走阿里云；测试注入 Fake。
type Client interface {
	Send(ctx context.Context, phone, scheme, templateCode string) error
	Check(ctx context.Context, phone, scheme, code string) (bool, error)
	// Configured 为 false 时不得调用阿里云；各场景应返回同一配置错误，避免按号枚举。
	Configured() bool
}

type aliyunClient struct {
	api      *dypnsapi.Client
	signName string
}

type disabledClient struct{}

func (disabledClient) Send(context.Context, string, string, string) error {
	return ErrNotConfigured
}
func (disabledClient) Check(context.Context, string, string, string) (bool, error) {
	return false, ErrNotConfigured
}
func (disabledClient) Configured() bool { return false }

func (c *aliyunClient) Configured() bool { return c != nil && c.api != nil }

func New(cfg config.Dypns) Client {
	if !cfg.Ready() {
		return disabledClient{}
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = "cn-hangzhou"
	}
	api, err := dypnsapi.NewClient(&openapi.Config{
		AccessKeyId:     tea.String(strings.TrimSpace(cfg.AccessKeyID)),
		AccessKeySecret: tea.String(strings.TrimSpace(cfg.AccessKeySecret)),
		RegionId:        tea.String(region),
		Endpoint:        tea.String("dypnsapi.aliyuncs.com"),
	})
	if err != nil {
		return disabledClient{}
	}
	return &aliyunClient{api: api, signName: strings.TrimSpace(cfg.SignName)}
}

func (c *aliyunClient) Send(_ context.Context, phone, scheme, templateCode string) error {
	req := &dypnsapi.SendSmsVerifyCodeRequest{
		PhoneNumber:      tea.String(phone),
		SignName:         tea.String(c.signName),
		TemplateCode:     tea.String(templateCode),
		TemplateParam:    tea.String(`{"code":"##code##","min":"5"}`),
		SchemeName:       tea.String(scheme),
		CountryCode:      tea.String("86"),
		CodeLength:       tea.Int64(6),
		ValidTime:        tea.Int64(300),
		Interval:         tea.Int64(120),
		DuplicatePolicy:  tea.Int64(1),
		CodeType:         tea.Int64(1),
		ReturnVerifyCode: tea.Bool(false),
	}
	resp, err := c.api.SendSmsVerifyCode(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSendFailed, err)
	}
	if resp == nil || resp.Body == nil || tea.StringValue(resp.Body.Code) != "OK" {
		msg := "unknown"
		if resp != nil && resp.Body != nil {
			msg = tea.StringValue(resp.Body.Message)
			if msg == "" {
				msg = tea.StringValue(resp.Body.Code)
			}
		}
		return fmt.Errorf("%w: %s", ErrSendFailed, msg)
	}
	return nil
}

func (c *aliyunClient) Check(_ context.Context, phone, scheme, code string) (bool, error) {
	req := &dypnsapi.CheckSmsVerifyCodeRequest{
		PhoneNumber: tea.String(phone),
		VerifyCode:  tea.String(code),
		SchemeName:  tea.String(scheme),
		CountryCode: tea.String("86"),
	}
	resp, err := c.api.CheckSmsVerifyCode(req)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrCheckFailed, err)
	}
	if resp == nil || resp.Body == nil {
		return false, ErrCheckFailed
	}
	if tea.StringValue(resp.Body.Code) != "OK" {
		return false, nil
	}
	if resp.Body.Model == nil {
		return false, nil
	}
	return tea.StringValue(resp.Body.Model.VerifyResult) == "PASS", nil
}
