package storage

import (
	"crypto/md5"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestEdgeOneTypeA(t *testing.T) {
	s, err := NewEdgeOneSigner(EdgeOneConfig{Domain: "assets.example.com", SecretKey: "0123456789abcdef", TTLSeconds: 86400})
	if err != nil {
		t.Fatal(err)
	}
	exp := time.Unix(1800000000, 0)
	raw, err := s.Sign("files/中文 a.png", nil, exp)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	parts := strings.Split(u.Query().Get("token"), "-")
	if len(parts) != 4 || parts[0] != "1799913600" || u.Host != "assets.example.com" {
		t.Fatal(raw)
	}
	want := fmt.Sprintf("%x", md5.Sum([]byte(u.EscapedPath()+"-"+strings.Join(parts[:3], "-")+"-0123456789abcdef")))
	if parts[3] != want {
		t.Fatal("签名与官方 Type A 计算规则不一致")
	}
	if _, err = s.Sign("x", url.Values{"unknown-header": {"text/html"}}, exp); err == nil {
		t.Fatal("不能签发不支持的响应头参数")
	}
	if _, _, err = s.SignPrefix("files/", exp); err != ErrUnsupported {
		t.Fatal(err)
	}
}

func TestEdgeOneConfigValidation(t *testing.T) {
	for _, domain := range []string{"", "https://a.example/x", "user@a.example", "a.example?x=1"} {
		if _, err := NewEdgeOneSigner(EdgeOneConfig{Domain: domain, SecretKey: "0123456789abcdef", TTLSeconds: 86400}); err == nil {
			t.Fatal(domain)
		}
	}
}
