package service

import (
	"context"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func TestOnlinePaymentBetaBlocksServiceCalls(t *testing.T) {
	f, s, uid, gateway, ids := onlineFixture(t)
	if err := f.db.AutoMigrate(&model.SystemSetting{}); err != nil {
		t.Fatal(err)
	}
	in := OnlineCheckoutInput{ItemIDs: ids, GatewayID: gateway.ID, PayType: "alipay", RequestID: "before-beta-mode"}
	p, err := s.Create(context.Background(), uid, in)
	if err != nil {
		t.Fatal(err)
	}
	// 直接落库模拟另一进程切换全局设置，正在使用的服务实例必须立即读取最新值。
	if err := NewSettingService(f.db).Set(context.Background(), "payment.online", map[string]bool{"beta_mode": true}, 0, "测试"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), uid, in); err == nil {
		t.Fatal("内测期间普通用户仍能使用创建接口（含重试）")
	}
	if _, err := s.Get(context.Background(), uid, p.Code); err != ErrOnlinePaymentBeta {
		t.Fatalf("内测期间仍能获取旧支付链接：%v", err)
	}
	if _, err := s.Refresh(context.Background(), uid, p.Code); err == nil {
		t.Fatal("内测期间普通用户仍能查单")
	}
	if err := s.Cancel(context.Background(), uid, p.Code); err == nil {
		t.Fatal("内测期间普通用户仍能使用支付取消接口")
	}
	if err := s.Notify(context.Background(), onlineNotify(p)); err != nil {
		t.Fatalf("切换模式不能中断已有款项确认：%v", err)
	}
	var stored model.OnlinePayment
	if err := f.db.First(&stored, p.ID).Error; err != nil || stored.Status != "paid" {
		t.Fatalf("回调未入账：%+v %v", stored, err)
	}
	if err := NewSettingService(f.db).Set(context.Background(), "payment.online", map[string]bool{"beta_mode": false}, 0, "测试"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(context.Background(), uid, in); err != nil {
		t.Fatalf("关闭内测后未恢复：%v", err)
	}
}
