// Package mcp 商城内置的 MCP（Model Context Protocol）服务：让 Claude Code、Cursor、Codex 等 AI agent
// 用商家的个人访问令牌（psk_，见 service.ApiTokenService）管理商品、上架、订单、B站导入和店铺设置。
//
// 传输：Streamable HTTP 的无状态子集——POST /api/v1/mcp 收发 JSON-RPC（单条或批量），不发 session id，
// 不开服务端推送的 SSE 流（GET / DELETE 回 405）。
//
// 工具不重复实现业务：每个工具都在进程内把请求转发给现有的 /api/v1/admin/... 接口（dispatch.go），
// 带着同一个令牌，所以权限、店铺隔离、校验、自动编码与网页后台完全一致。
package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// ServerName / ServerVersion initialize 返回的服务端信息。
const (
	ServerName    = "vup-shop"
	ServerTitle   = "VUP 商城"
	ServerVersion = "1.0.0"
)

// 支持的协议版本（新的在前）。客户端要的版本在列表里就照用，否则回最新的。
var protocolVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// JSON-RPC 错误码。
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternal       = -32603
	// codeRateLimited / codeResponseTooLarge 服务端自定义（-32000 ~ -32099）。
	codeRateLimited      = -32029
	codeResponseTooLarge = -32030
)

// 每个请求的工作量上限（NV-58）：批量请求每条消息都是一份完整的工作（tools/call 会在进程内重放一次后台请求），
// 所以每条都计入同一个按用户的限流桶；响应在内存里拼好再写出，总大小也要封顶。
const (
	mcpRateName   = "mcp"
	mcpRateLimit  = 600
	mcpRateWindow = time.Minute
	// mcpMaxBatch 一个批量请求最多几条消息；超出整批拒绝，一条都不执行。
	mcpMaxBatch = 20
)

// mcpMaxResponseBytes 一次响应（单条或整批）编码后的大小上限；超出的消息返回错误而不是结果。变量便于测试调小。
var mcpMaxResponseBytes = 8 << 20

// chargeMessage 批量请求里第 2 条起每条消息再记一次限流（第 1 条已由路由上的 RateLimitByUser 记过）。变量便于测试替换。
var chargeMessage = func(c *gin.Context) bool {
	return middleware.UserRateAllow(c, mcpRateName, mcpRateLimit, mcpRateWindow)
}

// Server MCP 服务。
type Server struct {
	engine http.Handler // gin engine：工具把请求转发给它
	db     *gorm.DB
	tokens *service.ApiTokenService
	tools  []*Tool
	byName map[string]*Tool
}

// New 建好工具目录。engine 是整个 gin 引擎（路由全部注册完后才会被调用，这里只存引用）。
func New(engine http.Handler, db *gorm.DB, tokens *service.ApiTokenService) *Server {
	s := &Server{engine: engine, db: db, tokens: tokens, byName: map[string]*Tool{}}
	for _, group := range [][]*Tool{contextTools(), productTools(), skuTools(), contentTools(),
		listingTools(), orderTools(), biliTools(), shopTools()} {
		for _, t := range group {
			if _, dup := s.byName[t.Name]; dup {
				panic("mcp: duplicate tool " + t.Name)
			}
			s.tools = append(s.tools, t)
			s.byName[t.Name] = t
		}
	}
	return s
}

// Mount 注册路由（在 api 组上，不在 secured 组里：这里自己认个人访问令牌）。
func (s *Server) Mount(api *gin.RouterGroup) {
	h := []gin.HandlerFunc{s.auth, middleware.RateLimitByUser(mcpRateName, mcpRateLimit, mcpRateWindow), s.handle}
	api.POST("/mcp", h...)
	api.GET("/mcp", s.notAllowed)
	api.DELETE("/mcp", s.notAllowed)
}

func (s *Server) notAllowed(c *gin.Context) {
	c.Header("Allow", "POST")
	c.AbortWithStatusJSON(http.StatusMethodNotAllowed, gin.H{"error": "this MCP server is stateless: use POST"})
}

// auth 只认个人访问令牌。401 只带 realm，不带 resource_metadata（否则客户端会去走 OAuth 发现而失败）。
func (s *Server) auth(c *gin.Context) {
	h := c.GetHeader("Authorization")
	token := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
	if !strings.HasPrefix(h, "Bearer ") || !strings.HasPrefix(token, service.ApiTokenPrefix) {
		c.Header("WWW-Authenticate", `Bearer realm="vup-shop", error="invalid_token"`)
		response.Unauthorized(c, "需要个人访问令牌：在商家后台「AI 助手（MCP）」里生成，放在 Authorization: Bearer psk_… 头里")
		return
	}
	a, err := s.tokens.Resolve(token, c.ClientIP())
	if err != nil {
		c.Header("WWW-Authenticate", `Bearer realm="vup-shop", error="invalid_token"`)
		response.Unauthorized(c, "个人访问令牌无效、已过期或已吊销（改过密码后旧令牌会失效），请在商家后台重新生成")
		return
	}
	middleware.SetPATContext(c, token, a)
	c.Next()
}

// ---------- JSON-RPC ----------

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

func (r *rpcRequest) isNotification() bool { return len(r.ID) == 0 || string(r.ID) == "null" }

func (s *Server) handle(c *gin.Context) {
	if v := c.GetHeader("MCP-Protocol-Version"); v != "" && !supportedVersion(v) {
		c.AbortWithStatusJSON(http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: codeInvalidRequest, Message: "unsupported MCP-Protocol-Version: " + v}})
		return
	}
	var raw json.RawMessage
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 8<<20))
	if err := dec.Decode(&raw); err != nil {
		c.JSON(http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: codeParseError, Message: "parse error: " + err.Error()}})
		return
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		var batch []json.RawMessage
		if err := json.Unmarshal(raw, &batch); err != nil || len(batch) == 0 {
			c.JSON(http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
				Error: &rpcError{Code: codeInvalidRequest, Message: "invalid batch"}})
			return
		}
		if len(batch) > mcpMaxBatch {
			c.JSON(http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
				Error: &rpcError{Code: codeInvalidRequest, Message: fmt.Sprintf("batch too large: at most %d messages per request", mcpMaxBatch)}})
			return
		}
		// 先为每条消息预留一份「响应过大」错误的位置：任何时候「已写出 + 预留」都不超过上限，
		// 这样超限时后面的消息仍能各自拿到一个错误，整个响应也不会超过 mcpMaxResponseBytes。
		const tooLargeMsg = "response size limit reached; request less data per call or send the remaining messages in a new request"
		reserved := make([][]byte, len(batch))
		reserve := 0
		for i, one := range batch {
			if e := errorFor(one, codeResponseTooLarge, tooLargeMsg); e != nil {
				reserved[i] = encodeJSON(e)
				reserve += len(reserved[i]) + 1
			}
		}
		if reserve+2 > mcpMaxResponseBytes {
			c.JSON(http.StatusBadRequest, rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
				Error: &rpcError{Code: codeResponseTooLarge, Message: tooLargeMsg}})
			return
		}
		var (
			out   [][]byte
			total = 2 // "[" + "]"
			full  bool
		)
		for i, one := range batch {
			if reserved[i] != nil {
				reserve -= len(reserved[i]) + 1
			}
			var b []byte
			switch {
			case full:
				// 响应已到上限：后面的消息不再执行。
				b = reserved[i]
			case i > 0 && !chargeMessage(c):
				if resp := errorFor(one, codeRateLimited, "rate limited: too many requests, retry later"); resp != nil {
					b = encodeJSON(resp)
				}
			default:
				if resp := s.handleOne(c, one); resp != nil {
					b = encodeJSON(resp)
				}
			}
			if b == nil {
				continue
			}
			if total+len(b)+1+reserve > mcpMaxResponseBytes {
				full = true
				if b = reserved[i]; b == nil {
					continue
				}
			}
			total += len(b) + 1
			out = append(out, b)
		}
		if len(out) == 0 {
			c.Status(http.StatusAccepted)
			return
		}
		body := make([]byte, 0, total)
		body = append(body, '[')
		for i, b := range out {
			if i > 0 {
				body = append(body, ',')
			}
			body = append(body, b...)
		}
		body = append(body, ']', '\n')
		c.Data(http.StatusOK, "application/json; charset=utf-8", body)
		return
	}
	resp := s.handleOne(c, raw)
	if resp == nil {
		c.Status(http.StatusAccepted) // 通知：没有响应体
		return
	}
	b := encodeJSON(resp)
	if len(b) > mcpMaxResponseBytes {
		b = encodeJSON(errorFor(raw, codeResponseTooLarge, "response too large; request less data per call"))
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", append(b, '\n'))
}

// errorFor 给一条消息回错误（不执行它）；通知（没有 id）不回。
func errorFor(raw json.RawMessage, code int, msg string) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: code, Message: msg}}
	}
	if req.isNotification() {
		return nil
	}
	return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: code, Message: msg}}
}

// encodeJSON 不转义 HTML（商品介绍里的 < > & 原样给模型看），去掉末尾换行。
func encodeJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func (s *Server) handleOne(c *gin.Context, raw json.RawMessage) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		return &rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"),
			Error: &rpcError{Code: codeInvalidRequest, Message: "invalid JSON-RPC request"}}
	}
	if req.isNotification() {
		return nil // notifications/initialized、notifications/cancelled……都不用回
	}
	result, rerr := s.dispatchMethod(c, &req)
	resp := &rpcResponse{JSONRPC: "2.0", ID: req.ID}
	if rerr != nil {
		resp.Error = rerr
	} else {
		resp.Result = result
	}
	return resp
}

func (s *Server) dispatchMethod(c *gin.Context, req *rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		v := protocolVersions[0]
		if supportedVersion(p.ProtocolVersion) {
			v = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": v,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"prompts":   map[string]any{"listChanged": false},
				"resources": map[string]any{"listChanged": false, "subscribe": false},
			},
			"serverInfo":   map[string]any{"name": ServerName, "title": ServerTitle, "version": ServerVersion},
			"instructions": instructions(baseURL(c)),
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.listTools(c)}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			return nil, &rpcError{Code: codeInvalidParams, Message: "tools/call needs {name, arguments}"}
		}
		t := s.byName[p.Name]
		if t == nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "unknown tool: " + p.Name}
		}
		return s.callTool(c, t, p.Arguments), nil
	case "prompts/list":
		return map[string]any{"prompts": promptList()}, nil
	case "prompts/get":
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "prompts/get needs {name, arguments}"}
		}
		res, err := getPrompt(p.Name, p.Arguments)
		if err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
		}
		return res, nil
	case "resources/list":
		return map[string]any{"resources": resourceList()}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil
	case "resources/read":
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{Code: codeInvalidParams, Message: "resources/read needs {uri}"}
		}
		res, err := readResource(p.URI)
		if err != nil {
			return nil, &rpcError{Code: -32002, Message: err.Error(), Data: map[string]any{"uri": p.URI}}
		}
		return res, nil
	case "logging/setLevel", "completion/complete":
		return map[string]any{}, nil
	}
	return nil, &rpcError{Code: codeMethodNotFound, Message: "method not found: " + req.Method}
}

// baseURL 商城地址（说明里的 curl 示例用）。
func baseURL(c *gin.Context) string {
	scheme := "https"
	if p := c.GetHeader("X-Forwarded-Proto"); p != "" {
		scheme = p
	} else if c.Request.TLS == nil && (strings.HasPrefix(c.Request.Host, "127.0.0.1") || strings.HasPrefix(c.Request.Host, "localhost")) {
		scheme = "http"
	}
	return scheme + "://" + c.Request.Host
}

func supportedVersion(v string) bool {
	for _, s := range protocolVersions {
		if s == v {
			return true
		}
	}
	return false
}

// ---------- tools ----------

// listTools 只列出这个令牌用得了的工具（权限不够的不给 agent 看，免得它去试）。
func (s *Server) listTools(c *gin.Context) []map[string]any {
	call := s.newCall(c, "")
	out := make([]map[string]any, 0, len(s.tools))
	for _, t := range s.tools {
		if call.missingScope(t) != "" || (t.SuperOnly && !call.isSuper()) {
			continue
		}
		out = append(out, t.descriptor())
	}
	return out
}

// callTool 执行工具。业务失败作为结果返回（isError: true），让模型看到原因和修复建议；协议错误才用 JSON-RPC error。
func (s *Server) callTool(c *gin.Context, t *Tool, args json.RawMessage) map[string]any {
	call := s.newCall(c, t.Name)
	if miss := call.missingScope(t); miss != "" {
		return errorResult(fmt.Errorf("这个令牌没有「%s」权限：请在商家后台「AI 助手（MCP）」里新建一个勾选了它的令牌", miss), nil)
	}
	if t.SuperOnly && !call.isSuper() {
		return errorResult(errors.New("只有平台超管能用这个工具"), nil)
	}
	if len(bytes.TrimSpace(args)) == 0 || string(bytes.TrimSpace(args)) == "null" {
		args = json.RawMessage("{}")
	}
	if t.Destructive {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(args, &fields)
		var confirm bool
		_ = json.Unmarshal(fields["confirm"], &confirm)
		if !confirm {
			return errorResult(fmt.Errorf("「%s」会改动或删除数据，不能撤销：先向用户说明将要做什么并征得同意，再带 confirm: true 调用", t.Title), nil)
		}
		// confirm 只是给这一层看的：转给工具的参数里去掉，没声明 confirm 的工具也照常解析。
		if fields != nil {
			delete(fields, "confirm")
			if b, err := json.Marshal(fields); err == nil {
				args = b
			}
		}
	}
	out, err := t.Run(call, args)
	if err != nil {
		return errorResult(err, out)
	}
	if len(t.Untrusted) > 0 {
		return untrustedResult(wrapUntrusted(out, t.Untrusted))
	}
	return okResult(out)
}

func okResult(v any) map[string]any {
	text := compactJSON(v)
	res := map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}
	if structured := asObject(v); structured != nil {
		res["structuredContent"] = structured
	}
	return res
}

func errorResult(err error, extra any) map[string]any {
	payload := map[string]any{"error": err.Error()}
	var ae *APIError
	if errors.As(err, &ae) {
		payload["status"] = ae.Status
		if ae.Hint != "" {
			payload["hint"] = ae.Hint
		}
		if len(ae.Data) > 0 && string(ae.Data) != "null" {
			payload["data"] = json.RawMessage(ae.Data)
		}
	}
	if extra != nil {
		payload["partial"] = extra
	}
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": compactJSON(payload)}},
		"isError": true,
	}
}

func compactJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprintf("%v", v)
	}
	return strings.TrimSpace(buf.String())
}

// asObject structuredContent 必须是 JSON 对象：map / 结构体照用，数组之类包一层 {items: …}。
func asObject(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	b = bytes.TrimSpace(b)
	if len(b) > 0 && b[0] == '{' {
		var m map[string]any
		if json.Unmarshal(b, &m) == nil {
			return m
		}
		return nil
	}
	if len(b) > 0 && b[0] == '[' {
		var arr []any
		if json.Unmarshal(b, &arr) == nil {
			return map[string]any{"items": arr}
		}
	}
	return nil
}
