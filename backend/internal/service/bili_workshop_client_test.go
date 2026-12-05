package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkshopHTTPLoginAndIsolation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/passport-login/web/qrcode/generate":
			fmtBody := `{"code":0,"data":{"url":"https://passport.bilibili.com/test","qrcode_key":"local-key"}}`
			w.Write([]byte(fmtBody))
		case "/x/passport-login/web/qrcode/poll":
			if r.URL.Query().Get("qrcode_key") != "local-key" {
				t.Error("wrong key")
			}
			http.SetCookie(w, &http.Cookie{Name: "SESSDATA", Value: "local-session", Path: "/"})
			w.Write([]byte(`{"code":0,"data":{"code":0}}`))
		case "/mall-merchant-portal/user/info":
			cookie, err := r.Cookie("SESSDATA")
			if err != nil || cookie.Value != "local-session" {
				t.Error("cookie not propagated")
			}
			w.Write([]byte(`{"code":0,"data":{"uid":1234567890123456789,"merchants":[{"merchantId":"200","shopName":"测试商家"}]}}`))
		case "/mall-merchant-items/user/shop/login":
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			if body["bindShopId"] != "200" {
				t.Error("wrong shop")
			}
			http.SetCookie(w, &http.Cookie{Name: "BILI-MALL-MERCHANT-ID", Value: "200", Path: "/"})
			w.Write([]byte(`{"code":0}`))
		case "/mall-up-c/order/list":
			// probe 现在新接口优先；这里让它失败，保留下面旧接口的商家 Cookie 断言。
			w.Write([]byte(`{"code":-101}`))
		case "/mall-merchant-order/merchant/order/list":
			if _, err := r.Cookie("BILI-MALL-MERCHANT-ID"); err != nil {
				t.Error("missing merchant cookie")
			}
			w.Write([]byte(`{"success":true,"code":0,"data":{"orderBasicVOList":[]}}`))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	}))
	defer server.Close()
	c := newWorkshopClient()
	c.shopURL = server.URL
	c.mallURL = server.URL
	c.passportURL = server.URL
	qr, err := c.createQR(context.Background())
	if err != nil || !strings.HasPrefix(qr.Image, "data:image/png;base64,") {
		t.Fatalf("QR %v", err)
	}
	poll, err := c.pollQR(context.Background(), qr.Key)
	if err != nil || poll.Status != "success" {
		t.Fatalf("poll %v", err)
	}
	identity, err := c.identity(context.Background(), poll.Cookie)
	if err != nil || string(identity.UID) != "1234567890123456789" {
		t.Fatalf("identity %v", err)
	}
	cookie, err := c.selectShop(context.Background(), poll.Cookie, string(identity.Shops[0].ID))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.probe(context.Background(), cookie); err != nil {
		t.Fatal(err)
	}
	if c.http.Jar != nil {
		t.Fatal("shared client stores cookies")
	}
	other := c.cookieClient("SESSDATA=another", c.shopURL)
	req, _ := http.NewRequest("GET", server.URL, nil)
	for _, v := range other.Jar.Cookies(req.URL) {
		if v.Name == "BILI-MALL-MERCHANT-ID" {
			t.Fatal("merchant leaked across accounts")
		}
	}
}

func TestWorkshopInvalidPoll(t *testing.T) {
	for _, body := range []string{`{"code":-101,"data":{"code":0}}`, `{"code":0,"data":{}}`, `{"code":0,"data":{"code":0}}`, `<html>login</html>`} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
			defer server.Close()
			c := newWorkshopClient()
			c.passportURL = server.URL
			if _, err := c.pollQR(context.Background(), "key"); err == nil {
				t.Fatal("invalid poll accepted")
			}
		})
	}
}

func TestWorkshopOrderContract(t *testing.T) {
	const valid = `{"success":true,"code":0,"data":{"orderBasicVOList":[{"orderId":1234567890123456789012345,"realPay":100,"statusCode":5,"status":"已完成","orderSkus":[{"itemsId":"123","skuId":"456","skuNum":2,"refundStatusCode":0,"refundStatus":"-","refundId":null}]}]}}`
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"正常长订单号", valid, true},
		{"未完成", strings.Replace(valid, `"statusCode":5`, `"statusCode":6`, 1), false},
		{"零实付", strings.Replace(valid, `"realPay":100`, `"realPay":0`, 1), false},
		{"售后", strings.Replace(valid, `"refundId":null`, `"refundId":"1"`, 1), false},
		{"缺失售后字段", strings.Replace(valid, `"refundStatusCode":0,`, "", 1), false},
		{"数量无效", strings.Replace(valid, `"skuNum":2`, `"skuNum":0`, 1), false},
		{"状态未知", strings.Replace(valid, `"status":"已完成"`, `"status":"其他"`, 1), false},
		{"失败响应", strings.Replace(valid, `"success":true`, `"success":false`, 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row, err := parseWorkshopOrder([]byte(tc.body), "1234567890123456789012345")
			if err == nil {
				err = eligibleWorkshopSKU(row, row.SKUs[0])
			}
			if (err == nil) != tc.ok {
				t.Fatalf("ok=%v err=%v", tc.ok, err)
			}
		})
	}
}

func TestWorkshopID(t *testing.T) {
	for _, raw := range []string{`"1234567890123456789012345"`, `1234567890123456789012345`} {
		var id workshopID
		if err := json.Unmarshal([]byte(raw), &id); err != nil || string(id) != "1234567890123456789012345" {
			t.Fatalf("%s: %s %v", raw, id, err)
		}
	}
	for _, raw := range []string{`1e4`, `1.5`, `null`, `"0"`, `"0123"`, `"abc"`} {
		var id workshopID
		if json.Unmarshal([]byte(raw), &id) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}
