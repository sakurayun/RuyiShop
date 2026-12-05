package provider

import (
	"context"
	"errors"
	"fmt"
	"image"
	"strings"

	allanwm "github.com/allanpk716/blind-watermark-go/watermark"

	"github.com/pointshop/backend/internal/model"
)

// allanpk716Provider 包装 github.com/allanpk716/blind-watermark-go。
//
// 该库的"密钥"是 mt19937 shuffle 种子（int），同时需要 mode（Fast/Normal）。
// payload 走 EmbedText/ExtractText（内部 string -> utf8 bytes -> bigInt -> binary string -> bits）。
//
// 注意：库内部 bigInt 在格式化为二进制时会丢前导 0 bit，导致同样字节数的不同字符串实际占用
// bit 数可能差 1~7。为了让 Extract 时能用一个**固定 bit 长度**调用，我们给 payload
// 前缀一个固定的多字节 UTF-8 字符 "À"（C3 80），其首字节 0xC3 高位为 1，bigInt 不会丢零。
// 这样任何 32 字符 hex audit_id 嵌入后的 bit 长度都恒为 (2 + 32) * 8 = 272。
const allanPayloadPrefix = "\xc3\x80" // "À" — UTF-8 首字节高位为 1，避免 bigInt 丢前导零

// allanMinSide 交给库处理的图片短边下限。库内部直接按宽高建矩阵（gonum 遇到 0 维直接 panic），
// 太小的图本来也装不下 272 bit，直接报错跳过。
const allanMinSide = 8

// errImageTooSmall 图片（或分块）太小，无法嵌入 / 提取。
var errImageTooSmall = errors.New("watermark: image too small")

func checkAllanBounds(img image.Image) error {
	if img == nil {
		return errImageTooSmall
	}
	b := img.Bounds()
	if b.Dx() < allanMinSide || b.Dy() < allanMinSide {
		return errImageTooSmall
	}
	return nil
}

// recoverAsError 第三方库在独立 goroutine 里跑：那里的 panic 不会被请求的 Recover 中间件接住，
// 会直接结束整个进程。转成错误送回调用方。
func recoverAsError(send func(error)) {
	if r := recover(); r != nil {
		send(fmt.Errorf("allanpk716: panic: %v", r))
	}
}

type allanpk716Provider struct{}

func init() { register(allanpk716Provider{}) }

func (allanpk716Provider) Name() string { return NameAllanpk716 }

// DefaultParams 用 ModeFast；够用且更快。BlockW/BlockH/D1/D2 在该 provider 不使用，恒填 0。
func (allanpk716Provider) DefaultParams() Params {
	return Params{Mode: allanwm.ModeFast}
}

func (allanpk716Provider) Embed(
	ctx context.Context,
	img image.Image,
	payload string,
	key *model.WatermarkKey,
) (image.Image, error) {
	if payload == "" {
		return nil, errors.New("watermark payload empty")
	}
	seed := int(key.Seed)
	if seed == 0 {
		seed = 1 // allan 库 seed=0 会跳过 shuffle，强制非零防止"密钥不私有"
	}
	mode := normalizeMode(key.Mode)
	wrapped := allanPayloadPrefix + payload
	type result struct {
		img image.Image
		err error
	}
	if err := checkAllanBounds(img); err != nil {
		return nil, err
	}
	ch := make(chan result, 1)
	go func() {
		defer recoverAsError(func(err error) { ch <- result{nil, err} })
		out, err := allanwm.EmbedText(img, wrapped, mode, seed)
		ch <- result{out, err}
	}()
	select {
	case r := <-ch:
		return r.img, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (allanpk716Provider) Extract(
	ctx context.Context,
	img image.Image,
	payloadCharLen int,
	key *model.WatermarkKey,
) (string, error) {
	if payloadCharLen <= 0 {
		return "", errors.New("watermark payloadCharLen must be > 0")
	}
	seed := int(key.Seed)
	if seed == 0 {
		seed = 1
	}
	mode := normalizeMode(key.Mode)
	// (前缀 2 字节 + payload N 字节) × 8 = wmLen bits
	wmLen := (len(allanPayloadPrefix) + payloadCharLen) * 8

	type result struct {
		s   string
		err error
	}
	if err := checkAllanBounds(img); err != nil {
		return "", err
	}
	ch := make(chan result, 1)
	go func() {
		defer recoverAsError(func(err error) { ch <- result{"", err} })
		out, err := allanwm.ExtractText(img, wmLen, mode, seed)
		ch <- result{out, err}
	}()
	var raw string
	var err error
	select {
	case r := <-ch:
		raw, err = r.s, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if err != nil {
		return "", err
	}
	// 必须以约定前缀开头，否则视为非本系统嵌入或密钥不匹配
	if !strings.HasPrefix(raw, allanPayloadPrefix) {
		return "", nil
	}
	return raw[len(allanPayloadPrefix):], nil
}

func normalizeMode(m int) int {
	if m == allanwm.ModeNormal {
		return allanwm.ModeNormal
	}
	return allanwm.ModeFast
}
