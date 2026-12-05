// Package watermark 在 HTTP 响应阶段为图片实时嵌入频域盲水印。
//
// 设计要点：
//   - 原图磁盘只存一份，下载时按 (file_scene.WatermarkEnabled && global.enabled && image/*)
//     的判定决定是否在响应级嵌入水印；嵌入产物不持久化。
//   - 真正写入图像的载荷只是一段 32 字符 hex AuditID，对应一行 watermark_audits，
//     行里保存 username / bili_uid / scene / extra 等溯源字段。
//   - "密钥"是 watermark_zero/mark.WithGolay(seed) 的 int64 seed，
//     永不通过 REST 暴露；轮换时旧密钥保留以便用历史密钥解码被盗图。
package watermark

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service/watermark/align"
	"github.com/pointshop/backend/internal/service/watermark/feature"
	"github.com/pointshop/backend/internal/service/watermark/imgdecode"
	"github.com/pointshop/backend/internal/service/watermark/prnu"
	"github.com/pointshop/backend/internal/service/watermark/provider"
	"github.com/pointshop/backend/internal/service/watermark/regional"
	"github.com/pointshop/backend/internal/service/watermark/tile"
	"github.com/pointshop/backend/internal/service/watermark/video"
	"github.com/pointshop/backend/internal/service/watermark/visible"
)

// AuditIDLen 嵌入图中的审计 ID 长度（hex 字符数）。
//   - 16 字节随机 -> 32 hex chars
const (
	AuditIDLen      = 32
	auditIDByteLen  = AuditIDLen / 2
	defaultJpegQ    = 92
	defaultCacheTTL = 60 * time.Second
)

// Config 由 system_settings.watermark.freq 反序列化而来。
type Config struct {
	Enabled         bool `json:"enabled"`
	CacheEnabled    bool `json:"cache_enabled"`
	CacheTTLSeconds int  `json:"cache_ttl_seconds"`
	JPEGQuality     int  `json:"jpeg_quality"`
	// TileGrid 分块重复嵌入栅格："1x1" 不分块；"2x2" 4 块（默认）；"3x3" 9 块。
	// 配置改了不会回填老 key；新轮换的 key 才会按这个栅格嵌入。
	TileGrid string `json:"tile_grid"`
	// Visible 可见水印（明水印）子配置；与外层 Enabled 是 OR 关系：
	// 任一开关 + scene.WatermarkEnabled 为真即触发解码-编码链路。
	Visible VisibleConfig `json:"visible"`
	// Fixed 固定文字水印子配置。文字对所有用户一致 → 产物字节级一致 →
	// 当某场景仅启用固定水印（无暗水印、无 per-user 明水印）时，下载链路可输出
	// public/private + max-age + ETag，让 CDN/浏览器缓存并支持 304，节省带宽。
	Fixed FixedConfig `json:"fixed"`
}

// VisibleConfig 明水印参数。所有字段均带默认值，缺省即可工作。
type VisibleConfig struct {
	Enabled  bool    `json:"enabled"`
	FontPath string  `json:"font_path"`
	FontSize float64 `json:"font_size"` // px；0 = 按图片短边自适应
	Opacity  int     `json:"opacity"`   // 0-100；默认 28
	Angle    float64 `json:"angle"`     // 度；默认 -30
	// Template 占位符：{username} {uid} {time} {ip}
	Template string `json:"template"`
}

// FixedConfig 固定文字水印参数。文字为字面量（不解析 per-user 占位符），
// 因此渲染结果与访问者无关，可被 CDN 缓存。
type FixedConfig struct {
	Enabled  bool    `json:"enabled"`
	Text     string  `json:"text"`      // 固定文字字面量，多行用 \n
	FontPath string  `json:"font_path"` // embed:misans / embed:douyin / 磁盘路径
	FontSize float64 `json:"font_size"` // px；0 = 按图片短边自适应
	Color    string  `json:"color"`     // #RRGGBB / #RRGGBBAA；默认 #FFFFFF
	Opacity  int     `json:"opacity"`   // 0-100；默认 28
	Angle    float64 `json:"angle"`     // 度；默认 -30
	SpacingX int     `json:"spacing_x"` // tile 横向额外间隔；0 = 自适应
	SpacingY int     `json:"spacing_y"` // tile 纵向额外间隔；0 = 自适应

	StrokeWidth int    `json:"stroke_width"` // 描边宽度 px；0 = 不描边
	StrokeColor string `json:"stroke_color"` // #RRGGBB；默认 #000000

	Shadow  FixedShadowConfig  `json:"shadow"`
	Distort FixedDistortConfig `json:"distortion"`
}

// FixedShadowConfig 固定水印投影参数。
type FixedShadowConfig struct {
	Enabled bool   `json:"enabled"`
	Dx      int    `json:"dx"`      // 横向偏移 px
	Dy      int    `json:"dy"`      // 纵向偏移 px
	Blur    int    `json:"blur"`    // 模糊半径 px；clamp [0,64]
	Color   string `json:"color"`   // #RRGGBB；默认 #000000
	Opacity int    `json:"opacity"` // 0-100；默认 50
}

// FixedDistortConfig 固定水印正弦扭曲参数。
type FixedDistortConfig struct {
	Enabled    bool    `json:"enabled"`
	Amplitude  float64 `json:"amplitude"`  // 位移幅度 px
	Wavelength float64 `json:"wavelength"` // 波长 px；需 > 0
}

// ApplyDefaults 给空字段填默认值（sane defaults）。
func (c *Config) ApplyDefaults() {
	if c.CacheTTLSeconds <= 0 {
		c.CacheTTLSeconds = int(defaultCacheTTL / time.Second)
	}
	if c.JPEGQuality <= 0 || c.JPEGQuality > 100 {
		c.JPEGQuality = defaultJpegQ
	}
	if c.TileGrid == "" {
		c.TileGrid = "2x2"
	}
	c.Visible.applyDefaults()
	c.Fixed.applyDefaults()
}

// applyDefaults 给固定水印空字段填默认值。
func (f *FixedConfig) applyDefaults() {
	if f.Opacity <= 0 || f.Opacity > 100 {
		f.Opacity = 28
	}
	if f.Angle == 0 {
		f.Angle = -30
	}
	if strings.TrimSpace(f.Color) == "" {
		f.Color = "#FFFFFF"
	}
	if strings.TrimSpace(f.StrokeColor) == "" {
		f.StrokeColor = "#000000"
	}
	if f.StrokeWidth < 0 {
		f.StrokeWidth = 0
	}
	if strings.TrimSpace(f.Text) == "" {
		f.Text = "© 示例水印"
	}
	if f.FontPath == "" {
		f.FontPath = visible.EmbedFontDefault
	}
	// 投影默认
	if strings.TrimSpace(f.Shadow.Color) == "" {
		f.Shadow.Color = "#000000"
	}
	if f.Shadow.Opacity <= 0 || f.Shadow.Opacity > 100 {
		f.Shadow.Opacity = 50
	}
	if f.Shadow.Blur < 0 {
		f.Shadow.Blur = 0
	}
	if f.Shadow.Blur > 64 {
		f.Shadow.Blur = 64
	}
	// 扭曲：启用但波长非法 → 关闭，防除零。
	if f.Distort.Enabled && f.Distort.Wavelength <= 0 {
		f.Distort.Enabled = false
	}
}

// version 用配置内容 + 影响产物字节的编码参数（JPEG 质量）派生 16 hex 稳定版本号，
// 用于缓存键与 ETag。json.Marshal 字段顺序固定 → 结果确定；任一输入变化 → 版本即变 →
// 浏览器/CDN 的旧 ETag 不再匹配、自动重取（否则改 jpeg_quality 后产物变了但 ETag 不变会误返 304）。
func (f FixedConfig) version(jpegQuality int) string {
	b, _ := json.Marshal(f)
	h := sha256.New()
	h.Write(b)
	h.Write([]byte(fmt.Sprintf("|q=%d", jpegQuality)))
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

// toOptions 把 FixedConfig 映射为 visible.Options（解析 hex、换算不透明度）。
// size 为最终字号（0 时调用方需先按短边自适应算好再传入）。
func (f FixedConfig) toOptions(size float64) visible.Options {
	// 描边色强制不透明：描边透明度无意义（renderTextTile 内部一律按满 alpha 画），
	// 且避免 "#RRGGBB00" 解析成零值 NRGBA{} 后误入 Render 的「StrokeColor 零值 = 旧默认 1px 黑边」
	// 兼容分支（那会让用户设的 StrokeWidth=0 被强制改回 1px 黑边）。
	strokeCol := parseHexColor(f.StrokeColor, color.NRGBA{0, 0, 0, 255})
	strokeCol.A = 255
	opts := visible.Options{
		Text:     f.Text,
		Color:    parseHexColor(f.Color, color.NRGBA{255, 255, 255, 255}),
		Opacity:  uint8(clampRange(f.Opacity, 0, 100) * 255 / 100),
		AngleDeg: f.Angle,
		FontSize: size,
		SpacingX: f.SpacingX,
		SpacingY: f.SpacingY,
		// 让 Render 用 StrokeWidth 真正控制（含 0 = 不描边）。
		StrokeWidth: f.StrokeWidth,
		StrokeColor: strokeCol,
	}
	if f.Shadow.Enabled {
		opts.Shadow = visible.ShadowOptions{
			Enabled: true,
			Dx:      f.Shadow.Dx,
			Dy:      f.Shadow.Dy,
			Blur:    f.Shadow.Blur,
			Color:   parseHexColor(f.Shadow.Color, color.NRGBA{0, 0, 0, 255}),
			Opacity: uint8(clampRange(f.Shadow.Opacity, 0, 100) * 255 / 100),
		}
	}
	if f.Distort.Enabled && f.Distort.Wavelength > 0 {
		opts.Distort = visible.DistortOptions{
			Amplitude:  f.Distort.Amplitude,
			Wavelength: f.Distort.Wavelength,
		}
	}
	return opts
}

// clampRange 把 v 限制在 [lo,hi]。
func clampRange(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// parseHexColor 解析 #RGB / #RRGGBB / #RRGGBBAA（# 可省略），失败返回 def。
// 返回的 NRGBA 始终带 alpha（缺省 255）。
func parseHexColor(s string, def color.NRGBA) color.NRGBA {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "#")
	switch len(s) {
	case 3: // RGB → RRGGBB
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	case 6, 8:
	default:
		return def
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return def
	}
	if len(s) == 6 {
		return color.NRGBA{
			R: uint8(v >> 16),
			G: uint8(v >> 8),
			B: uint8(v),
			A: 255,
		}
	}
	return color.NRGBA{
		R: uint8(v >> 24),
		G: uint8(v >> 16),
		B: uint8(v >> 8),
		A: uint8(v),
	}
}

func (v *VisibleConfig) applyDefaults() {
	if v.Opacity <= 0 || v.Opacity > 100 {
		v.Opacity = 28
	}
	if v.Angle == 0 {
		v.Angle = -30
	}
	if v.Template == "" {
		v.Template = "{username} #{uid}\n{time}"
	}
}

// parseTileGrid 把 "NxM" 解析成 (N, M)，非法值退回 (1,1)。
//
// 支持范围 1-8（4096px 大图最多切到 8×8 = 64 块，每块 512px 仍够 DCT/DWT 嵌入）。
// 实际嵌入时再走 tile.SmartGrid 智能降级——若某次嵌入图片太小，自动退到更粗的栅格。
func parseTileGrid(s string) (int, int) {
	var n, m int
	if _, err := fmt.Sscanf(strings.ToLower(strings.TrimSpace(s)), "%dx%d", &n, &m); err != nil {
		return 1, 1
	}
	if n < 1 || n > 8 || m < 1 || m > 8 {
		return 1, 1
	}
	return n, m
}

// Accessor 描述发起本次访问的人。匿名访问时 UserID==0、Username/BiliUID 为空。
type Accessor struct {
	UserID    uint
	Username  string
	BiliUID   string
	IP        string
	UserAgent string
}

// VerifyHit 后台校验被盗图时返回的命中详情。
type VerifyHit struct {
	AuditID  string         `json:"audit_id"`
	UserID   uint           `json:"user_id"`
	Username string         `json:"username"`
	BiliUID  string         `json:"bili_uid"`
	FileID   uint           `json:"file_id"`
	Scene    string         `json:"scene_code"`
	Extra    map[string]any `json:"extra"`
	KeyID    uint           `json:"key_id"`
	Provider string         `json:"provider"`
	IP       string         `json:"access_ip"`
	UA       string         `json:"user_agent"`
	At       time.Time      `json:"at"`
	Raw      map[string]any `json:"-"`
}

// settingFetcher 抽象出 settings.GetJSON 以避免循环依赖（service 层 → service 子包）。
type settingFetcher interface {
	GetJSON(ctx context.Context, key string, out any) error
	Set(ctx context.Context, key string, value any, operator uint, description string) error
}

// Service 水印模块入口。线程安全。
type Service struct {
	db       *gorm.DB
	settings settingFetcher
	cache    *cache
	visible  *visible.Loader // 可选；nil 则不启用明水印
}

// New 构造水印 Service。settings 用来读 watermark.freq 配置。
func New(db *gorm.DB, settings settingFetcher) *Service {
	return &Service{db: db, settings: settings, cache: newCache()}
}

// AttachVisible 注入明水印字体加载器。nil 表示禁用明水印。
// 配置中 visible.font_path 变化时会通过 SetPath 同步给 loader。
func (s *Service) AttachVisible(l *visible.Loader) { s.visible = l }

// VisibleAvailable 反映是否已挂载字体加载器；前端用以判断"明水印能否启用"。
func (s *Service) VisibleAvailable() bool { return s.visible != nil }

// PreviewVisible 在内存合成的渐变背景上即时叠加明水印，返回 PNG 字节流。
// 用于后台"明水印效果预览"——不依赖任何真实文件，不写盘。
func (s *Service) PreviewVisible(vc VisibleConfig, a Accessor, width, height int) ([]byte, error) {
	(&vc).applyDefaults()
	bg := previewBackground(width, height)
	rendered, ok := s.renderVisible(bg, vc, a)
	if !ok {
		return nil, fmt.Errorf("visible watermark not available (font?)")
	}
	out, err := encodeImage(rendered, "image/png", 0)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PreviewFixed 在内存渐变背景上即时叠加固定文字水印，返回 PNG 字节流。
// 用于后台「固定水印效果预览」——不依赖任何真实文件，不写盘，不依赖访问者身份。
func (s *Service) PreviewFixed(fc FixedConfig, width, height int) ([]byte, error) {
	(&fc).applyDefaults()
	bg := previewBackground(width, height)
	rendered, ok := s.renderFixed(bg, fc)
	if !ok {
		return nil, fmt.Errorf("fixed watermark not available (font?)")
	}
	out, err := encodeImage(rendered, "image/png", 0)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// previewBackground 合成浅蓝→浅紫竖向渐变背景，便于对比浅色水印。尺寸 clamp 到 [*,1600]。
func previewBackground(width, height int) *image.NRGBA {
	if width <= 0 {
		width = 640
	}
	if height <= 0 {
		height = 360
	}
	if width > 1600 {
		width = 1600
	}
	if height > 1600 {
		height = 1600
	}
	bg := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		t := float64(y) / float64(height-1)
		r := uint8(140 + 80*t)
		g := uint8(170 - 30*t)
		b := uint8(220 - 40*t)
		for x := 0; x < width; x++ {
			bg.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return bg
}

// LoadConfig 读全局水印配置（可能不存在 → 返回零值默认禁用）。
func (s *Service) LoadConfig(ctx context.Context) (Config, error) {
	cfg := Config{}
	if err := s.settings.GetJSON(ctx, model.SettingKeyWatermark, &cfg); err != nil {
		// 不存在视为 disabled
		if isNotFound(err) {
			return Config{}, nil
		}
		return Config{}, err
	}
	cfg.ApplyDefaults()
	return cfg, nil
}

// EnsureDefaultVisibleFont 启动期一次性预设：把 system_settings[watermark.freq] 行里
// visible.font_path 写成内嵌字体标识 embed:misans，让管理员勾上"启用明水印"开关后开箱即用。
//
// 行为：
//   - 配置完全不存在 → 直接 Set 一份"明水印禁用、字体已就位"的默认行；
//   - 配置存在但 visible.font_path 为空 → 仅补 font_path 字段，不动其它字段；
//   - 配置存在且已自定义 font_path（含磁盘路径或其它 embed:*）→ 不动。
//
// 注意：此函数应该在 boot 期同步调用一次；幂等。
func (s *Service) EnsureDefaultVisibleFont(ctx context.Context) error {
	cfg := Config{}
	err := s.settings.GetJSON(ctx, model.SettingKeyWatermark, &cfg)
	switch {
	case err == nil:
		if strings.TrimSpace(cfg.Visible.FontPath) != "" {
			return nil // 已自定义，尊重运维选择
		}
	case isNotFound(err):
		// 首启：用全默认（明水印关闭）行做底
		cfg = Config{}
	default:
		return err
	}
	cfg.ApplyDefaults()
	cfg.Visible.FontPath = visible.EmbedFontDefault
	// operator=0 表示"系统自动写入"；description 落到 system_settings 行里便于审计追溯。
	return s.settings.Set(ctx, model.SettingKeyWatermark, cfg, 0, "首启自动预设：明水印默认字体 = 内嵌 MiSans VF")
}

// SaveConfig 写全局水印配置。开启时若库中无活跃密钥，自动 bootstrap 一条。
func (s *Service) SaveConfig(ctx context.Context, cfg Config, operator uint) error {
	cfg.ApplyDefaults()
	if err := s.settings.Set(ctx, model.SettingKeyWatermark, cfg, operator, "频域盲水印总开关与缓存配置"); err != nil {
		return err
	}
	if cfg.Enabled {
		_, err := s.ensureActiveKey(ctx, operator)
		if err != nil {
			return err
		}
	}
	// 配置变更后清缓存（否则可能继续返回旧的开关下生成的图）
	s.cache.Purge()
	return nil
}

// MaybeEmbed 是 file 下载链路上的入口。
//
// 决策：
//  1. 全局开关关 → 透传
//  2. file_scene.watermark_enabled=false → 透传
//  3. mime 不是 image/png 或 image/jpeg → 透传
//  4. 没有活跃密钥 → 透传 + 后端 log（上层调用方记）
//  5. 解码图失败 / 图过小 → 透传，错误返回 nil（不要把 5xx 返回给前台）
//
// 返回的 ReadCloser 由调用方 Close。
//
// rawCloser 由本函数内部 Copy 完后立即关闭——调用方仍持有对原 rc 的引用，
// 因此调用方应当在拿到 (out, _) 后**不再使用** rc，由本函数负责其生命周期。
// WouldEmbed 这次下载会不会加水印（与 MaybeEmbed 同一套开关判断，不读文件内容）。
// 会加水印的文件不能 302 到 CDN 上的原文件，必须由服务端处理后下发。
func (s *Service) WouldEmbed(ctx context.Context, file *model.File, scene *model.FileScene) bool {
	if !isImage(file.Mime) {
		return false
	}
	cfg, err := s.LoadConfig(ctx)
	if err != nil {
		return false
	}
	return (cfg.Enabled && scene.WatermarkBlindEnabled) ||
		(cfg.Visible.Enabled && s.visible != nil && scene.WatermarkVisibleEnabled) ||
		(cfg.Fixed.Enabled && s.visible != nil && scene.WatermarkFixedEnabled)
}

func (s *Service) MaybeEmbed(
	ctx context.Context,
	file *model.File,
	scene *model.FileScene,
	accessor Accessor,
	extra map[string]any,
	rc io.ReadCloser,
) (out io.ReadCloser, mime string, embedded bool, cacheable bool, etag string, err error) {
	cfg, err := s.LoadConfig(ctx)
	// 四层拆分后的门控：
	//   暗水印     = 全局 cfg.Enabled         AND scene.WatermarkBlindEnabled
	//   动态明水印 = 全局 cfg.Visible.Enabled AND scene.WatermarkVisibleEnabled
	//   固定明水印 = 全局 cfg.Fixed.Enabled   AND scene.WatermarkFixedEnabled
	// 任一层在场景里都没勾 → 直接透传（图片下载链路只跑这三层；文件 trailer 不走这里）。
	wantBlind := err == nil && cfg.Enabled && scene.WatermarkBlindEnabled
	wantVisible := err == nil && cfg.Visible.Enabled && s.visible != nil && scene.WatermarkVisibleEnabled
	wantFixed := err == nil && cfg.Fixed.Enabled && s.visible != nil && scene.WatermarkFixedEnabled
	if err != nil || !isImage(file.Mime) || (!wantBlind && !wantVisible && !wantFixed) {
		return rc, file.Mime, false, false, "", nil
	}

	// 仅当需要盲水印时才需要 active key；纯明水印链路不依赖密钥。
	var key *model.WatermarkKey
	if wantBlind {
		k, kerr := s.activeKey(ctx)
		if kerr != nil || k == nil {
			// 盲水印想开但没 key：降级为只跑明水印（如果启用）；都没了就透传
			wantBlind = false
			if !wantVisible && !wantFixed {
				return rc, file.Mime, false, false, "", nil
			}
		}
		key = k
	}

	// 「可缓存意图」：本次唯一的逐图变换是固定文字水印（无暗水印、无 per-user 明水印）。
	// 此时产物与访问者无关 → 缓存键不含 user/IP，仅含 fileID + 配置版本号，
	// 且下载链路可据此输出 public/private + max-age + ETag。
	cacheableIntent := wantFixed && !wantBlind && !wantVisible
	fixedVersion := ""
	var ck string
	if cacheableIntent {
		fixedVersion = cfg.Fixed.version(cfg.JPEGQuality)
		ck = cacheKeyForFixed(file.ID, fixedVersion)
	} else {
		// 缓存键：同时区分用户/盲水印 keyID/明水印开关，避免不同分支共用同一缓存条目。
		ck = cacheKeyFor(file.ID, accessor, key, wantVisible)
	}

	if cfg.CacheEnabled {
		if buf, mt, ok := s.cache.Get(ck); ok {
			_ = rc.Close()
			et := ""
			if cacheableIntent {
				et = fixedETag(file.ID, fixedVersion, mt)
			}
			return io.NopCloser(bytes.NewReader(buf)), mt, true, cacheableIntent, et, nil
		}
	}

	src, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		return io.NopCloser(bytes.NewReader(src)), file.Mime, false, false, "", nil
	}

	img, dstMime, err := decodeImage(src, file.Mime)
	if err != nil {
		return io.NopCloser(bytes.NewReader(src)), file.Mime, false, false, "", nil
	}

	finalImg := img
	auditID := ""

	// 1) 频域盲水印（可选）
	if wantBlind && key != nil {
		id, idErr := newAuditID()
		if idErr == nil {
			if embeddedImg, eErr := embedAuditID(ctx, img, id, key); eErr == nil {
				finalImg = embeddedImg
				auditID = id
			}
			// 嵌入失败（图太小等）→ 静默降级，仍允许后续明水印
		}
	}

	// 2) 动态可见明水印（可选，per-user）
	if wantVisible {
		if rendered, ok := s.renderVisible(finalImg, cfg.Visible, accessor); ok {
			finalImg = rendered
		}
	}

	// 3) 固定文字水印（可选，与访问者无关）
	fixedApplied := false
	if wantFixed {
		if rendered, ok := s.renderFixed(finalImg, cfg.Fixed); ok {
			finalImg = rendered
			fixedApplied = true
		}
	}

	out2, err := encodeImage(finalImg, dstMime, cfg.JPEGQuality)
	if err != nil {
		return io.NopCloser(bytes.NewReader(src)), file.Mime, false, false, "", nil
	}

	if auditID != "" && key != nil {
		if aerr := s.writeAudit(ctx, auditID, key, file, scene, accessor, extra); aerr != nil {
			err = fmt.Errorf("watermark: audit insert failed: %w", aerr)
			return io.NopCloser(bytes.NewReader(out2)), dstMime, true, false, "", err
		}
	}

	// 仅当本次唯一变换是固定水印且确实贴上时才标记可缓存。
	cacheable = cacheableIntent && fixedApplied
	if cacheable {
		etag = fixedETag(file.ID, fixedVersion, dstMime)
	}

	if cfg.CacheEnabled {
		ttl := time.Duration(cfg.CacheTTLSeconds) * time.Second
		s.cache.Set(ck, out2, dstMime, ttl)
	}
	return io.NopCloser(bytes.NewReader(out2)), dstMime, true, cacheable, etag, nil
}

// Preheat 在后台异步生成"某用户 × 某图"的嵌入结果并写进 cache，让真正的下载请求秒级命中。
//
// 与 MaybeEmbed 的差别：
//   - 内部脱离请求 ctx，自带 30s 超时，避免被调用方 cancel 打断；
//   - 不返回任何字节、不阻塞调用方；调用约定就是"go svc.Preheat(...)"；
//   - 若缓存已命中则直接 short-circuit，零成本。
//
// 适用场景：
//   - 用户进入商品详情页 / 把商品加入购物车的瞬间，预热他将看到的主图水印；
//   - 直播开播提醒里把主图/封面预热到关注用户的缓存桶；
//   - 任何"知道某用户即将下载某图"的业务点。
//
// rcFactory 由调用方提供"重新打开原文件读取器"的能力——延迟到真要嵌入时才打开，
// 避免在 cache 命中或参数不合法时白白 IO。
func (s *Service) Preheat(
	file *model.File,
	scene *model.FileScene,
	accessor Accessor,
	extra map[string]any,
	rcFactory func() (io.ReadCloser, error),
) {
	if file == nil || scene == nil || rcFactory == nil {
		return
	}
	// 用独立 ctx：调用方那条请求 ctx 在响应结束后会被 cancel，预热不应该被拖累。
	// 30s 是经验值：单图嵌入并行后 ≤ 2s，预留余量给极端慢盘 / 大图。
	go func() {
		defer recoverStage("preheat")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// 先用同样的判定快速短路（已禁用 / 非图 / 缓存已命中）。
		cfg, err := s.LoadConfig(ctx)
		if err != nil {
			return
		}
		wantBlind := cfg.Enabled && scene.WatermarkBlindEnabled
		wantVisible := cfg.Visible.Enabled && s.visible != nil && scene.WatermarkVisibleEnabled
		wantFixed := cfg.Fixed.Enabled && s.visible != nil && scene.WatermarkFixedEnabled
		if !isImage(file.Mime) || (!wantBlind && !wantVisible && !wantFixed) {
			return
		}
		var key *model.WatermarkKey
		if wantBlind {
			if k, kerr := s.activeKey(ctx); kerr == nil && k != nil {
				key = k
			} else if !wantVisible && !wantFixed {
				return
			}
		}
		if cfg.CacheEnabled {
			ck := cacheKeyFor(file.ID, accessor, key, wantVisible)
			if wantFixed && !wantBlind && !wantVisible {
				ck = cacheKeyForFixed(file.ID, cfg.Fixed.version(cfg.JPEGQuality))
			}
			if _, _, ok := s.cache.Get(ck); ok {
				return
			}
		}
		rc, err := rcFactory()
		if err != nil || rc == nil {
			return
		}
		// 复用 MaybeEmbed 的完整链路（含写 cache + audit）。结果字节读完即丢，只为副作用。
		out, _, _, _, _, _ := s.MaybeEmbed(ctx, file, scene, accessor, extra, rc)
		if out != nil {
			_, _ = io.Copy(io.Discard, out)
			_ = out.Close()
		}
	}()
}

// IsImageMime 暴露给同包外包（giftbox / handler 等）判断是否值得走 freq 水印。
func IsImageMime(mime string) bool { return isImage(mime) }

// IsVideoMime 给同包外包用的视频 mime 判定。
func IsVideoMime(mime string) bool { return video.IsVideoMime(mime) }

// EmbedForVirtualGift 给"虚拟礼物"链路使用的强制嵌入入口。
//
// 与 MaybeEmbed 的差别：
//   - 不读全局 cfg.Enabled、不需要 file_scene.WatermarkEnabled = true；
//   - 不依赖请求级缓存（每次下载都生成不同 audit_id，缓存反而是 leak）；
//   - 没有 active key 时自动 bootstrap；
//   - 失败（图过小、解码异常等）静默返回原始字节，不阻断下载。
//
// 输出：
//   - outBytes / outMime：嵌入后的图片字节与 mime（嵌入失败则透传原值）
//   - auditID：成功嵌入返回 32 hex；失败返回 ""
//
// 调用方拿到 auditID 后可记录到自己的审计表（VirtualGiftFile.WatermarkPayload 等）便于事后跨表关联。
func (s *Service) EmbedForVirtualGift(
	ctx context.Context,
	rawImage []byte,
	mime string,
	accessor Accessor,
	extra map[string]any,
	file *model.File,
) (outBytes []byte, outMime string, auditID string, err error) {
	if !isImage(mime) {
		return rawImage, mime, "", nil
	}
	img, dstMime, derr := decodeImage(rawImage, mime)
	if derr != nil {
		return rawImage, mime, "", nil
	}
	key, kerr := s.ensureActiveKey(ctx, 0)
	if kerr != nil || key == nil {
		return rawImage, mime, "", nil
	}
	id, idErr := newAuditID()
	if idErr != nil {
		return rawImage, mime, "", nil
	}
	embedded, eErr := embedAuditID(ctx, img, id, key)
	if eErr != nil {
		// 图过小 / provider 拒绝 → 静默降级
		return rawImage, mime, "", nil
	}
	// PRNU-lite：在频域水印之上再加一层空域 ±1 噪声 marker。
	// 互相关解码不依赖编码恢复，因此能扛住更强的 JPEG 压缩 / 模糊 / 噪声攻击。
	prnuMarker := prnu.GenerateMarker(id, key.Seed)
	embedded = prnu.Embed(embedded, prnuMarker)
	out, encErr := encodeImage(embedded, dstMime, defaultJpegQ)
	if encErr != nil {
		return rawImage, mime, "", nil
	}
	// 写审计行；失败仍返回成功的水印图（让下载继续走）
	extraMap := map[string]any{}
	if len(extra) > 0 {
		// 把外部 extra 摊开到顶层
		for k, v := range extra {
			extraMap[k] = v
		}
	}
	// 局部 pHash 签名：自动选 8×8（≥256px 短边）或 4×4。
	// 即便频域水印被破坏，保留区域的 pHash 仍能与该 audit 行匹配，并可视化伪造区。
	if regSig, gridN, regErr := regional.SignatureAuto(embedded); regErr == nil && regSig != "" {
		extraMap["regional_signature"] = regSig
		extraMap["regional_grid_n"] = gridN
	}
	// 特征点签名（仅 gocv 启用时）：极强抗几何变形 / 拼接，因为 ORB 描述子对仿射近似不变。
	if feature.Available() {
		if featSig := feature.Compute(embedded); featSig != nil && featSig.Count > 0 {
			extraMap["feature_descriptors"] = hex.EncodeToString(featSig.Descriptors)
			extraMap["feature_count"] = featSig.Count
		}
	}
	rawExtra, _ := json.Marshal(extraMap)
	sceneCode := ""
	fileID := uint(0)
	if file != nil {
		sceneCode = file.SceneCode
		fileID = file.ID
	}
	if sceneCode == "" {
		sceneCode = "mall-virtual-gift"
	}
	row := model.WatermarkAudit{
		AuditID: id, KeyID: key.ID, Provider: key.Provider,
		FileID: fileID, SceneCode: truncate(sceneCode, 64),
		UserID: accessor.UserID, Username: truncate(accessor.Username, 64), BiliUID: truncate(accessor.BiliUID, 32),
		AccessIP: truncate(accessor.IP, 45), UserAgent: truncate(accessor.UserAgent, 255),
		Extra: string(rawExtra),
	}
	_ = s.db.WithContext(ctx).Create(&row).Error
	return out, dstMime, id, nil
}

// VerifyBytes 解码字节并跑 Verify；用于"水印解析"管理端。
//
// 不是图片 / 解码失败 → 返回 (nil, nil) 不报错；上层据此知道"没法做 freq 校验"。
func (s *Service) VerifyBytes(ctx context.Context, raw []byte) ([]VerifyHit, error) {
	if len(raw) < 16 {
		return nil, nil
	}
	img, _, err := decodeBounded(bytes.NewReader(raw))
	if err != nil {
		return nil, nil
	}
	return s.Verify(ctx, img)
}

// FeatureBackendAvailable 是否启用了 ORB 特征点签名（与 align gocv 同 tag）。
func (s *Service) FeatureBackendAvailable() bool { return feature.Available() }

// FeatureHit 特征点签名命中。Matched 是配对成功的特征点数，越多置信度越高。
type FeatureHit struct {
	VerifyHit
	Matched         int    `json:"matched"`   // 配对的描述子数
	Total           int    `json:"total"`     // 候选 audit 中的总描述子数
	MatchPct        int    `json:"match_pct"` // matched / min(K_query, K_cand)
	ConfidenceLevel string `json:"confidence_level"`
}

// VerifyImageFeature 用 ORB 描述子 fuzzy 匹配在所有 audit 中找配对最多者。
//
// 抗几何变形：ORB 本身就是为旋转/缩放/部分仿射设计的；剪裁/重压缩对 keypoint 影响也较小。
//
// gocv 缺失时直接返回 (nil, nil)，不报错。
func (s *Service) VerifyImageFeature(ctx context.Context, raw []byte) ([]FeatureHit, error) {
	if !feature.Available() || len(raw) < 16 {
		return nil, nil
	}
	img, _, err := decodeBounded(bytes.NewReader(raw))
	if err != nil {
		return nil, nil
	}
	querySig := feature.Compute(img)
	if querySig == nil || querySig.Count == 0 {
		return nil, nil
	}

	var rows []model.WatermarkAudit
	if err := s.db.WithContext(ctx).
		Where("extra LIKE ?", `%"feature_descriptors":%`).
		Order("id DESC").
		Limit(500).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	hits := make([]FeatureHit, 0)
	const matchThresholdPct = 30 // ≥ 30% 描述子配对即认（变形后 keypoint 重定位率不会 100%）
	for _, row := range rows {
		var ext map[string]any
		if jerr := json.Unmarshal([]byte(row.Extra), &ext); jerr != nil {
			continue
		}
		descHex, ok := ext["feature_descriptors"].(string)
		if !ok || descHex == "" {
			continue
		}
		descBytes, derr := hex.DecodeString(descHex)
		if derr != nil || len(descBytes) < feature.DescriptorBytes {
			continue
		}
		count := len(descBytes) / feature.DescriptorBytes
		candSig := &feature.SignatureView{
			Descriptors: descBytes,
			Count:       count,
		}
		matched := feature.Compare(querySig, candSig, 64)
		minK := querySig.Count
		if candSig.Count < minK {
			minK = candSig.Count
		}
		if minK == 0 {
			continue
		}
		pct := matched * 100 / minK
		if pct < matchThresholdPct {
			continue
		}
		conf := "low"
		switch {
		case pct >= 70:
			conf = "high"
		case pct >= 50:
			conf = "medium"
		}
		hits = append(hits, FeatureHit{
			VerifyHit:       s.rowToHit(row),
			Matched:         matched,
			Total:           candSig.Count,
			MatchPct:        pct,
			ConfidenceLevel: conf,
		})
	}
	// 按 MatchPct 降序
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].MatchPct > hits[j-1].MatchPct; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	return hits, nil
}

// PRNUHit PRNU-lite 噪声签名互相关命中。
//
// Correlation 范围 [-1, 1]；> 0.05 通常已显著高于背景噪声。
// 阈值 0.04 内被取最高一档命中即返回；多用户并行时显著高出第二名才认。
type PRNUHit struct {
	VerifyHit
	Correlation     float64 `json:"correlation"`
	PeakAdvantage   float64 `json:"peak_advantage"` // 最高 - 次高，用作"显著性"指标
	ConfidenceLevel string  `json:"confidence_level"`
}

// VerifyImagePRNU 用残差互相关在所有候选 PRNU marker 中找最相关的 audit。
//
// 与频域水印硬判决不同：互相关是软判决，对 JPEG 重压 / 模糊 / 加噪鲁棒得多。
// 但代价是 O(N_audit) 的扫描——目前限制最近 500 条 audit；可按场景调整。
func (s *Service) VerifyImagePRNU(ctx context.Context, raw []byte) (*PRNUHit, error) {
	if len(raw) < 16 {
		return nil, nil
	}
	img, _, err := decodeBounded(bytes.NewReader(raw))
	if err != nil {
		return nil, nil
	}
	residual := prnu.Residual(img)

	// 仅扫含 regional_signature 的（这是当前虚拟礼物分支的标记）；后续可加专用列
	var rows []model.WatermarkAudit
	if err := s.db.WithContext(ctx).
		Where("provider IN ?", provider.AllNames()).
		Where("extra LIKE ?", `%"regional_signature":%`).
		Order("id DESC").
		Limit(500).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	type cand struct {
		row  model.WatermarkAudit
		corr float64
	}
	cands := make([]cand, 0, len(rows))
	for _, row := range rows {
		// 拿到该 audit 对应的 key seed（必须用同一个 seed 派生 marker）
		var keyRow model.WatermarkKey
		if err := s.db.WithContext(ctx).First(&keyRow, row.KeyID).Error; err != nil {
			continue
		}
		marker := prnu.GenerateMarker(row.AuditID, keyRow.Seed)
		c := prnu.Correlate(residual, marker)
		cands = append(cands, cand{row: row, corr: c})
	}
	if len(cands) == 0 {
		return nil, nil
	}
	// 找最高 + 次高
	bestIdx := 0
	for i := 1; i < len(cands); i++ {
		if cands[i].corr > cands[bestIdx].corr {
			bestIdx = i
		}
	}
	best := cands[bestIdx]
	if best.corr < 0.04 {
		return nil, nil
	}
	secondBest := -1.0
	for i, c := range cands {
		if i == bestIdx {
			continue
		}
		if c.corr > secondBest {
			secondBest = c.corr
		}
	}
	advantage := best.corr - secondBest

	conf := "low"
	switch {
	case best.corr >= 0.15 && advantage >= 0.05:
		conf = "high"
	case best.corr >= 0.08 && advantage >= 0.02:
		conf = "medium"
	}

	return &PRNUHit{
		VerifyHit:       s.rowToHit(best.row),
		Correlation:     best.corr,
		PeakAdvantage:   advantage,
		ConfidenceLevel: conf,
	}, nil
}

// ImageRegionalHit 局部 pHash 签名命中。
//
// MatchMask 长度 = GridN*GridN，每位 true=该格匹配（来自原始图），false=不匹配（疑似拼接）。
// 前端用这个 mask 画"伪造区域热力图"。
type ImageRegionalHit struct {
	VerifyHit
	GridN           int     `json:"grid_n"`
	Matched         int     `json:"matched"`
	Total           int     `json:"total"`
	MatchPct        int     `json:"match_pct"`
	MatchMask       []bool  `json:"match_mask"`
	HammingMin      int     `json:"hamming_min"`
	HammingMean     float64 `json:"hamming_mean"`
	RotationDeg     int     `json:"rotation_deg,omitempty"` // 命中时的最佳朝向（0/90/180/270）
	SuspectedSplice bool    `json:"suspected_splice"`       // 25% ≤ matched < 80% 视为可疑拼接
}

// VerifyImageRegional 把上传图按 4×4 切，与库里所有 watermark_audits.extra.regional_signature
// 跑模糊匹配；命中阈值"≥ 25% 的格子（即 4/16）一致"——保证只要保留 1/4 真区域就能识别用户。
//
// 如果在原始朝向不命中，会自动尝试 90/180/270 旋转——配合 Verify 的翻转穷举链路。
func (s *Service) VerifyImageRegional(ctx context.Context, raw []byte) ([]ImageRegionalHit, error) {
	if len(raw) < 16 {
		return nil, nil
	}
	img, _, err := decodeBounded(bytes.NewReader(raw))
	if err != nil {
		return nil, nil
	}
	// 预算两档签名（4×4 与 8×8），按各 audit row 实际使用的 grid 进行匹配。
	// 数据库里两种 grid 都可能存在（老 audit 用 4×4，新的多用 8×8）。
	stolenSigDefault, sigErrDefault := regional.Signature(img, regional.DefaultGridN)
	stolenSigDense, sigErrDense := regional.Signature(img, regional.DenseGridN)
	if sigErrDefault != nil && sigErrDense != nil {
		return nil, nil
	}

	var rows []model.WatermarkAudit
	if err := s.db.WithContext(ctx).
		Where("extra LIKE ?", `%"regional_signature":%`).
		Order("id DESC").
		Limit(2000).
		Find(&rows).Error; err != nil {
		return nil, err
	}

	hits := make([]ImageRegionalHit, 0)
	const matchThresholdPct = 25 // ≥ 25% 即认为命中
	const hammingThreshold = 14

	for _, row := range rows {
		var ext map[string]any
		if jerr := json.Unmarshal([]byte(row.Extra), &ext); jerr != nil {
			continue
		}
		cand, ok := ext["regional_signature"].(string)
		if !ok || cand == "" {
			continue
		}
		// 按 cand 的网格大小选对应的 stolen 签名；任何一档可用即比
		candGrid := regional.SignatureGridN(cand)
		var stolenSig string
		switch candGrid {
		case regional.DenseGridN:
			stolenSig = stolenSigDense
		case regional.DefaultGridN:
			stolenSig = stolenSigDefault
		default:
			// 罕见：尝试都比一遍
			if stolenSigDense != "" {
				stolenSig = stolenSigDense
			} else {
				stolenSig = stolenSigDefault
			}
		}
		if stolenSig == "" {
			continue
		}
		result, rotation := regional.CompareWithRotation(stolenSig, cand, hammingThreshold)
		if result.Total == 0 || result.MatchPct < matchThresholdPct {
			continue
		}
		base := s.rowToHit(row)
		hits = append(hits, ImageRegionalHit{
			VerifyHit:       base,
			GridN:           result.GridN,
			Matched:         result.Matched,
			Total:           result.Total,
			MatchPct:        result.MatchPct,
			MatchMask:       result.MatchMask,
			HammingMin:      result.HammingMin,
			HammingMean:     result.HammingMean,
			RotationDeg:     rotation,
			SuspectedSplice: result.MatchPct >= matchThresholdPct && result.MatchPct < 80,
		})
	}

	// 按匹配率降序
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && hits[j].MatchPct > hits[j-1].MatchPct; j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	return hits, nil
}

// === 视频频域感知指纹（pHash 视频签名） ===
//
// 与图片 freq 水印的关键区别：
//   - 图片：直接改像素 DCT 系数，把 audit_id 嵌进去；解码时 provider 还原 audit_id
//   - 视频：不改字节，只在服务端把 N 帧 pHash 拼成 video_signature 落 audit；
//     校验时同样抽 N 帧 pHash，与库里所有视频签名跑汉明距离 fuzzy 匹配。
//
// 这种"频域指纹 + DB 匹配"的方式：不破坏视频质量、不丢音轨、不耗时；对剪辑、
// 转码、码率/分辨率变化均较鲁棒（DCT 低频对常规变换不敏感）。

// VideoBackendAvailable 当前节点是否能处理视频水印（依赖 ffmpeg）。
func (s *Service) VideoBackendAvailable() bool { return video.Available() }

// AudioBackendAvailable 当前节点是否能处理音频指纹（依赖 fpcalc / Chromaprint）。
//
// 与 video 后端独立：可能 ffmpeg 装了但 fpcalc 没装，反之亦然。
func (s *Service) AudioBackendAvailable() bool { return video.AudioBackendAvailable() }

const videoProviderTag = "video-phash"

// EmbedForVideoVirtualGift 给视频文件落一行带 pHash 视频签名的 watermark_audits。
//
// 不修改 rawVideo 字节；调用方拿到 auditID 后可写入 binarytag.Payload 用于联表。
//
//	auditID == "" 表示 ffmpeg 不可用 / 抽帧失败 / 不是视频，调用方静默继续。
func (s *Service) EmbedForVideoVirtualGift(
	ctx context.Context,
	rawVideo []byte,
	mime string,
	accessor Accessor,
	extra map[string]any,
	file *model.File,
) (auditID string, err error) {
	if !video.IsVideoMime(mime) || !video.Available() {
		return "", nil
	}
	// mime 是卖家填的标签；真正决定能不能交给 ffmpeg 的是文件头（只认 mp4/mov、webm/mkv）。
	if _, err := video.DetectContainer(rawVideo); err != nil {
		return "", nil
	}
	sig, sErr := video.Signature(rawVideo, video.DefaultFrameCount)
	if sErr != nil || sig == "" {
		return "", nil
	}
	id, idErr := newAuditID()
	if idErr != nil {
		return "", nil
	}
	// 从 active key 取 ID（仅作关联，不实际用 key 做嵌入）；缺失则 bootstrap 一份。
	key, kerr := s.ensureActiveKey(ctx, 0)
	if kerr != nil || key == nil {
		return "", nil
	}

	extraMap := map[string]any{
		"kind":            "video",
		"video_signature": sig,
		"mime":            mime,
		"frame_count":     video.DefaultFrameCount,
	}
	// 音频指纹（Chromaprint）：fpcalc 装了就一并算上；与视频签名两路冗余
	if video.AudioBackendAvailable() {
		if afp, aerr := video.AudioFingerprint(rawVideo); aerr == nil && afp != "" {
			extraMap["audio_fingerprint"] = afp
		}
	}
	for k, v := range extra {
		if _, dup := extraMap[k]; !dup {
			extraMap[k] = v
		}
	}
	rawExtra, _ := json.Marshal(extraMap)

	sceneCode := ""
	fileID := uint(0)
	if file != nil {
		sceneCode = file.SceneCode
		fileID = file.ID
	}
	if sceneCode == "" {
		sceneCode = "mall-virtual-gift"
	}

	row := model.WatermarkAudit{
		AuditID: id, KeyID: key.ID, Provider: videoProviderTag,
		FileID: fileID, SceneCode: truncate(sceneCode, 64),
		UserID: accessor.UserID, Username: truncate(accessor.Username, 64), BiliUID: truncate(accessor.BiliUID, 32),
		AccessIP: truncate(accessor.IP, 45), UserAgent: truncate(accessor.UserAgent, 255),
		Extra: string(rawExtra),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return "", nil
	}
	return id, nil
}

// VideoVerifyHit 在普通 VerifyHit 之上额外暴露匹配相似度，方便前端展示置信度。
type VideoVerifyHit struct {
	VerifyHit
	MatchedFrames int `json:"matched_frames"`
	TotalFrames   int `json:"total_frames"`
	MatchPct      int `json:"match_pct"` // matched/total 百分比 (0-100)
	// AudioMatchPct 音频指纹相似度（0-100）；未启用 / 无音轨时为 -1
	AudioMatchPct int `json:"audio_match_pct,omitempty"`
	// MatchSource 触发命中的主路径："video" / "audio" / "both"
	MatchSource string `json:"match_source,omitempty"`
}

// ErrUnsupportedVideo 待鉴定的视频不是允许的容器（mp4/mov、webm/mkv），没有交给外部工具。
var ErrUnsupportedVideo = video.ErrUnsupportedContainer

// VerifyVideoBytes 多路指纹匹配：视频 pHash + 音频 Chromaprint，任一命中即返回。
//
// 阈值（满足任一即认）：
//   - 视频路：≥ 40% 帧匹配（4×4 滑窗 LCS + 3×3 空间分块加成后）
//   - 音频路：≥ 85% 相似度（fpcalc 标准阈值）
//
// 任一信号源缺失（ffmpeg 没装 / 视频无音轨 / fpcalc 没装）静默降级，不报错。
func (s *Service) VerifyVideoBytes(ctx context.Context, raw []byte) ([]VideoVerifyHit, error) {
	if !video.Available() && !video.AudioBackendAvailable() {
		return nil, nil
	}
	// 上传的字节不可信：文件头不是允许的视频容器就不启动任何外部工具。
	if _, err := video.DetectContainer(raw); err != nil {
		return nil, ErrUnsupportedVideo
	}
	// 计算上传视频自己的两路指纹
	var sig string
	if video.Available() {
		if v, err := video.Signature(raw, video.DefaultFrameCount); err == nil {
			sig = v
		}
	}
	var audioFP string
	if video.AudioBackendAvailable() {
		if a, err := video.AudioFingerprint(raw); err == nil {
			audioFP = a
		}
	}
	if sig == "" && audioFP == "" {
		return nil, nil
	}

	var rows []model.WatermarkAudit
	if err := s.db.WithContext(ctx).
		Where("provider = ?", videoProviderTag).
		Order("id DESC").
		Limit(1000).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	hits := make([]VideoVerifyHit, 0)
	const videoMatchThreshold = 40 // 视频路命中阈值（百分比）
	const audioMatchThreshold = 85 // 音频路命中阈值（百分比）
	for _, row := range rows {
		if row.Extra == "" {
			continue
		}
		var ext map[string]any
		if jerr := json.Unmarshal([]byte(row.Extra), &ext); jerr != nil {
			continue
		}

		videoPct := -1
		matched, total := 0, 0
		if sig != "" {
			if cand, ok := ext["video_signature"].(string); ok && cand != "" {
				matched, total = video.SignatureSimilarity(sig, cand, 12)
				if total > 0 {
					videoPct = matched * 100 / total
				}
			}
		}

		audioPct := -1
		if audioFP != "" {
			if cand, ok := ext["audio_fingerprint"].(string); ok && cand != "" {
				audioPct = int(video.AudioSimilarity(audioFP, cand) * 100)
			}
		}

		videoHit := videoPct >= videoMatchThreshold
		audioHit := audioPct >= audioMatchThreshold
		if !videoHit && !audioHit {
			continue
		}
		source := "video"
		if videoHit && audioHit {
			source = "both"
		} else if audioHit {
			source = "audio"
		}

		base := s.rowToHit(row)
		hit := VideoVerifyHit{
			VerifyHit:     base,
			MatchedFrames: matched,
			TotalFrames:   total,
			MatchPct:      maxInt(videoPct, 0),
			AudioMatchPct: audioPct,
			MatchSource:   source,
		}
		hits = append(hits, hit)
	}
	// 按 max(video, audio) 降序
	sortVideoHits(hits)
	return hits, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// orientationVariants 生成 3 个常见镜像变体：水平翻转 / 垂直翻转 / 180° 旋转。
//
// 这是用户层面"最便宜的一类攻击"：在任何图片查看器里右键就能做。Verify 必须穷举这几种。
func orientationVariants(src image.Image) []image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]image.Image, 0, 3)

	flipH := image.NewRGBA(image.Rect(0, 0, w, h))
	flipV := image.NewRGBA(image.Rect(0, 0, w, h))
	rot180 := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := src.At(b.Min.X+x, b.Min.Y+y)
			flipH.Set(w-1-x, y, c)
			flipV.Set(x, h-1-y, c)
			rot180.Set(w-1-x, h-1-y, c)
		}
	}
	out = append(out, flipH, flipV, rot180)
	return out
}

// orthogonalRotations 生成 ±90° 两个变体（用 RGBA 像素拷贝，不依赖任何外部库）。
func orthogonalRotations(src image.Image) []image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	rotCW := image.NewRGBA(image.Rect(0, 0, h, w))  // +90° 顺时针
	rotCCW := image.NewRGBA(image.Rect(0, 0, h, w)) // -90° 逆时针
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := src.At(b.Min.X+x, b.Min.Y+y)
			// CW: (x,y) -> (h-1-y, x)
			rotCW.Set(h-1-y, x, c)
			// CCW: (x,y) -> (y, w-1-x)
			rotCCW.Set(y, w-1-x, c)
		}
	}
	return []image.Image{rotCW, rotCCW}
}

func sortVideoHits(hits []VideoVerifyHit) {
	score := func(h VideoVerifyHit) int {
		v := h.MatchPct
		a := h.AudioMatchPct
		if a > v {
			return a
		}
		return v
	}
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && score(hits[j]) > score(hits[j-1]); j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
}

// renderVisible 把明水印叠加到 img 上，失败/字体不可用时返回 (nil, false) 静默跳过。
func (s *Service) renderVisible(img image.Image, vc VisibleConfig, a Accessor) (image.Image, bool) {
	if s.visible == nil {
		return nil, false
	}
	size := vc.FontSize
	if size <= 0 {
		size = adaptiveFontSize(img.Bounds())
	}
	// FaceFor 原子解析路径并返回独立 face（opentype.Face 不可并发栅格化）。
	face, err := s.visible.FaceFor(vc.FontPath, size)
	if err != nil {
		return nil, false
	}
	text := buildWatermarkText(vc.Template, a)
	if text == "" {
		return nil, false
	}
	opts := visible.Options{
		Text:     text,
		Opacity:  uint8(vc.Opacity * 255 / 100),
		AngleDeg: vc.Angle,
		FontSize: size,
	}
	rendered := visible.Render(img, opts, face)
	return rendered, true
}

// renderFixed 把固定文字水印叠加到 img 上；不依赖 Accessor（文字为字面量）。
// 字体/渲染失败时返回 (nil, false) 静默跳过。
func (s *Service) renderFixed(img image.Image, fc FixedConfig) (image.Image, bool) {
	if s.visible == nil {
		return nil, false
	}
	if strings.TrimSpace(fc.Text) == "" {
		return nil, false
	}
	size := fc.FontSize
	if size <= 0 {
		size = adaptiveFontSize(img.Bounds())
	}
	// FaceFor 原子解析路径并返回独立 face（opentype.Face 不可并发栅格化）。
	face, err := s.visible.FaceFor(fc.FontPath, size)
	if err != nil {
		return nil, false
	}
	rendered := visible.Render(img, fc.toOptions(size), face)
	return rendered, true
}

// adaptiveFontSize 按图片短边的 ~3.5% 取字号，clamp 到 14-48px（与 renderVisible 一致）。
func adaptiveFontSize(b image.Rectangle) float64 {
	short := b.Dx()
	if b.Dy() < short {
		short = b.Dy()
	}
	size := float64(short) * 0.035
	if size < 14 {
		size = 14
	}
	if size > 48 {
		size = 48
	}
	return size
}

// buildWatermarkText 渲染模板。匿名（uid==0）退化为 guest@<ip-后两段>。
// 文本被截断到 96 字符防御长用户名 / 异常注入。
func buildWatermarkText(tpl string, a Accessor) string {
	if tpl == "" {
		tpl = "{username} #{uid}\n{time}"
	}
	now := time.Now().Format("2006-01-02 15:04")
	uname := a.Username
	uidStr := ""
	if a.UserID > 0 {
		uidStr = fmt.Sprintf("%d", a.UserID)
	}
	if a.UserID == 0 || uname == "" {
		uname = "guest@" + lastIPSegments(a.IP, 2)
	}
	r := strings.NewReplacer(
		"{username}", uname,
		"{uid}", uidStr,
		"{time}", now,
		"{ip}", a.IP,
	)
	out := r.Replace(tpl)
	if len(out) > 256 {
		out = out[:256]
	}
	return out
}

func lastIPSegments(ip string, n int) string {
	if ip == "" {
		return "anon"
	}
	// 适配 IPv6 简化处理：保留最后 n 段
	sep := "."
	if strings.Contains(ip, ":") && !strings.Contains(ip, ".") {
		sep = ":"
	}
	parts := strings.Split(ip, sep)
	if len(parts) <= n {
		return ip
	}
	return strings.Join(parts[len(parts)-n:], sep)
}

// cacheKeyFor 在原 cacheKey 的基础上，根据是否启用明水印 / 盲水印 key 做分桶。
// 明水印开启时，匿名访问按 IP+小时再混一次以降低游客串图风险。
func cacheKeyFor(fileID uint, a Accessor, key *model.WatermarkKey, withVisible bool) string {
	keyID := uint(0)
	if key != nil {
		keyID = key.ID
	}
	base := cacheKey(fileID, a.UserID, keyID)
	if !withVisible {
		return base
	}
	if a.UserID == 0 {
		hour := time.Now().Format("2006010215")
		return base + "|v|" + a.IP + "|" + hour
	}
	return base + "|v"
}

// Verify 后台校验被盗图：遍历所有历史密钥尝试解码，命中后从 watermark_audits 反查。
//
// 多策略穷举（按耗时升序）：
//  1. 原图直接 tryExtract（最常见的"未变换"情况）
//  2. 失败 → 尝试 horizontalFlip / verticalFlip / rotate180 三个变体
//  3. 失败 → 尝试 +90° / -90° 两个旋转（剪到正方形或拍照常见）
//  4. 失败 → 走重叠窗口扫描（让中度剪裁的图也有机会命中）
//
// 任一组合命中即返回；多个变体都命中则去重。
func (s *Service) Verify(ctx context.Context, img image.Image) ([]VerifyHit, error) {
	var keys []model.WatermarkKey
	if err := s.db.WithContext(ctx).Order("active DESC, id DESC").Find(&keys).Error; err != nil {
		return nil, err
	}
	hits := make([]VerifyHit, 0, 1)
	var hitsMu sync.Mutex
	seen := map[string]struct{}{}

	addDecoded := func(decoded string) {
		hitsMu.Lock()
		defer hitsMu.Unlock()
		if _, dup := seen[decoded]; dup {
			return
		}
		seen[decoded] = struct{}{}
		hit, ok := s.lookupAudit(ctx, decoded)
		if !ok {
			return
		}
		hits = append(hits, hit)
	}

	hasHit := func() bool {
		hitsMu.Lock()
		defer hitsMu.Unlock()
		return len(hits) > 0
	}

	// 阶段 1：原图（默认 7 档尺度，覆盖最常见的"未变换"和缩放）
	for i := range keys {
		k := &keys[i]
		if decoded, ok := tryExtract(ctx, img, k); ok {
			addDecoded(decoded)
		}
	}
	if hasHit() {
		return hits, nil
	}

	// 阶段 2-4 并发：3 个翻转 + 2 个旋转 + 重叠扫描，共 6 路赛跑
	//
	// 关键优化（vs 旧版）：
	//   - 翻转/旋转分支只跑 [1.0] 单尺度（翻转后再叠多档缩放收益接近 0，浪费 7×）
	//   - 6 个分支并发执行，任一命中则 cancel 其它（节省负样本时长）
	//   - 重叠扫描仍按它内部逻辑跑（已有早退 + 仅原始尺度）
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	tryFastAll := func(candidate image.Image) {
		for i := range keys {
			if subCtx.Err() != nil {
				return
			}
			k := &keys[i]
			if decoded, ok := tryExtractFast(subCtx, candidate, k); ok {
				addDecoded(decoded)
				cancel()
				return
			}
		}
	}

	var wg sync.WaitGroup
	candidates := make([]image.Image, 0, 5)
	candidates = append(candidates, orientationVariants(img)...)
	candidates = append(candidates, orthogonalRotations(img)...)
	for _, c := range candidates {
		c := c
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer recoverStage("variant")
			tryFastAll(c)
		}()
	}

	// 阶段 4：重叠扫描原图（独立分支，并发跑）
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer recoverStage("overlap-scan")
		for i := range keys {
			if subCtx.Err() != nil {
				return
			}
			k := &keys[i]
			if decoded, ok := tile.TryExtractWithOverlapScan(subCtx, mustProvider(k.Provider), img, AuditIDLen, k, looksLikeAuditID); ok {
				addDecoded(decoded)
				cancel()
				return
			}
		}
	}()

	wg.Wait()
	return hits, nil
}

// recoverStage 用在水印服务自己起的 goroutine 里：那里的 panic 请求的 Recover 中间件接不住，
// 会结束整个进程。记一条日志，当作这一路没有结果。
func recoverStage(stage string) {
	if r := recover(); r != nil {
		logger.L.Error("watermark: panic recovered", "stage", stage, "err", r)
	}
}

// tryExtractFast 与 tryExtract 同语义，但**只跑 1.0 尺度**（不做多档重采样）。
//
// 用于翻转/旋转 fallback 分支：变体本身已经是几何变换，再叠 0.5/2.0/0.75 等重采样，
// 实测命中率提升 < 1%，但耗时翻 7 倍——明显得不偿失。
func tryExtractFast(ctx context.Context, img image.Image, k *model.WatermarkKey) (string, bool) {
	p, err := provider.Get(k.Provider)
	if err != nil {
		return "", false
	}
	return tile.TryExtractWithScales(ctx, p, img, AuditIDLen, k, []float64{1.0}, looksLikeAuditID)
}

// mustProvider 包一层 provider.Get；未知 provider 返回 nil，调用方对 nil 已经容错（OverlapScan 内部判 nil 即跳过）。
func mustProvider(name string) provider.Provider {
	p, _ := provider.Get(name)
	return p
}

// AlignAvailable 反映当前二进制是否启用了 OpenCV 几何对齐（带 -tags gocv 编译）。
// 给 handler 用于决定是否暴露 verify-aligned 端点的可用状态。
func (s *Service) AlignAvailable() bool { return align.Available() }

// VerifyAligned 在已知"原图"的前提下做几何对齐重试。
//
// 与旧实现相比的速度优化：
//
//   - 不再调两次完整 Verify（其内部跑 7 档尺度 + 3 翻转 + 2 旋转 + 重叠扫描，6 路并发）。
//     正确性观察：被盗图能直读时单尺度即可命中，多档/翻转/旋转分支是"无几何信息"
//     场景下的兜底；既然这里能提供原图，就用 align 做精确几何归一化，这些兜底没意义。
//   - Align 内部本身已经把 ORB / 匹配 / RANSAC 改成在 ≤1024px 缩放小图上跑。
//
// 流程：
//  1. 快路径：单尺度直读被盗图。命中即返回（图原本未变换的常见情况）
//  2. align.Align(original, stolen) — ORB+RANSAC 把被盗图变换回原图坐标系
//  3. 在对齐后的图上跑多尺度（应对 warp 后的亚像素误差），不做翻转/旋转/重叠扫描
//
// 返回的 hits 已按 audit_id 去重。
func (s *Service) VerifyAligned(
	ctx context.Context,
	stolen image.Image,
	original image.Image,
) ([]VerifyHit, error) {
	if stolen == nil {
		return nil, errors.New("stolen image is nil")
	}

	var keys []model.WatermarkKey
	if err := s.db.WithContext(ctx).Order("active DESC, id DESC").Find(&keys).Error; err != nil {
		return nil, err
	}

	// 1) 快路径：单尺度直读。未变换 / 仅重压的图会在这里命中。
	if hits := s.scanKeys(ctx, stolen, keys, tryExtractFast); len(hits) > 0 {
		return hits, nil
	}

	// 2) 需要 align 才能继续：原图缺失或 gocv 缺失时直接返回未命中。
	if original == nil {
		return nil, nil
	}
	if !align.Available() {
		return nil, align.ErrNotAvailable
	}

	warped, err := align.Align(original, stolen)
	if err != nil {
		// 对齐失败：上层据此告知操作员"特征点不足/原图不匹配"
		return nil, err
	}

	// 3) 对齐后跑多尺度（warp 残余亚像素误差），不再做翻转/旋转/重叠扫描。
	return s.scanKeys(ctx, warped, keys, tryExtract), nil
}

// scanKeys 用给定 extractor 在 img 上扫一遍所有 keys，收集命中 → 反查 audit → 去重返回。
// extractor 通常是 tryExtractFast（单尺度）或 tryExtract（多尺度），让调用方决定速度/覆盖权衡。
func (s *Service) scanKeys(
	ctx context.Context,
	img image.Image,
	keys []model.WatermarkKey,
	extractor func(ctx context.Context, img image.Image, k *model.WatermarkKey) (string, bool),
) []VerifyHit {
	hits := make([]VerifyHit, 0, 1)
	seen := map[string]struct{}{}
	for i := range keys {
		if ctx.Err() != nil {
			return hits
		}
		k := &keys[i]
		decoded, ok := extractor(ctx, img, k)
		if !ok {
			continue
		}
		if _, dup := seen[decoded]; dup {
			continue
		}
		seen[decoded] = struct{}{}
		if hit, found := s.lookupAudit(ctx, decoded); found {
			hits = append(hits, hit)
		}
	}
	return hits
}

// RotateOpts 控制 RotateKey 的可选行为。
type RotateOpts struct {
	// Provider 指定新密钥使用的 provider 名。空字符串：继承当前 active 的 provider；
	// 若没有 active 行（首次 bootstrap）则退回 provider.DefaultProvider。
	Provider string
}

// RotateKey 轮换：旧 active 设为 false 并写 RetiredAt，新行 active=true。
// 调用方必须先在 handler 层校验过超管密码。
func (s *Service) RotateKey(ctx context.Context, byUserID uint, opts RotateOpts) (*model.WatermarkKey, error) {
	target := strings.TrimSpace(opts.Provider)
	if target != "" {
		if _, err := provider.Get(target); err != nil {
			return nil, err
		}
	}
	cfg, _ := s.LoadConfig(ctx)
	var created *model.WatermarkKey
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		// 决定 targetProvider：opts > 现 active.Provider > DefaultProvider
		if target == "" {
			var current model.WatermarkKey
			if err := tx.Where("active = ?", true).First(&current).Error; err == nil {
				target = current.Provider
			}
		}
		if target == "" {
			target = provider.DefaultProvider
		}
		if err := tx.Model(&model.WatermarkKey{}).
			Where("active = true").
			Updates(map[string]any{"active": false, "retired_at": &now}).Error; err != nil {
			return err
		}
		k, err := newRandomKey(byUserID, target, cfg.TileGrid)
		if err != nil {
			return err
		}
		if err := tx.Create(k).Error; err != nil {
			return err
		}
		created = k
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.cache.Purge()
	return created, nil
}

// ListKeys 返回历史密钥（绝不含 Seed/BlockShape/D1D2 等可推断密钥的字段；
// 这些字段的 json tag 已经是 "-"，但出于双保险，本函数显式构造投影）。
type KeyDTO struct {
	ID          uint       `json:"id"`
	Active      bool       `json:"active"`
	Fingerprint string     `json:"fingerprint"`
	Provider    string     `json:"provider"`
	TileN       int        `json:"tile_n"`
	TileM       int        `json:"tile_m"`
	CreatedAt   time.Time  `json:"created_at"`
	CreatedBy   uint       `json:"created_by"`
	RetiredAt   *time.Time `json:"retired_at,omitempty"`
}

func (s *Service) ListKeys(ctx context.Context) ([]KeyDTO, error) {
	var rows []model.WatermarkKey
	if err := s.db.WithContext(ctx).Order("active DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]KeyDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, KeyDTO{
			ID: r.ID, Active: r.Active, Fingerprint: r.Fingerprint, Provider: r.Provider,
			TileN: r.TileN, TileM: r.TileM,
			CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, RetiredAt: r.RetiredAt,
		})
	}
	return out, nil
}

// ----------- internals -----------

func (s *Service) ensureActiveKey(ctx context.Context, operator uint) (*model.WatermarkKey, error) {
	var existing model.WatermarkKey
	err := s.db.WithContext(ctx).Where("active = ?", true).First(&existing).Error
	if err == nil {
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	// 首次 bootstrap 用 DefaultProvider + 当前 cfg 的 TileGrid。
	cfg, _ := s.LoadConfig(ctx)
	k, err := newRandomKey(operator, provider.DefaultProvider, cfg.TileGrid)
	if err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Create(k).Error; err != nil {
		return nil, err
	}
	return k, nil
}

// ActiveProvider 返回当前活跃密钥的 provider name；无 active 时返回空字符串。
func (s *Service) ActiveProvider(ctx context.Context) string {
	k, err := s.activeKey(ctx)
	if err != nil || k == nil {
		return ""
	}
	return k.Provider
}

// AvailableProviders 返回所有已注册 provider 名。
func (s *Service) AvailableProviders() []string {
	return provider.AllNames()
}

func (s *Service) activeKey(ctx context.Context) (*model.WatermarkKey, error) {
	var k model.WatermarkKey
	err := s.db.WithContext(ctx).Where("active = ?", true).First(&k).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &k, nil
}

func (s *Service) writeAudit(
	ctx context.Context,
	auditID string,
	key *model.WatermarkKey,
	file *model.File,
	scene *model.FileScene,
	a Accessor,
	extra map[string]any,
) error {
	rawExtra := []byte("{}")
	if len(extra) > 0 {
		if b, err := json.Marshal(extra); err == nil {
			rawExtra = b
		}
	}
	row := model.WatermarkAudit{
		AuditID: auditID, KeyID: key.ID, Provider: key.Provider,
		FileID: file.ID, SceneCode: truncate(scene.Code, 64),
		UserID: a.UserID, Username: truncate(a.Username, 64), BiliUID: truncate(a.BiliUID, 32),
		AccessIP: truncate(a.IP, 45), UserAgent: truncate(a.UserAgent, 255),
		Extra: string(rawExtra),
	}
	return s.db.WithContext(ctx).Create(&row).Error
}

// AuditByID 用于后台详情查询。
func (s *Service) AuditByID(ctx context.Context, id uint) (VerifyHit, bool) {
	var row model.WatermarkAudit
	if err := s.db.WithContext(ctx).First(&row, id).Error; err != nil {
		return VerifyHit{}, false
	}
	return s.rowToHit(row), true
}

func (s *Service) rowToHit(row model.WatermarkAudit) VerifyHit {
	var extra map[string]any
	if row.Extra != "" {
		_ = json.Unmarshal([]byte(row.Extra), &extra)
	}
	return VerifyHit{
		AuditID:  row.AuditID,
		UserID:   row.UserID,
		Username: row.Username,
		BiliUID:  row.BiliUID,
		FileID:   row.FileID,
		Scene:    row.SceneCode,
		Extra:    extra,
		KeyID:    row.KeyID,
		Provider: row.Provider,
		IP:       row.AccessIP,
		UA:       row.UserAgent,
		At:       row.CreatedAt,
	}
}

func (s *Service) lookupAudit(ctx context.Context, auditID string) (VerifyHit, bool) {
	var row model.WatermarkAudit
	if err := s.db.WithContext(ctx).Where("audit_id = ?", auditID).First(&row).Error; err != nil {
		return VerifyHit{}, false
	}
	return s.rowToHit(row), true
}

// newRandomKey 生成新的 WatermarkKey。
//
// providerName 决定使用哪个 provider 的 DefaultParams 填补私有字段；
// 未传或未注册 → 退回 provider.DefaultProvider。
// tileGrid 形如 "2x2"，决定分块重复嵌入栅格；非法值退回 1x1。
func newRandomKey(creator uint, providerName, tileGrid string) (*model.WatermarkKey, error) {
	if _, err := provider.Get(providerName); err != nil {
		providerName = provider.DefaultProvider
	}
	p, err := provider.Get(providerName)
	if err != nil {
		return nil, err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	seed := int64(binary.BigEndian.Uint64(b[:]))
	if seed == 0 {
		seed = 1
	}
	params := p.DefaultParams()
	tn, tm := parseTileGrid(tileGrid)
	return &model.WatermarkKey{
		Seed:        seed,
		Provider:    p.Name(),
		BlockW:      params.BlockW,
		BlockH:      params.BlockH,
		D1:          params.D1,
		D2:          params.D2,
		Mode:        params.Mode,
		TileN:       tn,
		TileM:       tm,
		Active:      true,
		Fingerprint: fingerprintOf(seed),
		CreatedBy:   creator,
	}, nil
}

func fingerprintOf(seed int64) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(seed))
	sum := sha256.Sum256(buf[:])
	return hex.EncodeToString(sum[:8]) // 16 hex chars
}

func newAuditID() (string, error) {
	var b [auditIDByteLen]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// embedAuditID 委托给 key.Provider；如果 key.TileN/M > 1，把图按栅格切分独立嵌入再拼回。
func embedAuditID(ctx context.Context, img image.Image, auditID string, k *model.WatermarkKey) (image.Image, error) {
	p, err := provider.Get(k.Provider)
	if err != nil {
		return nil, err
	}
	return tile.Embed(ctx, p, img, auditID, k)
}

// tryExtract 委托给 key.Provider，叠加"分块 + 多尺度重采样"扫描：
//   - 1×1 + 1.0 倍：等价于以前的"直接 Extract"
//   - 其它：按栅格切块、按多尺度重采样组合扫描，第一个解出合法 AuditID 即返回
func tryExtract(ctx context.Context, img image.Image, k *model.WatermarkKey) (string, bool) {
	p, err := provider.Get(k.Provider)
	if err != nil {
		return "", false
	}
	return tile.TryExtractWithScales(ctx, p, img, AuditIDLen, k, nil, looksLikeAuditID)
}

func looksLikeAuditID(s string) bool {
	if len(s) != AuditIDLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}

// maxDecodePixels 是允许解码的最大像素数（宽*高）。超过则拒绝，防止「解压炸弹」
// ——一张几十 KB 的图声明极大尺寸，解码时膨胀到数 GB 像素缓冲导致 OOM。
// 8000*8000 ≈ 64M 像素，覆盖正常高清图，同时挡住恶意超大图。
const maxDecodePixels = imgdecode.MaxPixels

// decodeBounded 解码不可信的图片：先 DecodeConfig 检查尺寸（读不出图片头或超过 maxDecodePixels 都拒绝），
// 再解码。水印校验入口都走这里，不要直接调 image.Decode。
func decodeBounded(r io.Reader) (image.Image, string, error) {
	return imgdecode.Bounded(r)
}

// DecodeBounded 供 handler 使用的 decodeBounded。
func DecodeBounded(r io.Reader) (image.Image, string, error) {
	return decodeBounded(r)
}

func decodeImage(src []byte, mime string) (image.Image, string, error) {
	// 先只解析图片头（DecodeConfig 不分配像素缓冲）校验尺寸，读不出或超限直接拒绝。
	if err := imgdecode.Check(src); err != nil {
		return nil, "", err
	}
	mime = strings.ToLower(strings.TrimSpace(mime))
	switch mime {
	case "image/jpeg", "image/jpg":
		img, err := jpeg.Decode(bytes.NewReader(src))
		return img, "image/jpeg", err
	case "image/png":
		img, err := png.Decode(bytes.NewReader(src))
		return img, "image/png", err
	}
	// 兜底：用 image.Decode 自动嗅探
	img, fmtName, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, "", err
	}
	switch fmtName {
	case "jpeg":
		return img, "image/jpeg", nil
	case "png":
		return img, "image/png", nil
	}
	return nil, "", fmt.Errorf("unsupported image format: %s", fmtName)
}

func encodeImage(img image.Image, mime string, jpegQ int) ([]byte, error) {
	var buf bytes.Buffer
	switch mime {
	case "image/jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQ}); err != nil {
			return nil, err
		}
	case "image/png":
		enc := png.Encoder{CompressionLevel: png.DefaultCompression}
		if err := enc.Encode(&buf, img); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unsupported encode mime: %s", mime)
	}
	return buf.Bytes(), nil
}

func isImage(mime string) bool {
	mime = strings.ToLower(strings.TrimSpace(mime))
	return mime == "image/jpeg" || mime == "image/jpg" || mime == "image/png"
}

func cacheKey(fileID, userID, keyID uint) string {
	return fmt.Sprintf("%d:%d:%d", fileID, userID, keyID)
}

// cacheKeyForFixed 固定文字水印的缓存键：不含 user/IP/hour（产物与访问者无关），
// 含配置版本号 version 以便配置变更后旧缓存自动失效。
func cacheKeyForFixed(fileID uint, version string) string {
	return fmt.Sprintf("fixed:%d:%s", fileID, version)
}

// fixedETag 由 fileID + 配置版本 + mime 派生强校验 ETag（带引号）。
// 固定水印产物字节确定，故用强 ETag；下载链路据此支持 If-None-Match → 304。
func fixedETag(fileID uint, version, mime string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%d|%s|%s", fileID, version, mime)))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// 静态错误判定不引入 service 包以避免循环依赖
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "不存在")
}

// 防止编译器抱怨没用到 sync
var _ = sync.Mutex{}
