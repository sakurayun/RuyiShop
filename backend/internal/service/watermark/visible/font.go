// Package visible 实时叠加可见水印（明水印），不持久化产物。
//
// 字体加载：运行时从磁盘读 TTF/OTF；按 sizePx 缓存 font.Face；
// 通过 mtime 失效允许运维替换字体后无需重启（短 TTL 探测）。
package visible

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// ErrFontUnavailable 字体不可用：路径未配置 / 读盘失败 / 解析失败。
// 调用方应捕获该错误并降级（跳过明水印，原图直返）。
var ErrFontUnavailable = errors.New("visible watermark: font unavailable")

// Loader 字体加载器。线程安全。
type Loader struct {
	mu          sync.RWMutex
	primary     string   // 由配置/构造参数指定的首选路径
	fallbacks   []string // 兜底搜索路径
	parsed      *opentype.Font
	parsedFrom  string
	parsedMtime time.Time
	checkedAt   time.Time
	faces       map[float64]font.Face
	// parseCache 按"已解析路径 → *opentype.Font"缓存，供 FaceFor 使用。
	// 解析后的 sfnt.Font 只读、可被多个 face 并发引用；避免反复解析大字体（MiSans ~20MB）。
	parseCache map[string]*opentype.Font
}

// NewLoader 用首选路径构造 Loader；fallbacks 是兜底候选。
// 路径都允许为空：调用 Face 时返回 ErrFontUnavailable。
func NewLoader(primary string, fallbacks ...string) *Loader {
	return &Loader{
		primary:   primary,
		fallbacks: fallbacks,
		faces:     make(map[float64]font.Face),
	}
}

// SetPath 热更新首选路径（管理后台改 settings.font_path 时调用）。
func (l *Loader) SetPath(p string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if p == l.primary {
		return
	}
	l.primary = p
	l.invalidateLocked()
}

// Face 返回指定像素大小的 font.Face；不可用时返回 ErrFontUnavailable。
// 多个 size 共享同一份 *opentype.Font，仅 NewFace 的开销。
func (l *Loader) Face(sizePx float64) (font.Face, error) {
	if sizePx < 6 {
		sizePx = 6
	}
	if sizePx > 256 {
		sizePx = 256
	}
	l.mu.RLock()
	if l.parsed != nil && time.Since(l.checkedAt) < 30*time.Second {
		if f, ok := l.faces[sizePx]; ok {
			l.mu.RUnlock()
			return f, nil
		}
	}
	l.mu.RUnlock()

	l.mu.Lock()
	defer l.mu.Unlock()

	if err := l.ensureParsedLocked(); err != nil {
		return nil, err
	}

	if f, ok := l.faces[sizePx]; ok {
		return f, nil
	}
	face, err := opentype.NewFace(l.parsed, &opentype.FaceOptions{
		Size:    sizePx,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: NewFace: %v", ErrFontUnavailable, err)
	}
	l.faces[sizePx] = face
	return face, nil
}

// FaceFor 为指定 path（含兜底）原子地返回一个**全新**的 font.Face。
//
// 相比 SetPath + Face 两段式调用，本方法解决两个并发问题：
//  1. 路径解析与 face 创建在同一把锁内完成，避免「A 设了路径、B 抢先改路径、A 再取 face」拿到错字体；
//  2. 每次返回独立的 opentype.Face —— opentype.Face 的栅格化会改内部 buf/rast/mask，
//     **不能跨 goroutine 共享**；独立 face 让并发渲染各用各的，杜绝花字 / 偶发 panic。
//
// 解析后的 *opentype.Font 按路径缓存复用（只读、可并发引用），不重复解析大字体。
// 代价：不再做磁盘字体 mtime 热更新（运维替换磁盘字体需重启）；内嵌字体不受影响。
func (l *Loader) FaceFor(path string, sizePx float64) (font.Face, error) {
	if sizePx < 6 {
		sizePx = 6
	}
	if sizePx > 256 {
		sizePx = 256
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	ft, err := l.parsedFontForLocked(path)
	if err != nil {
		return nil, err
	}
	face, err := opentype.NewFace(ft, &opentype.FaceOptions{
		Size:    sizePx,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: NewFace: %v", ErrFontUnavailable, err)
	}
	return face, nil
}

// parsedFontForLocked 解析 path（含兜底候选）为 *opentype.Font，按解析路径缓存。调用方须持锁。
func (l *Loader) parsedFontForLocked(path string) (*opentype.Font, error) {
	if l.parseCache == nil {
		l.parseCache = make(map[string]*opentype.Font)
	}
	candidates := make([]string, 0, 1+len(l.fallbacks))
	if path != "" {
		candidates = append(candidates, filepath.Clean(path))
	}
	for _, p := range l.fallbacks {
		if p == "" {
			continue
		}
		candidates = append(candidates, filepath.Clean(p))
	}
	for _, p := range candidates {
		if ft, ok := l.parseCache[p]; ok {
			return ft, nil
		}
		// 1) embed:* — 内嵌字节
		if data, ok := embeddedFontFor(p); ok {
			ft, err := opentype.Parse(data)
			if err != nil {
				continue
			}
			l.parseCache[p] = ft
			return ft, nil
		}
		// 2) 磁盘路径
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		ft, err := opentype.Parse(data)
		if err != nil {
			continue
		}
		l.parseCache[p] = ft
		return ft, nil
	}
	return nil, ErrFontUnavailable
}

func (l *Loader) ensureParsedLocked() error {
	candidates := l.candidatesLocked()
	if len(candidates) == 0 {
		return ErrFontUnavailable
	}

	// 已解析且首选路径未变 → 检查 mtime（embed:* 没有 mtime，直接复用）
	if l.parsed != nil && l.parsedFrom == candidates[0] {
		if _, ok := embeddedFontFor(l.parsedFrom); ok {
			l.checkedAt = time.Now()
			return nil
		}
		if fi, err := os.Stat(l.parsedFrom); err == nil && fi.ModTime().Equal(l.parsedMtime) {
			l.checkedAt = time.Now()
			return nil
		}
		l.invalidateLocked()
	}

	for _, p := range candidates {
		// 1) embed:* — 直接走内嵌字节，无需触盘
		if data, ok := embeddedFontFor(p); ok {
			ft, err := opentype.Parse(data)
			if err != nil {
				continue
			}
			l.parsed = ft
			l.parsedFrom = p
			l.parsedMtime = time.Time{}
			l.checkedAt = time.Now()
			l.faces = make(map[float64]font.Face)
			return nil
		}
		// 2) 普通磁盘路径
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		ft, err := opentype.Parse(data)
		if err != nil {
			continue
		}
		l.parsed = ft
		l.parsedFrom = p
		l.parsedMtime = fi.ModTime()
		l.checkedAt = time.Now()
		l.faces = make(map[float64]font.Face)
		return nil
	}
	return ErrFontUnavailable
}

func (l *Loader) candidatesLocked() []string {
	out := make([]string, 0, 1+len(l.fallbacks))
	if p := filepath.Clean(l.primary); l.primary != "" {
		out = append(out, p)
	}
	for _, p := range l.fallbacks {
		if p == "" {
			continue
		}
		out = append(out, filepath.Clean(p))
	}
	return out
}

func (l *Loader) invalidateLocked() {
	for _, f := range l.faces {
		_ = f.Close()
	}
	l.parsed = nil
	l.parsedFrom = ""
	l.parsedMtime = time.Time{}
	l.faces = make(map[float64]font.Face)
}

// DefaultFallbacks 字体兜底候选。**第一条永远是内嵌的 MiSans VF**：
// 保证后端解压即用、跨平台一致；其后是常见 CJK 字体路径，作为运维主动替换字体的窗口。
func DefaultFallbacks() []string {
	return []string{
		EmbedFontDefault, // 内嵌 MiSans VF —— 与前台视觉一致的首选兜底
		EmbedFontDouyin,  // 内嵌 Douyin Sans Bold —— 副字体兜底
		"./assets/fonts/wm.ttf",
		"./assets/fonts/wm.otf",
		"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/System/Library/Fonts/PingFang.ttc",
		"C:/Windows/Fonts/msyh.ttc",
		"C:/Windows/Fonts/simhei.ttf",
	}
}
