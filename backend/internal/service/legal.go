package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/legal"
)

// LegalService 《用户协议》《隐私政策》：后台「系统设置 → 用户协议与隐私政策」编辑，保存即生效。
//
// 正文存在 system_settings（legal.terms / legal.privacy）；从未保存过时正文为空（Empty=true，版本为空串）。
// 网站与桌面应用都读 GET /api/v1/legal/:doc。渲染结果缓存在进程内，保存时清掉（单实例部署）。
type LegalService struct {
	settings *SettingService

	mu    sync.RWMutex
	cache map[string]*LegalDocView
}

func NewLegal(settings *SettingService) *LegalService {
	return &LegalService{settings: settings, cache: map[string]*LegalDocView{}}
}

const legalMaxRunes = 100_000

var (
	ErrLegalUnknown = errors.New("协议不存在")
	ErrLegalEmpty   = errors.New("正文不能为空")
	ErrLegalTooLong = errors.New("正文太长（最多 10 万字）")
)

// legalStored system_settings 里存的一份协议。
type legalStored struct {
	Markdown  string    `json:"markdown"`
	Version   string    `json:"version"`
	UpdatedAt time.Time `json:"updated_at"`
	UpdatedBy uint      `json:"updated_by"`
}

// LegalDocView 对外的一份协议（网站与桌面应用）。
type LegalDocView struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	// Version 用户同意的版本：后台保存时选择「发布为新版本」才会变。
	Version   string     `json:"version"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
	Markdown  string     `json:"markdown"`
	HTML      string     `json:"html"`
	// Customized 后台保存过正文。
	Customized bool `json:"customized"`
	// Empty 还没有正文（后台从未保存过）：markdown / html 为空串，前端可隐藏协议入口或显示「暂无」。
	Empty bool `json:"empty"`
}

// LegalAdminView 后台编辑页：当前正文（DefaultMarkdown 恒为空串，保留字段兼容旧前端）。
type LegalAdminView struct {
	LegalDocView
	DefaultMarkdown string `json:"default_markdown"`
	UpdatedBy       uint   `json:"updated_by,omitempty"`
}

func legalSettingKey(key string) string { return "legal." + key }

// Get 一份协议（key = terms / privacy）。
func (s *LegalService) Get(ctx context.Context, key string) (*LegalDocView, error) {
	if !legal.Valid(key) {
		return nil, ErrLegalUnknown
	}
	s.mu.RLock()
	v := s.cache[key]
	s.mu.RUnlock()
	if v != nil {
		return v, nil
	}
	v, _, err := s.load(ctx, key)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.cache[key] = v
	s.mu.Unlock()
	return v, nil
}

func (s *LegalService) load(ctx context.Context, key string) (*LegalDocView, *legalStored, error) {
	var st legalStored
	stored := false
	if s.settings != nil {
		err := s.settings.GetJSON(ctx, legalSettingKey(key), &st)
		switch {
		case err == nil:
			stored = strings.TrimSpace(st.Markdown) != ""
		case !errors.Is(err, ErrSettingNotFound):
			return nil, nil, err
		}
	}
	v := &LegalDocView{Key: key, Version: legal.DefaultVersion}
	if stored {
		v.Markdown, v.Customized = st.Markdown, true
		if st.Version != "" {
			v.Version = st.Version
		}
		if !st.UpdatedAt.IsZero() {
			t := st.UpdatedAt
			v.UpdatedAt = &t
		}
	} else {
		v.Markdown = legal.Default(key)
	}
	html, err := legal.Render(v.Markdown)
	if err != nil {
		return nil, nil, err
	}
	v.HTML = html
	v.Empty = strings.TrimSpace(v.Markdown) == ""
	v.Title = legal.TitleOf(v.Markdown)
	if v.Title == "" {
		v.Title = legal.DefaultTitle(key)
	}
	if !stored {
		return v, nil, nil
	}
	return v, &st, nil
}

// AdminGet 后台编辑页读取。
func (s *LegalService) AdminGet(ctx context.Context, key string) (*LegalAdminView, error) {
	if !legal.Valid(key) {
		return nil, ErrLegalUnknown
	}
	v, st, err := s.load(ctx, key)
	if err != nil {
		return nil, err
	}
	out := &LegalAdminView{LegalDocView: *v, DefaultMarkdown: legal.Default(key)}
	if st != nil {
		out.UpdatedBy = st.UpdatedBy
	}
	return out, nil
}

// LegalUpdateInput 后台保存。NewVersion=true 时版本号更新为保存时间：之后登录的用户同意的是新版本。
// 只改错别字之类的小修改可以不发布新版本。
type LegalUpdateInput struct {
	Markdown   string `json:"markdown"`
	NewVersion bool   `json:"new_version"`
}

// Update 保存一份协议，立即生效。
func (s *LegalService) Update(ctx context.Context, key string, in LegalUpdateInput, operator uint) (*LegalAdminView, error) {
	if !legal.Valid(key) {
		return nil, ErrLegalUnknown
	}
	text := strings.ReplaceAll(in.Markdown, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		return nil, ErrLegalEmpty
	}
	if utf8.RuneCountInString(text) > legalMaxRunes {
		return nil, ErrLegalTooLong
	}
	if _, err := legal.Render(text); err != nil {
		return nil, err
	}
	cur, _, err := s.load(ctx, key)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	version := cur.Version
	// 第一次保存（还没有版本号）一律生成版本：用户同意的必须是一个确定的版本。
	if in.NewVersion || version == "" {
		version = legalVersionAt(now, cur.Version)
	}
	st := legalStored{Markdown: text, Version: version, UpdatedAt: now, UpdatedBy: operator}
	if err := s.settings.Set(ctx, legalSettingKey(key), st, operator, "《"+legal.DefaultTitle(key)+"》正文"); err != nil {
		return nil, err
	}
	s.mu.Lock()
	delete(s.cache, key)
	s.mu.Unlock()
	return s.AdminGet(ctx, key)
}

// legalVersionAt 新版本号：保存日期（北京时间）；同一天再发布一次时带上时分，保证和上一版不同。
func legalVersionAt(t time.Time, previous string) string {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}
	day := t.In(loc).Format("2006-01-02")
	if !strings.HasPrefix(previous, day) {
		return day
	}
	v := t.In(loc).Format("2006-01-02 15:04")
	if v == previous {
		v = t.In(loc).Format("2006-01-02 15:04:05")
	}
	return v
}

// Preview 后台编辑时的实时预览。
func (s *LegalService) Preview(markdown string) (string, error) {
	if utf8.RuneCountInString(markdown) > legalMaxRunes {
		return "", ErrLegalTooLong
	}
	return legal.Render(markdown)
}

// CurrentVersion 用户登录时同意的协议版本：两份中较新的那个（版本号按日期写，可直接比较）；都没有正文时为空串。
func (s *LegalService) CurrentVersion(ctx context.Context) string {
	latest := legal.DefaultVersion
	for _, key := range legal.Keys {
		if v, err := s.Get(ctx, key); err == nil && v.Version > latest {
			latest = v.Version
		}
	}
	return latest
}
