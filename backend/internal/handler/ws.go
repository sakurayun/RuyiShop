package handler

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/response"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/ws"
	"gorm.io/gorm"
)

const (
	realtimeProtocol = "pointshop.realtime"
	bearerPrefix     = "bearer."
)

var wsOriginChecker = NewWSOriginChecker(config.CORS{})

// ConfigureWSOrigin 使用与 HTTP CORS 一致的白名单约束 WebSocket Origin。
func ConfigureWSOrigin(corsCfg config.CORS) {
	wsOriginChecker = NewWSOriginChecker(corsCfg)
}

// NewWSOriginChecker 构造 WebSocket Origin 校验器。
// 非浏览器客户端可能不带 Origin，此时允许连接；浏览器请求必须命中精确白名单或通配模式。
func NewWSOriginChecker(corsCfg config.CORS) func(*http.Request) bool {
	exact := make(map[string]struct{}, len(corsCfg.AllowOrigins))
	for _, origin := range corsCfg.AllowOrigins {
		exact[origin] = struct{}{}
	}
	patterns := append([]string{}, corsCfg.AllowOriginPatterns...)
	if len(exact) == 0 && len(patterns) == 0 {
		patterns = []string{"http://localhost:*", "http://127.0.0.1:*"}
	}
	return func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		if _, ok := exact[origin]; ok {
			return true
		}
		for _, pattern := range patterns {
			if matchOriginPattern(pattern, origin) {
				return true
			}
		}
		return false
	}
}

func matchOriginPattern(pattern, value string) bool {
	pi, vi := 0, 0
	star := -1
	match := 0
	for vi < len(value) {
		if pi < len(pattern) && pattern[pi] == value[vi] {
			pi++
			vi++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			star = pi
			match = vi
			pi++
		} else if star != -1 {
			pi = star + 1
			match++
			vi = match
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

// 升级器：Origin 走白名单；token 通过 Sec-WebSocket-Protocol 携带，避免落入 URL。
var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	Subprotocols:    []string{realtimeProtocol},
	CheckOrigin:     func(r *http.Request) bool { return wsOriginChecker(r) },
}

type WSHandler struct {
	jm  *jwt.Manager
	db  *gorm.DB // 非 nil 时握手与定期复核都校验用户状态和 token_version
	hub *ws.Hub  // nil = ws.H（测试可注入独立 hub）
}

func NewWS(jm *jwt.Manager) *WSHandler { return &WSHandler{jm: jm} }

// wsRevalidateInterval 在线连接的会话复核间隔：登出（令牌拉黑）、改密 / 禁用（token_version 变化）后，
// 旧连接最迟这么久被服务端关闭。令牌到期则按 exp 定时关闭（见 ws.Hub.ServePump）。
const wsRevalidateInterval = time.Minute

// WithSessionCheck 启用会话复核：握手时校验用户状态与 token_version，并定期复核全部在线连接（NV-57）。
func (h *WSHandler) WithSessionCheck(db *gorm.DB) *WSHandler {
	h.db = db
	h.hubOf().StartRevalidator(wsRevalidateInterval, h.staleClients)
	return h
}

func (h *WSHandler) hubOf() *ws.Hub {
	if h.hub != nil {
		return h.hub
	}
	return ws.H
}

// sessionValid 用户仍启用且 token_version 与令牌一致。
func sessionValid(u *model.User, ver int) bool {
	return u != nil && u.Status == model.UserStatusActive && u.TokenVersion == ver
}

// staleClients 找出会话已失效的连接：令牌被拉黑（登出）、用户被禁用、token_version 变了（改密 / 重置）。
// 查库失败时不断开（下一轮再查）。
func (h *WSHandler) staleClients(clients []*ws.Client) []*ws.Client {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ids := make([]uint, 0, len(clients))
	seen := map[uint]bool{}
	for _, c := range clients {
		if !seen[c.UserID] {
			seen[c.UserID] = true
			ids = append(ids, c.UserID)
		}
	}
	users := map[uint]*model.User{}
	if h.db != nil {
		var rows []model.User
		if err := h.db.WithContext(ctx).Select("id", "status", "token_version").Where("id IN ?", ids).Find(&rows).Error; err != nil {
			return nil
		}
		for i := range rows {
			users[rows[i].ID] = &rows[i]
		}
	}
	var stale []*ws.Client
	for _, c := range clients {
		if h.db != nil && !sessionValid(users[c.UserID], c.Ver) {
			stale = append(stale, c)
			continue
		}
		if c.Token != "" && rds.IsBlacklisted(ctx, c.Token) {
			stale = append(stale, c)
		}
	}
	return stale
}

// Connect godoc
// @Summary  实时通道（WebSocket，二进制协议）
// @Description token 通过 Sec-WebSocket-Protocol 的 bearer.<token> 携带；建立连接后服务器会先发 hello 帧
// @Tags     realtime
// @Router   /ws [get]
func (h *WSHandler) Connect(c *gin.Context) {
	token := websocketBearerToken(c.Request)
	if token == "" {
		response.Unauthorized(c, "missing token")
		return
	}
	if jwt.TooLong(token) {
		response.Unauthorized(c, "invalid token")
		return
	}
	if rds.IsBlacklisted(c.Request.Context(), token) {
		response.Unauthorized(c, "token revoked")
		return
	}
	claims, err := h.jm.Parse(token)
	if err != nil || claims.Type != jwt.TypeAccess {
		response.Unauthorized(c, "invalid token")
		return
	}
	if h.db != nil {
		var u model.User
		if err := h.db.WithContext(c.Request.Context()).Select("id", "status", "token_version").
			First(&u, claims.UserID).Error; err != nil || !sessionValid(&u, claims.Ver) {
			response.Unauthorized(c, "token revoked")
			return
		}
	}

	// 连接名额（每用户 / 全站）在升级前占用，超出直接 429，不升级（NV-57）。
	hub := h.hubOf()
	release, ok := hub.Reserve(claims.UserID)
	if !ok {
		response.TooManyRequests(c, "实时连接过多，请关闭部分页面后重试")
		return
	}
	defer release()

	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	client := &ws.Client{
		UserID: claims.UserID,
		Conn:   conn,
		Key:    ws.DeriveKey(token),
		Token:  token,
		Ver:    claims.Ver,
	}
	if claims.ExpiresAt != nil {
		client.ExpiresAt = claims.ExpiresAt.Time
	}

	// 阻塞直到该连接退出（hello 帧由 ServePump 在 Add 之后入队；令牌到期由 ServePump 定时关闭）
	hub.ServePump(client)
}

func websocketBearerToken(r *http.Request) string {
	for _, raw := range r.Header.Values("Sec-WebSocket-Protocol") {
		if len(raw) > jwt.MaxTokenLen+256 { // 协议名 + 一个令牌远小于此；超长的整段不拆分
			continue
		}
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(part, bearerPrefix) {
				return strings.TrimPrefix(part, bearerPrefix)
			}
		}
	}
	return ""
}
