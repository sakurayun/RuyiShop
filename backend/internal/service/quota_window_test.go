package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
	rds "github.com/pointshop/backend/internal/redis"
)

// stubSetting 把一条设置直接放进 SettingService 的缓存（不需要数据库）。
func stubSetting(t *testing.T, s *SettingService, key string, value any) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	s.cache.Store(key, &settingCacheEntry{loadedAt: time.Now(), row: &model.SystemSetting{Key: key, Value: string(b)}})
}

// useLocalCounters 本测试使用进程内计数（rds.Client 为空），前后清空，避免不同测试的同号用户互相串计数。
func useLocalCounters(t *testing.T) {
	t.Helper()
	prev := rds.Client
	rds.Client = nil
	rds.ResetLocalCounters()
	t.Cleanup(func() {
		rds.Client = prev
		rds.ResetLocalCounters()
	})
}

// NV-54：地址识别每次都调用付费上游。每用户每天 200 次、全站每天 2000 次；超出后不再调用上游。
func TestAddressParseDailyQuota(t *testing.T) {
	useLocalCounters(t)
	var upstream int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&upstream, 1)
		_, _ = w.Write([]byte(`{"code":200,"success":true,"data":{"data":{"name":"张三","province":"上海"}}}`))
	}))
	defer srv.Close()
	settings := NewSettingService(nil)
	stubSetting(t, settings, model.SettingKeyAddressParser, AddressParserConfig{Endpoint: srv.URL, AppCode: "dummy-appcode", TimeoutMS: 2000})
	p := NewAddressParser(settings)
	ctx := context.Background()

	for i := 0; i < addressParseUserDailyLimit; i++ {
		if _, err := p.Parse(ctx, 1, "上海市 张三 13800000000"); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if _, err := p.Parse(ctx, 1, "上海市 张三 13800000000"); !errors.Is(err, ErrAddressParseQuota) {
		t.Fatalf("user daily limit not enforced: %v", err)
	}
	if got := atomic.LoadInt64(&upstream); got != addressParseUserDailyLimit {
		t.Fatalf("upstream calls = %d, want %d", got, addressParseUserDailyLimit)
	}

	// 其他账号把全站额度用完（各自都没超本人额度）：之后任何账号都不再调用上游。
	for uid := uint(2); ; uid++ {
		used := 0
		for used < addressParseUserDailyLimit && p.takeDailyQuota(ctx, uid) == nil {
			used++
		}
		if used < addressParseUserDailyLimit {
			break
		}
	}
	before := atomic.LoadInt64(&upstream)
	if _, err := p.Parse(ctx, 999, "北京市 李四"); !errors.Is(err, ErrAddressParseQuota) {
		t.Fatalf("site daily limit not enforced: %v", err)
	}
	if atomic.LoadInt64(&upstream) != before {
		t.Fatal("upstream called after site quota exhausted")
	}
}

// 没配置凭据时不扣额度（不调用上游的请求不算数）。
func TestAddressParseQuotaNotChargedWhenUnconfigured(t *testing.T) {
	useLocalCounters(t)
	settings := NewSettingService(nil)
	stubSetting(t, settings, model.SettingKeyAddressParser, AddressParserConfig{Endpoint: "https://example.invalid/", AppCode: ""})
	p := NewAddressParser(settings)
	for i := 0; i < addressParseUserDailyLimit+5; i++ {
		if _, err := p.Parse(context.Background(), 7, "x"); !errors.Is(err, ErrAddressParserNotConfigured) {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if err := p.takeDailyQuota(context.Background(), 7); err != nil {
		t.Fatalf("quota consumed by unconfigured calls: %v", err)
	}
}
