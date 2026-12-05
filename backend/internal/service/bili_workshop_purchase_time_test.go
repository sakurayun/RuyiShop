package service

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestWorkshopPurchaseTime(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"秒", `1782041935`, "2026-06-21T11:38:55Z"},
		{"毫秒", `1782041935123`, "2026-06-21T11:38:55.123Z"},
		{"数字字符串", `"1782041935"`, "2026-06-21T11:38:55Z"},
		{"北京日期", `"2026-06-21 20:58:55"`, "2026-06-21T12:58:55Z"},
		{"带时区", `"2026-06-21T20:58:55+08:00"`, "2026-06-21T12:58:55Z"},
		{"空", ``, ""}, {"null", `null`, ""}, {"零", `0`, ""}, {"负数", `-1`, ""},
		{"非法", `"未知"`, ""}, {"对象", `{}`, ""}, {"过大", `9223372036854775807`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := workshopPurchaseTime(json.RawMessage(tc.raw))
			if tc.want == "" {
				if got != nil {
					t.Fatalf("unexpected time %s", got)
				}
			} else if got == nil || got.Format(time.RFC3339Nano) != tc.want {
				t.Fatalf("got %v want %s", got, tc.want)
			}
		})
	}
}

func TestWorkshopPurchaseTimeSources(t *testing.T) {
	up, err := parseWorkshopUpOrder([]byte(workshopUpOrderBody), workshopUpOrderID)
	if err != nil {
		t.Fatal(err)
	}
	if at := up.normalize().PurchasedAt; at == nil || at.Unix() != 1782041935 {
		t.Fatalf("workshop: %v", at)
	}
	// 小店裁剪夹具不包含时间；以下覆盖字段存在和缺失的契约，不冒充线上原始响应。
	for _, value := range []string{`1782041935`, `"1782041935000"`, `"2026-06-21 19:38:55"`, `null`, `"bad"`} {
		body := strings.Replace(workshopShopOrderBody, `"realPay":168`, `"realPay":168,"payTime":`+value, 1)
		o, err := parseWorkshopOrder([]byte(body), workshopUpOrderID)
		if err != nil {
			t.Fatal(err)
		}
		at := o.normalize().PurchasedAt
		if value == `null` || value == `"bad"` {
			if at != nil {
				t.Fatalf("invalid time %v", at)
			}
		} else if at == nil || at.Unix() != 1782041935 {
			t.Fatalf("shop: %v", at)
		}
	}
	missing, err := parseWorkshopOrder([]byte(workshopShopOrderBody), workshopUpOrderID)
	if err != nil || missing.normalize().PurchasedAt != nil {
		t.Fatalf("missing: %v %v", missing, err)
	}
}
