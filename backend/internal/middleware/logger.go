package middleware

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pterm/pterm"
)

// 方法颜色
var methodStyle = map[string]*pterm.Style{
	"GET":    pterm.NewStyle(pterm.FgLightCyan, pterm.Bold),
	"POST":   pterm.NewStyle(pterm.FgLightGreen, pterm.Bold),
	"PUT":    pterm.NewStyle(pterm.FgLightYellow, pterm.Bold),
	"DELETE": pterm.NewStyle(pterm.FgLightRed, pterm.Bold),
	"PATCH":  pterm.NewStyle(pterm.FgLightMagenta, pterm.Bold),
}

func methodColor(m string) string {
	if s, ok := methodStyle[m]; ok {
		return s.Sprintf("%-6s", m)
	}
	return fmt.Sprintf("%-6s", m)
}

func statusColor(code int) string {
	style := pterm.NewStyle(pterm.FgLightGreen)
	switch {
	case code >= 500:
		style = pterm.NewStyle(pterm.FgLightRed, pterm.Bold)
	case code >= 400:
		style = pterm.NewStyle(pterm.FgLightYellow, pterm.Bold)
	case code >= 300:
		style = pterm.NewStyle(pterm.FgCyan)
	}
	return style.Sprintf("%d", code)
}

func RequestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		// 跳过高频静态/探活/遥测上报类，避免噪声
		if strings.HasPrefix(path, "/swagger/") || path == "/healthz" ||
			path == "/favicon.ico" || strings.HasPrefix(path, "/otel/") {
			c.Next()
			return
		}
		start := time.Now()
		c.Next()
		latency := time.Since(start)

		// 单行输出：METHOD STATUS PATH latency ip
		line := fmt.Sprintf("%s %s %s  %s  %s",
			methodColor(c.Request.Method),
			statusColor(c.Writer.Status()),
			path,
			pterm.Gray(latency.Truncate(time.Microsecond).String()),
			pterm.Gray(c.ClientIP()),
		)
		// MCP 工具转发进来的内部请求：标上是哪个工具调的，便于审计。
		if tool := MCPToolFrom(c.Request.Context()); tool != "" {
			line += pterm.Gray("  mcp:" + tool)
		}
		// 用 *Context 变体：otelgin 已把 span 放进请求 ctx，日志随之带上 trace_id/span_id，
		// 在 SigNoz 里可从该请求日志直接跳到对应 trace。
		logger.L.InfoContext(c.Request.Context(), line)
	}
}

type mcpToolKey struct{}

// WithMCPTool 标记这个请求是 MCP 工具在进程内转发的（值只能由服务端代码设置，客户端伪造不了）。
func WithMCPTool(ctx context.Context, tool string) context.Context {
	return context.WithValue(ctx, mcpToolKey{}, tool)
}

// MCPToolFrom 取 WithMCPTool 设置的工具名（不是 MCP 转发的请求返回空）。
func MCPToolFrom(ctx context.Context) string {
	v, _ := ctx.Value(mcpToolKey{}).(string)
	return v
}

func Recover() gin.HandlerFunc {
	return gin.CustomRecoveryWithWriter(nil, func(c *gin.Context, err any) {
		logger.L.ErrorContext(c.Request.Context(), "panic recovered", "err", err, "path", c.Request.URL.Path)
		c.AbortWithStatusJSON(500, gin.H{"code": 500, "msg": "服务暂时出错，请稍后再试"})
	})
}
