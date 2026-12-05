package redis

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// 需真实 Redis（Lua 脚本）：REDIS_TEST_ADDR / REDIS_TEST_PASSWORD；键带随机后缀，结束即删。
func smsQuotaTestClient(t *testing.T) string {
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
	phone := fmt.Sprintf("test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		c.Del(context.Background(), smsCooldownPrefix+phone, smsCountPrefix+phone)
		c.Close()
		Client = prev
	})
	return phone
}

func TestSMSQuotaLimitsAndReset(t *testing.T) {
	phone := smsQuotaTestClient(t)
	ctx := context.Background()
	// 间隔用 50ms 以便测试快速越过冷却；窗口 1 小时。
	take := func() (int, time.Duration) { return SMSQuotaTake(ctx, phone, 5, time.Hour, 50*time.Millisecond) }
	if s, _ := take(); s != SMSQuotaOK {
		t.Fatalf("first send state=%d", s)
	}
	if s, wait := take(); s != SMSQuotaCooldown || wait <= 0 {
		t.Fatalf("cooldown not enforced state=%d wait=%v", s, wait)
	}
	for i := 2; i <= 5; i++ {
		time.Sleep(60 * time.Millisecond)
		if s, _ := take(); s != SMSQuotaOK {
			t.Fatalf("send %d state=%d", i, s)
		}
	}
	time.Sleep(60 * time.Millisecond)
	s, wait := take()
	if s != SMSQuotaExhausted || wait <= 55*time.Minute {
		t.Fatalf("6th send state=%d wait=%v", s, wait)
	}
	// 被拒不应占名额，也不应开启新冷却。
	if n, _ := Client.Get(ctx, smsCountPrefix+phone).Int(); n != 5 {
		t.Fatalf("count=%d after rejection", n)
	}
	SMSQuotaReset(ctx, phone)
	if s, _ := take(); s != SMSQuotaOK {
		t.Fatalf("after reset state=%d", s)
	}
	SMSQuotaRelease(ctx, phone)
	if n, _ := Client.Get(ctx, smsCountPrefix+phone).Int(); n != 0 {
		t.Fatalf("count=%d after release", n)
	}
	if s, _ := take(); s != SMSQuotaOK {
		t.Fatalf("release did not clear cooldown, state=%d", s)
	}
}

func TestSMSQuotaConcurrent(t *testing.T) {
	phone := smsQuotaTestClient(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok := 0
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s, _ := SMSQuotaTake(ctx, phone, 5, time.Hour, 2*time.Minute); s == SMSQuotaOK {
				mu.Lock()
				ok++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if ok != 1 {
		t.Fatalf("concurrent sends allowed=%d want 1", ok)
	}
}
