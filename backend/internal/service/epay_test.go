package service

import (
	"crypto/md5"
	"fmt"
	"net/url"
	"testing"
)

func TestEpaySignMatchesPythonDemo(t *testing.T) {
	p := url.Values{"money": {"12.30"}, "name": {"商品 & 测试"}, "pid": {"1001"}, "type": {"alipay"}, "out_trade_no": {"PAY1"}, "notify_url": {"https://shop.test/notify"}, "return_url": {"https://shop.test/orders"}, "sitename": {"商城"}, "empty": {""}, "sign": {"ignored"}, "sign_type": {"MD5"}}
	raw := "money=12.30&name=商品 & 测试&notify_url=https://shop.test/notify&out_trade_no=PAY1&pid=1001&return_url=https://shop.test/orders&sitename=商城&type=alipaytest-key"
	want := fmt.Sprintf("%x", md5.Sum([]byte(raw)))
	if got := epaySign(p, "test-key"); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	p.Set("sign", want)
	if !epayVerify(p, "test-key") {
		t.Fatal("valid signature rejected")
	}
	p.Set("money", "0.01")
	if epayVerify(p, "test-key") {
		t.Fatal("modified amount accepted")
	}
}

func TestOnlineCurrencyRejectsUSD(t *testing.T) {
	for _, code := range []string{"USD", "points", "", "RMB"} {
		if requireOnlineCNY(code) == nil {
			t.Fatalf("accepted %q", code)
		}
	}
	if err := requireOnlineCNY("cny"); err != nil {
		t.Fatal(err)
	}
}
