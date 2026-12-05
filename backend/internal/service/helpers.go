package service

import "strings"

// truncate 按字节截断，避免超长 UA / IP 写入 varchar 列触发 SQLSTATE 22001。
func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// truncateRunes 按 rune 截断，用于昵称等按字符计宽的列。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// httpsURL 把 http:// 头像等资源地址升为 https://，空串原样返回。
func httpsURL(u string) string {
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}
