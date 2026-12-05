package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func TestProductPublicViewMerchantLogoJSON(t *testing.T) {
	v := ProductPublicView{
		Product:         model.Product{Name: "p"},
		MerchantCode:    "acme",
		MerchantName:    "Acme Shop",
		MerchantLogoURL: "/api/v1/files/9",
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		`"merchant_code":"acme"`,
		`"merchant_name":"Acme Shop"`,
		`"merchant_logo_url":"/api/v1/files/9"`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
}

func TestMerchantPublicBriefOmitsEmptyLogo(t *testing.T) {
	b, err := json.Marshal(MerchantPublicBrief{ID: 1, Code: "a", Name: "A"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "logo_url") {
		t.Fatalf("empty logo should omit: %s", b)
	}
}

func TestOrderListRowMerchantJSON(t *testing.T) {
	row := OrderListRow{
		MerchantCode:    "acme",
		MerchantName:    "Acme",
		MerchantLogoURL: "/logo.png",
	}
	b, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"merchant_code":"acme"`, `"merchant_name":"Acme"`, `"merchant_logo_url":"/logo.png"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
}
