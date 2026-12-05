package vtdplugin

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const foliaReadme = `# Folia

连接 Folia 桌面版 Stage API，在 VtubeDeck 里搜歌、点播和控制播放。

从 VtubeDeck 商城购买并安装后即可使用。在 Folia 打开设置 → 集成设置，开启 Stage Mode（来源选 Stage API），把地址和 Token 填进本插件。

## 功能

- 按歌曲、歌手或专辑搜索曲库
- 点选结果立即播放，或加入队列稍后播放

## 1.0.1

- 完善功能介绍与使用说明

## 1.0.0

- 从 Deck 内置功能改为可安装插件
`

func TestReadmeIntroStopsAtVersionHeading(t *testing.T) {
	intro := ReadmeIntro(foliaReadme)
	if !strings.Contains(intro, "搜歌、点播") {
		t.Fatalf("intro missing feature text: %q", intro)
	}
	if !strings.Contains(intro, "## 功能") {
		t.Fatalf("intro should keep 功能 section: %q", intro)
	}
	if strings.Contains(intro, "1.0.1") || strings.Contains(intro, "1.0.0") {
		t.Fatalf("intro leaked changelog: %q", intro)
	}
}

func TestReadmeIntroWholeFileWhenNoVersion(t *testing.T) {
	md := "# Hello\n\n一句话简介。\n"
	if got := ReadmeIntro(md); got != strings.TrimSpace(md) {
		t.Fatalf("got %q", got)
	}
}

func TestReadmeIntroEmptyWhenOnlyChangelog(t *testing.T) {
	md := "## 0.1.0\n\n- 首次发布\n"
	if got := ReadmeIntro(md); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestReadmeBriefIncludesIntroAndFeatures(t *testing.T) {
	brief := ReadmeBrief(ReadmeIntro(foliaReadme), 500)
	if !strings.Contains(brief, "连接 Folia 桌面版 Stage API") {
		t.Fatalf("brief missing lead: %q", brief)
	}
	if !strings.Contains(brief, "按歌曲、歌手或专辑搜索曲库") {
		t.Fatalf("brief missing features: %q", brief)
	}
	if strings.Contains(brief, "1.0.1") {
		t.Fatalf("brief leaked changelog: %q", brief)
	}
}

func TestIsBlankCopy(t *testing.T) {
	if !IsBlankCopy("") || !IsBlankCopy("  \n") {
		t.Fatal("plain empty")
	}
	for _, s := range []string{"<p></p>", "<p><br></p>", "<p><br/></p>", "<p>&nbsp;</p>"} {
		if !IsBlankCopy(s) {
			t.Fatalf("html empty: %q", s)
		}
	}
	if IsBlankCopy("<p>介绍</p>") || IsBlankCopy("连接 Folia") {
		t.Fatal("real copy should not be blank")
	}
}

func TestReadmeBriefTruncatesRunes(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 80; i++ {
		b.WriteString("你好")
	}
	got := ReadmeBrief(b.String(), 10)
	if utf8.RuneCountInString(got) != 10 {
		t.Fatalf("len=%d %q", utf8.RuneCountInString(got), got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("missing ellipsis: %q", got)
	}
}

func TestReadmeHTMLEscapesAndLists(t *testing.T) {
	md := "# Title\n\nHello <script>x</script>\n\n## 功能\n\n- 搜歌\n- 点播\n"
	html := ReadmeHTML(md)
	if strings.Contains(html, "<script>") {
		t.Fatalf("script not escaped: %s", html)
	}
	if !strings.Contains(html, "&lt;script&gt;") {
		t.Fatalf("expected escaped script: %s", html)
	}
	if strings.Contains(html, "<h") && strings.Contains(html, "Title") {
		t.Fatalf("leading h1 should be skipped: %s", html)
	}
	if !strings.Contains(html, "<h3>") || !strings.Contains(html, "功能") {
		t.Fatalf("missing 功能 heading: %s", html)
	}
	if !strings.Contains(html, "<li>搜歌</li>") || !strings.Contains(html, "<li>点播</li>") {
		t.Fatalf("missing list: %s", html)
	}
}

func TestReadmeChangelogExtractsVersionBody(t *testing.T) {
	got := ReadmeChangelog(foliaReadme, "1.0.1")
	if !strings.Contains(got, "完善功能介绍") {
		t.Fatalf("got %q", got)
	}
	if strings.Contains(got, "1.0.0") || strings.Contains(got, "## 功能") {
		t.Fatalf("leaked other sections: %q", got)
	}
}

func TestReadmeChangelogUnstructuredKeepsFull(t *testing.T) {
	md := "# Hello\n\n首次发布\n"
	if got := ReadmeUpdateNotes(md, "0.1.0"); got != strings.TrimSpace(md) {
		t.Fatalf("got %q", got)
	}
}

func TestHasVersionHeading(t *testing.T) {
	if !HasVersionHeading(foliaReadme) {
		t.Fatal("expected version heading")
	}
	if HasVersionHeading("# Hello\n\n简介\n") {
		t.Fatal("plain intro should not count")
	}
}
