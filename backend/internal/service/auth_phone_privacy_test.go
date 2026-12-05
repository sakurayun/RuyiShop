package service

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// TestLooksLikePhone 用户名/昵称的手机号形状判定。
func TestLooksLikePhone(t *testing.T) {
	phones := []string{"13800138000", "19912345678", "15000000000", " 13800138000 "}
	for _, v := range phones {
		if !model.LooksLikePhone(v) {
			t.Fatalf("%q 应当被识别为手机号", v)
		}
	}
	notPhones := []string{
		"",
		"1380013800",   // 10 位
		"138001380000", // 12 位
		"12800138000",  // 第二位 2，不是有效号段
		"23800138000",  // 不以 1 开头
		"m13800138000", // 占位前缀，由 UsernameIsPhonePlaceholder 单独覆盖
		"u_a1b2c3d4e5", // 新的随机用户名
		"2024001",      // 普通数字用户名
		"hana_01",
	}
	for _, v := range notPhones {
		if model.LooksLikePhone(v) {
			t.Fatalf("%q 不该被识别为手机号", v)
		}
	}
}

// TestUsernameIsPhonePlaceholder 两类历史脏数据都要认出来。
func TestUsernameIsPhonePlaceholder(t *testing.T) {
	phone := "13800138000"
	cases := []struct {
		name string
		user model.User
		want bool
	}{
		{"用户名就是手机号", model.User{Username: phone, Phone: &phone}, true},
		{"撞名时的 m+手机号", model.User{Username: "m" + phone, Phone: &phone}, true},
		{"手机号已解绑但用户名还留着号码", model.User{Username: phone, Phone: nil}, true},
		{"m+手机号但 phone 列为空则认不出", model.User{Username: "m" + phone, Phone: nil}, false},
		{"随机用户名", model.User{Username: "u_a1b2c3d4e5", Phone: &phone}, false},
		{"自己取的名字", model.User{Username: "hana_01", Phone: &phone}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.user.UsernameIsPhonePlaceholder(); got != tc.want {
				t.Fatalf("= %v, want %v", got, tc.want)
			}
		})
	}
}

// TestProfileSetupRejectsPhoneIdentity 完善资料页不能把用户名/昵称填成手机号。
// 拦的是任意手机号而不只是本人的，顺带挡住冒充他人号码。
func TestProfileSetupRejectsPhoneIdentity(t *testing.T) {
	// 用户名先过 UsernamePattern（纯数字合法），再被手机号规则拦下。
	if !UsernamePattern.MatchString("13800138000") {
		t.Fatal("前提：纯数字符合用户名字符集，所以必须有独立的手机号校验")
	}
	if !model.LooksLikePhone("13800138000") {
		t.Fatal("手机号形状的用户名必须被拦")
	}
	if !model.LooksLikePhone("19900001111") {
		t.Fatal("非本人的手机号同样要拦")
	}
}

// TestNormalizeProfileUpdateRejectsPhoneNickname 改昵称接口是另一条能写入手机号的路径。
func TestNormalizeProfileUpdateRejectsPhoneNickname(t *testing.T) {
	nick := "13800138000"
	if _, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: &nick}); err != ErrNicknameIsPhone {
		t.Fatalf("手机号昵称应被拒绝，得到 %v", err)
	}
	ok := "阿花"
	updates, err := normalizeProfileUpdate(UpdateProfileInput{Nickname: &ok})
	if err != nil || updates["nickname"] != "阿花" {
		t.Fatalf("正常昵称应放行: %v %v", updates, err)
	}
}
