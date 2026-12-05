// Package provider 抽象掉具体的频域盲水印库，让 watermark Service 可以同时
// 支持 yyyoichi/watermark_zero 与 allanpk716/blind-watermark-go。
//
// 任何一条 watermark_keys 行都通过 .Provider 字段自描述了它该用哪个库，
// Service 在 Embed/Extract 时只读 key 行的 Provider 找对应实现，不读全局配置。
package provider

import (
	"context"
	"errors"
	"image"

	"github.com/pointshop/backend/internal/model"
)

// Name 常量。新增 provider 时在这里登记并在 init() 注册。
const (
	NameYyyoichi   = "yyyoichi"
	NameAllanpk716 = "allanpk716"
)

// DefaultProvider 是新环境第一次 bootstrap 自动选择的 provider。
const DefaultProvider = NameAllanpk716

// ErrUnknownProvider 未知 provider 名（来自 RotateOpts 或 db 中的脏数据）。
var ErrUnknownProvider = errors.New("unknown watermark provider")

// Params 由 provider 自行决定如何填充 watermark_keys 行的私有字段。
// Seed 在外层（Service.RotateKey）已经随机出来，这里 provider 只填补充字段。
type Params struct {
	BlockW int
	BlockH int
	D1     int
	D2     int
	Mode   int
}

// Provider 接口：一种盲水印库的最小契约。
type Provider interface {
	// Name 返回 provider 名（"yyyoichi" / "allanpk716"），用于密钥行 tag。
	Name() string

	// DefaultParams 返回新建该 provider 密钥时填入 watermark_keys 的私有参数。
	DefaultParams() Params

	// Embed 把 payload 字符串作为水印嵌入图。payload 假定已经是合法 ASCII（实现里不做编码转换）。
	Embed(ctx context.Context, img image.Image, payload string, key *model.WatermarkKey) (image.Image, error)

	// Extract 在已知"原始 payload 字符长度"的前提下提取并返回字符串。
	// 字符长度统一以 ASCII 字节数计；提取出的字符串需要由调用方进一步校验合法性。
	Extract(ctx context.Context, img image.Image, payloadCharLen int, key *model.WatermarkKey) (string, error)
}

// registry 由 init() 填入；外部只读。
var registry = make(map[string]Provider, 2)

// register 注册一个 provider。重复注册会直接 panic（程序启动期错误）。
func register(p Provider) {
	if _, dup := registry[p.Name()]; dup {
		panic("watermark provider already registered: " + p.Name())
	}
	registry[p.Name()] = p
}

// Get 取 provider；name 为空字符串视为未知。
func Get(name string) (Provider, error) {
	p, ok := registry[name]
	if !ok {
		return nil, ErrUnknownProvider
	}
	return p, nil
}

// AllNames 返回已注册 provider 名列表（顺序固定，便于前端展示稳定）。
func AllNames() []string {
	out := make([]string, 0, len(registry))
	// 固定顺序：先列已知常量，未知的按字母序追加，避免 map 迭代抖动
	known := []string{NameAllanpk716, NameYyyoichi, NameFMT, NameFFTSync}
	seen := make(map[string]struct{}, len(known))
	for _, n := range known {
		if _, ok := registry[n]; ok {
			out = append(out, n)
			seen[n] = struct{}{}
		}
	}
	for n := range registry {
		if _, dup := seen[n]; dup {
			continue
		}
		out = append(out, n)
	}
	return out
}
