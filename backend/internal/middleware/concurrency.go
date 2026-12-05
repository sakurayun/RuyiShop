package middleware

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/pkg/response"
)

// ConcurrencyGate 进程内并发闸门：全站最多 global 个、每个用户最多 perUser 个（≤0 不限）同时进行。
// 用于整文件读进内存 / 解码大图这类单次请求就很吃内存的接口：请求数限流挡不住几个并发请求叠加，
// 这里直接限制同时在跑的数量。只在本进程内生效（单实例部署）。
type ConcurrencyGate struct {
	slots   chan struct{}
	perUser int
	wait    time.Duration

	mu    sync.Mutex
	inUse map[uint]int
}

var (
	// ErrGateBusy 全站名额在等待时间内没有空出来。
	ErrGateBusy = errors.New("concurrency gate: busy")
	// ErrGateUserBusy 该用户同时进行的请求已达上限。
	ErrGateUserBusy = errors.New("concurrency gate: too many concurrent requests for user")
)

// NewConcurrencyGate global 全站并发上限；perUser 每用户上限（≤0 不限）；
// wait 全站名额已满时最多排队等待多久（0 = 不等，立即拒绝）。
func NewConcurrencyGate(global, perUser int, wait time.Duration) *ConcurrencyGate {
	if global < 1 {
		global = 1
	}
	return &ConcurrencyGate{
		slots:   make(chan struct{}, global),
		perUser: perUser,
		wait:    wait,
		inUse:   map[uint]int{},
	}
}

// Acquire 占一个名额，成功时返回的 release 必须调用（可重复调用）。uid=0 不做每用户计数。
// 每用户超限立即返回 ErrGateUserBusy；全站已满时最多等 wait（或 ctx 结束），仍没有名额返回 ErrGateBusy。
func (g *ConcurrencyGate) Acquire(ctx context.Context, uid uint) (release func(), err error) {
	if uid != 0 && g.perUser > 0 {
		g.mu.Lock()
		if g.inUse[uid] >= g.perUser {
			g.mu.Unlock()
			return nil, ErrGateUserBusy
		}
		g.inUse[uid]++
		g.mu.Unlock()
	}
	releaseUser := func() {
		if uid == 0 || g.perUser <= 0 {
			return
		}
		g.mu.Lock()
		if g.inUse[uid] <= 1 {
			delete(g.inUse, uid)
		} else {
			g.inUse[uid]--
		}
		g.mu.Unlock()
	}

	select {
	case g.slots <- struct{}{}:
	default:
		if g.wait <= 0 {
			releaseUser()
			return nil, ErrGateBusy
		}
		t := time.NewTimer(g.wait)
		defer t.Stop()
		select {
		case g.slots <- struct{}{}:
		case <-t.C:
			releaseUser()
			return nil, ErrGateBusy
		case <-ctx.Done():
			releaseUser()
			return nil, ErrGateBusy
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			<-g.slots
			releaseUser()
		})
	}, nil
}

// Middleware 把整个请求放进闸门：每用户超限 429，全站繁忙 503。须挂在鉴权之后（按登录用户计数）。
func (g *ConcurrencyGate) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		release, err := g.Acquire(c.Request.Context(), CurrentUserID(c))
		if err != nil {
			AbortGateBusy(c, err)
			return
		}
		defer release()
		c.Next()
	}
}

// AbortGateBusy 按 Acquire 的错误写响应：每用户超限 429，全站繁忙 503（带 Retry-After）。
func AbortGateBusy(c *gin.Context, err error) {
	if errors.Is(err, ErrGateUserBusy) {
		response.TooManyRequests(c, "同时进行的请求太多，请等当前的完成后再试")
		return
	}
	c.Header("Retry-After", "10")
	response.Fail(c, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "服务繁忙，请稍后再试")
}
