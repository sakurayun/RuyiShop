// Package legal 《用户协议》《隐私政策》的渲染与公共常量。
//
// 正文由后台「系统设置 → 用户协议与隐私政策」编辑（service.LegalService，存在 system_settings），
// 保存后立即生效。程序不再打包默认正文：后台从未保存过时正文为空（markdown / html 都是空串，empty=true）。
// 网站（/legal/*）和桌面应用都通过 GET /api/v1/legal/:doc 读取同一份。
package legal

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// DefaultVersion 没有正文时的版本（空串）：后台第一次保存时生成日期版本号。
const DefaultVersion = ""

// Keys 可读取的协议：terms = 用户协议，privacy = 隐私政策。
var Keys = []string{"terms", "privacy"}

// DefaultTitle 正文里没有「# 标题」时用的标题。
func DefaultTitle(key string) string {
	if key == "privacy" {
		return "隐私政策"
	}
	return "用户协议"
}

// Valid key 是否是可读取的协议。
func Valid(key string) bool {
	for _, k := range Keys {
		if k == key {
			return true
		}
	}
	return false
}

// Default 默认正文：不再预置，一律为空串（由管理员在后台编写）。
func Default(key string) string { return "" }

// 原始 HTML 不输出（goldmark 默认），javascript: 等危险链接也不会成为 href：后台填的内容也只当 Markdown。
var md = goldmark.New(goldmark.WithExtensions(extension.Table, extension.Strikethrough))

// Render Markdown → HTML（含表格）。空正文返回空串。
func Render(markdown string) (string, error) {
	if strings.TrimSpace(markdown) == "" {
		return "", nil
	}
	var out bytes.Buffer
	if err := md.Convert([]byte(markdown), &out); err != nil {
		return "", err
	}
	return out.String(), nil
}

// TitleOf 第一行「# 标题」，没有时返回空串。
func TitleOf(markdown string) string {
	for _, line := range strings.Split(markdown, "\n") {
		if t, ok := strings.CutPrefix(strings.TrimSpace(line), "# "); ok {
			return strings.TrimSpace(t)
		}
	}
	return ""
}
