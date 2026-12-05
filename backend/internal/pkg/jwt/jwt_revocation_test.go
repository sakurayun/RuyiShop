package jwt

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/pointshop/backend/internal/config"
)

// NV-13：每个令牌带随机 jti；签名段换一种编码（末位多余比特、夹换行）解析失败，吊销键不变。
func TestTokenJTIAndCanonicalSignature(t *testing.T) {
	m := New(config.JWT{Secret: "dummy-test-secret-0123456789abcdef", AccessTTLMin: 5, RefreshTTLHour: 1})
	a, err := m.Issue(1, "u", 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := m.Issue(1, "u", 0)
	ca, err := m.Parse(a.AccessToken)
	if err != nil {
		t.Fatal(err)
	}
	cb, _ := m.Parse(b.AccessToken)
	if ca.ID == "" || ca.ID == cb.ID || len(ca.ID) != 2*jtiBytes {
		t.Fatalf("jti %q / %q", ca.ID, cb.ID)
	}
	if got := RevocationKey(a.AccessToken); got != "jti:"+ca.ID {
		t.Fatalf("revocation key %q", got)
	}

	tok := a.RefreshToken
	i := strings.LastIndexByte(tok, '.')
	sig := tok[i+1:]
	raw, _ := base64.RawURLEncoding.DecodeString(sig)
	variants := []string{tok[:i+1] + sig[:5] + "\n" + sig[5:]}
	for _, ch := range "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_" {
		alt := sig[:len(sig)-1] + string(ch)
		if d, err := base64.RawURLEncoding.DecodeString(alt); alt != sig && err == nil && string(d) == string(raw) {
			variants = append(variants, tok[:i+1]+alt)
			break
		}
	}
	if len(variants) != 2 {
		t.Fatal("no trailing-bits variant")
	}
	for _, v := range variants {
		if _, err := m.Parse(v); err == nil {
			t.Fatalf("non-canonical signature accepted: %q", v)
		}
		if RevocationKey(v) != RevocationKey(tok) {
			t.Fatalf("revocation key differs for %q", v)
		}
	}
	if RevocationKey("not-a-jwt") != "" || RevocationKey(strings.Repeat("a.", MaxTokenLen)) != "" {
		t.Fatal("garbage must have no revocation key")
	}
}
