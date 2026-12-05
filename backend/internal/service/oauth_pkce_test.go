package service

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
)

func TestLoopbackRedirectMatch_CallbackPath(t *testing.T) {
	registered := "http://127.0.0.1:17890/callback"
	cases := []struct {
		uri  string
		want bool
	}{
		{"http://127.0.0.1:17890/callback", true},
		{"http://127.0.0.1:18001/callback", true},
		{"http://localhost:17890/callback", true},
		{"http://127.0.0.1:17890/oauth/callback", false},
		{"https://127.0.0.1:17890/callback", false},
		{"http://example.com:17890/callback", false},
	}
	for _, tc := range cases {
		got := loopbackRedirectMatch(registered, tc.uri)
		if got != tc.want {
			t.Errorf("loopbackRedirectMatch(%q) = %v, want %v", tc.uri, got, tc.want)
		}
	}
}

func TestRedirectURIAllowed_LoopbackPublicClient(t *testing.T) {
	c := &model.OAuthClient{
		RedirectURIs: `["http://127.0.0.1:17890/callback"]`,
	}
	if !redirectURIAllowed(c, "http://127.0.0.1:19100/callback") {
		t.Fatal("expected loopback port relaxation")
	}
	if redirectURIAllowed(c, "http://127.0.0.1:19100/oauth/callback") {
		t.Fatal("path must match registered callback")
	}
}

func TestVerifyPKCE_S256(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	// RFC 7636 appendix B
	challenge := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if !verifyPKCE(challenge, "S256", verifier) {
		t.Fatal("S256 should accept RFC example")
	}
	if verifyPKCE(challenge, "S256", "wrong-verifier") {
		t.Fatal("S256 should reject wrong verifier")
	}
	if verifyPKCE(challenge, "S256", "") {
		t.Fatal("empty verifier must fail")
	}
}
