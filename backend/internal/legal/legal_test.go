package legal

import (
	"strings"
	"testing"
)

// 不再预置默认正文：两份都是空的，渲染结果也是空串。
func TestDefaultsAreEmpty(t *testing.T) {
	for _, key := range Keys {
		if md := Default(key); md != "" {
			t.Fatalf("%s: default should be empty, got %d bytes", key, len(md))
		}
		if html, err := Render(Default(key)); err != nil || html != "" {
			t.Fatalf("%s: render empty: %q %v", key, html, err)
		}
	}
	if DefaultVersion != "" {
		t.Fatalf("default version should be empty, got %q", DefaultVersion)
	}
	if Valid("../legal") || !Valid("terms") || DefaultTitle("privacy") != "隐私政策" || DefaultTitle("terms") != "用户协议" {
		t.Fatal("key checks")
	}
}

func TestRenderMarkdown(t *testing.T) {
	html, err := Render("# 标题\n\n## 一、条款\n\n| 信息 | 用途 |\n|---|---|\n| a | b |\n")
	if err != nil || !strings.Contains(html, "<h2>一、条款</h2>") || !strings.Contains(html, "<table>") {
		t.Fatalf("render: %v %s", err, html)
	}
	if TitleOf("# 标题\n\n正文") != "标题" {
		t.Fatal("title")
	}
}

// 后台填进来的内容只当 Markdown：原始 HTML 与危险链接都不会原样输出。
func TestRenderDropsHTMLAndDangerousLinks(t *testing.T) {
	html, err := Render("# 标题\n\n<script>alert(1)</script>\n\n[点我](javascript:alert(1)) [好的](https://example.com)")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "<script>") || strings.Contains(html, "javascript:") {
		t.Fatalf("unsafe output: %s", html)
	}
	if !strings.Contains(html, `href="https://example.com"`) {
		t.Fatalf("safe link lost: %s", html)
	}
}
