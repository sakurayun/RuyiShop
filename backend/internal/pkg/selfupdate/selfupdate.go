// Package selfupdate 处理自更新流水线：下载 → 校验 → 解包 → 原地替换 → 重启。
//
// 调用方（service.UpdateService）只关心 Apply(ctx, opts, progress)，平台细节
// （Windows rename trick / Unix chmod）由 swap_unix.go / swap_windows.go 提供。
package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/pointshop/backend/internal/pkg/httpx"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ProgressFn 由调用方传入；selfupdate 在不同阶段调用它向上汇报。
// percent 取值 0..100；stage/message 为业务可读字符串。
type ProgressFn func(percent int, stage, message string)

// ApplyOptions 描述一次自更新的输入。所有字段由 UpdateService 计算好。
type ApplyOptions struct {
	// AssetURL 必填。GitHub release asset 的直接下载 URL（.tar.gz 或 .zip）。
	// 公开仓库直接可用；私有仓库通常会 404，需要走 AssetAPIURL + Token。
	AssetURL string

	// AssetAPIURL 可选。形如 https://api.github.com/repos/x/y/releases/assets/123
	// 私有仓库必须带这个 + Token 才能下到。
	AssetAPIURL string

	// AssetName 必填。形如 "pointshop-v0.1.2-linux-amd64.tar.gz"，
	// 用来在归档内部确定要解出的二进制名 + 在 SHA256SUMS 里查 hash。
	AssetName string

	// SumsURL 必填。同一个 release 下 SHA256SUMS 文件的直接下载 URL。
	SumsURL string

	// SumsAPIURL 可选。SHA256SUMS 的 API URL（私有仓库下载需用）。
	SumsAPIURL string

	// Token 可选。GitHub PAT；私有仓库必填。会注入 Authorization: Bearer。
	Token string

	// HTTPClient 可选；nil 时使用默认 30s 超时的 http.Client。
	HTTPClient *http.Client

	// TempDir 可选；nil 时使用 os.TempDir() 下的 "pointshop-update" 子目录。
	TempDir string
}

// Apply 执行完整自更新流程；progress 可为 nil。
// 返回 nil 表示新二进制已替换到位且子进程已启动，调用方应立即触发 graceful shutdown
// (http.Server.Shutdown + os.Exit(0))；返回错误则调用方仍可正常服务。
func Apply(ctx context.Context, opts ApplyOptions, progress ProgressFn) error {
	if progress == nil {
		progress = func(int, string, string) {}
	}
	if opts.AssetURL == "" || opts.AssetName == "" || opts.SumsURL == "" {
		return errors.New("selfupdate: AssetURL / AssetName / SumsURL 必填")
	}

	client := opts.HTTPClient
	if client == nil {
		client = httpx.NewClient(0) // 下载体积不定，由 ctx 控制超时
	}

	// 默认把临时目录放到可执行文件同目录下（".pointshop-update"）：
	// 让下载、解包、swap 都在同一个文件系统上完成，避免 rename 跨设备触发
	// EXDEV（"invalid cross-device link"）。/tmp 常是独立挂载点 (tmpfs)，
	// 老版本（< v0.0.15）没有 EXDEV 回退路径，会在 swap 阶段直接失败。
	// 同目录写失败时（只读 FS / 权限不足）才回退到 os.TempDir()。
	tmpDir := opts.TempDir
	if tmpDir == "" {
		if exe, err := os.Executable(); err == nil {
			if resolved, err := filepath.EvalSymlinks(exe); err == nil {
				exe = resolved
			}
			candidate := filepath.Join(filepath.Dir(exe), ".pointshop-update")
			if err := os.MkdirAll(candidate, 0o755); err == nil {
				tmpDir = candidate
			}
		}
		if tmpDir == "" {
			tmpDir = filepath.Join(os.TempDir(), "pointshop-update")
		}
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}

	// 1. 下载归档：有 Token 时优先用 API URL（私有仓库必备）
	dlURL, dlAccept := pickDownloadURL(opts.AssetURL, opts.AssetAPIURL, opts.Token)
	archivePath := filepath.Join(tmpDir, opts.AssetName)
	progress(1, "downloading", "开始下载更新包")
	if err := downloadWithProgress(ctx, client, dlURL, dlAccept, opts.Token, archivePath,
		func(pct int, msg string) {
			// 下载占整个流程 0..80%，留 20% 给校验 + 解包 + swap
			progress(pct*80/100, "downloading", msg)
		}); err != nil {
		return fmt.Errorf("download asset: %w", err)
	}

	// 2. 拉 SHA256SUMS 并校验
	progress(82, "verifying", "校验 SHA256")
	sumsURL, sumsAccept := pickDownloadURL(opts.SumsURL, opts.SumsAPIURL, opts.Token)
	expected, err := fetchExpectedHash(ctx, client, sumsURL, sumsAccept, opts.Token, opts.AssetName)
	if err != nil {
		return fmt.Errorf("fetch sha256sums: %w", err)
	}
	actual, err := sha256OfFile(archivePath)
	if err != nil {
		return fmt.Errorf("compute sha256: %w", err)
	}
	if !strings.EqualFold(expected, actual) {
		return fmt.Errorf("sha256 mismatch: expected %s, got %s", expected, actual)
	}

	// 3. 解包出新二进制
	progress(88, "verifying", "解包归档")
	binSuffix := ""
	if runtime.GOOS == "windows" {
		binSuffix = ".exe"
	}
	binName := "pointshop" + binSuffix
	newBinPath := filepath.Join(tmpDir, "pointshop.new"+binSuffix)
	if err := extractBinary(archivePath, binName, newBinPath); err != nil {
		return fmt.Errorf("extract binary: %w", err)
	}

	// 4. 平台分流的 swap
	progress(94, "swapping", "替换运行中的二进制")
	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate self exe: %w", err)
	}
	exePath, _ = filepath.EvalSymlinks(exePath)
	if err := swapBinary(exePath, newBinPath); err != nil {
		return fmt.Errorf("swap binary: %w", err)
	}

	// 5. 启动新进程；调用方负责退出当前进程。
	// 例外：systemd / launchd 环境下不能 fork —— 子进程仍在父进程的 cgroup/job 里，
	// 父进程一退出会被 init 一并带走（systemd 默认 KillMode=control-group）。
	// 此时直接退出，由 init 用 Restart=always 拉起新二进制即可。
	progress(98, "restarting", "启动新版本进程")
	if isManagedByInit() {
		progress(100, "restarting", "重启中，5 秒后请刷新页面")
		return nil
	}
	if err := spawnDetached(exePath); err != nil {
		return fmt.Errorf("spawn new process: %w", err)
	}
	progress(100, "restarting", "重启中，5 秒后请刷新页面")
	return nil
}

// isManagedByInit 探测当前进程是否被 systemd / launchd 托管。
// systemd 会注入 INVOCATION_ID（也可能有 NOTIFY_SOCKET / JOURNAL_STREAM）；
// launchd 会注入 XPC_SERVICE_NAME。任何一个命中都意味着我们不应该自己 fork —
// 退出后由 init 重启更安全（cgroup 不会带走新进程）。
func isManagedByInit() bool {
	for _, key := range []string{"INVOCATION_ID", "JOURNAL_STREAM", "NOTIFY_SOCKET", "XPC_SERVICE_NAME"} {
		if os.Getenv(key) != "" {
			return true
		}
	}
	return false
}

// pickDownloadURL 决定 asset 走 browser URL 还是 API URL。
// 私有仓库必须用 API URL + Authorization + Accept: application/octet-stream；
// GitHub 会签发一个 S3 短期 URL 然后 302，Go http.Client 默认在跨主机重定向时剥掉
// Authorization（防止泄漏给 S3），刚好满足 S3 签名只认 query 的预期。
// 公开仓库 / 无 token 直接走 browser URL，省一次 API 调用。
func pickDownloadURL(browserURL, apiURL, token string) (string, string) {
	if token != "" && apiURL != "" {
		return apiURL, "application/octet-stream"
	}
	if browserURL != "" {
		return browserURL, "application/octet-stream"
	}
	return apiURL, "application/octet-stream"
}

// downloadWithProgress 流式下载并按 5% 阈值 emit 进度。
func downloadWithProgress(
	ctx context.Context,
	client *http.Client,
	url, accept, token, dst string,
	progress func(percent int, message string),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if accept == "" {
		accept = "application/octet-stream"
	}
	req.Header.Set("Accept", accept)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("http %d", resp.StatusCode)
	}

	total := resp.ContentLength // 可能 -1
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 256*1024)
	var read int64
	lastEmit := time.Now()
	lastPct := -1
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			read += int64(n)
			if total > 0 {
				pct := int(read * 100 / total)
				if pct != lastPct && (pct-lastPct >= 1 || time.Since(lastEmit) > 250*time.Millisecond) {
					lastPct = pct
					lastEmit = time.Now()
					progress(pct, fmt.Sprintf("已下载 %s / %s", humanBytes(read), humanBytes(total)))
				}
			} else if time.Since(lastEmit) > 500*time.Millisecond {
				lastEmit = time.Now()
				progress(0, fmt.Sprintf("已下载 %s", humanBytes(read)))
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	return nil
}

func fetchExpectedHash(ctx context.Context, client *http.Client, sumsURL, accept, token, name string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)) // 1MB 上限足够
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// sha256sum 格式：<hex>  <filename>（两个空格）
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if filepath.Base(fields[1]) == name {
			return fields[0], nil
		}
	}
	return "", fmt.Errorf("asset %q not listed in SHA256SUMS", name)
}

func sha256OfFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// extractBinary 从 .tar.gz 或 .zip 归档中抽出名为 binName 的可执行文件到 dst。
// 归档内层目录约定为 release.yml 里的 PKG_DIR/<bin>，但这里只按文件名匹配，
// 不依赖具体目录布局。
func extractBinary(archivePath, binName, dst string) error {
	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractFromZip(archivePath, binName, dst)
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return extractFromTarGz(archivePath, binName, dst)
	default:
		return fmt.Errorf("unsupported archive format: %s", filepath.Base(archivePath))
	}
}

func extractFromZip(archivePath, binName, dst string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if filepath.Base(f.Name) != binName {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeBinary(rc, dst)
		_ = rc.Close()
		return err
	}
	return fmt.Errorf("binary %q not found in %s", binName, filepath.Base(archivePath))
}

func extractFromTarGz(archivePath, binName, dst string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("binary %q not found in %s", binName, filepath.Base(archivePath))
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != binName {
			continue
		}
		return writeBinary(tr, dst)
	}
}

func writeBinary(src io.Reader, dst string) error {
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, src); err != nil {
		return err
	}
	return out.Sync()
}

// spawnDetached 启动一个新进程：脱离当前进程的 stdin/stdout/stderr，
// 让父进程退出后子进程继续运行。args 沿用当前进程的 os.Args[1:]。
func spawnDetached(exePath string) error {
	cmd := exec.Command(exePath, os.Args[1:]...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	configureDetach(cmd) // 平台相关：unix 设 Setsid，windows 设 DETACHED_PROCESS
	if err := cmd.Start(); err != nil {
		return err
	}
	// 子进程已 fork；不 Wait（也不能 Wait，因为父进程要立即退出）
	return cmd.Process.Release()
}

// CleanupOldBinary 删除 Windows rename trick 留下的 <exe>.old 文件。
// Unix 的 .bak 不动 —— 给管理员人工 rollback 的余地。
func CleanupOldBinary() {
	if runtime.GOOS != "windows" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	_ = os.Remove(exe + ".old")
}

func humanBytes(n int64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)
	switch {
	case n >= GB:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(GB))
	case n >= MB:
		return fmt.Sprintf("%.2f MB", float64(n)/float64(MB))
	case n >= KB:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(KB))
	default:
		return fmt.Sprintf("%d B", n)
	}
}
