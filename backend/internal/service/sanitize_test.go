package service

import (
	"strings"
	"testing"
)

func TestSanitizeHTMLRemovesScriptsAndUnsafeAttributes(t *testing.T) {
	input := `<p onclick="alert(1)">你好<script>alert(1)</script><a href="javascript:alert(1)">坏链接</a><a href="https://example.test">好链接</a></p>`

	out := SanitizeHTML(input)

	for _, forbidden := range []string{"<script", "onclick", "javascript:"} {
		if strings.Contains(strings.ToLower(out), forbidden) {
			t.Fatalf("sanitized output still contains %q: %s", forbidden, out)
		}
	}
	if !strings.Contains(out, "https://example.test") {
		t.Fatalf("expected safe link to survive, got %s", out)
	}
}

// 编辑器产出的 Markdown 排版（标题 H1–H6、删除线、分割线、任务清单、表格）要能存活；
// 任务清单只放行复选框，别的 input 类型与未知 data-type 取值一律剥掉。
func TestSanitizeHTMLKeepsMarkdownFormatting(t *testing.T) {
	in := `<h1>一</h1><h4>四</h4><h6>六</h6><p><s>删</s> <del>删</del></p><hr>` +
		`<ul data-type="taskList"><li data-checked="true" data-type="taskItem"><label><input type="checkbox" checked="checked"><span></span></label><div><p>完成</p></div></li>` +
		`<li data-checked="false" data-type="taskItem"><label><input type="checkbox"><span></span></label><div><p>待办</p></div></li></ul>` +
		`<table style="min-width: 50px;"><tbody><tr><th colspan="1" rowspan="1" style="text-align: right;"><p>表头</p></th></tr><tr><td colspan="2" rowspan="1" style="text-align: center; color: red"><p>单元格</p></td></tr></tbody></table>`
	out := SanitizeHTML(in)
	for _, want := range []string{
		"<h1>", "<h4>", "<h6>", "<s>", "<del>", "<hr", `data-type="taskList"`, `data-type="taskItem"`,
		`data-checked="true"`, `data-checked="false"`, "<label>", `type="checkbox"`, `checked=`,
		"<th", "<td", `colspan="2"`, "text-align: right", "text-align: center",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q to survive, got %s", want, out)
		}
	}

	for _, forbidden := range []string{"min-width", "color"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("only text-align may survive on cells, got %s", out)
		}
	}

	bad := `<ul data-type="evil"><li data-type="x" data-checked="maybe"><input type="text" value="phish" onfocus="alert(1)"><input type="password"></li></ul>`
	out = SanitizeHTML(bad)
	for _, forbidden := range []string{`data-type="evil"`, `data-type="x"`, "maybe", `type="text"`, `type="password"`, "onfocus", "phish"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("sanitized output still contains %q: %s", forbidden, out)
		}
	}
}
