// Package version 持有构建时由 ldflags 注入的版本元信息。
//
// 注入点在 cmd/server/main.go 的包级变量 (version/commit/buildDate/repo)，
// main 包在 init() 中调用 version.Init() 把值同步过来。这样既允许 main 包用
// `-X main.version=...` 风格（go build 命令最直白），又能在其它子包通过
// import 拿到稳定的访问点。
package version

import "sync/atomic"

var (
	v atomic.Value // string，当前版本，例如 "v0.1.2" 或 "dev"
	c atomic.Value // string，git commit 短哈希
	b atomic.Value // string，构建时间 RFC3339
	r atomic.Value // string，"owner/repo"
)

const (
	devVersion = "dev"
	devCommit  = "none"
	devDate    = "unknown"
)

func init() {
	v.Store(devVersion)
	c.Store(devCommit)
	b.Store(devDate)
	r.Store("")
}

// Init 由 cmd/server/main.go 的 init() 调用，把 ldflags 注入的值同步过来。
// 任何字段为空字符串时保留当前默认（dev）。
func Init(version, commit, buildDate, repo string) {
	if version != "" {
		v.Store(version)
	}
	if commit != "" {
		c.Store(commit)
	}
	if buildDate != "" {
		b.Store(buildDate)
	}
	if repo != "" {
		r.Store(repo)
	}
}

// Version 返回当前二进制版本号；dev 构建为 "dev"。
func Version() string { return v.Load().(string) }

// Commit 返回 git commit 短哈希；dev 构建为 "none"。
func Commit() string { return c.Load().(string) }

// BuildDate 返回构建时间 (RFC3339)；dev 构建为 "unknown"。
func BuildDate() string { return b.Load().(string) }

// Repo 返回 GitHub 仓库坐标 "owner/repo"；dev 构建为空字符串。
// 自更新服务依赖此值定位 release；为空时应禁用更新功能。
func Repo() string { return r.Load().(string) }

// IsDev 判断当前是否未经 CI 注入版本（开发环境运行）。
func IsDev() bool { return Version() == devVersion }
