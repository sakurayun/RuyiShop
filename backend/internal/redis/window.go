package redis

import (
	"context"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// 原子固定窗口计数（限流、失败计数、各类每日额度共用）。
//
// 旧写法先 INCR、再在 n==1 时单独发 EXPIRE：第二条命令失败（请求上下文已取消、超时、进程退出）后，
// 计数就永远没有 TTL —— 限流桶一旦超限就永久 429，失败计数则被 AttemptFailures 当成「没有失败」。
// 这里把「加一」和「设窗口」放进同一个 Lua 脚本；遇到 PTTL=-1 的旧计数顺手补上窗口（与 smsQuotaScript 相同的不变量）。
//
// Redis 未初始化（单测）或调用出错时退回进程内计数：只部署一个实例，进程内计数同样有效，
// 不能因为 Redis 故障就放开限流或付费接口的额度。

// windowIncrScript 计数 +1；第一次计数或计数没有 TTL 时设置窗口。返回加一后的计数。
var windowIncrScript = redis.NewScript(`
local n = redis.call('INCR', KEYS[1])
if n == 1 or redis.call('PTTL', KEYS[1]) < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return n
`)

// windowTakeScript 一组计数器「都还有余量才一起 +1」：任何一个已满就都不加，返回它的序号（从 1 起）；全部占用成功返回 0。
// ARGV 依次是每个计数器的 limit 与窗口毫秒数。检查阶段也会给没有 TTL 的计数补上窗口。
var windowTakeScript = redis.NewScript(`
for i = 1, #KEYS do
  local n = tonumber(redis.call('GET', KEYS[i]) or '0')
  if n > 0 and redis.call('PTTL', KEYS[i]) < 0 then
    redis.call('PEXPIRE', KEYS[i], ARGV[2 * i])
  end
  if n >= tonumber(ARGV[2 * i - 1]) then return i end
end
for i = 1, #KEYS do
  if redis.call('INCR', KEYS[i]) == 1 or redis.call('PTTL', KEYS[i]) < 0 then
    redis.call('PEXPIRE', KEYS[i], ARGV[2 * i])
  end
end
return 0
`)

// Window 一个固定窗口计数器：Key 在 Window 内最多计 Limit 次。
type Window struct {
	Key    string
	Limit  int
	Window time.Duration
}

func windowMillis(d time.Duration) int64 {
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return ms
}

func windowIncrRedis(ctx context.Context, key string, window time.Duration) (int64, error) {
	return windowIncrScript.Run(ctx, Client, []string{key}, windowMillis(window)).Int64()
}

// WindowIncr 对 key 计数 +1 并返回窗口内（含本次）的计数。key 为完整键名。
func WindowIncr(ctx context.Context, key string, window time.Duration) int64 {
	if Client != nil {
		if n, err := windowIncrRedis(ctx, key, window); err == nil {
			return n
		}
	}
	return localWindows.incr(key, window, time.Now())
}

// WindowTake 原子地给一组计数器各占用 1 次：全部还有余量才一起 +1，返回 (true, -1)；
// 有一个已满则都不加，返回 (false, 满的那个下标)。被拒绝的请求不消耗额度。key 为完整键名。
func WindowTake(ctx context.Context, counters ...Window) (bool, int) {
	if len(counters) == 0 {
		return true, -1
	}
	if Client != nil {
		keys := make([]string, len(counters))
		args := make([]any, 0, 2*len(counters))
		for i, w := range counters {
			keys[i] = w.Key
			args = append(args, w.Limit, windowMillis(w.Window))
		}
		if idx, err := windowTakeScript.Run(ctx, Client, keys, args...).Int(); err == nil {
			if idx == 0 {
				return true, -1
			}
			return false, idx - 1
		}
	}
	return localWindows.take(counters, time.Now())
}

// WindowTTL 计数窗口还剩多久（限流响应的 Retry-After）。没有计数或查不到时返回 0。key 为完整键名。
func WindowTTL(ctx context.Context, key string) time.Duration {
	if Client != nil {
		if d, err := Client.PTTL(ctx, key).Result(); err == nil {
			if d > 0 {
				return d
			}
			return 0
		}
	}
	localWindows.mu.Lock()
	defer localWindows.mu.Unlock()
	now := time.Now()
	if row := localWindows.current(key, now); row.n > 0 {
		return row.until.Sub(now)
	}
	return 0
}

// ===== 进程内退路 =====

type localWindow struct {
	n     int64
	until time.Time
}

type localWindowStore struct {
	mu   sync.Mutex
	rows map[string]localWindow
}

var localWindows = &localWindowStore{rows: map[string]localWindow{}}

// current 读取 key 当前窗口内的计数（窗口已过视为 0）。调用方持锁。
func (s *localWindowStore) current(key string, now time.Time) localWindow {
	row, ok := s.rows[key]
	if !ok || !now.Before(row.until) {
		return localWindow{}
	}
	return row
}

// pruneLocked 计数很多时顺手清掉过期行，免得长期运行后堆积。调用方持锁。
func (s *localWindowStore) pruneLocked(now time.Time) {
	if len(s.rows) <= 10000 {
		return
	}
	for k, v := range s.rows {
		if !now.Before(v.until) {
			delete(s.rows, k)
		}
	}
}

func (s *localWindowStore) bump(key string, window time.Duration, now time.Time) int64 {
	row := s.current(key, now)
	if row.n == 0 {
		row.until = now.Add(window)
	}
	row.n++
	s.rows[key] = row
	return row.n
}

func (s *localWindowStore) incr(key string, window time.Duration, now time.Time) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	return s.bump(key, window, now)
}

func (s *localWindowStore) take(counters []Window, now time.Time) (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	for i, w := range counters {
		if s.current(w.Key, now).n >= int64(w.Limit) {
			return false, i
		}
	}
	for _, w := range counters {
		s.bump(w.Key, w.Window, now)
	}
	return true, -1
}

// ResetLocalCounters 清空进程内计数。仅供测试使用（各测试的用户 / 店铺 ID 会重复，避免互相串计数）。
func ResetLocalCounters() {
	localWindows.mu.Lock()
	defer localWindows.mu.Unlock()
	localWindows.rows = map[string]localWindow{}
}

// DayWindow 当地日历日的计数键后缀与窗口：键带日期，TTL 到次日 0 点再加 5 分钟容差。
func DayWindow(now time.Time) (string, time.Duration) {
	now = now.Local()
	next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, now.Location())
	return now.Format("20060102"), next.Sub(now) + 5*time.Minute
}
