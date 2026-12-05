package service

import (
	"context"
	"sync"
	"time"

	rds "github.com/pointshop/backend/internal/redis"
)

// 失败次数计数：短信验证码校验与密码登录共用，用来挡在线爆破。
//
// 键是调用方给的业务键（如 "sms:login:13800138000"、"pwd:hana"），窗口从第一次失败起算。
// 生产走 Redis；Redis 未初始化（单测）或不可用时退回进程内计数 —— 只部署一个实例，
// 进程内计数同样有效，不能因为 Redis 故障就放开爆破。

type attemptStore interface {
	// Failures 返回 key 当前累计的失败次数和距窗口结束的剩余时间。
	Failures(ctx context.Context, key string) (int, time.Duration)
	// Fail 记一次失败，返回记完后的次数。
	Fail(ctx context.Context, key string, window time.Duration) int
	// Clear 清零（成功或重新发码后）。
	Clear(ctx context.Context, key string)
}

type redisAttempts struct{ fallback *memoryAttempts }

func (r redisAttempts) Failures(ctx context.Context, key string) (int, time.Duration) {
	if n, ttl, ok := rds.AttemptFailures(ctx, key); ok {
		return n, ttl
	}
	return r.fallback.Failures(ctx, key)
}

func (r redisAttempts) Fail(ctx context.Context, key string, window time.Duration) int {
	if n, ok := rds.AttemptFail(ctx, key, window); ok {
		return n
	}
	return r.fallback.Fail(ctx, key, window)
}

func (r redisAttempts) Clear(ctx context.Context, key string) {
	rds.AttemptClear(ctx, key)
	r.fallback.Clear(ctx, key)
}

type memoryAttempt struct {
	n     int
	until time.Time
}

type memoryAttempts struct {
	mu   sync.Mutex
	rows map[string]memoryAttempt
}

func newMemoryAttempts() *memoryAttempts { return &memoryAttempts{rows: map[string]memoryAttempt{}} }

func (m *memoryAttempts) Failures(_ context.Context, key string) (int, time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[key]
	if !ok {
		return 0, 0
	}
	left := time.Until(row.until)
	if left <= 0 {
		delete(m.rows, key)
		return 0, 0
	}
	return row.n, left
}

func (m *memoryAttempts) Fail(_ context.Context, key string, window time.Duration) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	// 顺手清理过期行，免得长期运行后堆积。
	if len(m.rows) > 10000 {
		for k, v := range m.rows {
			if now.After(v.until) {
				delete(m.rows, k)
			}
		}
	}
	row, ok := m.rows[key]
	if !ok || now.After(row.until) {
		row = memoryAttempt{until: now.Add(window)}
	}
	row.n++
	m.rows[key] = row
	return row.n
}

func (m *memoryAttempts) Clear(_ context.Context, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rows, key)
}

var processAttempts = newMemoryAttempts()

// attempts 取失败计数存储。单测可用 SetAttemptStore 注入独立实例。
func (s *AuthService) attempts() attemptStore {
	if s.attemptStore != nil {
		return s.attemptStore
	}
	return redisAttempts{fallback: processAttempts}
}

// SetAttemptStore 注入失败计数存储（单测用，避免测试之间互相串计数）。
func (s *AuthService) SetAttemptStore(v attemptStore) { s.attemptStore = v }

func retryAfterSeconds(d time.Duration) int {
	secs := int((d + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return secs
}
