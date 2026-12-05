package service

import (
	"context"
	"errors"
)

const SettingKeyOnlinePayment = "payment.online"

var ErrOnlinePaymentBeta = errors.New("线上支付暂未对当前账号开放")

type OnlinePaymentSettings struct {
	BetaMode bool `json:"beta_mode"`
}

func (s *OnlinePaymentService) Settings(ctx context.Context) (*OnlinePaymentSettings, error) {
	cfg := &OnlinePaymentSettings{}
	// 使用现有设置读取逻辑，但不跨请求保留缓存，使多实例也能立即读取全局开关。
	err := NewSettingService(s.db).GetJSON(ctx, SettingKeyOnlinePayment, cfg)
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return nil, err
	}
	return cfg, nil
}

func (s *OnlinePaymentService) SaveSettings(ctx context.Context, uid uint, cfg OnlinePaymentSettings) error {
	ok, err := IsSuperAdminDirect(ctx, s.db, uid)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOnlinePaymentBeta
	}
	return NewSettingService(s.db).Set(ctx, SettingKeyOnlinePayment, cfg, uid, "全局线上支付内测模式")
}

func (s *OnlinePaymentService) CanUse(ctx context.Context, uid uint) (bool, error) {
	if uid == 0 {
		return false, nil
	}
	cfg, err := s.Settings(ctx)
	if err != nil {
		return false, err
	}
	if !cfg.BetaMode {
		return true, nil
	}
	return IsSuperAdminDirect(ctx, s.db, uid)
}

func (s *OnlinePaymentService) assertAccess(ctx context.Context, uid uint) error {
	ok, err := s.CanUse(ctx, uid)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOnlinePaymentBeta
	}
	return nil
}
