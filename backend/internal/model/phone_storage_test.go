package model

import (
	"bytes"
	"testing"
)

func TestPhoneProtection(t *testing.T) {
	p, err := NewPhoneProtection(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	phone := "13800138000"
	a, h, err := p.Protect(phone)
	if err != nil {
		t.Fatal(err)
	}
	b, h2, err := p.Protect(phone)
	if err != nil || a == b || h != h2 || len(h) != 64 {
		t.Fatal("随机密文或稳定摘要不符合约定")
	}
	if got, err := p.Open(a); err != nil || got != phone {
		t.Fatalf("解密失败: %v", err)
	}
	other, _ := NewPhoneProtection(bytes.Repeat([]byte{8}, 32))
	if other.Digest(phone) == h {
		t.Fatal("不同密钥摘要相同")
	}
	if _, err := other.Open(a); err == nil {
		t.Fatal("错误密钥被接受")
	}
	if _, err := p.Open(a[:len(a)-4] + "AAAA"); err == nil {
		t.Fatal("篡改密文被接受")
	}
	if _, _, err := p.Protect("+8613800138000"); err == nil {
		t.Fatal("未规范化号码被接受")
	}
	if _, err := NewPhoneProtection(nil); err == nil {
		t.Fatal("空密钥被接受")
	}
}
