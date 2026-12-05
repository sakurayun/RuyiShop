package frontend

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pterm/pterm"
)

// Runner 负责在 dev 模式下拉起前端 vp dev 子进程
type Runner struct {
	cfg config.Frontend
}

func New(cfg config.Frontend) *Runner { return &Runner{cfg: cfg} }

var feTag = pterm.NewStyle(pterm.FgCyan, pterm.Bold).Sprint("[fe]")

func (r *Runner) Start(ctx context.Context) error {
	if !r.cfg.Enabled {
		logger.L.Info("frontend runner disabled")
		return nil
	}

	cmdName, args := r.resolveCommand()
	logger.L.Info("starting frontend", "cmd", cmdName, "cwd", r.cfg.Cwd)

	cmd := exec.CommandContext(ctx, cmdName, args...)
	cmd.Dir = r.cfg.Cwd
	configurePlatform(cmd)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start frontend: %w", err)
	}

	go pipe(stdout, os.Stdout)
	go pipe(stderr, os.Stderr)

	go func() {
		if waitPort(ctx, r.cfg.Port, 180*time.Second) {
			pterm.Success.Printfln("Frontend ready ➜ http://localhost:%d", r.cfg.Port)
		} else {
			pterm.Warning.Printfln("Frontend port :%d 未在预期时间内就绪", r.cfg.Port)
		}
	}()

	go func() {
		if err := cmd.Wait(); err != nil && ctx.Err() == nil {
			logger.L.Warn("frontend exited", "err", err)
		}
	}()
	return nil
}

func (r *Runner) resolveCommand() (string, []string) {
	if _, err := exec.LookPath(r.cfg.Command); err == nil {
		return r.cfg.Command, r.cfg.Args
	}
	logger.L.Warn("primary frontend command not found, fallback",
		"primary", r.cfg.Command, "fallback", r.cfg.FallbackCommand)
	return r.cfg.FallbackCommand, r.cfg.FallbackArgs
}

// pipe 把子进程输出**裸打印**到指定 writer，仅在前面加一个 `[fe]` 标签。
// 不再走 charm log（避免出现 `INFO ... pointshop:` 包装层），保留 vite 自带的色彩。
func pipe(rc io.ReadCloser, out io.Writer) {
	defer rc.Close()
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if line == "" {
			continue
		}
		fmt.Fprintln(out, feTag+" "+line)
	}
}

func waitPort(ctx context.Context, port int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return false
		default:
		}
		conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

var _ = runtime.GOOS
