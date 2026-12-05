package service

import (
	"errors"
	"testing"
)

// 店铺编码就是前台地址 /<code>：现有的店铺编码都合法；系统路径（不区分大小写）与格式不对的被拒。
func TestValidateShopCode(t *testing.T) {
	for _, ok := range []string{"FAN", "KIKOIRO", "Sizen", "default", "rabbit", "ruyi", "uou", "luna", "a_1"} {
		if err := ValidateShopCode(ok); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"cart", "Orders", "OWNER", "owner", "api", "p", "mall", "shop", "login"} {
		if err := ValidateShopCode(bad); !errors.Is(err, ErrShopCodeReserved) {
			t.Fatalf("%s 应该是保留编码: %v", bad, err)
		}
	}
	for _, bad := range []string{"", "-x", "a b", "店铺", "a/b", "a.b"} {
		if err := ValidateShopCode(bad); !errors.Is(err, ErrShopCodeInvalid) {
			t.Fatalf("%q 格式应该不合法: %v", bad, err)
		}
	}
}
