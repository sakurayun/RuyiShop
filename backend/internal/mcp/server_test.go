package mcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

func mcpTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("mcp_test_%d", time.Now().UnixNano())
	if err := admin.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		if sqlDB, err := admin.DB(); err == nil {
			sqlDB.Close()
		}
	})
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["search_path"] = schema
	conns := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { conns.Close() })
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conns}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Role{}, &model.Permission{}, &model.ApiToken{}, &model.Merchant{},
		&model.MerchantMember{}, &model.Currency{}); err != nil {
		t.Fatal(err)
	}
	return db
}

type mcpFixture struct {
	srv         *Server
	r           *gin.Engine
	full        string // 商品读写令牌
	readOnly    string // 只读令牌
	destructive string // 商品读写 + 允许不可撤销的操作（mcp:destructive）
	seen        []string
}

// newMCPFixture 外层是真的 MCP 路由（含个人访问令牌鉴权）；被转发的「后台接口」是假的，只记录调用并回固定数据。
func newMCPFixture(t *testing.T) *mcpFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db := mcpTestDB(t)
	u := model.User{Username: "m" + uuid.NewString()[:6], Email: uuid.NewString()[:8] + "@t.local", Status: model.UserStatusActive}
	db.Create(&u)
	role := model.Role{Code: "mall_merchant_admin", Name: "商家管理员"}
	db.Create(&role)
	for _, code := range []string{"mall:product:read", "mall:product:write"} {
		p := model.Permission{Code: code, Name: code, Group: "mall"}
		db.Create(&p)
		db.Exec("INSERT INTO role_permissions (role_id, permission_id) VALUES (?, ?)", role.ID, p.ID)
	}
	db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", u.ID, role.ID)
	m := model.Merchant{Code: "s" + uuid.NewString()[:6], Name: "测试店", IsEnabled: true}
	db.Create(&m)
	db.Create(&model.MerchantMember{MerchantID: m.ID, UserID: u.ID, Role: model.MerchantRoleAdmin})
	db.Create(&model.Currency{Code: "CNY", Name: "人民币", Symbol: "¥", DecimalPlaces: 2, IsEnabled: true})

	tokens := service.NewApiToken(db)
	_, full, err := tokens.Create(u.ID, service.ApiTokenCreateInput{Name: "全", Scopes: []string{"mall:product:read", "mall:product:write"}})
	if err != nil {
		t.Fatal(err)
	}
	_, ro, err := tokens.Create(u.ID, service.ApiTokenCreateInput{Name: "读", Scopes: []string{"mall:product:read"}})
	if err != nil {
		t.Fatal(err)
	}

	_, destr, err := tokens.Create(u.ID, service.ApiTokenCreateInput{Name: "可删", Scopes: []string{"mall:product:read", "mall:product:write", service.ScopeMCPDestructive}})
	if err != nil {
		t.Fatal(err)
	}

	f := &mcpFixture{full: full, readOnly: ro, destructive: destr}
	r := gin.New()
	ok := func(c *gin.Context, data any) { c.JSON(200, response.Body{Code: 0, Msg: "ok", Data: data}) }
	record := func(c *gin.Context) {
		f.seen = append(f.seen, fmt.Sprintf("%s %s auth=%v tool=%s ip=%s", c.Request.Method, c.Request.URL.Path,
			strings.HasPrefix(c.GetHeader("Authorization"), "Bearer psk_"), middleware.MCPToolFrom(c.Request.Context()), c.ClientIP()))
	}
	api := r.Group("/api/v1")
	api.GET("/admin/mall/products/:id", func(c *gin.Context) {
		record(c)
		ok(c, map[string]any{"id": 7, "merchant_id": m.ID, "code": "p-abc", "name": "测试商品", "status": "draft", "product_type": "virtual"})
	})
	api.GET("/admin/mall/products/:id/readiness", func(c *gin.Context) {
		record(c)
		ok(c, map[string]any{"product_id": 7, "status": "draft", "can_submit": false, "blockers": 1,
			"items": []map[string]any{{"key": "skus", "level": "blocker", "title": "还没有 SKU", "section": "specs", "tools": []string{"sku_generate"}}}})
	})
	api.PUT("/admin/mall/products/:id/status", func(c *gin.Context) {
		record(c)
		response.FailData(c, http.StatusUnprocessableEntity, response.CodeListingBlocked, "还有 1 项需要补全才能上架：还没有 SKU",
			map[string]any{"product_id": 7, "can_submit": false, "blockers": 1,
				"items": []map[string]any{{"key": "skus", "level": "blocker", "title": "还没有 SKU", "section": "specs", "tools": []string{"sku_generate"}}}})
	})
	api.DELETE("/admin/mall/products/:id", func(c *gin.Context) { record(c); ok(c, map[string]any{"ok": true}) })
	f.srv = New(r, db, tokens)
	f.srv.Mount(api)
	f.r = r
	return f
}

func (f *mcpFixture) post(t *testing.T, token string, body any, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.RemoteAddr = "203.0.113.9:5555"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	f.r.ServeHTTP(w, req)
	return w
}

func rpc(id int, method string, params any) map[string]any {
	m := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		m["params"] = params
	}
	return m
}

func decode(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("bad json %q: %v", w.Body.String(), err)
	}
	return out
}

func TestMCPProtocol(t *testing.T) {
	f := newMCPFixture(t)

	// 没有令牌 / 网页 JWT：401，带 WWW-Authenticate（不带 resource_metadata）。
	w := f.post(t, "", rpc(1, "initialize", nil))
	if w.Code != 401 || !strings.Contains(w.Header().Get("WWW-Authenticate"), "Bearer") ||
		strings.Contains(w.Header().Get("WWW-Authenticate"), "resource_metadata") {
		t.Fatalf("no token = %d %q", w.Code, w.Header().Get("WWW-Authenticate"))
	}
	if w := f.post(t, "psk_bogus", rpc(1, "ping", nil)); w.Code != 401 {
		t.Fatalf("bad token = %d", w.Code)
	}

	// initialize：协商版本、带说明。
	w = f.post(t, f.full, rpc(1, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}}))
	res := decode(t, w)["result"].(map[string]any)
	if res["protocolVersion"] != "2025-06-18" || !strings.Contains(res["instructions"].(string), "shop_overview") ||
		res["capabilities"].(map[string]any)["tools"] == nil {
		t.Fatalf("initialize = %v", res)
	}
	if !strings.Contains(res["instructions"].(string), "https://example.com/api/v1/files") {
		t.Fatalf("instructions should carry the shop base url: %v", res["instructions"])
	}
	res = decode(t, f.post(t, f.full, rpc(2, "initialize", map[string]any{"protocolVersion": "1999-01-01"})))["result"].(map[string]any)
	if res["protocolVersion"] != protocolVersions[0] {
		t.Fatalf("unknown version → latest, got %v", res["protocolVersion"])
	}
	if w := f.post(t, f.full, rpc(3, "ping", nil), "MCP-Protocol-Version", "1999-01-01"); w.Code != 400 {
		t.Fatalf("unsupported protocol header = %d", w.Code)
	}

	// 通知：202 无响应体；批量：只回有 id 的。
	if w := f.post(t, f.full, map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); w.Code != 202 || w.Body.Len() != 0 {
		t.Fatalf("notification = %d %q", w.Code, w.Body.String())
	}
	w = f.post(t, f.full, []any{rpc(1, "ping", nil), map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"},
		rpc(2, "tools/list", nil)})
	var batch []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &batch); err != nil || len(batch) != 2 {
		t.Fatalf("batch = %s", w.Body.String())
	}
	if e := decode(t, f.post(t, f.full, rpc(4, "nope/method", nil)))["error"].(map[string]any); e["code"].(float64) != codeMethodNotFound {
		t.Fatalf("unknown method = %v", e)
	}

	// GET / DELETE：405（无状态，不开 SSE）。
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequest(m, "/api/v1/mcp", nil)
		rec := httptest.NewRecorder()
		f.r.ServeHTTP(rec, req)
		if rec.Code != 405 {
			t.Fatalf("%s = %d", m, rec.Code)
		}
	}
}

func TestMCPToolsListAndSchemas(t *testing.T) {
	f := newMCPFixture(t)
	names := func(token string) map[string]map[string]any {
		res := decode(t, f.post(t, token, rpc(1, "tools/list", nil)))["result"].(map[string]any)
		out := map[string]map[string]any{}
		for _, x := range res["tools"].([]any) {
			tool := x.(map[string]any)
			out[tool["name"].(string)] = tool
		}
		return out
	}
	full := names(f.full)
	for _, want := range []string{"shop_overview", "product_create", "listing_check", "image_upload"} {
		if full[want] == nil {
			t.Fatalf("missing tool %s", want)
		}
	}
	// 覆盖 / 删除 / 改状态类工具只给勾了「允许不可撤销的操作」的令牌（NV-41）。
	destr := names(f.destructive)
	for _, name := range []string{"sku_update_batch", "listing_submit", "product_update", "product_delete", "product_media_set"} {
		if full[name] != nil {
			t.Fatalf("destructive tool %s listed without mcp:destructive", name)
		}
		if destr[name] == nil {
			t.Fatalf("destructive tool %s missing with mcp:destructive", name)
		}
		if destr[name]["annotations"].(map[string]any)["destructiveHint"] != true {
			t.Fatalf("%s must advertise destructiveHint", name)
		}
	}
	// 令牌没勾订单 / 导入，用户也不是超管：这些工具不出现。
	for _, hidden := range []string{"order_list", "bili_import", "category_manage", "shop_get"} {
		if full[hidden] != nil {
			t.Fatalf("tool %s should be hidden", hidden)
		}
	}
	for name, tool := range full {
		schema, _ := tool["inputSchema"].(map[string]any)
		if schema["type"] != "object" || tool["description"] == "" || tool["title"] == "" {
			t.Fatalf("tool %s descriptor = %v", name, tool)
		}
		ann := tool["annotations"].(map[string]any)
		if _, ok := ann["readOnlyHint"]; !ok {
			t.Fatalf("tool %s has no annotations", name)
		}
	}
	ro := names(f.readOnly)
	if ro["product_create"] != nil || ro["product_get"] == nil {
		t.Fatalf("read-only token tools = %v", ro)
	}
	// 所有工具（不管权限）的 schema 都能序列化、必填字段都在 properties 里。
	for _, tool := range f.srv.tools {
		d := tool.descriptor()
		schema := d["inputSchema"].(map[string]any)
		propsMap := schema["properties"].(map[string]any)
		if reqs, ok := schema["required"].([]string); ok {
			for _, r := range reqs {
				if propsMap[r] == nil {
					t.Fatalf("%s: required %s not in properties", tool.Name, r)
				}
			}
		}
		if _, err := json.Marshal(d); err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		if tool.Destructive && propsMap["confirm"] == nil {
			t.Fatalf("%s is destructive but has no confirm", tool.Name)
		}
	}
}

func callTool(t *testing.T, f *mcpFixture, token, name string, args any) (map[string]any, string) {
	t.Helper()
	res := decode(t, f.post(t, token, rpc(9, "tools/call", map[string]any{"name": name, "arguments": args})))
	r, ok := res["result"].(map[string]any)
	if !ok {
		t.Fatalf("tools/call %s = %v", name, res)
	}
	text := r["content"].([]any)[0].(map[string]any)["text"].(string)
	return r, text
}

func TestMCPToolCalls(t *testing.T) {
	f := newMCPFixture(t)

	// 没有 confirm 的破坏性工具：不转发，直接告诉模型先征得同意。
	r, text := callTool(t, f, f.destructive, "product_delete", map[string]any{"product_id": 7})
	if r["isError"] != true || !strings.Contains(text, "confirm") || len(f.seen) != 0 {
		t.Fatalf("delete without confirm = %v %s seen=%v", r, text, f.seen)
	}
	// 权限不够的工具调用：说明缺什么权限。
	r, text = callTool(t, f, f.readOnly, "product_delete", map[string]any{"product_id": 7, "confirm": true})
	if r["isError"] != true || !strings.Contains(text, "mall:product:write") {
		t.Fatalf("read-only delete = %s", text)
	}

	// 转发带同一个令牌、工具名和真实客户端 IP；id 可以是字符串。
	r, text = callTool(t, f, f.full, "listing_check", map[string]any{"product_id": "7"})
	if r["isError"] == true || !strings.Contains(text, "还没有 SKU") || !strings.Contains(text, "sku_generate") {
		t.Fatalf("listing_check = %s", text)
	}
	if len(f.seen) == 0 || !strings.Contains(f.seen[0], "auth=true tool=listing_check ip=203.0.113.9") {
		t.Fatalf("forwarded = %v", f.seen)
	}
	if r["structuredContent"] == nil {
		t.Fatal("structuredContent missing")
	}

	// 上架被拦：isError + 清单（blockers 和修复工具），不是 JSON-RPC error。
	r, text = callTool(t, f, f.destructive, "listing_submit", map[string]any{"product_id": 7, "confirm": true})
	if r["isError"] != true || !strings.Contains(text, "还没有 SKU") || !strings.Contains(text, "sku_generate") {
		t.Fatalf("listing_submit blocked = %s", text)
	}

	// 参数不对：给出提示。
	r, text = callTool(t, f, f.full, "product_get", map[string]any{"product_id": 7, "bogus": 1})
	if r["isError"] != true || !strings.Contains(text, "参数不对") {
		t.Fatalf("bad args = %s", text)
	}
	// 不存在的工具：JSON-RPC 错误。
	res := decode(t, f.post(t, f.full, rpc(9, "tools/call", map[string]any{"name": "nope", "arguments": map[string]any{}})))
	if res["error"] == nil {
		t.Fatalf("unknown tool = %v", res)
	}
	// SSRF：内网地址不抓。
	r, text = callTool(t, f, f.full, "image_upload", map[string]any{"url": "http://169.254.169.254/latest/meta-data"})
	if r["isError"] != true || !strings.Contains(text, "不允许") {
		t.Fatalf("ssrf = %s", text)
	}
	r, text = callTool(t, f, f.full, "image_upload", map[string]any{"url": "http://127.0.0.1:1/x.png"})
	if r["isError"] != true || !strings.Contains(text, "不允许") {
		t.Fatalf("ssrf loopback = %s", text)
	}
}

func TestMCPPromptsAndResources(t *testing.T) {
	f := newMCPFixture(t)
	res := decode(t, f.post(t, f.full, rpc(1, "prompts/list", nil)))["result"].(map[string]any)
	if len(res["prompts"].([]any)) < 5 {
		t.Fatalf("prompts = %v", res)
	}
	res = decode(t, f.post(t, f.full, rpc(2, "prompts/get", map[string]any{"name": "create_product",
		"arguments": map[string]string{"description": "卖一个 9.9 元的滤镜"}})))["result"].(map[string]any)
	msg := res["messages"].([]any)[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	if !strings.Contains(msg, "卖一个 9.9 元的滤镜") || !strings.Contains(msg, "listing_submit") {
		t.Fatalf("prompt text = %s", msg)
	}
	if e := decode(t, f.post(t, f.full, rpc(3, "prompts/get", map[string]any{"name": "create_product"})))["error"]; e == nil {
		t.Fatal("missing required prompt argument should fail")
	}
	res = decode(t, f.post(t, f.full, rpc(4, "resources/list", nil)))["result"].(map[string]any)
	if len(res["resources"].([]any)) != len(resources) {
		t.Fatalf("resources = %v", res)
	}
	for _, r := range resources {
		got := decode(t, f.post(t, f.full, rpc(5, "resources/read", map[string]any{"uri": r.URI})))["result"].(map[string]any)
		text := got["contents"].([]any)[0].(map[string]any)["text"].(string)
		if len(text) < 100 {
			t.Fatalf("resource %s too short", r.URI)
		}
	}
}

func TestMaskPrivate(t *testing.T) {
	v := maskPrivate(map[string]any{"ship_phone": "13812345678", "items": []any{map[string]any{"receiver_mobile": "+86 13912345678"}},
		"code": "20261007123456789"})
	m := v.(map[string]any)
	if m["ship_phone"] != "138****5678" || m["code"] != "20261007123456789" {
		t.Fatalf("masked = %v", m)
	}
	if inner := m["items"].([]any)[0].(map[string]any)["receiver_mobile"]; inner != "+86 139****5678" {
		t.Fatalf("inner = %v", inner)
	}
}
