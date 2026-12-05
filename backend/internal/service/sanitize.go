package service

import (
	"regexp"

	"github.com/microcosm-cc/bluemonday"
)

var richTextPolicy = newRichTextPolicy()

func newRichTextPolicy() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	// 问卷富文本附件节点用 data-* 标记「是否可下载 / 文件名 / MIME」，前端 RichTextView 据此
	// 渲染下载按钮或内联预览。data-* 属性惰性无害，允许其存活以免下载开关被清洗掉。
	p.AllowAttrs("data-attachment", "data-download", "data-name", "data-mime").Globally()
	// Markdown 任务清单（TipTap TaskList）：<ul data-type="taskList"><li data-type="taskItem" data-checked>
	// <label><input type="checkbox" checked></label><div>…</div></li></ul>。只放行这几个取值与复选框。
	p.AllowAttrs("data-type").Matching(regexp.MustCompile(`^(taskList|taskItem)$`)).OnElements("ul", "li")
	p.AllowAttrs("data-checked").Matching(regexp.MustCompile(`^(true|false)$`)).OnElements("li")
	p.AllowNoAttrs().OnElements("label")
	p.AllowAttrs("type").Matching(regexp.MustCompile(`^checkbox$`)).OnElements("input")
	p.AllowAttrs("checked", "disabled").Matching(regexp.MustCompile(`^(|checked|disabled|true)$`)).OnElements("input")
	// Markdown 表格的列对齐（| :--- | :---: | ---: |）以 text-align 表示；只放行这一条样式。
	p.AllowStyles("text-align").MatchingEnum("left", "center", "right").OnElements("th", "td")
	return p
}

// SanitizeHTML 统一净化可被前端 RichTextView 渲染的富文本。
// 保留常见排版、图片和安全链接，移除脚本、事件属性和 javascript: 等危险协议。
func SanitizeHTML(input string) string {
	if input == "" {
		return ""
	}
	return richTextPolicy.Sanitize(input)
}
