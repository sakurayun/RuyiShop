package service

import (
	"crypto/md5"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strings"
)

var ErrOnlineCurrency = errors.New("无法同时勾选 USD 支付和人民币结算网关；线上支付仅支持已配置人民币（CNY）价格的商品")

func requireOnlineCNY(code string) error {
	if !strings.EqualFold(strings.TrimSpace(code), "CNY") {
		return ErrOnlineCurrency
	}
	return nil
}

// epaySign 按示例对非空原始参数排序后拼接密钥；签名后再做 URL 编码。
func epaySign(values url.Values, key string) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		if k != "sign" && k != "sign_type" && values.Get(k) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+values.Get(k))
	}
	sum := md5.Sum([]byte(strings.Join(parts, "&") + key))
	return hex.EncodeToString(sum[:])
}

func epayVerify(values url.Values, key string) bool {
	for _, v := range values {
		if len(v) != 1 {
			return false
		}
	}
	if t := values.Get("sign_type"); t != "" && t != "MD5" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.ToLower(values.Get("sign"))), []byte(epaySign(values, key))) == 1
}

func normalizePaymentURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("请填写有效的 http/https 地址，不包含查询参数")
	}
	return strings.TrimRight(u.String(), "/"), nil
}
