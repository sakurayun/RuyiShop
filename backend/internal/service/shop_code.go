package service

import (
	"errors"
	"regexp"
	"strings"
)

// 店铺编码就是店铺在前台的地址：https://<域名>/<code>（店铺里的商品是 /<code>/p/<商品编码>）。
// 前台顶层的系统路径（购物车、订单、登录、后台……）不能当店铺编码，否则店铺页会被系统页面盖住。
// 与前端 lib/shop-paths.ts 的 RESERVED_TOP_LEVEL 保持一致（比较时不区分大小写）。

var (
	ErrShopCodeInvalid  = errors.New("店铺编码只能用字母、数字、- 和 _，以字母或数字开头，最长 60 个字符")
	ErrShopCodeReserved = errors.New("这个店铺编码是系统保留的地址，请换一个")
)

var shopCodeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,59}$`)

// reservedShopCodes 前台顶层路径（含后端自己在根路径下的地址：/api /app /healthz /ws /otel）。
var reservedShopCodes = map[string]bool{}

func init() {
	for _, c := range []string{
		"about", "account", "address", "admin", "api", "app", "assets", "authorized-apps", "cart", "checkout",
		"files", "forgot-password", "healthz", "help", "home", "legal", "live", "login", "logout", "mall", "me", "oauth",
		"orders", "payments", "otel", "owner", "p", "s", "settings",
		"setup-profile", "share", "shop", "shops", "signup", "static", "wallet", "workshop-redemptions", "ws",
	} {
		reservedShopCodes[c] = true
	}
}

// ValidateShopCode 新店铺的编码：格式正确、且不是系统保留的地址。
func ValidateShopCode(code string) error {
	if !shopCodeRe.MatchString(code) {
		return ErrShopCodeInvalid
	}
	if reservedShopCodes[strings.ToLower(code)] {
		return ErrShopCodeReserved
	}
	return nil
}
