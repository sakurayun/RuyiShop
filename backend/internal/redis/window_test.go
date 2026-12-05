package redis

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// NV-56：没有 Redis 时限流不再直接放行，而是退回进程内的固定窗口。
func TestRateAllowLocalFallbackEnforcesWindow(t *testing.T) {
	prev := Client
	Client = nil
	t.Cleanup(func() { Client = prev; ResetLocalCounters() })
	ResetLocalCounters()
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		if !RateAllow(ctx, "ip:test:192.0.2.1", 3, 80*time.Millisecond) {
			t.Fatalf("request %d rejected inside limit", i)
		}
	}
	if RateAllow(ctx, "ip:test:192.0.2.1", 3, 80*time.Millisecond) {
		t.Fatal("4th request allowed: limit not enforced without redis")
	}
	if !RateAllow(ctx, "ip:test:192.0.2.2", 3, 80*time.Millisecond) {
		t.Fatal("other bucket affected")
	}
	time.Sleep(100 * time.Millisecond)
	if !RateAllow(ctx, "ip:test:192.0.2.1", 3, 80*time.Millisecond) {
		t.Fatal("window did not reset")
	}
}

// WindowTake：任何一个计数器已满时都不加（被拒绝的请求不消耗其它计数器的额度）。
func TestWindowTakeLocalAllOrNothing(t *testing.T) {
	prev := Client
	Client = nil
	t.Cleanup(func() { Client = prev; ResetLocalCounters() })
	ResetLocalCounters()
	ctx := context.Background()
	user := Window{Key: "q:user", Limit: 5, Window: time.Hour}
	site := Window{Key: "q:site", Limit: 2, Window: time.Hour}
	for i := 0; i < 2; i++ {
		if ok, _ := WindowTake(ctx, user, site); !ok {
			t.Fatalf("take %d rejected", i)
		}
	}
	ok, idx := WindowTake(ctx, user, site)
	if ok || idx != 1 {
		t.Fatalf("site limit not enforced ok=%v idx=%d", ok, idx)
	}
	if n := localWindows.current("q:user", time.Now()).n; n != 2 {
		t.Fatalf("rejected take consumed user quota: n=%d", n)
	}
}

func redisWindowTestClient(t *testing.T) context.Context {
	t.Helper()
	addr := os.Getenv("REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("REDIS_TEST_ADDR unset")
	}
	c := redis.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("REDIS_TEST_PASSWORD")})
	if err := c.Ping(context.Background()).Err(); err != nil {
		t.Fatal(err)
	}
	prev := Client
	Client = c
	t.Cleanup(func() { c.Close(); Client = prev })
	return context.Background()
}

// NV-56：计数存在却没有 TTL（旧写法 EXPIRE 丢失）时，下一次计数补上窗口，桶不会永久冻结。
func TestRateAllowRepairsCounterWithoutTTL(t *testing.T) {
	ctx := redisWindowTestClient(t)
	key := fmt.Sprintf("ip:login:test-%d", time.Now().UnixNano())
	full := "pointshop:rl:" + key
	t.Cleanup(func() { Client.Del(context.Background(), full) })
	if err := Client.Set(ctx, full, 10, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if RateAllow(ctx, key, 3, 2*time.Second) {
		t.Fatal("over-limit bucket allowed")
	}
	if ttl := Client.PTTL(ctx, full).Val(); ttl <= 0 {
		t.Fatalf("ttl not repaired: %v", ttl)
	}
}

// NV-56：没有 TTL 的失败计数不再被当成「没有失败」（否则账号锁定失效），而是补上窗口并照常返回次数。
func TestAttemptFailuresRepairsCounterWithoutTTL(t *testing.T) {
	ctx := redisWindowTestClient(t)
	key := fmt.Sprintf("pwd:name:test-%d", time.Now().UnixNano())
	t.Cleanup(func() { Client.Del(context.Background(), attemptPrefix+key) })
	if err := Client.Set(ctx, attemptPrefix+key, 7, 0).Err(); err != nil {
		t.Fatal(err)
	}
	n, left, ok := AttemptFailures(ctx, key)
	if !ok || n != 7 || left <= 0 {
		t.Fatalf("failures=%d left=%v ok=%v", n, left, ok)
	}
	if ttl := Client.PTTL(ctx, attemptPrefix+key).Val(); ttl <= 0 {
		t.Fatalf("ttl not repaired: %v", ttl)
	}
	if n, ok := AttemptFail(ctx, key, time.Minute); !ok || n != 8 {
		t.Fatalf("fail n=%d ok=%v", n, ok)
	}
}

func TestWindowTakeRedisAllOrNothing(t *testing.T) {
	ctx := redisWindowTestClient(t)
	suffix := time.Now().UnixNano()
	user := Window{Key: fmt.Sprintf("pointshop:test:user:%d", suffix), Limit: 5, Window: time.Minute}
	site := Window{Key: fmt.Sprintf("pointshop:test:site:%d", suffix), Limit: 2, Window: time.Minute}
	t.Cleanup(func() { Client.Del(context.Background(), user.Key, site.Key) })
	for i := 0; i < 2; i++ {
		if ok, _ := WindowTake(ctx, user, site); !ok {
			t.Fatalf("take %d rejected", i)
		}
	}
	if ok, idx := WindowTake(ctx, user, site); ok || idx != 1 {
		t.Fatalf("site limit not enforced ok=%v idx=%d", ok, idx)
	}
	if n, _ := Client.Get(ctx, user.Key).Int(); n != 2 {
		t.Fatalf("rejected take consumed user quota: %d", n)
	}
	if ttl := Client.PTTL(ctx, site.Key).Val(); ttl <= 0 {
		t.Fatalf("no ttl on counter: %v", ttl)
	}
}
