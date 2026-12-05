package model

import "regexp"

// SettingKeyAppearance 主题外观配置（首页 Hero 渐变 / 背景图 / 装饰光斑 / 全站主品牌色）。
const SettingKeyAppearance = "appearance.theme"

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// AppearanceHero 首页 Hero 区视觉配置。
//
// 历史上只支持单张 ImageURL；2026-05 起改造为"全局背景图（多图轮播）"：
//   - ImageURLs：完整的图集（顺序即播放顺序）。
//   - ImageURL ：保留为遗留字段；ApplyDefaults 会与 ImageURLs[0] 双向同步，
//     旧前端只读 ImageURL 仍可拿到第一张图。
//   - CarouselIntervalMs ：图与图之间停留的毫秒数（建议 3000~30000）。
//   - CarouselTransitionMs：交叉淡入淡出毫秒数（建议 300~3000）。
type AppearanceHero struct {
	Mode                 string   `json:"mode"` // "gradient" | "image"
	GradientFrom         string   `json:"gradient_from"`
	GradientVia          string   `json:"gradient_via"`
	GradientTo           string   `json:"gradient_to"`
	ImageURL             string   `json:"image_url"`  // 遗留：=ImageURLs[0]
	ImageURLs            []string `json:"image_urls"` // 全局背景图集
	CarouselIntervalMs   int      `json:"carousel_interval_ms"`
	CarouselTransitionMs int      `json:"carousel_transition_ms"`
	BlobA                string   `json:"blob_a"`
	BlobB                string   `json:"blob_b"`
}

// AppearanceGlass 全站毛玻璃风格（开关 + 强度 + 表面不透明度 + 饱和度）。
type AppearanceGlass struct {
	Enabled  bool    `json:"enabled"`
	Blur     int     `json:"blur"`     // px, 0–40
	Opacity  float64 `json:"opacity"`  // 0.30–1.00
	Saturate int     `json:"saturate"` // 100–200，单位 %
}

// AppearanceProfile 站长 / 主播身份信息（前台介绍页 / 直播位置消费）。
type AppearanceProfile struct {
	BiliUID      string `json:"bili_uid"`
	RoomID       string `json:"room_id"`
	FansGroupURL string `json:"fans_group_url"` // 加入粉丝群链接（前台介绍页"加入粉丝群"按钮）
	AnchorName   string `json:"anchor_name"`    // 站长 / 主播名称（前台介绍页 Navbar 左侧显示）
}

// AppearanceMall 商城页面布局配置。
//
//	Layout 控制 /mall（hall）页面的商品陈列方式：
//	  - "by-category"（默认）：按"分类"分段展示，每段一个标题 + 网格
//	  - "waterfall"          ：全部商品打通成瀑布流（封面宽度固定、高度等比缩放）
type AppearanceMall struct {
	Layout string `json:"layout"`
}

// AppearanceSettings 主题外观（key = appearance.theme）。
type AppearanceSettings struct {
	Primary      string            `json:"primary"`
	PrimaryHover string            `json:"primary_hover"`
	Hero         AppearanceHero    `json:"hero"`
	Glass        AppearanceGlass   `json:"glass"`
	Profile      AppearanceProfile `json:"profile"`
	Mall         AppearanceMall    `json:"mall"`
}

// ApplyDefaults 缺省值与现有红色 Hero 一致，保证升级零视觉差。
func (c *AppearanceSettings) ApplyDefaults() {
	if !isHex(c.Primary) {
		c.Primary = "#e10e14"
	}
	if !isHex(c.PrimaryHover) {
		c.PrimaryHover = "#c50a10"
	}
	if c.Hero.Mode != "image" {
		c.Hero.Mode = "gradient"
	}
	if !isHex(c.Hero.GradientFrom) {
		c.Hero.GradientFrom = "#fff5f5"
	}
	if !isHex(c.Hero.GradientVia) {
		c.Hero.GradientVia = "#ffece8"
	}
	if !isHex(c.Hero.GradientTo) {
		c.Hero.GradientTo = "#ffe2dc"
	}
	if !isHex(c.Hero.BlobA) {
		c.Hero.BlobA = "#e10e14"
	}
	if !isHex(c.Hero.BlobB) {
		c.Hero.BlobB = "#ff6b3d"
	}
	// 背景图集与遗留字段双向同步：
	//   - 旧记录只有 ImageURL：把它升级到 ImageURLs[0]
	//   - 新记录有 ImageURLs：去掉空串后回写 ImageURL = ImageURLs[0]
	cleaned := make([]string, 0, len(c.Hero.ImageURLs))
	for _, u := range c.Hero.ImageURLs {
		if u != "" {
			cleaned = append(cleaned, u)
		}
	}
	if len(cleaned) == 0 && c.Hero.ImageURL != "" {
		cleaned = []string{c.Hero.ImageURL}
	}
	c.Hero.ImageURLs = cleaned
	if len(cleaned) > 0 {
		c.Hero.ImageURL = cleaned[0]
	} else {
		c.Hero.ImageURL = ""
	}
	// 轮播节奏：默认 6 秒切换、1.2 秒交叉淡入淡出，并夹紧到合理区间。
	if c.Hero.CarouselIntervalMs <= 0 {
		c.Hero.CarouselIntervalMs = 6000
	} else if c.Hero.CarouselIntervalMs < 1500 {
		c.Hero.CarouselIntervalMs = 1500
	} else if c.Hero.CarouselIntervalMs > 60000 {
		c.Hero.CarouselIntervalMs = 60000
	}
	if c.Hero.CarouselTransitionMs <= 0 {
		c.Hero.CarouselTransitionMs = 1200
	} else if c.Hero.CarouselTransitionMs < 100 {
		c.Hero.CarouselTransitionMs = 100
	} else if c.Hero.CarouselTransitionMs > 5000 {
		c.Hero.CarouselTransitionMs = 5000
	}
	// Glass：旧记录字段为零值时补全到禁用态默认；同时夹紧到合理区间。
	if c.Glass.Blur < 0 {
		c.Glass.Blur = 0
	} else if c.Glass.Blur > 40 {
		c.Glass.Blur = 40
	} else if c.Glass.Blur == 0 && !c.Glass.Enabled && c.Glass.Opacity == 0 && c.Glass.Saturate == 0 {
		c.Glass.Blur = 12 // 整体零值才视为"未配置"，给一份默认强度
	}
	if c.Glass.Opacity <= 0 {
		c.Glass.Opacity = 0.65
	} else if c.Glass.Opacity < 0.30 {
		c.Glass.Opacity = 0.30
	} else if c.Glass.Opacity > 1.0 {
		c.Glass.Opacity = 1.0
	}
	if c.Glass.Saturate <= 0 {
		c.Glass.Saturate = 140
	} else if c.Glass.Saturate < 100 {
		c.Glass.Saturate = 100
	} else if c.Glass.Saturate > 200 {
		c.Glass.Saturate = 200
	}
	// 商城布局：仅接受白名单两种值，其它一律落回 by-category（与历史行为一致）
	if c.Mall.Layout != "waterfall" {
		c.Mall.Layout = "by-category"
	}
}

func isHex(s string) bool { return hexColorRe.MatchString(s) }
