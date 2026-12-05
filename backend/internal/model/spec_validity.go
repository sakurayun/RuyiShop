package model

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrSpecValidityNegative = errors.New("有效期不能为负数")
	ErrSpecValidityEmpty    = errors.New("请设置有效期长度，或勾选永久有效")
	ErrSpecValidityTooLong  = errors.New("有效期过长")
)

const specValidityMaxSeconds = int64(100 * 365 * 24 * 3600)

// NormalizeSpecDisplayMode 规格轴呈现方式。未知值回落到 text。
func NormalizeSpecDisplayMode(raw string) string {
	switch strings.TrimSpace(raw) {
	case SpecDisplayColor:
		return SpecDisplayColor
	case SpecDisplayDuration:
		return SpecDisplayDuration
	default:
		return SpecDisplayText
	}
}

// NormalizeSpecValidity 校验并返回总秒数。永久有效时 seconds=0。
func NormalizeSpecValidity(permanent bool, days, hours, minutes, seconds int) (int64, error) {
	if days < 0 || hours < 0 || minutes < 0 || seconds < 0 {
		return 0, ErrSpecValidityNegative
	}
	if permanent {
		return 0, nil
	}
	total := int64(days)*86400 + int64(hours)*3600 + int64(minutes)*60 + int64(seconds)
	if total <= 0 {
		return 0, ErrSpecValidityEmpty
	}
	if total > specValidityMaxSeconds {
		return 0, ErrSpecValidityTooLong
	}
	return total, nil
}

// FormatSpecValidity 把有效期格式化为「永久有效」或「7天1小时」。
func FormatSpecValidity(permanent bool, days, hours, minutes, seconds int) string {
	if permanent {
		return "永久有效"
	}
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d天", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d小时", hours))
	}
	if minutes > 0 {
		parts = append(parts, fmt.Sprintf("%d分", minutes))
	}
	if seconds > 0 {
		parts = append(parts, fmt.Sprintf("%d秒", seconds))
	}
	if len(parts) == 0 {
		return "永久有效"
	}
	return strings.Join(parts, "")
}

func (o SpecOption) ValidityTotalSeconds() int64 {
	if o.ValidityPermanent {
		return 0
	}
	return int64(o.ValidityDays)*86400 + int64(o.ValidityHours)*3600 + int64(o.ValidityMinutes)*60 + int64(o.ValiditySeconds)
}

// SpecLicenseStart 许可证起算时刻：优先付款时间，否则下单时间。
func SpecLicenseStart(paidAt *time.Time, placedAt time.Time) time.Time {
	if paidAt != nil {
		return *paidAt
	}
	if !placedAt.IsZero() {
		return placedAt
	}
	return time.Now()
}

// SpecLicenseExpiresAt 永久或未设时长返回 nil。
func SpecLicenseExpiresAt(start time.Time, permanent bool, seconds int64) *time.Time {
	if permanent || seconds <= 0 {
		return nil
	}
	t := start.Add(time.Duration(seconds) * time.Second)
	return &t
}

// SpecLicenseActive 过期时刻为空视为永久有效。
func SpecLicenseActive(expiresAt *time.Time, now time.Time) bool {
	return expiresAt == nil || expiresAt.After(now)
}

// PluginLicenseSnapshotActive 用下单快照判定许可证是否仍有效。
// 非永久且时长为 0 视为无效（与「未设时长当永久」区分，避免脏数据被当成终身授权）。
func PluginLicenseSnapshotActive(permanent bool, seconds int64, paidAt *time.Time, placedAt, now time.Time) bool {
	if permanent {
		return true
	}
	if seconds <= 0 {
		return false
	}
	start := SpecLicenseStart(paidAt, placedAt)
	exp := SpecLicenseExpiresAt(start, false, seconds)
	return SpecLicenseActive(exp, now)
}

// OrderItemPluginLicenseActive 订单项快照的许可证是否仍有效。
func OrderItemPluginLicenseActive(order *Order, item *OrderItem, now time.Time) bool {
	if order == nil || item == nil {
		return false
	}
	return PluginLicenseSnapshotActive(item.PluginLicensePermanent, item.PluginValiditySeconds, order.PaidAt, order.PlacedAt, now)
}
