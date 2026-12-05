package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// Tool 一个 MCP 工具。描述是写给模型看的：用途、什么时候用、参数要点、常见失败、下一步。
type Tool struct {
	Name        string
	Title       string
	Description string
	Schema      map[string]any
	// Scope 需要令牌带的权限（空 = 任何有效令牌）。
	Scope string
	// SuperOnly 只有平台超管能用（分类管理）。
	SuperOnly bool
	// ReadOnly / Destructive / Idempotent → MCP 工具注解；Destructive 还要求参数带 confirm: true，
	// 且令牌要勾「允许不可撤销的操作」（service.ScopeMCPDestructive），否则不列出也不能执行（NV-41）。
	// 删除、整表覆盖 / 替换已有数据、改商品或订单状态、发货的工具都必须标 Destructive。
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	// Untrusted 输出里哪些字段是买家 / 店员 / 物流方写的原文（JSON 键名 → 来源）：返回前包进不可信内容信封（S8）。
	Untrusted map[string]string
	Run       func(c *Call, args json.RawMessage) (any, error)
}

func (t *Tool) descriptor() map[string]any {
	schema := t.Schema
	if schema == nil {
		schema = obj(nil)
	}
	if t.Destructive {
		schema = withConfirm(schema)
	}
	return map[string]any{
		"name":        t.Name,
		"title":       t.Title,
		"description": t.Description,
		"inputSchema": schema,
		"annotations": map[string]any{
			"title":           t.Title,
			"readOnlyHint":    t.ReadOnly,
			"destructiveHint": t.Destructive,
			"idempotentHint":  t.Idempotent || t.ReadOnly,
			"openWorldHint":   false,
		},
	}
}

// ---------- JSON Schema 小工具 ----------

type prop struct {
	name     string
	schema   map[string]any
	required bool
}

func obj(props []prop) map[string]any {
	p := map[string]any{}
	req := []string{}
	for _, x := range props {
		p[x.name] = x.schema
		if x.required {
			req = append(req, x.name)
		}
	}
	out := map[string]any{"type": "object", "properties": p, "additionalProperties": false}
	if len(req) > 0 {
		out["required"] = req
	}
	return out
}

func props(ps ...prop) []prop { return ps }

func req(name string, schema map[string]any) prop {
	return prop{name: name, schema: schema, required: true}
}
func opt(name string, schema map[string]any) prop { return prop{name: name, schema: schema} }

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func enum(desc string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": desc, "enum": values}
}
func integer(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

// idSchema id：整数（也接受数字字符串，见 ID）。
func idSchema(desc string) map[string]any {
	return map[string]any{"type": []string{"integer", "string"}, "description": desc}
}

// money 金额：字符串或数字，币种单位（元），最多两位小数。
func money(desc string) map[string]any {
	return map[string]any{"type": []string{"string", "number"}, "description": desc}
}

func array(desc string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": desc, "items": items}
}

func objOf(desc string, ps ...prop) map[string]any {
	o := obj(ps)
	o["description"] = desc
	return o
}

var confirmProp = opt("confirm", boolean("必须为 true：表示已经向用户说明这次操作并得到同意"))

// withConfirm 破坏性工具的 schema 一定带 confirm（没写的补上；不改原 schema）。
func withConfirm(schema map[string]any) map[string]any {
	props, _ := schema["properties"].(map[string]any)
	if props != nil && props["confirm"] != nil {
		return schema
	}
	out := make(map[string]any, len(schema))
	for k, v := range schema {
		out[k] = v
	}
	np := make(map[string]any, len(props)+1)
	for k, v := range props {
		np[k] = v
	}
	np[confirmProp.name] = confirmProp.schema
	out["properties"] = np
	return out
}

// ID 接受数字或数字字符串（agent 经常把 id 写成字符串）。
type ID uint

func (i *ID) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*i = 0
		return nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return fmt.Errorf("不是有效的 id：%s", string(b))
	}
	*i = ID(n)
	return nil
}

// Money 接受字符串或数字的金额，统一成字符串。
type Money string

func (m *Money) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "null" {
		s = ""
	}
	*m = Money(s)
	return nil
}

// bind 解析参数；出错时给出模型能看懂的提示。
func bind(args json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("参数不对：%v（看一下工具的 inputSchema）", err)
	}
	return nil
}

// ---------- 一次调用 ----------

// Call 一次工具调用：带着外层请求（令牌、IP），把请求转发给现有接口。
type Call struct {
	s      *Server
	c      *gin.Context
	tool   string
	userID uint
	scopes map[string]bool
	super  *bool
}

func (s *Server) newCall(c *gin.Context, tool string) *Call {
	sc := map[string]bool{}
	for _, x := range middleware.OAuthScopes(c) {
		sc[x] = true
	}
	return &Call{s: s, c: c, tool: tool, userID: middleware.CurrentUserID(c), scopes: sc}
}

func (c *Call) ctx() context.Context { return c.c.Request.Context() }

func (c *Call) missingScope(t *Tool) string {
	if t.Scope != "" && !c.scopes[t.Scope] {
		return t.Scope
	}
	if t.Destructive && !c.scopes[service.ScopeMCPDestructive] {
		return service.ScopeMCPDestructive
	}
	return ""
}

func (c *Call) isSuper() bool {
	if c.super == nil {
		ok, _ := service.IsSuperAdmin(c.s.db, c.userID)
		c.super = &ok
	}
	return *c.super
}

// APIError 转发的接口返回了错误。
type APIError struct {
	Status int
	Code   int
	Msg    string
	Data   json.RawMessage
	Hint   string
}

func (e *APIError) Error() string { return e.Msg }

// do 进程内转发：同一个令牌、真实客户端 IP，走完整的中间件链（鉴权、权限、店铺隔离、日志）。
func (c *Call) do(method, path string, query url.Values, body io.Reader, contentType string, header http.Header) (json.RawMessage, error) {
	target := "/api/v1" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	ctx := middleware.WithMCPTool(c.ctx(), c.tool)
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", c.c.GetHeader("Authorization"))
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if p := c.c.GetHeader("X-Forwarded-Proto"); p != "" {
		req.Header.Set("X-Forwarded-Proto", p)
	}
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Host = c.c.Request.Host
	// 真实客户端 IP 放进 RemoteAddr；不复制 X-Forwarded-For（那是反代的，内部请求没有经过反代）。
	req.RemoteAddr = net.JoinHostPort(c.c.ClientIP(), "0")
	rec := httptest.NewRecorder()
	c.s.engine.ServeHTTP(rec, req)

	var env struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	raw := rec.Body.Bytes()
	if err := json.Unmarshal(raw, &env); err != nil {
		if rec.Code >= 400 {
			return nil, &APIError{Status: rec.Code, Msg: fmt.Sprintf("接口返回 %d", rec.Code)}
		}
		return json.RawMessage(raw), nil
	}
	if rec.Code >= 400 || env.Code != 0 {
		ae := &APIError{Status: rec.Code, Code: env.Code, Msg: env.Msg, Data: env.Data}
		ae.Hint = hintFor(ae)
		return nil, ae
	}
	return env.Data, nil
}

func (c *Call) get(path string, query url.Values, out any) error {
	data, err := c.do(http.MethodGet, path, query, nil, "", nil)
	if err != nil {
		return err
	}
	return decodeInto(data, out)
}

func (c *Call) send(method, path string, body any, out any) error {
	return c.sendWithHeader(method, path, body, out, nil)
}

func (c *Call) sendWithHeader(method, path string, body any, out any, header http.Header) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	data, err := c.do(method, path, nil, r, "application/json", header)
	if err != nil {
		return err
	}
	return decodeInto(data, out)
}

func decodeInto(data json.RawMessage, out any) error {
	if out == nil || len(data) == 0 {
		return nil
	}
	if p, ok := out.(*json.RawMessage); ok {
		*p = data
		return nil
	}
	return json.Unmarshal(data, out)
}

// upload 以令牌身份把文件传到商城图片（mall 场景），返回可以用在 cover_url / 图集里的地址。
func (c *Call) upload(filename string, data []byte) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("scene", "mall")
	_ = w.WriteField("owner_type", "mall.mcp.upload")
	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", err
	}
	_ = w.Close()
	raw, err := c.do(http.MethodPost, "/files", nil, &buf, w.FormDataContentType(), nil)
	if err != nil {
		return "", err
	}
	var f struct {
		URL      string `json:"url"`
		PublicID string `json:"public_id"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return "", err
	}
	if f.URL == "" && f.PublicID != "" {
		f.URL = "/api/v1/files/" + f.PublicID
	}
	if f.URL == "" {
		return "", errors.New("上传成功但没有拿到地址")
	}
	return f.URL, nil
}

// merchant 确定店铺：传了就用（权限由接口自己校验）；没传且只属于一个店铺就用那个。
func (c *Call) merchant(given ID) (uint, error) {
	if given != 0 {
		return uint(given), nil
	}
	var ids []uint
	if err := c.s.db.Model(&model.MerchantMember{}).Where("user_id = ?", c.userID).Distinct("merchant_id").
		Pluck("merchant_id", &ids).Error; err != nil {
		return 0, err
	}
	switch len(ids) {
	case 1:
		return ids[0], nil
	case 0:
		return 0, errors.New("你不是任何店铺的成员：请传 merchant_id（超管可以操作任意店铺，先用 shop_overview 查看）")
	default:
		return 0, fmt.Errorf("你属于 %d 个店铺，请传 merchant_id（用 shop_overview 查看各店铺的 id）", len(ids))
	}
}

// hintFor 把常见的接口错误翻译成「下一步怎么做」。
func hintFor(e *APIError) string {
	switch {
	case e.Code == response.CodeListingBlocked:
		return "商品还没满足上架条件：data 里是完整的上架清单，按每个 blocker 的 tools 逐项修好后再调 listing_submit。"
	case e.Status == http.StatusNotFound:
		return "找不到：id 可能不对，或者这个商品 / 订单不属于你的店铺。先用 product_list / order_list 查准 id。"
	case e.Status == http.StatusForbidden && strings.Contains(e.Msg, "scope"):
		return "令牌缺少需要的权限：请用户在商家后台「AI 助手（MCP）」新建勾选了相应权限的令牌。"
	case e.Status == http.StatusForbidden:
		return "没有权限：可能需要店主 / 超管身份，或这个分类仅超管可选。"
	case e.Status == http.StatusConflict:
		return "冲突：数据正在被使用（如规格已被 SKU 引用、组合重复）或状态已经变了。先 product_get 看当前状态。"
	case e.Status == http.StatusTooManyRequests:
		return "请求太频繁，稍等一会儿再试。"
	}
	return ""
}
