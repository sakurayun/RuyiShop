package provider

import (
	"context"
	"image"
	"sync"

	wm "github.com/yyyoichi/watermark_zero"
	wmmark "github.com/yyyoichi/watermark_zero/mark"

	"github.com/pointshop/backend/internal/model"
)

// yyyoichiProvider 包装 github.com/yyyoichi/watermark_zero。
//
// 该库的"密钥"是 mark.WithGolay(seed) 的 int64 shuffle 种子；
// 嵌入器还需要 BlockShape 和 D1D2 两组配置，匹配 watermark_keys 表里同名字段。
type yyyoichiProvider struct{}

func init() { register(yyyoichiProvider{}) }

func (yyyoichiProvider) Name() string { return NameYyyoichi }

// DefaultParams 与 README 推荐值保持一致；适合 720p+ 商品图。
func (yyyoichiProvider) DefaultParams() Params {
	return Params{BlockW: 8, BlockH: 8, D1: 36, D2: 20}
}

// yyyoichiCfgKey 是 wm.New 的"配置指纹"。watermark_zero 的 *Watermark 是无状态配置结构，
// 同一参数实例可被多 goroutine 共享调用（每次 Embed 会用入参 src 做局部计算）。
type yyyoichiCfgKey struct {
	BlockW, BlockH, D1, D2 int
}

// 不用 sync.Pool：Pool 假设条目可被回收，而我们想"长期保留"已构造的 *Watermark。
// sync.Map 在低 cardinality（参数组合通常 ≤ 几种）下 read 路径无锁，正好契合。
var yyyoichiWmCache sync.Map // map[yyyoichiCfgKey]*wm.Watermark

func yyyoichiResolve(key *model.WatermarkKey) (*wm.Watermark, error) {
	k := yyyoichiCfgKey{
		BlockW: safePos(key.BlockW, 8),
		BlockH: safePos(key.BlockH, 8),
		D1:     safePos(key.D1, 36),
		D2:     safePos(key.D2, 20),
	}
	if v, ok := yyyoichiWmCache.Load(k); ok {
		return v.(*wm.Watermark), nil
	}
	w, err := wm.New(
		wm.WithBlockShape(k.BlockW, k.BlockH),
		wm.WithD1D2(k.D1, k.D2),
	)
	if err != nil {
		return nil, err
	}
	// LoadOrStore 处理并发 miss → 多协程同时 wm.New 的胜出者归一化。
	if actual, loaded := yyyoichiWmCache.LoadOrStore(k, w); loaded {
		return actual.(*wm.Watermark), nil
	}
	return w, nil
}

func (yyyoichiProvider) Embed(
	ctx context.Context,
	img image.Image,
	payload string,
	key *model.WatermarkKey,
) (image.Image, error) {
	w, err := yyyoichiResolve(key)
	if err != nil {
		return nil, err
	}
	m := wmmark.NewString(payload, wmmark.WithGolay(key.Seed))
	return w.Embed(ctx, img, m)
}

func (yyyoichiProvider) Extract(
	ctx context.Context,
	img image.Image,
	payloadCharLen int,
	key *model.WatermarkKey,
) (string, error) {
	w, err := yyyoichiResolve(key)
	if err != nil {
		return "", err
	}
	// payloadCharLen 是字符数（ASCII，1 字节/字符），mark 接受 bit 数 = char × 8
	ex := wmmark.NewExtract(payloadCharLen*8, wmmark.WithGolay(key.Seed))
	dec, err := w.Extract(ctx, img, ex)
	if err != nil {
		return "", err
	}
	return dec.DecodeToString(), nil
}

// safePos 兜底：旧迁移上来的行可能 0 值，给一个合理默认。
func safePos(v, def int) int {
	if v <= 0 {
		return def
	}
	return v
}
