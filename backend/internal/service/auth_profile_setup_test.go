package service

import (
	"testing"
	"time"

	"github.com/pointshop/backend/internal/model"
)

// TestProfileIncomplete 是否放行完全由用户数据实时判定，存量用户不需要迁移回填。
func TestProfileIncomplete(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		user model.User
		want bool
	}{
		{
			name: "手机号注册的新用户：用户名是占位手机号、无昵称、未设密码",
			user: model.User{Username: "13800138000", Phone: ptr("13800138000"), PasswordSet: false},
			want: true,
		},
		{
			name: "撞名时的 m+手机号 占位用户名同样算不全",
			user: model.User{Username: "m13800138000", Phone: ptr("13800138000"), Nickname: "阿花", PasswordSet: true},
			want: true,
		},
		{
			name: "没设过密码",
			user: model.User{Username: "hana", Nickname: "阿花", PasswordSet: false},
			want: true,
		},
		{
			name: "昵称为空白",
			user: model.User{Username: "hana", Nickname: "   ", PasswordSet: true},
			want: true,
		},
		{
			name: "存量的完整账号直接放行",
			user: model.User{Username: "hana", Nickname: "阿花", PasswordSet: true},
			want: false,
		},
		{
			name: "手机号用户自己取了名字",
			user: model.User{Username: "hana_01", Phone: ptr("13800138000"), Nickname: "阿花", PasswordSet: true},
			want: false,
		},
		{
			name: "走过引导的一律放行，之后清空昵称也不再回到引导",
			user: model.User{Username: "hana", Nickname: "", PasswordSet: false, ProfileCompletedAt: &now},
			want: false,
		},
		{
			// 手机号形状一律算泄漏：历史数据里有 username=手机号、但 phone 列已被解绑置空的行，
			// 只比对 phone 列会漏掉它们。
			name: "手机号形状的用户名即使没绑手机号也算不全",
			user: model.User{Username: "13800138000", Nickname: "阿花", PasswordSet: true},
			want: true,
		},
		{
			name: "非手机号形状的纯数字用户名正常放行",
			user: model.User{Username: "2024001", Nickname: "阿花", PasswordSet: true},
			want: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.user.ProfileIncomplete(); got != tc.want {
				t.Fatalf("ProfileIncomplete() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestUsernamePattern(t *testing.T) {
	ok := []string{"abc", "Hana_01", "___", "13800138000", "a1_B2", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	for _, v := range ok {
		if !UsernamePattern.MatchString(v) {
			t.Fatalf("%q 应当合法", v)
		}
	}
	bad := []string{
		"ab",                                // 太短
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", // 33 位，太长
		"阿花",                                // 中文
		"has space",
		"dash-not-allowed",
		"dot.not.allowed",
		"emoji😀",
		"",
		" abc",
		"abc ",
	}
	for _, v := range bad {
		if UsernamePattern.MatchString(v) {
			t.Fatalf("%q 应当被拒绝", v)
		}
	}
}
