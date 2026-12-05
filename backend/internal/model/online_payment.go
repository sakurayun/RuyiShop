package model

import "time"

const PayChannelOnline = "online"

// PaymentGateway 平台统一收款的易支付网关；密钥只用于服务端签名。
type PaymentGateway struct {
	Base
	Name      string `gorm:"size:120;not null" json:"name"`
	BaseURL   string `gorm:"size:500;not null" json:"base_url"`
	PID       string `gorm:"size:80;not null" json:"pid"`
	Key       string `gorm:"type:text;not null" json:"-"`
	PayTypes  string `gorm:"size:120;not null" json:"pay_types"`
	SiteURL   string `gorm:"size:500;not null" json:"site_url"`
	IsEnabled bool   `gorm:"not null;default:false" json:"is_enabled"`
}

// MerchantPaymentConfig 授权与店铺启用分开保存，默认均关闭。
type MerchantPaymentConfig struct {
	MerchantID uint      `gorm:"primaryKey" json:"merchant_id"`
	Authorized bool      `gorm:"not null;default:false" json:"authorized"`
	Enabled    bool      `gorm:"not null;default:false" json:"enabled"`
	GatewayIDs string    `gorm:"type:jsonb;not null;default:'[]'" json:"gateway_ids"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// OnlinePayment 一次聚合付款。网关凭据快照保证配置变更后仍可核验旧单。
type OnlinePayment struct {
	Base
	Code        string     `gorm:"size:32;uniqueIndex;not null" json:"code"`
	BuyerUserID uint       `gorm:"not null;uniqueIndex:uk_payment_request" json:"buyer_user_id"`
	RequestID   string     `gorm:"size:80;not null;uniqueIndex:uk_payment_request" json:"-"`
	GatewayID   uint       `gorm:"not null;index;uniqueIndex:uk_online_gateway_trade,where:trade_no <> ''" json:"gateway_id"`
	GatewayName string     `gorm:"size:120" json:"gateway_name"`
	GatewayURL  string     `gorm:"size:500" json:"-"`
	GatewayPID  string     `gorm:"size:80" json:"-"`
	GatewayKey  string     `gorm:"type:text" json:"-"`
	SiteURL     string     `gorm:"size:500" json:"-"`
	PayType     string     `gorm:"size:16;not null" json:"pay_type"`
	Amount      string     `gorm:"type:numeric(18,2);not null" json:"amount"`
	Status      string     `gorm:"size:24;not null;index" json:"status"`
	TradeNo     string     `gorm:"size:120;uniqueIndex:uk_online_gateway_trade,where:trade_no <> ''" json:"trade_no,omitempty"`
	PaidAt      *time.Time `json:"paid_at,omitempty"`
}

// PaymentAllocation 订单对应的商家应结算金额；仅账务记录，不表示已向商家打款。
type PaymentAllocation struct {
	Base
	PaymentID  uint   `gorm:"not null;index" json:"payment_id"`
	OrderID    uint   `gorm:"not null;uniqueIndex" json:"order_id"`
	OrderCode  string `gorm:"size:32;not null" json:"order_code"`
	MerchantID uint   `gorm:"not null;index" json:"merchant_id"`
	Amount     string `gorm:"type:numeric(18,2);not null" json:"amount"`
	Status     string `gorm:"size:24;not null;index" json:"status"`
}

// OrderPaymentEvent 沿订单状态流转留档，金额与网关流水可追溯。
type OrderPaymentEvent struct {
	Base
	OrderID   uint   `gorm:"not null;index" json:"order_id"`
	PaymentID uint   `gorm:"not null;index" json:"payment_id"`
	Kind      string `gorm:"size:40;not null" json:"kind"`
	Message   string `gorm:"type:text;not null" json:"message"`
}
