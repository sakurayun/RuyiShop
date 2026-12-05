package model

import (
	"testing"
	"time"
)

func TestNormalizeSpecValidity(t *testing.T) {
	sec, err := NormalizeSpecValidity(true, 1, 2, 3, 4)
	if err != nil || sec != 0 {
		t.Fatalf("permanent: sec=%d err=%v", sec, err)
	}
	sec, err = NormalizeSpecValidity(false, 1, 2, 3, 4)
	want := int64(1*86400 + 2*3600 + 3*60 + 4)
	if err != nil || sec != want {
		t.Fatalf("sum: sec=%d want=%d err=%v", sec, want, err)
	}
	if _, err := NormalizeSpecValidity(false, 0, 0, 0, 0); err == nil {
		t.Fatal("empty duration should fail")
	}
	if _, err := NormalizeSpecValidity(false, -1, 0, 0, 0); err == nil {
		t.Fatal("negative should fail")
	}
}

func TestFormatSpecValidity(t *testing.T) {
	if got := FormatSpecValidity(true, 1, 0, 0, 0); got != "永久有效" {
		t.Fatalf("got %q", got)
	}
	if got := FormatSpecValidity(false, 7, 1, 30, 0); got != "7天1小时30分" {
		t.Fatalf("got %q", got)
	}
}

func TestOrderItemPluginLicenseActive(t *testing.T) {
	now := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	paid := now.Add(-2 * time.Hour)
	order := &Order{PaidAt: &paid, PlacedAt: paid}
	perm := &OrderItem{PluginLicensePermanent: true}
	if !OrderItemPluginLicenseActive(order, perm, now) {
		t.Fatal("permanent should be active")
	}
	alive := &OrderItem{PluginLicensePermanent: false, PluginValiditySeconds: 3 * 3600}
	if !OrderItemPluginLicenseActive(order, alive, now) {
		t.Fatal("3h license paid 2h ago should be active")
	}
	dead := &OrderItem{PluginLicensePermanent: false, PluginValiditySeconds: 3600}
	if OrderItemPluginLicenseActive(order, dead, now) {
		t.Fatal("1h license paid 2h ago should expire")
	}
	zero := &OrderItem{PluginLicensePermanent: false, PluginValiditySeconds: 0}
	if OrderItemPluginLicenseActive(order, zero, now) {
		t.Fatal("non-permanent zero duration should be inactive")
	}
}
