package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type countingShowapi struct{ calls int64 }

func (c *countingShowapi) RoundTrip(*http.Request) (*http.Response, error) {
	atomic.AddInt64(&c.calls, 1)
	body := `{"showapi_res_code":0,"showapi_res_body":{"ret_code":0,"flag":true,"status":2,"data":[]}}`
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)),
		Header: http.Header{"Content-Type": []string{"application/json"}}}, nil
}

// NV-55：任何一家店都不能耗尽全站共享的物流额度。每家店每天最多占全站额度的 25%；
// 店铺管理员刷新同一运单有 60 秒冷却（不再因 IsAdmin 跳过）；只有超管 / 平台巡检不受店铺限制。
func TestLogisticsShopQuotaAndAdminCooldown(t *testing.T) {
	useTempDatabase(t, "logistics_quota")
	useLocalCounters(t)
	if applog.L == nil {
		applog.Init("test")
	}
	db, err := gorm.Open(postgres.Open(os.Getenv("POSTGRES_TEST_DSN")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			s.Close()
		}
	})
	if err := db.AutoMigrate(&model.OrderShipment{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE orders (id bigserial PRIMARY KEY, merchant_id bigint NOT NULL, status text, closed_at timestamptz, updated_at timestamptz)`).Error; err != nil {
		t.Fatal(err)
	}
	// 店 A（1 号）三个订单、店 B（2 号）一个订单。
	ships := map[string]*model.OrderShipment{}
	for i, o := range []struct {
		code     string
		merchant uint
	}{{"A1", 1}, {"A2", 1}, {"A3", 1}, {"B1", 2}} {
		if err := db.Exec("INSERT INTO orders (id, merchant_id, status) VALUES (?, ?, 'in_progress')", i+1, o.merchant).Error; err != nil {
			t.Fatal(err)
		}
		ship := &model.OrderShipment{OrderID: uint(i + 1), OrderCode: o.code, CarrierCode: "yuantong",
			TrackingNumber: "YT000" + o.code, ReceiverPhone: "13800001234", Status: model.ShipmentStatusDispatched}
		if err := db.Create(ship).Error; err != nil {
			t.Fatal(err)
		}
		ships[o.code] = ship
	}

	settings := NewSettingService(db)
	// 全站 8 次 → 每家店 2 次。
	stubSetting(t, settings, model.SettingKeyLogisticsShowapi, LogisticsConfig{AppCode: "dummy-appcode", DailyQuota: 8})
	rt := &countingShowapi{}
	s := NewLogisticsService(db, settings)
	s.http = &http.Client{Transport: rt}
	ctx := context.Background()
	shopAdmin := RefreshOptions{Force: true, IsAdmin: true}

	if _, err := s.Refresh(ctx, ships["A1"], shopAdmin); err != nil {
		t.Fatalf("A1 first refresh: %v", err)
	}
	// 同一运单 60 秒内再刷：店铺管理员也要冷却。
	if _, err := s.Refresh(ctx, ships["A1"], shopAdmin); !errors.Is(err, ErrUserRefreshCooldown) {
		t.Fatalf("shop admin cooldown not enforced: %v", err)
	}
	if _, err := s.Refresh(ctx, ships["A2"], shopAdmin); err != nil {
		t.Fatalf("A2 refresh: %v", err)
	}
	// 店 A 的份额（2 次）用完。
	if _, err := s.Refresh(ctx, ships["A3"], shopAdmin); !errors.Is(err, ErrShopQuotaExceeded) || !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("shop quota not enforced: %v", err)
	}
	// 店 B 不受影响：管理员和买家都能刷新。
	if _, err := s.Refresh(ctx, ships["B1"], shopAdmin); err != nil {
		t.Fatalf("other shop admin blocked: %v", err)
	}
	if _, err := s.Refresh(ctx, ships["B1"], RefreshOptions{Force: true, UserID: 42}); err != nil {
		t.Fatalf("other shop buyer blocked: %v", err)
	}
	// 平台（超管 / 巡检）不受店铺冷却与份额限制，仍计全站额度。
	for i := 0; i < 2; i++ {
		if _, err := s.Refresh(ctx, ships["A3"], RefreshOptions{Force: true, IsAdmin: true, Platform: true}); err != nil {
			t.Fatalf("platform refresh %d: %v", i, err)
		}
	}
	if got := atomic.LoadInt64(&rt.calls); got != 6 {
		t.Fatalf("remote calls = %d, want 6", got)
	}
	// 全站额度（8 次）照常封顶：再两次平台刷新后，第三次被拒且不再请求远端。
	for i := 0; i < 2; i++ {
		if _, err := s.Refresh(ctx, ships["A3"], RefreshOptions{Force: true, IsAdmin: true, Platform: true}); err != nil {
			t.Fatalf("platform refresh: %v", err)
		}
	}
	if _, err := s.Refresh(ctx, ships["A3"], RefreshOptions{Force: true, IsAdmin: true, Platform: true}); !errors.Is(err, ErrDailyQuotaExceeded) {
		t.Fatalf("site quota not enforced: %v", err)
	}
	if got := atomic.LoadInt64(&rt.calls); got != 8 {
		t.Fatalf("remote calls = %d, want 8 (site budget)", got)
	}
}

// daily_quota=0 不再表示不限：按默认值 2000。
func TestLogisticsDailyQuotaZeroUsesDefault(t *testing.T) {
	for _, q := range []int{0, -5} {
		c := LogisticsConfig{DailyQuota: q}
		c.ApplyDefaults()
		if c.DailyQuota != DefaultLogisticsDailyQuota {
			t.Fatalf("daily_quota %d → %d", q, c.DailyQuota)
		}
	}
	if got := logisticsShopQuota(2000); got != 500 {
		t.Fatal(fmt.Sprint("shop quota ", got))
	}
}
