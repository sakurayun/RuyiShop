package visible

import _ "embed"

// 把前台正在用的字体（与商城 / 直播页文本一致的 MiSans VF + 副字体 Douyin Sans Bold）
// 一起打包进后端二进制。运维不需要再单独投递 .ttf 文件到目标机器，
// "解压即用 + 默认就能贴可见水印"。
//
// 文件来源：frontend/fonts/，构建脚本（或 release.yml）已在归档前完成同步。
// 二进制体积：MiSansVF ~20MB + DouyinSansBold ~2MB。release 后产物会因此增加 ~22MB，
// 这是有意识的取舍：与前台视觉强一致 > 二进制小。
//
// 使用方式：
//   - 在 VisibleConfig.font_path 写 EmbedFontDefault / EmbedFontDouyin 之一即可；
//   - 也可继续填磁盘路径，Loader 优先用磁盘路径，缺失时回退到内嵌字体。

//go:embed assets/MiSansVF.ttf
var embeddedMiSans []byte

//go:embed assets/DouyinSansBold.ttf
var embeddedDouyin []byte

// EmbedFontPrefix 是写到 VisibleConfig.font_path 的特殊前缀。
// 值符合"伪 URL 风格"，便于运维一眼区分内嵌 vs 磁盘路径。
const (
	EmbedFontPrefix  = "embed:"
	EmbedFontDefault = "embed:misans" // 与前台 MiSans VF 一致，是默认选择
	EmbedFontDouyin  = "embed:douyin" // 副字体，体积小、风格偏粗黑
)

// embeddedFontFor 把 font_path 上的 embed:* 标识解析成原始字节；非 embed:* 路径返回 nil, false。
func embeddedFontFor(path string) ([]byte, bool) {
	switch path {
	case EmbedFontDefault, "embed:default":
		return embeddedMiSans, true
	case EmbedFontDouyin:
		return embeddedDouyin, true
	}
	return nil, false
}

// EmbedFontIDs 列出已知的 embed:* 标识，供管理后台下拉框使用。
func EmbedFontIDs() []string {
	return []string{EmbedFontDefault, EmbedFontDouyin}
}
