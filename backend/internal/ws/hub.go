package ws

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pointshop/backend/internal/logger"
)

// 连接上限（NV-57）：每个连接都占一个 goroutine、读写缓冲和文件描述符，单进程服务所有店铺，
// 不能让一个账号无限开连接。超出时握手阶段就拒绝（429），不升级。
const (
	MaxConnsPerUser = 5
	MaxConnsTotal   = 2000
)

// 服务端主动断开时的关闭码（4000-4999 为应用自定义）。前端收到关闭后会用当前令牌重连。
const (
	CloseSessionExpired = 4001 // 令牌到期
	CloseSessionRevoked = 4003 // 已登出 / 改密 / 禁用（令牌被吊销或 token_version 变化）
)

// Client 表示一个登录用户的 WS 连接
type Client struct {
	UserID uint
	Conn   *websocket.Conn
	Key    []byte // session key (来自 token 派生)
	// Token 握手用的访问令牌；定期复核时查黑名单（登出会拉黑）。
	Token string
	// Ver 令牌里的 token_version；复核时与用户当前值比较。
	Ver int
	// ExpiresAt 令牌到期时间；到期由服务端关闭连接（零值 = 不定时）。
	ExpiresAt time.Time

	send      chan []byte
	closeOnce sync.Once
}

// Validator 复核一批在线连接，返回需要断开的那些（令牌已吊销、用户被禁用或 token_version 变了）。
type Validator func(clients []*Client) []*Client

// Hub 维护 userID -> 多个连接（同一账号多端登录）
type Hub struct {
	mu      sync.RWMutex
	clients map[uint]map[*Client]struct{}

	// 连接名额：含握手中（已占位未升级）和已连上的。
	slots      map[uint]int
	slotTotal  int
	maxPerUser int
	maxTotal   int

	validateMu sync.Mutex
	validator  Validator
	revalOnce  sync.Once
}

var H = NewHub()

func NewHub() *Hub { return NewHubWithLimits(MaxConnsPerUser, MaxConnsTotal) }

// NewHubWithLimits 自定义连接上限（测试用）。
func NewHubWithLimits(perUser, total int) *Hub {
	return &Hub{
		clients:    map[uint]map[*Client]struct{}{},
		slots:      map[uint]int{},
		maxPerUser: perUser,
		maxTotal:   total,
	}
}

// Reserve 在升级前为 userID 占一个连接名额。已达每用户或全站上限时返回 ok=false。
// 成功时返回的 release 必须在连接结束（或升级失败）时调用，可重复调用。
func (h *Hub) Reserve(userID uint) (release func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.slots[userID] >= h.maxPerUser || h.slotTotal >= h.maxTotal {
		return func() {}, false
	}
	h.slots[userID]++
	h.slotTotal++
	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.slots[userID] <= 1 {
				delete(h.slots, userID)
			} else {
				h.slots[userID]--
			}
			h.slotTotal--
		})
	}, true
}

// Count 当前已连上的连接数（userID=0 时为全站）。
func (h *Hub) Count(userID uint) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if userID != 0 {
		return len(h.clients[userID])
	}
	n := 0
	for _, set := range h.clients {
		n += len(set)
	}
	return n
}

func (h *Hub) Add(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set, ok := h.clients[c.UserID]
	if !ok {
		set = map[*Client]struct{}{}
		h.clients[c.UserID] = set
	}
	set[c] = struct{}{}
	logger.L.Info("ws connected", "user_id", c.UserID, "total", len(set))
}

func (h *Hub) Remove(c *Client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if set, ok := h.clients[c.UserID]; ok {
		delete(set, c)
		if len(set) == 0 {
			delete(h.clients, c.UserID)
		}
	}
	close(c.send)
}

// Disconnect 由服务端关闭一个连接：先发关闭帧（尽力），再关底层连接；读循环随之退出并从 hub 移除。
func (h *Hub) Disconnect(c *Client, code int, reason string) {
	c.closeOnce.Do(func() {
		if c.Conn == nil {
			return
		}
		_ = c.Conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason),
			time.Now().Add(2*time.Second))
		_ = c.Conn.Close()
	})
}

// snapshot 某个用户（userID=0 时为全部）当前的连接。
func (h *Hub) snapshot(userID uint) []*Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*Client
	for uid, set := range h.clients {
		if userID != 0 && uid != userID {
			continue
		}
		for c := range set {
			out = append(out, c)
		}
	}
	return out
}

// StartRevalidator 每隔 interval 用 v 复核全部在线连接，断开它返回的那些（登出、改密、禁用后的旧连接）。
// 只生效一次；之后 RevalidateUser 也用同一个 v。
func (h *Hub) StartRevalidator(interval time.Duration, v Validator) {
	h.revalOnce.Do(func() {
		h.validateMu.Lock()
		h.validator = v
		h.validateMu.Unlock()
		go func() {
			t := time.NewTicker(interval)
			defer t.Stop()
			for range t.C {
				h.revalidate(0)
			}
		}()
	})
}

func (h *Hub) revalidate(userID uint) {
	h.validateMu.Lock()
	v := h.validator
	h.validateMu.Unlock()
	if v == nil {
		return
	}
	clients := h.snapshot(userID)
	if len(clients) == 0 {
		return
	}
	for _, c := range v(clients) {
		h.Disconnect(c, CloseSessionRevoked, "session revoked")
	}
}

// RevalidateUser 用户的会话刚失效（禁用、改密、token_version 递增）时调用：稍等让「强制下线」等通知帧先发出，
// 再复核该用户的连接，断开已失效的。没有注册复核器时什么都不做（之后的定期复核兜底）。
func (h *Hub) RevalidateUser(userID uint) {
	if userID == 0 {
		return
	}
	time.AfterFunc(time.Second, func() { h.revalidate(userID) })
}

// NotifyUser 向某用户的所有连接推送
func (h *Hub) NotifyUser(userID uint, evt byte, payload any) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	set, ok := h.clients[userID]
	if !ok {
		return
	}
	for c := range set {
		frame, err := Encode(c.Key, evt, payload)
		if err != nil {
			continue
		}
		select {
		case c.send <- frame:
		default:
			// 慢消费者直接丢弃
		}
	}
}

// Broadcast 向所有在线连接推送（用各自的 session key 加密）
func (h *Hub) Broadcast(evt byte, payload any) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, set := range h.clients {
		for c := range set {
			frame, err := Encode(c.Key, evt, payload)
			if err != nil {
				continue
			}
			select {
			case c.send <- frame:
			default:
			}
		}
	}
}

// NotifyUsers 用于角色 / 菜单变化时通知一组受影响的用户
func (h *Hub) NotifyUsers(userIDs []uint, evt byte, payload any) {
	for _, uid := range userIDs {
		h.NotifyUser(uid, evt, payload)
	}
}

// ServePump 启动一个连接的读 / 写循环；调用方退出时会从 hub 移除。
// 令牌到期（ExpiresAt）时服务端关闭连接：连接寿命不超过握手令牌的有效期。
func (h *Hub) ServePump(c *Client) {
	c.send = make(chan []byte, 16)
	h.Add(c)
	defer func() {
		h.Remove(c)
		_ = c.Conn.Close()
	}()
	if !c.ExpiresAt.IsZero() {
		timer := time.AfterFunc(time.Until(c.ExpiresAt), func() {
			h.Disconnect(c, CloseSessionExpired, "token expired")
		})
		defer timer.Stop()
	}

	// hello 帧：直接放入该连接的发送队列
	if frame, err := Encode(c.Key, EventHello, map[string]any{"ok": true, "user_id": c.UserID}); err == nil {
		c.send <- frame
	}

	// 写循环
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case msg, ok := <-c.send:
				if !ok {
					return
				}
				_ = c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := c.Conn.WriteMessage(websocket.BinaryMessage, msg); err != nil {
					return
				}
			case <-ticker.C:
				_ = c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if err := c.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
					return
				}
			}
		}
	}()

	// 读循环（仅用于探测断连，不期望客户端主动发数据）
	c.Conn.SetReadLimit(8 << 10)
	_ = c.Conn.SetReadDeadline(time.Now().Add(120 * time.Second))
	c.Conn.SetPongHandler(func(string) error {
		_ = c.Conn.SetReadDeadline(time.Now().Add(120 * time.Second))
		return nil
	})
	for {
		if _, _, err := c.Conn.ReadMessage(); err != nil {
			return
		}
	}
}
