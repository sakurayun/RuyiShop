package logger

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/lipgloss"
	clog "github.com/charmbracelet/log"
	"github.com/pterm/pterm"
	otellog "go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

// L 全局 logger。控制台输出走 charmbracelet/log；若经 AttachOTel 挂上 OTLP
// LoggerProvider，则每条日志同时以 OTLP Logs 形式导出（见 emit）。
var L *Logger

// Logger 在 charmbracelet 控制台 logger 之上做一层 fan-out：既写终端，也写 OTLP。
// 方法集刻意与 charmbracelet/log 对齐（Info/Warn/Error/Debug/Fatal(msg any, kv ...any)），
// 使既有 logger.L.* 调用点无需改动。
type Logger struct {
	c *clog.Logger
}

// otelSink 持有一个 OTLP log.Logger；用 atomic.Pointer 保证并发安全（守护进程日志）。
type otelSink struct{ lg otellog.Logger }

var otelSinkPtr atomic.Pointer[otelSink]

// AttachOTel 由 telemetry.Setup 在成功建立 LoggerProvider 后调用，开启 OTLP 日志导出。
// 调用前的日志只写控制台；调用后所有 logger.L.* 额外走 OTLP。传 nil 为 no-op。
func AttachOTel(lp *sdklog.LoggerProvider) {
	if lp == nil {
		return
	}
	otelSinkPtr.Store(&otelSink{lg: lp.Logger("pointshop")})
}

// DetachOTel 关闭 OTLP 日志导出（热重载到禁用态时调用）；之后日志只写控制台。
func DetachOTel() {
	otelSinkPtr.Store(nil)
}

// emit 把一条日志转成 OTLP log.Record 发出。ctx 携带活动 span 时，SDK 会自动附带
// trace_id/span_id，实现日志 ↔ trace 关联。未 AttachOTel 时为 no-op。
func emit(ctx context.Context, sev otellog.Severity, sevText string, msg any, kv ...any) {
	s := otelSinkPtr.Load()
	if s == nil {
		return
	}
	var rec otellog.Record
	rec.SetTimestamp(time.Now())
	rec.SetSeverity(sev)
	rec.SetSeverityText(sevText)
	rec.SetBody(otellog.StringValue(fmt.Sprint(msg)))
	for i := 0; i+1 < len(kv); i += 2 {
		rec.AddAttributes(otellog.String(fmt.Sprint(kv[i]), fmt.Sprint(kv[i+1])))
	}
	s.lg.Emit(ctx, rec)
}

func (l *Logger) Debug(msg any, kv ...any) {
	l.c.Debug(msg, kv...)
	emit(context.Background(), otellog.SeverityDebug, "DEBUG", msg, kv...)
}

func (l *Logger) Info(msg any, kv ...any) {
	l.c.Info(msg, kv...)
	emit(context.Background(), otellog.SeverityInfo, "INFO", msg, kv...)
}

func (l *Logger) Warn(msg any, kv ...any) {
	l.c.Warn(msg, kv...)
	emit(context.Background(), otellog.SeverityWarn, "WARN", msg, kv...)
}

func (l *Logger) Error(msg any, kv ...any) {
	l.c.Error(msg, kv...)
	emit(context.Background(), otellog.SeverityError, "ERROR", msg, kv...)
}

// Fatal 记录后退出进程（保留 charmbracelet Fatal 的 os.Exit(1) 语义）。
func (l *Logger) Fatal(msg any, kv ...any) {
	emit(context.Background(), otellog.SeverityFatal, "FATAL", msg, kv...)
	l.c.Fatal(msg, kv...)
}

// *Context 变体：在 ctx 携带活动 span 时使用，使该条日志带上 trace_id/span_id，
// 便于在 SigNoz 里日志与 trace 互跳。仅在请求中间件、Recover 等热点手动使用。
func (l *Logger) InfoContext(ctx context.Context, msg any, kv ...any) {
	l.c.Info(msg, kv...)
	emit(ctx, otellog.SeverityInfo, "INFO", msg, kv...)
}

func (l *Logger) WarnContext(ctx context.Context, msg any, kv ...any) {
	l.c.Warn(msg, kv...)
	emit(ctx, otellog.SeverityWarn, "WARN", msg, kv...)
}

func (l *Logger) ErrorContext(ctx context.Context, msg any, kv ...any) {
	l.c.Error(msg, kv...)
	emit(ctx, otellog.SeverityError, "ERROR", msg, kv...)
}

// Init 配置全局 logger
//   - 不打印 caller（路径太长）
//   - 不带 prefix（"pointshop:" 重复刷屏）
//   - level 缩写并彩色
//   - 时间精确到秒
func Init(env string) {
	level := clog.InfoLevel
	if env == "dev" {
		level = clog.DebugLevel
	}

	styles := clog.DefaultStyles()
	styles.Levels[clog.DebugLevel] = lipgloss.NewStyle().
		SetString("DBG").Bold(true).Foreground(lipgloss.Color("245")) // gray
	styles.Levels[clog.InfoLevel] = lipgloss.NewStyle().
		SetString("INF").Bold(true).Foreground(lipgloss.Color("39")) // cyan
	styles.Levels[clog.WarnLevel] = lipgloss.NewStyle().
		SetString("WRN").Bold(true).Foreground(lipgloss.Color("208")) // orange
	styles.Levels[clog.ErrorLevel] = lipgloss.NewStyle().
		SetString("ERR").Bold(true).Foreground(lipgloss.Color("203")) // red
	styles.Levels[clog.FatalLevel] = lipgloss.NewStyle().
		SetString("FTL").Bold(true).Foreground(lipgloss.Color("196")) // bright red
	styles.Timestamp = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styles.Key = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

	c := clog.NewWithOptions(os.Stderr, clog.Options{
		ReportCaller:    false,
		ReportTimestamp: true,
		TimeFormat:      "15:04:05",
		Level:           level,
	})
	c.SetStyles(styles)
	L = &Logger{c: c}
}

// banner 用紧凑手写 ASCII，宽度 ~52 列，避免在窄终端被自动折行
var bannerLines = []string{
	`  ____       _       _   ____  _                 `,
	` |  _ \ ___ (_)_ __ | |_/ ___|| |__   ___  _ __  `,
	` | |_) / _ \| | '_ \| __\___ \| '_ \ / _ \| '_ \ `,
	` |  __/ (_) | | | | | |_ ___) | | | | (_) | |_) |`,
	` |_|   \___/|_|_| |_|\__|____/|_| |_|\___/| .__/ `,
	`                                          |_|    `,
}

// Banner 打印 ASCII Banner + 信息表格
func Banner(appName, env, addr string) {
	pterm.Println()
	for i, line := range bannerLines {
		style := pterm.NewStyle(pterm.FgLightCyan)
		if i >= 3 {
			style = pterm.NewStyle(pterm.FgLightMagenta)
		}
		style.Println(line)
	}
	pterm.Println()

	_ = pterm.DefaultTable.WithHasHeader().WithBoxed().WithData(pterm.TableData{
		{"Field", "Value"},
		{"App", appName},
		{"Env", env},
		{"Listen", addr},
		{"Started", time.Now().Format("2006-01-02 15:04:05")},
	}).Render()
}

// Section 用 pterm 打印一个二级标题
func Section(title string) {
	pterm.DefaultSection.Println(title)
}

// Spinner 返回一个 pterm spinner，调用方负责 Success/Fail
func Spinner(text string) *pterm.SpinnerPrinter {
	sp, _ := pterm.DefaultSpinner.WithRemoveWhenDone(false).Start(text)
	return sp
}
