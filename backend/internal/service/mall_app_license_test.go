package service

import (
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

func TestOAuthScopeAppLicenseCode(t *testing.T) {
	if OAuthScopeAppLicense != "mall:app-license" {
		t.Fatalf("scope=%q", OAuthScopeAppLicense)
	}
}

func TestSummarizeAppLicenseNone(t *testing.T) {
	prod := model.Product{Code: "desk", Name: "桌面"}
	view := summarizeAppLicense(prod, nil, time.Now())
	if view.Purchased || view.Active || view.Status != AppLicenseStatusNone {
		t.Fatalf("%+v", view)
	}
	if view.ProductCode != "desk" || view.ProductName != "桌面" {
		t.Fatalf("%+v", view)
	}
}

func TestSummarizeAppLicensePermanent(t *testing.T) {
	now := time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)
	paid := now.Add(-24 * time.Hour)
	view := summarizeAppLicense(model.Product{Code: "app", Name: "A"}, []appLicenseSnap{{
		OrderCode: "O1", PaidAt: &paid, PlacedAt: paid,
		LicensePermanent: true,
	}}, now)
	if !view.Purchased || !view.Active || !view.Permanent || view.Status != AppLicenseStatusActive {
		t.Fatalf("%+v", view)
	}
	if view.ExpiresAt != nil {
		t.Fatalf("permanent should have no expires_at: %v", view.ExpiresAt)
	}
	if view.OrderCode != "O1" || view.StartsAt == nil {
		t.Fatalf("%+v", view)
	}
}

func TestSummarizeAppLicenseExpired(t *testing.T) {
	now := time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)
	paid := now.Add(-48 * time.Hour)
	view := summarizeAppLicense(model.Product{Code: "app", Name: "A"}, []appLicenseSnap{{
		OrderCode: "OEXP", PaidAt: &paid, PlacedAt: paid,
		LicensePermanent: false, ValiditySeconds: 3600,
	}}, now)
	if !view.Purchased || view.Active || view.Permanent || view.Status != AppLicenseStatusExpired {
		t.Fatalf("%+v", view)
	}
	if view.ExpiresAt == nil || !view.ExpiresAt.Before(now) {
		t.Fatalf("expires=%v", view.ExpiresAt)
	}
}

func TestSummarizeAppLicensePicksLongerTerm(t *testing.T) {
	now := time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)
	paid := now.Add(-time.Hour)
	short := appLicenseSnap{
		OrderCode: "OSHORT", PaidAt: &paid, PlacedAt: paid,
		LicensePermanent: false, ValiditySeconds: 2 * 3600,
	}
	long := appLicenseSnap{
		OrderCode: "OLONG", PaidAt: &paid, PlacedAt: paid,
		LicensePermanent: false, ValiditySeconds: 30 * 24 * 3600,
	}
	view := summarizeAppLicense(model.Product{Code: "app"}, []appLicenseSnap{short, long}, now)
	if view.OrderCode != "OLONG" || !view.Active {
		t.Fatalf("%+v", view)
	}
}

func TestSummarizeAppLicensePermanentBeatsTimed(t *testing.T) {
	now := time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)
	paid := now.Add(-time.Hour)
	timed := appLicenseSnap{
		OrderCode: "OT", PaidAt: &paid, PlacedAt: paid,
		LicensePermanent: false, ValiditySeconds: 365 * 24 * 3600,
	}
	perm := appLicenseSnap{
		OrderCode: "OP", PaidAt: &paid, PlacedAt: paid,
		LicensePermanent: true,
	}
	view := summarizeAppLicense(model.Product{Code: "app"}, []appLicenseSnap{timed, perm}, now)
	if !view.Permanent || view.OrderCode != "OP" {
		t.Fatalf("%+v", view)
	}
}

func TestSummarizeAppLicenseClosedDirtyZeroDurationIsExpired(t *testing.T) {
	now := time.Now()
	paid := now.Add(-time.Hour)
	view := summarizeAppLicense(model.Product{Code: "app"}, []appLicenseSnap{{
		OrderCode: "O0", PaidAt: &paid, PlacedAt: paid,
		LicensePermanent: false, ValiditySeconds: 0,
	}}, now)
	if view.Status != AppLicenseStatusExpired || view.Active {
		t.Fatalf("zero-length non-permanent must not be treated as lifetime: %+v", view)
	}
}
