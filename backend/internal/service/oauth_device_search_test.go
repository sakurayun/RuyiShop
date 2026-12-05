package service

import (
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// NV-27：应用设备用户搜索只在本应用的用户里找；手机号只整段匹配；LIKE 通配符按字面匹配。
// 与应用无关的平台账号（没有授权、会话或单独上限）无论怎么搜都不出现，也不计入 total。
func TestAppDeviceUserSearchScopedToAppUsers(t *testing.T) {
	useTempDatabase(t, "device_search")
	f, g := newOAuthDeviceFixture(t, 3)
	if _, err := f.login(t, &g, "ua-1", "1.1.1.1", "pc-1"); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&f.user).Update("phone", "13900005678").Error; err != nil {
		t.Fatal(err)
	}
	strangerPhone := "13800001234"
	stranger := model.User{Username: "stranger-u", Nickname: "路人", Email: "stranger@example.test", PasswordHash: "x",
		Phone: &strangerPhone, Status: model.UserStatusActive}
	if err := f.db.Create(&stranger).Error; err != nil {
		t.Fatal(err)
	}
	search := func(kw string) *OAuthDeviceUserPage {
		t.Helper()
		page, err := f.svc.ListAppDeviceUsers(f.prod.ID, kw, 1, 100)
		if err != nil {
			t.Fatalf("search %q: %v", kw, err)
		}
		return page
	}
	for _, kw := range []string{"0000123", "13800001234", "stranger", "路人", "%", "_", "%u%", `\`} {
		page := search(kw)
		for _, it := range page.Items {
			if it.UserID == stranger.ID {
				t.Fatalf("unrelated user returned for %q", kw)
			}
		}
		if page.Total != 0 {
			t.Fatalf("%q total=%d must not count unrelated accounts or match wildcards", kw, page.Total)
		}
	}
	// 本应用用户：手机号整段可以找到，片段找不到；用户名子串照常。
	if p := search("13900005678"); p.Total != 1 || p.Items[0].UserID != f.user.ID {
		t.Fatalf("full phone of app user: %+v", p)
	}
	if p := search("0000567"); p.Total != 0 {
		t.Fatalf("phone fragment must not match, total=%d", p.Total)
	}
	if p := search("lim-u"); p.Total != 1 {
		t.Fatalf("username substring: total=%d", p.Total)
	}
}
