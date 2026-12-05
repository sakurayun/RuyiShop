package mcp

import (
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/pkg/response"
)

// CatalogHandler GET /me/mcp/catalog（网页登录态）：商家后台「AI 助手（MCP）」页面展示的工具 / prompts / 资源目录，
// 与 MCP 里实际提供的同源。
func (s *Server) CatalogHandler(c *gin.Context) {
	tools := make([]map[string]any, 0, len(s.tools))
	for _, t := range s.tools {
		// 第一句（到第一个换行或句号）作为摘要
		desc := t.Description
		if i := strings.Index(desc, "\n"); i > 0 {
			desc = desc[:i]
		}
		if i := strings.Index(desc, "。"); i > 0 {
			desc = desc[:i+len("。")]
		}
		tools = append(tools, map[string]any{"name": t.Name, "title": t.Title, "summary": strings.TrimSpace(desc),
			"scope": t.Scope, "read_only": t.ReadOnly, "destructive": t.Destructive, "super_only": t.SuperOnly})
	}
	response.OK(c, gin.H{
		"endpoint":         "/api/v1/mcp",
		"server_name":      ServerName,
		"protocol_version": protocolVersions[0],
		"tools":            tools,
		"prompts":          promptList(),
		"resources":        resourceList(),
	})
}
