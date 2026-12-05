package response

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func failWith(staff bool, status int, msg string) string {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
	if staff {
		MarkStaff(c)
	}
	Fail(c, status, status, msg)
	var b Body
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	return b.Msg
}

// 普通用户看不到技术原文（换成通用说法 + 编号）；业务提示照常；后台请求照常给原文。
func TestUserSafeMessage(t *testing.T) {
	leaks := []struct {
		status int
		msg    string
		want   string
	}{
		{500, "failed to connect to `host=10.0.0.5 user=shop database=shop`: dial tcp 10.0.0.5:5432: connect: connection refused", "服务暂时出错"},
		{400, `ERROR: duplicate key value violates unique constraint "idx_users_email" (SQLSTATE 23505)`, "操作没有成功"},
		{500, "复制滤镜素材失败：open /src/data/uploads/owl-sync/12/abc: no such file or directory", "服务暂时出错"},
		{400, "验证码发送失败: SDKError:\n   StatusCode: 400\n   Code: isv.AMOUNT_NOT_ENOUGH", "操作没有成功"},
		{400, "Key: 'RegisterInput.Password' Error:Field validation for 'Password' failed on the 'min' tag", "提交的内容格式不对"},
		{400, `showapi: Get "https://route.showapi.com/64-19?senderPhone=13800138000": dial tcp: i/o timeout`, "操作没有成功"},
		{500, "internal error", "服务暂时出错"},
		{400, "record not found（已连续失败 1 次，连续失败 5 次将暂停兑换）", "操作没有成功"},
	}
	for _, c := range leaks {
		got := failWith(false, c.status, c.msg)
		if !strings.HasPrefix(got, c.want) || !strings.Contains(got, "编号 ") {
			t.Errorf("%q → %q, want %s…（编号 …）", c.msg, got, c.want)
		}
		if staff := failWith(true, c.status, c.msg); staff != c.msg {
			t.Errorf("staff request should keep the original: %q", staff)
		}
	}
	for _, ok := range []struct {
		status int
		msg    string
	}{
		{400, "请输入有效的B站订单号"},
		{403, "oauth scope not granted: owl:sync"},
		{401, "not authenticated"},
		{500, "云存储暂时不可用，请稍后重试"},
		{429, "操作太频繁，请稍后再试"},
	} {
		if got := failWith(false, ok.status, ok.msg); got != ok.msg {
			t.Errorf("business message changed: %q → %q", ok.msg, got)
		}
	}
}
