// Package aliyuncaptcha 阿里云验证码 2.0 服务端校验（VerifyIntelligentCaptcha）。
//
// 流程：前端 initAliyunCaptcha 验证通过后拿到 captchaVerifyParam，原样随业务请求
// 提交；服务端在执行业务（这里是发短信）之前调本接口确认，通过才放行。
//
// 容灾（阿里云文档要求）：接口调用异常（网络超时、服务不可用）默认放行，保障业务可用。
// 但 4xx 类错误（AccessKey 错误、无权限、参数错误）属于配置问题，放行等于人机验证
// 形同虚设且无人察觉，所以这类错误按「不通过」处理，并把原因带出去便于排查。
package aliyuncaptcha

import (
	"context"
	"errors"
	"fmt"
	"strings"

	captcha "github.com/alibabacloud-go/captcha-20230305/client"
	openapiutil "github.com/alibabacloud-go/darabonba-openapi/v2/utils"
	"github.com/alibabacloud-go/tea/dara"
	"github.com/alibabacloud-go/tea/tea"
)

var (
	// ErrRejected 人机验证未通过（含重复提交、场景不匹配等）。
	ErrRejected = errors.New("人机验证未通过，请重试")
	// ErrMissing 开启了人机验证但请求没带验证参数。
	ErrMissing = errors.New("请先完成人机验证")
)

// Config 服务端校验所需参数。
type Config struct {
	AccessKeyID     string
	AccessKeySecret string
	SceneID         string
	// Region cn（中国内地，上海）或 sgp（新加坡），与前端 AliyunCaptchaConfig.region 一致。
	Region string
}

// Verifier 校验一次前端回传的 captchaVerifyParam。
type Verifier interface {
	// Verify 返回 nil 表示放行（包括接口异常时的容灾放行）；ErrMissing / ErrRejected /
	// 配置错误时返回非 nil。degraded 为 true 表示本次是容灾放行，调用方可记日志。
	Verify(ctx context.Context, param string) (degraded bool, err error)
}

// Endpoint 按区域返回服务端接入点。
func Endpoint(region string) string {
	if strings.TrimSpace(region) == "sgp" {
		return "captcha.ap-southeast-1.aliyuncs.com"
	}
	return "captcha.cn-shanghai.aliyuncs.com"
}

type client struct {
	api     *captcha.Client
	sceneID string
}

// New 构造阿里云校验器。
func New(cfg Config) (Verifier, error) {
	if strings.TrimSpace(cfg.AccessKeyID) == "" || strings.TrimSpace(cfg.AccessKeySecret) == "" || strings.TrimSpace(cfg.SceneID) == "" {
		return nil, errors.New("人机验证未配置完整（AccessKey 与场景ID必填）")
	}
	api, err := captcha.NewClient(&openapiutil.Config{
		AccessKeyId:     tea.String(strings.TrimSpace(cfg.AccessKeyID)),
		AccessKeySecret: tea.String(strings.TrimSpace(cfg.AccessKeySecret)),
		Endpoint:        tea.String(Endpoint(cfg.Region)),
		// 校验在发短信的请求链路上，不能让用户久等；超时即走容灾放行。
		ConnectTimeout: tea.Int(3000),
		ReadTimeout:    tea.Int(5000),
	})
	if err != nil {
		return nil, fmt.Errorf("初始化人机验证客户端失败: %w", err)
	}
	return &client{api: api, sceneID: strings.TrimSpace(cfg.SceneID)}, nil
}

func (c *client) Verify(ctx context.Context, param string) (bool, error) {
	param = strings.TrimSpace(param)
	if param == "" {
		return false, ErrMissing
	}
	resp, err := c.api.VerifyIntelligentCaptchaWithContext(ctx, &captcha.VerifyIntelligentCaptchaRequest{
		CaptchaVerifyParam: tea.String(param),
		// 带上服务端配置的场景ID，防止前端篡改场景（不一致时返回 F012）。
		SceneId: tea.String(c.sceneID),
	}, &dara.RuntimeOptions{})
	if err != nil {
		if isClientSideError(err) {
			return false, fmt.Errorf("人机验证服务配置有误: %v", err)
		}
		return true, nil
	}
	if resp == nil || resp.Body == nil || resp.Body.Result == nil || resp.Body.Result.VerifyResult == nil {
		// 响应结构异常视同服务不可用，按文档容灾放行。
		return true, nil
	}
	if !tea.BoolValue(resp.Body.Result.VerifyResult) {
		return false, ErrRejected
	}
	return false, nil
}

// isClientSideError 4xx：请求本身有问题（AK 错、无权限、参数错），重试也不会好。
func isClientSideError(err error) bool {
	var te *tea.SDKError
	if errors.As(err, &te) && te.StatusCode != nil {
		return *te.StatusCode >= 400 && *te.StatusCode < 500
	}
	var de *dara.SDKError
	if errors.As(err, &de) && de.StatusCode != nil {
		return *de.StatusCode >= 400 && *de.StatusCode < 500
	}
	var re dara.ResponseError
	if errors.As(err, &re) && re.GetStatusCode() != nil {
		return *re.GetStatusCode() >= 400 && *re.GetStatusCode() < 500
	}
	return false
}

// Fake 单测用：param == "pass" 通过，"down" 模拟服务异常（容灾放行），其余不通过。
type Fake struct{}

func (Fake) Verify(_ context.Context, param string) (bool, error) {
	switch strings.TrimSpace(param) {
	case "":
		return false, ErrMissing
	case "pass":
		return false, nil
	case "down":
		return true, nil
	}
	return false, ErrRejected
}
