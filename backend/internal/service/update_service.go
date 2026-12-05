package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/pkg/httpx"
	"github.com/pointshop/backend/internal/pkg/selfupdate"
	"github.com/pointshop/backend/internal/pkg/version"
)

// UpdateSettings 系统更新功能的可配置项；持久化到 system_settings 表 key=update.policy。
//
// 字段分两组：
//   - 检查策略（AutoCheckEnabled / CheckIntervalHours / AllowPrerelease）
//     仅决定"何时去 GitHub 拉最新版本"。
//   - 应用策略（AutoApplyEnabled 作为 master + 两个独立的触发条件）
//     AutoApplyNight / AutoApplyIdle 用 OR 关系：任一满足且发现新版本时自动应用。
//     master 关闭 → 永远手动；master 开 + 都不开 → 实际不会触发（用户可见 hint）。
type UpdateSettings struct {
	AutoCheckEnabled   bool `json:"auto_check_enabled"`
	CheckIntervalHours int  `json:"check_interval_hours"`

	// 发布通道：stable / beta / nightly。
	//   stable  → 仅纯 vX.Y.Z（与 GitHub `/releases/latest` 一致）
	//   beta    → stable + 任何 -beta/-rc/-alpha 后缀；不含 nightly
	//   nightly → 全包含（最激进）
	// 通道是"包含关系"：beta 的用户会同时收到 stable 升级；nightly 会收到全部。
	Channel string `json:"channel"`

	// AllowPrerelease 已被 Channel 字段取代，保留 JSON 字段做向后兼容。
	// 应用 defaults 时若 Channel 为空但此字段为 true，则升级为 beta。
	AllowPrerelease bool `json:"allow_prerelease"`

	// === 自动应用（无人值守的下载-替换-重启） ===
	AutoApplyEnabled bool `json:"auto_apply_enabled"`

	// 凌晨低流量时段：本机时区，[start, end) 的小时区间。end<=start 视为跨午夜（如 23~5）。
	AutoApplyNightEnabled   bool `json:"auto_apply_night_enabled"`
	AutoApplyNightStartHour int  `json:"auto_apply_night_start_hour"`
	AutoApplyNightEndHour   int  `json:"auto_apply_night_end_hour"`

	// 持续无访客：最近 N 分钟无任何非流式 API 请求（/healthz / *_stream 等不计入）。
	AutoApplyIdleEnabled bool `json:"auto_apply_idle_enabled"`
	AutoApplyIdleMinutes int  `json:"auto_apply_idle_minutes"`

	// GitHub Personal Access Token，访问私有仓库 release 必备。
	// 公开仓库可以留空。最小权限：classic PAT 只勾 `repo`（私有仓库读取）。
	// 持久化时明文存（system_settings 表只有 setting:read 权限可看），但 GET /settings
	// 返回时永远只 echo 空字符串；PUT 时空串视为"保留旧值"，"-" 视为清空。
	GithubToken string `json:"github_token"`

	// === 国内下载加速（GitHub 镜像 / 代理源） ===
	// 开启后，下载更新包时把 https://github.com/... 直链改写为镜像前缀，
	// 显著提升国内访问 release CDN 的速度。
	//
	// 仅作用于「安装包下载」（检查更新的 api.github.com 元数据仍直连）；且仅对公开仓库
	// （GithubToken 为空）生效——私有仓库走 API + Token 直连，代理无法携带私有鉴权。
	// SHA256SUMS 始终从 GitHub 原站获取（NV-11）：校验值与安装包不同源，镜像替换了安装包也过不了校验。
	// 修改本组设置只允许超管本人（路由 RequireSuperAdmin）。
	GithubMirrorEnabled bool   `json:"github_mirror_enabled"`
	GithubMirror        string `json:"github_mirror"` // 代理前缀，如 https://gh-proxy.com
}

func (s *UpdateSettings) applyDefaults() {
	if s.CheckIntervalHours <= 0 {
		s.CheckIntervalHours = 6
	}
	if s.CheckIntervalHours > 168 {
		s.CheckIntervalHours = 168 // 一周封顶
	}
	// Channel 兜底 + 老字段升级
	switch s.Channel {
	case ChannelStable, ChannelBeta, ChannelNightly:
		// ok
	default:
		if s.AllowPrerelease {
			s.Channel = ChannelBeta
		} else {
			s.Channel = ChannelStable
		}
	}
	// 凌晨默认 02:00 ~ 05:00（业务最低谷）
	if s.AutoApplyNightStartHour < 0 || s.AutoApplyNightStartHour > 23 {
		s.AutoApplyNightStartHour = 2
	}
	if s.AutoApplyNightEndHour < 0 || s.AutoApplyNightEndHour > 23 {
		s.AutoApplyNightEndHour = 5
	}
	// 空闲阈值 5..240 min；默认 30
	if s.AutoApplyIdleMinutes < 5 {
		s.AutoApplyIdleMinutes = 30
	}
	if s.AutoApplyIdleMinutes > 240 {
		s.AutoApplyIdleMinutes = 240
	}
	// 下载加速：规范化镜像前缀；开启但未填则回退到默认源
	s.GithubMirror = strings.TrimSpace(s.GithubMirror)
	if s.GithubMirrorEnabled && s.GithubMirror == "" {
		s.GithubMirror = DefaultGithubMirror
	}
}

const updateSettingsKey = "update.policy"

// 发布通道。约定与 .github/workflows/release.yml 的归类一致；
// 后端 classifyChannel 也使用相同规则。
const (
	ChannelStable  = "stable"
	ChannelBeta    = "beta"
	ChannelNightly = "nightly"
)

// DefaultGithubMirror 是「国内下载加速」开启但未显式指定镜像源时的回退前缀。
// 约定：镜像形如 https://gh-proxy.com，最终地址 = 前缀 + "/" + 原始 https://github.com/... URL。
const DefaultGithubMirror = "https://gh-proxy.com"

// classifyChannel 按 tag 名归类发布通道（与 CI 的 bash 规则保持等价）：
//   - 含 "-nightly" 或以 "nightly-" 开头 → nightly
//   - 纯 vX.Y.Z 形                       → stable
//   - 其它任何 - 后缀（rc/beta/alpha …）  → beta
func classifyChannel(tag string) string {
	if strings.Contains(tag, "-nightly") || strings.HasPrefix(tag, "nightly-") {
		return ChannelNightly
	}
	if !strings.Contains(tag, "-") && strings.HasPrefix(tag, "v") {
		return ChannelStable
	}
	return ChannelBeta
}

// channelAllows 判断订阅 subscribed 通道的用户，是否应该看见 tag 这个版本。
// 高通道包含低通道：beta 用户能看到 stable + beta；nightly 用户看到全部。
func channelAllows(subscribed, tag string) bool {
	tc := classifyChannel(tag)
	switch subscribed {
	case ChannelNightly:
		return true
	case ChannelBeta:
		return tc == ChannelStable || tc == ChannelBeta
	default: // stable
		return tc == ChannelStable
	}
}

// ReleaseInfo 由 CheckLatest 返回；包含解析过的、本平台所需的关键字段。
type ReleaseInfo struct {
	Tag         string    `json:"tag"`
	Channel     string    `json:"channel"` // stable / beta / nightly
	PublishedAt time.Time `json:"published_at"`
	HTMLURL     string    `json:"html_url"` // GitHub 网页地址，前端 "在 GitHub 查看" 按钮
	Body        string    `json:"body"`     // markdown release notes
	Prerelease  bool      `json:"prerelease"`
	AssetName   string    `json:"asset_name"` // 当前平台匹配到的归档名
	AssetURL    string    `json:"asset_url"`  // browser_download_url（公开仓库直接可用）
	AssetAPIURL string    `json:"-"`          // assets/{id} API 端点；私有仓库必须用它带 token 才能下到
	AssetSize   int64     `json:"asset_size"`
	SumsURL     string    `json:"sums_url"` // SHA256SUMS browser_download_url
	SumsAPIURL  string    `json:"-"`        // SHA256SUMS 的 API 端点
}

// UpdateStatus 暴露给前端 GET /status 的形状。
type UpdateStatus struct {
	CurrentVersion string         `json:"current_version"`
	CurrentCommit  string         `json:"current_commit"`
	BuildDate      string         `json:"build_date"`
	Repo           string         `json:"repo"`
	Platform       string         `json:"platform"` // "linux/amd64" 等
	Latest         *ReleaseInfo   `json:"latest,omitempty"`
	HasUpdate      bool           `json:"has_update"`
	LastCheckedAt  time.Time      `json:"last_checked_at"`
	CheckError     string         `json:"check_error,omitempty"`
	Settings       UpdateSettings `json:"settings"`
	Disabled       bool           `json:"disabled"` // dev 构建（无 repo）或 IsDev 时为 true

	// 实时运行指标（让前端能直观看到 daemon 在做什么）
	IdleSeconds    int64  `json:"idle_seconds"`     // 距离上次有效请求的秒数
	ServerHour     int    `json:"server_hour"`      // 服务端本机时区当前小时（0..23）
	AutoApplyState string `json:"auto_apply_state"` // off / waiting / matched
}

// UpdateService 自更新协调器：内存缓存 + GitHub API + selfupdate 包。
type UpdateService struct {
	settings  *SettingService
	asyncTask *AsyncTaskService

	mu        sync.RWMutex
	cache     map[string]*cachedReleaseEntry // channel → release+checkedAt
	lastErr   string
	lastErrAt time.Time

	// 自动应用守护：原子时间戳 + onRestart 钩 + 限流计时器
	lastActivity     atomic.Int64 // unix nano；非流式请求每次都会更新
	lastApplyAttempt atomic.Int64 // unix nano；失败重试间至少 1h 冷却
	autoState        atomic.Value // string；off / waiting / matched，供前端显示

	restartHookMu sync.RWMutex
	restartHook   func()

	httpClient *http.Client
}

// cachedReleaseEntry 是 per-channel 缓存条目。
type cachedReleaseEntry struct {
	release   *ReleaseInfo
	checkedAt time.Time
}

func NewUpdate(settings *SettingService, asyncTask *AsyncTaskService) *UpdateService {
	s := &UpdateService{
		settings:   settings,
		asyncTask:  asyncTask,
		httpClient: httpx.NewClient(20 * time.Second),
		cache:      make(map[string]*cachedReleaseEntry, 3),
	}
	s.autoState.Store("off")
	// 启动那一刻视为"刚刚有活动"，避免冷启动 30s 内被误判为无人值守
	s.lastActivity.Store(time.Now().UnixNano())
	return s
}

// MarkActivity 由 middleware.TrackActivity 在每次非流式 / 非健康检查 API 请求时调用。
// 整个调用路径只摸一个 atomic，不会成为热路径瓶颈。
func (s *UpdateService) MarkActivity() {
	s.lastActivity.Store(time.Now().UnixNano())
}

// IdleFor 返回距离上次活动的时长。
func (s *UpdateService) IdleFor() time.Duration {
	t := s.lastActivity.Load()
	if t == 0 {
		return 24 * time.Hour
	}
	return time.Since(time.Unix(0, t))
}

// SetRestartHook 由 main 在 signal context 装配后注入；触发后等价于收到 sigterm。
func (s *UpdateService) SetRestartHook(fn func()) {
	s.restartHookMu.Lock()
	s.restartHook = fn
	s.restartHookMu.Unlock()
}

func (s *UpdateService) getRestartHook() func() {
	s.restartHookMu.RLock()
	defer s.restartHookMu.RUnlock()
	return s.restartHook
}

// LoadSettings 从 system_settings 读策略；未设置时返回默认值。
func (s *UpdateService) LoadSettings(ctx context.Context) (UpdateSettings, error) {
	var us UpdateSettings
	if err := s.settings.GetJSON(ctx, updateSettingsKey, &us); err != nil && !errors.Is(err, ErrSettingNotFound) {
		return us, err
	}
	us.applyDefaults()
	return us, nil
}

// SaveSettings 持久化策略。
// 若 channel 或 token 发生变化，会清掉所有 channel 的缓存。
// GithubToken 特别处理：传入 "" 视为"保留旧值"（避免前端 GET 后再 PUT 把空值覆盖回去），
// 传入 "-"（一个减号）显式清空。
func (s *UpdateService) SaveSettings(ctx context.Context, in UpdateSettings, operator uint) (UpdateSettings, error) {
	in.applyDefaults()

	old, _ := s.LoadSettings(ctx)
	switch in.GithubToken {
	case "":
		in.GithubToken = old.GithubToken
	case "-":
		in.GithubToken = ""
	}

	if err := s.settings.Set(ctx, updateSettingsKey, in, operator, "系统更新策略"); err != nil {
		return in, err
	}
	if old.Channel != in.Channel || old.GithubToken != in.GithubToken {
		s.InvalidateCache()
	}
	// 返回给前端时不暴露 token 明文
	in.GithubToken = ""
	return in, nil
}

// Status 组装给前端：当前版本 + 最新版本 + 策略 + 上次检查时间。
// 若未曾检查过 latest，会触发一次（带缓存）。
func (s *UpdateService) Status(ctx context.Context) (*UpdateStatus, error) {
	cur := UpdateStatus{
		CurrentVersion: version.Version(),
		CurrentCommit:  version.Commit(),
		BuildDate:      version.BuildDate(),
		Repo:           version.Repo(),
		Platform:       fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH),
	}
	us, err := s.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	cur.Settings = us
	cur.Settings.GithubToken = "" // 状态接口只读权限可见：token 永不回显（与 GET /settings 一致）

	if version.Repo() == "" || version.IsDev() {
		cur.Disabled = true
		return &cur, nil
	}

	// 复用缓存（非强制）
	rel, _ := s.CheckLatest(ctx, false)
	s.mu.RLock()
	if entry := s.cache[us.Channel]; entry != nil {
		cur.LastCheckedAt = entry.checkedAt
	}
	if s.lastErr != "" {
		cur.CheckError = s.lastErr
	}
	s.mu.RUnlock()

	if rel != nil {
		cur.Latest = rel
		cur.HasUpdate = isNewer(rel.Tag, version.Version())
	}

	// 实时指标：让前端能即时看到 daemon 当前判定
	cur.IdleSeconds = int64(s.IdleFor() / time.Second)
	cur.ServerHour = time.Now().Hour()
	if v, ok := s.autoState.Load().(string); ok {
		cur.AutoApplyState = v
	} else {
		cur.AutoApplyState = "off"
	}
	return &cur, nil
}

// CheckLatest 按当前 settings.Channel 拉取最新 release。
// force=false 时复用 5 分钟内的同 channel 缓存；force=true 强制刷新。
// 任何错误都会被记到 s.lastErr，给 Status 显示用。
func (s *UpdateService) CheckLatest(ctx context.Context, force bool) (*ReleaseInfo, error) {
	if version.Repo() == "" {
		return nil, errors.New("当前构建未注入 GitHub 仓库坐标，无法检查更新")
	}
	us, err := s.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	channel := us.Channel

	// 命中缓存
	s.mu.RLock()
	if entry := s.cache[channel]; !force && entry != nil &&
		entry.release != nil && time.Since(entry.checkedAt) < 5*time.Minute {
		rel := entry.release
		s.mu.RUnlock()
		return rel, nil
	}
	s.mu.RUnlock()

	rel, err := s.fetchLatestForChannel(ctx, channel, us.GithubToken)
	if err != nil {
		s.recordErr(err.Error())
		return nil, err
	}

	s.mu.Lock()
	s.cache[channel] = &cachedReleaseEntry{release: rel, checkedAt: time.Now()}
	s.lastErr = ""
	s.mu.Unlock()
	return rel, nil
}

// fetchLatestForChannel 根据 channel 选择不同的 GitHub endpoint：
//   - stable：/releases/latest（GitHub 自动跳过所有 prerelease）
//   - beta / nightly：/releases?per_page=20 然后按 channelAllows 过滤选首条
//
// 私有仓库必须带 token，否则 GitHub 返回 404（API 不区分"不存在"与"无权访问"）。
func (s *UpdateService) fetchLatestForChannel(ctx context.Context, channel, token string) (*ReleaseInfo, error) {
	if channel == ChannelStable {
		var ghRel ghRelease
		if err := s.githubGet(ctx,
			fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", version.Repo()),
			token, &ghRel); err != nil {
			return nil, hintIfPrivate(err, token)
		}
		return assembleReleaseInfo(ghRel)
	}

	var list []ghRelease
	if err := s.githubGet(ctx,
		fmt.Sprintf("https://api.github.com/repos/%s/releases?per_page=20", version.Repo()),
		token, &list); err != nil {
		return nil, hintIfPrivate(err, token)
	}
	for _, r := range list {
		if r.Draft {
			continue
		}
		if !channelAllows(channel, r.TagName) {
			continue
		}
		rel, err := assembleReleaseInfo(r)
		if err != nil {
			// 该 tag 没匹配的平台资源 → 继续看下一个，而不是直接报错
			continue
		}
		return rel, nil
	}
	return nil, fmt.Errorf("仓库 %s 在 %s 通道下没有可用 release（最近 20 条均不匹配）", version.Repo(), channel)
}

// hintIfPrivate 在 404 / 401 时若 token 为空，给出更明确的提示，引导管理员配置 PAT。
func hintIfPrivate(err error, token string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if token == "" && (strings.Contains(msg, "404") || strings.Contains(msg, "401")) {
		return fmt.Errorf("%v；如果 %s 是私有仓库，请在「系统更新 → 检查与应用」设置 GitHub Token", err, version.Repo())
	}
	return err
}

func (s *UpdateService) githubGet(ctx context.Context, url, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub API %d: %s", resp.StatusCode, truncateBody(body))
	}
	return json.Unmarshal(body, out)
}

// assembleReleaseInfo 把单条 ghRelease 转成本平台可下载的 ReleaseInfo。
func assembleReleaseInfo(rel ghRelease) (*ReleaseInfo, error) {
	info, err := pickAssetFor(rel, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	info.Channel = classifyChannel(rel.TagName)
	return info, nil
}

// mirrorRewrite 把 GitHub 公开下载直链改写为国内镜像 / 代理地址。
// 约定：proxy 形如 https://gh-proxy.com，结果 = proxy + "/" + 原始 https://github.com/... URL，
// 这是 gh-proxy / ghproxy 等主流代理的通用形式。
//
// 防御：proxy 为空、缺少 http(s):// scheme，或 rawURL 不是 https://github.com/ 直链
// （如私有仓库的 api.github.com assets 端点）时一律原样返回——镜像帮不上忙，强行拼接反而出错。
func mirrorRewrite(proxy, rawURL string) string {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" || !strings.HasPrefix(rawURL, "https://github.com/") {
		return rawURL
	}
	if !strings.HasPrefix(proxy, "http://") && !strings.HasPrefix(proxy, "https://") {
		return rawURL
	}
	return strings.TrimRight(proxy, "/") + "/" + rawURL
}

// applyDownloadURLs 本次自更新的安装包与 SHA256SUMS 下载地址。
//
// 国内下载加速：仅对公开仓库（无 Token）把安装包直链改写为镜像源。
// 私有仓库（有 Token）会走 selfupdate.pickDownloadURL 的 API 直连分支，
// 镜像无法携带私有鉴权，故这里跳过——保持语义自洽，避免改写了却被丢弃。
// SHA256SUMS 永远用 release 的原始 github.com 地址（NV-11）：校验值若也来自镜像，
// 镜像运营者（或 http 镜像路径上的中间人）就能同时换掉安装包和校验值，决定服务器运行的代码。
// 只返回新值，不动 rel（缓存里始终是原始 github.com 直链）。
func applyDownloadURLs(us UpdateSettings, rel *ReleaseInfo) (assetURL, sumsURL string) {
	assetURL, sumsURL = rel.AssetURL, rel.SumsURL
	if us.GithubMirrorEnabled && us.GithubToken == "" {
		assetURL = mirrorRewrite(us.GithubMirror, assetURL)
	}
	return assetURL, sumsURL
}

// Apply 启动一个 AsyncTask 执行下载-校验-替换-重启；返回 task ID。
// 进程退出由内部 onRestart 钩在 spawn 之后触发（来自 main 注入）。
// operator=0 表示由 daemon 自动触发。
func (s *UpdateService) Apply(ctx context.Context, operator uint) (uint, error) {
	rel, err := s.CheckLatest(ctx, true)
	if err != nil {
		return 0, err
	}
	if !isNewer(rel.Tag, version.Version()) {
		return 0, fmt.Errorf("当前已是最新版本 %s", version.Version())
	}

	us, _ := s.LoadSettings(ctx)

	assetURL, sumsURL := applyDownloadURLs(us, rel)
	opts := selfupdate.ApplyOptions{
		AssetURL:    assetURL,
		AssetAPIURL: rel.AssetAPIURL,
		AssetName:   rel.AssetName,
		SumsURL:     sumsURL,
		SumsAPIURL:  rel.SumsAPIURL,
		Token:       us.GithubToken,
	}

	s.lastApplyAttempt.Store(time.Now().UnixNano())

	taskID, err := s.asyncTask.Run(ctx, "system.update.apply", map[string]any{
		"target_tag":   rel.Tag,
		"asset_name":   rel.AssetName,
		"from_version": version.Version(),
		"automatic":    operator == 0,
	}, operator, func(taskCtx context.Context, emit func(TaskUpdate)) (any, error) {
		err := selfupdate.Apply(taskCtx, opts, func(percent int, stage, message string) {
			emit(TaskUpdate{Progress: percent, Stage: stage, Message: message})
		})
		if err != nil {
			return nil, err
		}
		// 给 SSE 推送 + 用户感知留 1 秒缓冲，再触发 graceful shutdown。
		go func() {
			time.Sleep(1 * time.Second)
			if hook := s.getRestartHook(); hook != nil {
				hook()
			}
		}()
		return map[string]any{"target_tag": rel.Tag}, nil
	})
	return taskID, err
}

// TestMirror 对给定镜像源做一次连通性 / 延迟探测：用最新 release 的 SHA256SUMS
// （体积小，与安装包在同一个 release 下载目录）经镜像改写后发起一次 GET，返回往返延迟。
// 只用于测速；真正更新时校验文件仍从 GitHub 原站取（见 applyDownloadURLs）。
// 复用缓存的 release（不 force，避免测速顺带刷 GitHub）；用独立 8s 超时让失败快速返回，
// 覆盖 s.httpClient 自带的 20s（测速要的是快速反馈，不是耐心等待）。
func (s *UpdateService) TestMirror(ctx context.Context, mirror string) (latencyMS int64, finalURL string, err error) {
	if version.Repo() == "" {
		return 0, "", errors.New("当前构建未注入 GitHub 仓库坐标，无法测速")
	}
	rel, err := s.CheckLatest(ctx, false)
	if err != nil {
		return 0, "", fmt.Errorf("暂无可用 release 用于测速：%w", err)
	}
	if rel == nil || rel.SumsURL == "" {
		return 0, "", errors.New("暂无可用 release 的校验文件用于测速")
	}
	target := mirrorRewrite(mirror, rel.SumsURL)
	if target == rel.SumsURL {
		return 0, "", errors.New("镜像源无效（需以 http(s):// 开头），未能改写下载地址")
	}

	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, target, err
	}
	start := time.Now()
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return 0, target, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	latencyMS = time.Since(start).Milliseconds()
	if resp.StatusCode != http.StatusOK {
		return latencyMS, target, fmt.Errorf("镜像返回 HTTP %d", resp.StatusCode)
	}
	return latencyMS, target, nil
}

// StartAutoCheckDaemon 启动两个互相独立的协程：
//  1. checkLoop：按 settings.CheckIntervalHours 强制刷新缓存
//  2. applyLoop：每分钟评估一次"自动应用条件"，匹配则启动 Apply
func (s *UpdateService) StartAutoCheckDaemon(ctx context.Context) {
	go s.checkLoop(ctx)
	go s.applyLoop(ctx)
}

func (s *UpdateService) checkLoop(ctx context.Context) {
	time.Sleep(30 * time.Second) // 冷启动让出
	for {
		us, _ := s.LoadSettings(ctx)
		if !us.AutoCheckEnabled || version.Repo() == "" {
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Minute):
			}
			continue
		}
		if _, err := s.CheckLatest(ctx, true); err != nil {
			logger.L.Warn("update auto check failed", "err", err)
		}
		interval := time.Duration(us.CheckIntervalHours) * time.Hour
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}
	}
}

// applyLoop 每分钟评估一次「自动应用」条件。
// 关键约束：
//   - master 关闭 → 立即 off
//   - master 开 + 两个子开关都关 → waiting + 告警（永远不会触发）
//   - 必须有新版本（CheckLatest 缓存）+ 至少一个子条件命中 → 触发 Apply
//   - 同一进程内 1 小时只尝试 1 次（防止失败循环）
func (s *UpdateService) applyLoop(ctx context.Context) {
	time.Sleep(60 * time.Second)
	t := time.NewTicker(60 * time.Second)
	defer t.Stop()
	for {
		s.evaluateAutoApply(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *UpdateService) evaluateAutoApply(ctx context.Context) {
	if version.Repo() == "" || version.IsDev() {
		s.autoState.Store("off")
		return
	}
	us, err := s.LoadSettings(ctx)
	if err != nil || !us.AutoApplyEnabled {
		s.autoState.Store("off")
		return
	}
	if !us.AutoApplyNightEnabled && !us.AutoApplyIdleEnabled {
		// 两个子条件都关 = 没有触发器；视为 waiting 让前端提示
		s.autoState.Store("waiting")
		return
	}

	// 必须先有 cached release 且确实更新（按当前 channel）
	s.mu.RLock()
	var rel *ReleaseInfo
	if entry := s.cache[us.Channel]; entry != nil {
		rel = entry.release
	}
	s.mu.RUnlock()
	if rel == nil || !isNewer(rel.Tag, version.Version()) {
		s.autoState.Store("waiting")
		return
	}

	// 1h 冷却
	if last := s.lastApplyAttempt.Load(); last != 0 && time.Since(time.Unix(0, last)) < time.Hour {
		s.autoState.Store("waiting")
		return
	}

	now := time.Now()
	matched := ""
	if us.AutoApplyNightEnabled && inHourWindow(now.Hour(), us.AutoApplyNightStartHour, us.AutoApplyNightEndHour) {
		matched = "night"
	}
	if matched == "" && us.AutoApplyIdleEnabled &&
		s.IdleFor() >= time.Duration(us.AutoApplyIdleMinutes)*time.Minute {
		matched = "idle"
	}
	if matched == "" {
		s.autoState.Store("waiting")
		return
	}

	s.autoState.Store("matched")
	logger.L.Warn("update auto-apply: triggering",
		"reason", matched,
		"from", version.Version(),
		"to", rel.Tag,
	)
	if _, err := s.Apply(ctx, 0); err != nil {
		logger.L.Error("update auto-apply: Apply() failed", "err", err)
		s.autoState.Store("waiting")
	}
}

// inHourWindow 判断小时是否在 [start, end) 区间内。
// end<=start 时视为跨午夜：例如 start=23, end=5 → 23/0/1/2/3/4 命中，5..22 不命中。
func inHourWindow(hour, start, end int) bool {
	if start == end {
		return false
	}
	if start < end {
		return hour >= start && hour < end
	}
	// 跨午夜
	return hour >= start || hour < end
}

func (s *UpdateService) recordErr(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.lastErrAt = time.Now()
	s.mu.Unlock()
}

// InvalidateCache 在 channel 切换后调用，避免新通道命中旧通道缓存的版本。
// SaveSettings 自动调一次。
func (s *UpdateService) InvalidateCache() {
	s.mu.Lock()
	s.cache = make(map[string]*cachedReleaseEntry, 3)
	s.mu.Unlock()
}

// --- 内部：GitHub API 响应解析与平台资源筛选 ---

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	PublishedAt time.Time `json:"published_at"`
	HTMLURL     string    `json:"html_url"`
	Body        string    `json:"body"`
	Prerelease  bool      `json:"prerelease"`
	Draft       bool      `json:"draft"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	URL                string `json:"url"` // assets/{id} API 端点；私有仓库下载必备
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// pickAssetFor 从 ghRelease.Assets 里挑出本平台对应归档 + SHA256SUMS。
// 命名规则与 release.yml 一致：pointshop-<tag>-<goos>-<goarch>.{tar.gz|zip}
func pickAssetFor(rel ghRelease, goos, goarch string) (*ReleaseInfo, error) {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	platformSuffix := fmt.Sprintf("-%s-%s%s", goos, goarch, ext)

	var assetName, assetURL, assetAPIURL, sumsURL, sumsAPIURL string
	var assetSize int64
	for _, a := range rel.Assets {
		switch {
		case a.Name == "SHA256SUMS":
			sumsURL = a.BrowserDownloadURL
			sumsAPIURL = a.URL
		case len(a.Name) > len(platformSuffix) &&
			a.Name[len(a.Name)-len(platformSuffix):] == platformSuffix:
			assetName = a.Name
			assetURL = a.BrowserDownloadURL
			assetAPIURL = a.URL
			assetSize = a.Size
		}
	}
	if assetName == "" {
		return nil, fmt.Errorf("release %s 没有匹配 %s/%s 的归档", rel.TagName, goos, goarch)
	}
	if sumsURL == "" {
		return nil, fmt.Errorf("release %s 缺少 SHA256SUMS 校验文件", rel.TagName)
	}
	return &ReleaseInfo{
		Tag:         rel.TagName,
		PublishedAt: rel.PublishedAt,
		HTMLURL:     rel.HTMLURL,
		Body:        rel.Body,
		Prerelease:  rel.Prerelease,
		AssetName:   assetName,
		AssetURL:    assetURL,
		AssetAPIURL: assetAPIURL,
		AssetSize:   assetSize,
		SumsURL:     sumsURL,
		SumsAPIURL:  sumsAPIURL,
	}, nil
}

// isNewer 简单的版本比较：
//   - 主版本号 (vMAJOR.MINOR.PATCH) 数字段不同 → 数字大者更新
//   - 主版本号相同但 tag 字符串不同 → 视为更新（覆盖 beta/nightly 等场景，
//     例如 v1.2.3 ↔ v1.2.3-nightly.20260511：通道决定能看见哪个；
//     既然 GitHub 给到了，就信任它是用户期望的较新版本）
//   - 完全相等 → false
func isNewer(latestTag, currentVersion string) bool {
	if latestTag == "" || currentVersion == "" {
		return false
	}
	if currentVersion == "dev" {
		return true
	}
	a := trimV(latestTag)
	b := trimV(currentVersion)
	if a == b {
		return false
	}
	as, bs := splitSemver(a), splitSemver(b)
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			x = as[i]
		}
		if i < len(bs) {
			y = bs[i]
		}
		if x != y {
			return x > y
		}
	}
	// 主版本号一致但完整 tag 不同：beta/nightly 后缀场景 → 视为可更新
	return true
}

func trimV(s string) string {
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		return s[1:]
	}
	return s
}

func splitSemver(s string) []int {
	parts := []int{}
	num := 0
	hasDigit := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch >= '0' && ch <= '9' {
			num = num*10 + int(ch-'0')
			hasDigit = true
			continue
		}
		if ch == '.' {
			if hasDigit {
				parts = append(parts, num)
			}
			num = 0
			hasDigit = false
			continue
		}
		// "-rc.1" 等后缀：在第一个非数字 / 非点处停下；预发版视为"小于正式版"
		if hasDigit {
			parts = append(parts, num)
		}
		return parts
	}
	if hasDigit {
		parts = append(parts, num)
	}
	return parts
}

func truncateBody(b []byte) string {
	const max = 200
	if len(b) > max {
		return string(b[:max]) + "..."
	}
	return string(b)
}
