// Package webfs 把前端 SPA 构建产物嵌入 Go 二进制，并通过 Gin 提供静态资源 + SPA 路由 fallback。
//
// 目录布局约定：
//
//	internal/pkg/webfs/
//	  embed.go         本文件
//	  dist/            前端 build/client 内容，由 CI 在 go build 前注入；
//	                   仓库里只保留 .gitkeep 让 go:embed 在本地空 dist 下也能编译。
//
// CI 工作流会把 frontend/build/client/* 复制到 dist/，然后 go build 时静态资源就被打进二进制。
package webfs

import (
	"bytes"
	"compress/gzip"
	"embed"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"
)

//go:embed all:dist
var distFS embed.FS

// Sub 返回去掉 "dist/" 前缀后的子 FS（即 SPA 根）。
func sub() (fs.FS, error) {
	return fs.Sub(distFS, "dist")
}

// HasContent 判断 dist 下是否真的有前端产物（CI 之外的本地编译可能只剩 .gitkeep）。
// 主要给 dev 时 main.go 用来决定是否启用嵌入 SPA。
func HasContent() bool {
	root, err := sub()
	if err != nil {
		return false
	}
	_, err = fs.Stat(root, "index.html")
	return err == nil
}

// MountSPA 在 r 上挂载 SPA：
//   - 已被业务接管的前缀（API/swagger/ws/healthz/files）一律放行给原有 handler。
//   - 浏览器扩展 .well-known/* 探测一律 204，避免污染 Gin 日志。
//   - 其它静态资源命中 dist 时按文件返回，未命中则回退 index.html，由 react-router 客户端路由接管。
//
// 必须在所有业务路由注册完之后调用：依赖 NoRoute 兜底。
func MountSPA(r *gin.Engine) {
	if !HasContent() {
		// dev 模式下没有产物：仅吃掉 .well-known 噪音，其它交给 Gin 默认 404。
		r.NoRoute(func(c *gin.Context) {
			if strings.HasPrefix(c.Request.URL.Path, "/.well-known/") {
				c.Status(http.StatusNoContent)
				return
			}
			c.Status(http.StatusNotFound)
		})
		return
	}

	root, _ := sub()
	indexBytes, _ := fs.ReadFile(root, "index.html")
	// 重启后第一批访客不再替所有人做压缩：后台把全部可压缩的产物先压好。
	go warmGzip(root)

	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path

		// 业务前缀严格不接管（防止与 Gin 已有 404 行为冲突）
		if isAPIPath(p) {
			c.Status(http.StatusNotFound)
			return
		}
		// 浏览器/扩展探测
		if strings.HasPrefix(p, "/.well-known/") {
			c.Status(http.StatusNoContent)
			return
		}

		// 尝试当作静态文件取
		rel := strings.TrimPrefix(path.Clean(p), "/")
		if rel == "" || rel == "." {
			serveIndex(c, indexBytes)
			return
		}

		f, err := root.Open(rel)
		if err == nil {
			defer f.Close()
			st, _ := f.Stat()
			if st != nil && !st.IsDir() {
				c.Header("Content-Type", contentTypeOf(rel))
				if isHashed(rel) {
					c.Header("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					c.Header("Cache-Control", "no-cache")
				}
				// 必须显式设置 200：Gin 在进入 NoRoute 链路之前把 writermem.status 预置为 404
				// （c.handlers = engine.allNoRoute + serveError(404)），如果业务侧只 Write body
				// 而不调用 c.Status(...)，最终响应仍是 404 + 我们的 body。
				if wantsGzip(c) && compressible(rel) {
					if gz, ok := gzipped(root, rel); ok {
						writeGzip(c, gz)
						return
					}
				}
				c.Status(http.StatusOK)
				_, _ = io.Copy(c.Writer, f)
				return
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			c.Status(http.StatusInternalServerError)
			return
		}

		// 未命中静态文件 → SPA fallback
		serveIndex(c, indexBytes)
	})
}

func serveIndex(c *gin.Context, body []byte) {
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	if wantsGzip(c) {
		if gz, ok := gzipped(nil, "index.html"); ok {
			writeGzip(c, gz)
			return
		}
	}
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(body)
}

// === gzip ===
//
// 前端产物是按路由拆分的 JS chunk，点击跳转时 react-router 要先下载目标路由的 chunk 才会
// 切换页面。之前静态资源一律原样返回，几百 KB 的 chunk 在公网上要等很久，表现为
// 「点了没反应，要等加载完才跳」。JS/CSS 压缩后通常只剩 1/3～1/4。
//
// 嵌入的文件在进程生命周期内不变（hash 文件名），所以每个文件只压缩一次、结果常驻内存。
//
// 以前是「第一次被请求时现场压缩」：每次重启（部署）后，最先访问的那批用户要等服务端用最高压缩级别
// 把几 MB 的 JS 逐个压完，同一文件的并发请求还会各压一遍，表现为重启后的一段时间商城特别卡、CPU 打满。
// 现在启动时在后台把全部产物预先压好（warmGzip），同一文件只压一次（sync.Once），赶在预压完成前
// 请求到的文件会等那一次压缩完成而不是重复压缩。

type gzEntry struct {
	once sync.Once
	data []byte // nil：压缩失败或不值得压缩
}

var gzCache sync.Map // rel -> *gzEntry

// minGzipSize 太小的文件压缩收益抵不过开销。
const minGzipSize = 1024

func wantsGzip(c *gin.Context) bool {
	for _, part := range strings.Split(c.GetHeader("Accept-Encoding"), ",") {
		enc := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if enc == "gzip" && !strings.Contains(part, "q=0") {
			return true
		}
	}
	return false
}

func compressible(name string) bool {
	for _, ext := range []string{".js", ".mjs", ".css", ".html", ".json", ".svg", ".map", ".txt", ".ttf", ".wasm"} {
		if strings.HasSuffix(name, ext) {
			return true
		}
	}
	return false
}

// gzipped 返回 rel 的 gzip 结果；root 为 nil 时自行取 dist 根。
func gzipped(root fs.FS, rel string) ([]byte, bool) {
	v, _ := gzCache.LoadOrStore(rel, &gzEntry{})
	e := v.(*gzEntry)
	e.once.Do(func() { e.data = compressFile(root, rel) })
	return e.data, e.data != nil
}

func compressFile(root fs.FS, rel string) []byte {
	if root == nil {
		var err error
		if root, err = sub(); err != nil {
			return nil
		}
	}
	raw, err := fs.ReadFile(root, rel)
	if err != nil || len(raw) < minGzipSize {
		return nil
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if _, err := zw.Write(raw); err != nil || zw.Close() != nil || buf.Len() >= len(raw) {
		return nil
	}
	return buf.Bytes()
}

// warmGzip 后台预压缩全部可压缩的产物（index.html 先压，其余按目录顺序）。
func warmGzip(root fs.FS) {
	gzipped(root, "index.html")
	_ = fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !compressible(p) {
			return nil
		}
		gzipped(root, p)
		return nil
	})
}

func writeGzip(c *gin.Context, body []byte) {
	c.Header("Content-Encoding", "gzip")
	c.Header("Vary", "Accept-Encoding")
	c.Header("Content-Length", strconv.Itoa(len(body)))
	c.Status(http.StatusOK)
	_, _ = c.Writer.Write(body)
}

func isAPIPath(p string) bool {
	switch {
	case strings.HasPrefix(p, "/api/"),
		strings.HasPrefix(p, "/swagger/"),
		p == "/ws",
		p == "/healthz":
		return true
	}
	return false
}

// react-router 的 assets 文件名带 hash，可长期 immutable 缓存。
func isHashed(rel string) bool {
	return strings.HasPrefix(rel, "assets/")
}

func contentTypeOf(name string) string {
	switch {
	case strings.HasSuffix(name, ".html"):
		return "text/html; charset=utf-8"
	case strings.HasSuffix(name, ".js"), strings.HasSuffix(name, ".mjs"):
		return "application/javascript; charset=utf-8"
	case strings.HasSuffix(name, ".css"):
		return "text/css; charset=utf-8"
	case strings.HasSuffix(name, ".json"):
		return "application/json; charset=utf-8"
	case strings.HasSuffix(name, ".svg"):
		return "image/svg+xml"
	case strings.HasSuffix(name, ".png"):
		return "image/png"
	case strings.HasSuffix(name, ".jpg"), strings.HasSuffix(name, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(name, ".webp"):
		return "image/webp"
	case strings.HasSuffix(name, ".ico"):
		return "image/x-icon"
	case strings.HasSuffix(name, ".woff2"):
		return "font/woff2"
	case strings.HasSuffix(name, ".woff"):
		return "font/woff"
	case strings.HasSuffix(name, ".ttf"):
		return "font/ttf"
	case strings.HasSuffix(name, ".map"):
		return "application/json; charset=utf-8"
	case strings.HasSuffix(name, ".txt"):
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}
