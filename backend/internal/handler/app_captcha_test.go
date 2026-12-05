package handler

import (
	"strings"
	"testing"
)

// 开启人机验证：配置写进页面，阿里云组件随 HTML 加载；标题协议前缀为 app-captcha（桌面端按这个前缀识别）。
func TestAppCaptchaPageEmbedsTheCaptchaConfig(t *testing.T) {
	page, err := renderAppCaptcha(appCaptchaConfig{Enabled: true, Region: "cn", Prefix: "1fyoo3", SceneID: "7v06xyaw"})
	if err != nil {
		t.Fatal(err)
	}
	s := string(page)
	for _, want := range []string{
		"<title>app-captcha|loading</title>",
		`"scene_id":"7v06xyaw"`,
		`region: "cn", prefix: "1fyoo3"`,
		"aliyunCaptcha/AliyunCaptcha.js",
		"window.appCaptcha =",
		`mode: "embed"`,
		"#app-size=",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

// 未开启：不加载阿里云组件（页面显示替身，点一下直接发送）。
func TestAppCaptchaPageWithoutCaptchaSkipsTheSdk(t *testing.T) {
	page, err := renderAppCaptcha(appCaptchaConfig{})
	if err != nil {
		t.Fatal(err)
	}
	s := string(page)
	if strings.Contains(s, "AliyunCaptcha.js") {
		t.Error("SDK loaded although the captcha is off")
	}
	if !strings.Contains(s, `"enabled":false`) {
		t.Error("config not embedded")
	}
}

// 配置来自后台输入：写进 <script> 时必须转义，不能闭合脚本标签。
func TestAppCaptchaPageEscapesTheConfig(t *testing.T) {
	page, err := renderAppCaptcha(appCaptchaConfig{Enabled: true, Region: "cn", Prefix: "</script><b>x", SceneID: `"};alert(1)//`})
	if err != nil {
		t.Fatal(err)
	}
	s := string(page)
	if strings.Contains(s, "</script><b>") {
		t.Error("prefix closes the script tag")
	}
	if !strings.Contains(s, `"scene_id":"\"};alert(1)//"`) {
		t.Error("scene id not escaped as a JS string")
	}
}
