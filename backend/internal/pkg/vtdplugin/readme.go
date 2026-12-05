package vtdplugin

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

const DefaultBriefRunes = 500

var versionHeadingRE = regexp.MustCompile(`(?i)^#{1,3}\s+v?(\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.]+)?)(?:\s+.*)?$`)

func normalizeReadme(md string) string {
	return strings.ReplaceAll(md, "\r\n", "\n")
}

func versionFromHeading(line string) (string, bool) {
	m := versionHeadingRE.FindStringSubmatch(strings.TrimSpace(line))
	if len(m) < 2 {
		return "", false
	}
	return strings.ToLower(m[1]), true
}

// HasVersionHeading 判断文档是否含 semver 分段标题（如 ## 1.0.1）。
func HasVersionHeading(md string) bool {
	for _, line := range strings.Split(normalizeReadme(md), "\n") {
		if _, ok := versionFromHeading(line); ok {
			return true
		}
	}
	return false
}

// ReadmeIntro 取第一个版本标题之前的功能介绍。纯更新日志则返回空。
func ReadmeIntro(md string) string {
	md = strings.TrimSpace(normalizeReadme(md))
	if md == "" {
		return ""
	}
	lines := strings.Split(md, "\n")
	cut := len(lines)
	for i, line := range lines {
		if _, ok := versionFromHeading(line); ok {
			cut = i
			break
		}
	}
	return strings.TrimSpace(strings.Join(lines[:cut], "\n"))
}

func isATXHeading(line string) bool {
	t := strings.TrimSpace(line)
	return strings.HasPrefix(t, "# ") || strings.HasPrefix(t, "## ") || strings.HasPrefix(t, "### ")
}

func headingText(line string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
}

func listItemText(line string) (string, bool) {
	t := strings.TrimSpace(line)
	if strings.HasPrefix(t, "- ") {
		return strings.TrimSpace(t[2:]), true
	}
	if strings.HasPrefix(t, "* ") {
		return strings.TrimSpace(t[2:]), true
	}
	return "", false
}

var htmlTagRE = regexp.MustCompile(`(?i)<[^>]*>`)

// IsBlankCopy 判断商品摘要/详情是否等于空（含编辑器留下的空 HTML）。
func IsBlankCopy(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = htmlTagRE.ReplaceAllString(s, "")
	return strings.TrimSpace(s) == ""
}

func stripInlineMarkdown(s string) string {
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '*' && s[len(s)-1] == '*' {
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		max = DefaultBriefRunes
	}
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	runes := []rune(s)
	return string(runes[:max-1]) + "…"
}

// ReadmeBrief 从介绍里拼一段纯文本简介（段落 + 功能列表），最长 max 个 Unicode 字符。
func ReadmeBrief(md string, max int) string {
	md = strings.TrimSpace(normalizeReadme(md))
	if md == "" {
		return ""
	}
	if max <= 0 {
		max = DefaultBriefRunes
	}
	var parts []string
	var list []string
	flushList := func() {
		if len(list) == 0 {
			return
		}
		parts = append(parts, strings.Join(list, "、"))
		list = nil
	}
	for _, raw := range strings.Split(md, "\n") {
		line := strings.TrimSpace(raw)
		if isATXHeading(line) || line == "" {
			flushList()
			continue
		}
		if item, ok := listItemText(line); ok {
			list = append(list, stripInlineMarkdown(item))
			continue
		}
		flushList()
		parts = append(parts, stripInlineMarkdown(line))
	}
	flushList()
	return truncateRunes(strings.Join(parts, " "), max)
}

// ReadmeHTML 把介绍转成可写入商品详情的简易 HTML（文本已转义）。
func ReadmeHTML(md string) string {
	md = strings.TrimSpace(normalizeReadme(md))
	if md == "" {
		return ""
	}
	lines := strings.Split(md, "\n")
	var b strings.Builder
	var para []string
	var list []string
	skippedH1 := false
	flushPara := func() {
		if len(para) == 0 {
			return
		}
		b.WriteString("<p>")
		b.WriteString(html.EscapeString(strings.Join(para, " ")))
		b.WriteString("</p>")
		para = nil
	}
	flushList := func() {
		if len(list) == 0 {
			return
		}
		b.WriteString("<ul>")
		for _, item := range list {
			b.WriteString("<li>")
			b.WriteString(html.EscapeString(item))
			b.WriteString("</li>")
		}
		b.WriteString("</ul>")
		list = nil
	}
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			flushPara()
			flushList()
			continue
		}
		if isATXHeading(line) {
			flushPara()
			flushList()
			text := headingText(line)
			if !skippedH1 && strings.HasPrefix(strings.TrimSpace(raw), "# ") {
				skippedH1 = true
				continue
			}
			skippedH1 = true
			b.WriteString("<h3>")
			b.WriteString(html.EscapeString(text))
			b.WriteString("</h3>")
			continue
		}
		if item, ok := listItemText(line); ok {
			flushPara()
			list = append(list, item)
			continue
		}
		if strings.HasPrefix(line, "> ") || line == ">" {
			flushPara()
			flushList()
			b.WriteString("<blockquote>")
			b.WriteString(html.EscapeString(strings.TrimSpace(strings.TrimPrefix(line, ">"))))
			b.WriteString("</blockquote>")
			continue
		}
		flushList()
		para = append(para, line)
	}
	flushPara()
	flushList()
	return b.String()
}

// ReadmeChangelog 取出某一版本标题下的正文（不含标题本身）。没有该分段则返回空。
func ReadmeChangelog(md, version string) string {
	version = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(version)), "v")
	if version == "" {
		return ""
	}
	lines := strings.Split(normalizeReadme(md), "\n")
	start := -1
	end := len(lines)
	for i, line := range lines {
		v, ok := versionFromHeading(line)
		if !ok {
			continue
		}
		if start < 0 {
			if v == version {
				start = i + 1
			}
			continue
		}
		end = i
		break
	}
	if start < 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[start:end], "\n"))
}

// ReadmeUpdateNotes 前台更新说明：有版本分段则只返回该版正文，否则保留全文。
func ReadmeUpdateNotes(md, version string) string {
	md = strings.TrimSpace(normalizeReadme(md))
	if md == "" {
		return ""
	}
	if HasVersionHeading(md) {
		return ReadmeChangelog(md, version)
	}
	return md
}
