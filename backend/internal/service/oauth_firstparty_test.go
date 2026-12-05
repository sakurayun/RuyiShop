package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/pointshop/backend/internal/model"
)

// NV-10：回调地址只允许 https，或本机回环的 http；javascript: / data: / 自定义协议、userinfo、片段一律拒绝。
func TestValidateRedirectURI(t *testing.T) {
	ok := []string{
		"https://app.example.com/oauth/callback",
		"https://app.example.com:8443/cb?x=1",
		"http://127.0.0.1:17890/callback",
		"http://localhost/cb",
		"http://[::1]:8080/cb",
		"HTTPS://APP.EXAMPLE.COM/cb",
	}
	for _, u := range ok {
		if err := ValidateRedirectURI(u, false); err != nil {
			t.Errorf("%q rejected: %v", u, err)
		}
	}
	bad := []string{
		"", " https://a.example/cb", "javascript:alert(1)", "JavaScript:alert(1)//https://a.example",
		"data:text/html,<script>alert(1)</script>", "vbscript:msgbox(1)", "myapp://callback",
		"com.example.app:/oauth", "http://app.example.com/cb", "https://user:pw@app.example.com/cb",
		"https://app.example.com/cb#frag", "https:///cb", "https:app.example.com", "//app.example.com/cb",
		"/relative/cb", "ftp://app.example.com/cb", "http://127.0.0.1.evil.example/cb",
	}
	for _, u := range bad {
		if err := ValidateRedirectURI(u, false); !errors.Is(err, ErrOAuthRedirectURIInvalid) {
			t.Errorf("%q accepted or wrong error: %v", u, err)
		}
	}
	if err := ValidateRedirectURI("https://app.example.com/cb", true); !errors.Is(err, ErrOAuthRedirectURILoopback) {
		t.Errorf("first-party non-loopback: %v", err)
	}
	if err := ValidateRedirectURI("http://127.0.0.1:17915/oauth/callback", true); err != nil {
		t.Errorf("first-party loopback: %v", err)
	}
	if !IsFirstPartyClient(&model.OAuthClient{ClientID: VtubeDeckOAuthClientID}) ||
		!IsFirstPartyClient(&model.OAuthClient{ClientID: "psc_x", NativeLogin: true}) ||
		IsFirstPartyClient(&model.OAuthClient{ClientID: "psc_x"}) || IsFirstPartyClient(nil) {
		t.Fatal("IsFirstPartyClient")
	}
}

func seedScopes(t *testing.T, f oauthLimitFixture, codes ...string) {
	t.Helper()
	for _, c := range codes {
		if err := f.db.Where(model.OAuthScope{Code: c}).FirstOrCreate(&model.OAuthScope{Code: c, Name: c, GroupName: "个人数据"}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// NV-06 / NV-09 / NV-10：店铺商品客户端的回调过白名单，只能预设个人数据 scope，profile:write 被剔除；
// 授权页也不会把 profile:write 交给它；库里修复前存下的不合规回调在授权时被拒。
func TestShopProductClientConfigRules(t *testing.T) {
	f, _ := newOAuthDeviceFixture(t, 5)
	seedScopes(t, f, OAuthScopeAppLicense, OAuthScopeProfileWrite)
	shop := OAuthActor{UserID: f.user.ID}

	for _, u := range []string{"javascript:alert(document.cookie)", "myapp://cb", "http://shop.example/cb"} {
		if _, err := f.svc.UpdateProductOAuth(shop, f.prod.ID, ProductOAuthInput{RedirectURIs: []string{u}}); !errors.Is(err, ErrOAuthRedirectURIInvalid) {
			t.Fatalf("redirect %q: %v", u, err)
		}
	}
	// 回调被拒时商品字段也不应写进去。
	max := 9
	if _, err := f.svc.UpdateProductOAuth(shop, f.prod.ID, ProductOAuthInput{OAuthMaxDevices: &max, RedirectURIs: []string{"myapp://cb"}}); err == nil {
		t.Fatal("bad redirect accepted")
	}
	var p model.Product
	if err := f.db.First(&p, f.prod.ID).Error; err != nil || p.OAuthMaxDevices == 9 {
		t.Fatalf("product updated despite rejected client config: %v %d", err, p.OAuthMaxDevices)
	}

	v, err := f.svc.UpdateProductOAuth(shop, f.prod.ID, ProductOAuthInput{
		RedirectURIs: []string{"https://shop.example/cb", "http://127.0.0.1:17890/callback"},
		ScopeCodes:   []string{"profile", OAuthScopeProfileWrite, OAuthScopeAppLicense},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(v.ScopeCodes, []string{"profile", OAuthScopeAppLicense}) {
		t.Fatalf("scopes = %v, profile:write must be stripped", v.ScopeCodes)
	}
	// 后台权限节点（RBAC）不能预设在店铺客户端上。
	if _, err := f.svc.UpdateProductOAuth(shop, f.prod.ID, ProductOAuthInput{ScopeCodes: []string{"profile", "user:write"}}); !errors.Is(err, ErrOAuthShopScopeNotPersonal) {
		t.Fatalf("rbac preset: %v", err)
	}

	// 修复前存下的 profile:write：授权页不再列出。
	if err := f.db.Model(&model.OAuthClient{}).Where("id = ?", f.client.ID).
		Update("scope_codes", `["profile","profile:write"]`).Error; err != nil {
		t.Fatal(err)
	}
	info, err := f.svc.AuthorizeInfo(f.client.ClientID, "http://127.0.0.1:17890/callback", "", "", "", f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range info.Scopes {
		if sc.Code == OAuthScopeProfileWrite {
			t.Fatal("profile:write offered to a shop client")
		}
	}
	// 同一客户端是第一方时照常列出。
	if err := f.db.Model(&model.OAuthClient{}).Where("id = ?", f.client.ID).Update("native_login", true).Error; err != nil {
		t.Fatal(err)
	}
	info, err = f.svc.AuthorizeInfo(f.client.ClientID, "http://127.0.0.1:17890/callback", "", "", "", f.user.ID)
	if err != nil || !slices.ContainsFunc(info.Scopes, func(s OAuthScopeView) bool { return s.Code == OAuthScopeProfileWrite }) {
		t.Fatalf("first-party profile:write: %v %+v", err, info)
	}
	if err := f.db.Model(&model.OAuthClient{}).Where("id = ?", f.client.ID).Update("native_login", false).Error; err != nil {
		t.Fatal(err)
	}

	// 修复前存下的 javascript: 回调：授权页直接拒绝，启动自检能找出来。
	if err := f.db.Model(&model.OAuthClient{}).Where("id = ?", f.client.ID).
		Update("redirect_uris", `["javascript:alert(1)"]`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AuthorizeInfo(f.client.ClientID, "javascript:alert(1)", "", "", "", f.user.ID); !errors.Is(err, ErrOAuthBadRedirectURI) {
		t.Fatalf("stored javascript: callback: %v", err)
	}
	issues, err := AuditOAuthClientConfig(f.db)
	if err != nil {
		t.Fatal(err)
	}
	var fields []string
	for _, it := range issues {
		if it.ClientID == f.client.ClientID {
			fields = append(fields, it.Field+"="+it.Value)
		}
	}
	if !slices.Equal(fields, []string{"redirect_uri=javascript:alert(1)", "scope=profile:write"}) {
		t.Fatalf("audit = %v", fields)
	}
}

// NV-07：挂在商品上的官方客户端，回调与 scope 只有超管本人（网页登录）能改，且回调只能是本机回环；
// 店铺仍可改设备上限；挂着官方客户端的商品，删除和改分类只有超管能做。
func TestFirstPartyProductClientSuperOnly(t *testing.T) {
	f, _ := newOAuthDeviceFixture(t, 5)
	if err := f.db.Model(&model.OAuthClient{}).Where("id = ?", f.client.ID).Update("client_id", VtubeDeckOAuthClientID).Error; err != nil {
		t.Fatal(err)
	}
	super := model.User{Username: "nv07-super", Email: "nv07-super@example.com", PasswordHash: "x", Status: model.UserStatusActive}
	if err := f.db.Create(&super).Error; err != nil {
		t.Fatal(err)
	}
	role := model.Role{Code: model.RoleSuperAdmin, Name: "超级管理员"}
	if err := f.db.Where(model.Role{Code: model.RoleSuperAdmin}).FirstOrCreate(&role).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", super.ID, role.ID).Error; err != nil {
		t.Fatal(err)
	}
	// 夹具每次重建 users 表：留下的 user_roles 行会让下一个测试的迁移撞外键。
	t.Cleanup(func() { f.db.Exec("DELETE FROM user_roles WHERE user_id = ?", super.ID) })
	shop := OAuthActor{UserID: f.user.ID}
	admin := OAuthActor{UserID: super.ID}
	loop := []string{"http://127.0.0.1:17890/callback", "http://localhost:17891/callback"}

	if _, err := f.svc.UpdateProductOAuth(shop, f.prod.ID, ProductOAuthInput{RedirectURIs: loop}); !errors.Is(err, ErrOAuthFirstPartySuperOnly) {
		t.Fatalf("shop changed first-party callbacks: %v", err)
	}
	if _, err := f.svc.UpdateProductOAuth(shop, f.prod.ID, ProductOAuthInput{ScopeCodes: []string{"profile"}}); !errors.Is(err, ErrOAuthFirstPartySuperOnly) {
		t.Fatalf("shop changed first-party scopes: %v", err)
	}
	// 商品页面板每次都会带上回调：没变化时设备上限照常可改。
	max := 3
	if _, err := f.svc.UpdateProductOAuth(shop, f.prod.ID, ProductOAuthInput{OAuthMaxDevices: &max,
		RedirectURIs: []string{"http://127.0.0.1:17890/callback"}}); err != nil {
		t.Fatalf("shop device limit: %v", err)
	}
	if _, err := f.svc.UpdateProductOAuth(admin, f.prod.ID, ProductOAuthInput{RedirectURIs: []string{"https://evil.example/cb"}}); !errors.Is(err, ErrOAuthRedirectURILoopback) {
		t.Fatalf("super set non-loopback callback: %v", err)
	}
	if _, err := f.svc.UpdateProductOAuth(OAuthActor{UserID: super.ID, Delegated: true}, f.prod.ID, ProductOAuthInput{RedirectURIs: loop}); !errors.Is(err, ErrOAuthFirstPartySuperOnly) {
		t.Fatalf("delegated super token changed first-party callbacks: %v", err)
	}
	v, err := f.svc.UpdateProductOAuth(admin, f.prod.ID, ProductOAuthInput{RedirectURIs: loop,
		ScopeCodes: []string{"profile", "mall:app-publish", OAuthScopeProfileWrite}})
	if err != nil {
		t.Fatalf("super: %v", err)
	}
	if !slices.Equal(v.RedirectURIs, loop) || !slices.Equal(v.ScopeCodes, []string{"profile", "mall:app-publish", OAuthScopeProfileWrite}) {
		t.Fatalf("super update = %+v", v)
	}

	// oauth:manage 的应用管理入口同样只认超管。
	in := OAuthClientInput{Name: "Owl", RedirectURIs: loop, ScopeCodes: []string{"profile"}}
	if _, err := f.svc.UpdateClient(shop, f.client.ID, in); !errors.Is(err, ErrOAuthFirstPartySuperOnly) {
		t.Fatalf("UpdateClient by non-super: %v", err)
	}
	if err := f.svc.DeleteClient(shop, f.client.ID); !errors.Is(err, ErrOAuthFirstPartySuperOnly) {
		t.Fatalf("DeleteClient by non-super: %v", err)
	}
	in.RedirectURIs = []string{"https://evil.example/cb"}
	if _, err := f.svc.UpdateClient(admin, f.client.ID, in); !errors.Is(err, ErrOAuthRedirectURILoopback) {
		t.Fatalf("UpdateClient non-loopback: %v", err)
	}

	// 商品删除 / 改分类（含清空）。
	prods := NewMallProduct(f.db)
	if err := prods.DeleteScoped(context.Background(), f.user.ID, f.prod.ID); !errors.Is(err, ErrOAuthFirstPartySuperOnly) {
		t.Fatalf("shop deleted first-party product: %v", err)
	}
	zero := uint(0)
	if _, err := prods.UpdateScoped(context.Background(), f.user.ID, f.prod.ID, ProductInput{Name: "x", CategoryID: &zero}); !errors.Is(err, ErrOAuthFirstPartySuperOnly) {
		t.Fatalf("shop moved first-party product out of application: %v", err)
	}
	if err := AssertFirstPartyProductChange(context.Background(), f.db, super.ID, f.prod.ID); err != nil {
		t.Fatalf("super: %v", err)
	}
	var c model.OAuthClient
	if err := f.db.First(&c, f.client.ID).Error; err != nil || c.Status != model.OAuthClientEnabled {
		t.Fatalf("client after rejected changes: %v %+v", err, c)
	}
}
