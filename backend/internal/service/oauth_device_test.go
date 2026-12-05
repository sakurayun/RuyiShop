package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/model"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newOAuthLimitDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	protection, err := model.NewPhoneProtection(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Use(protection); err != nil {
		t.Fatal(err)
	}
	tables := []any{
		&model.OAuthToken{}, &model.OAuthSession{}, &model.OAuthUserDeviceLimit{},
		&model.OAuthGrant{}, &model.OAuthClient{},
		&model.OAuthScope{}, &model.ProductAppLicense{},
		&model.Product{}, &model.ProductCategory{}, &model.Merchant{}, &model.User{},
	}
	if err := db.Migrator().DropTable(tables...); err != nil {
		t.Fatalf("drop: %v", err)
	}
	if err := db.AutoMigrate(tables...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	_ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uk_oauth_client_product ON oauth_clients (product_id) WHERE product_id IS NOT NULL`).Error
	return db
}

type oauthLimitFixture struct {
	db       *gorm.DB
	svc      *OAuthService
	prod     model.Product
	client   model.OAuthClient
	user     model.User
	cat      model.ProductCategory
	merchant model.Merchant
}

func seedOAuthLimit(t *testing.T, db *gorm.DB, maxDevices int) oauthLimitFixture {
	t.Helper()
	cat := model.ProductCategory{Code: ReservedApplicationCategoryCode, Name: "应用程序", IsEnabled: true}
	if err := db.Create(&cat).Error; err != nil {
		t.Fatal(err)
	}
	m := model.Merchant{Code: "oauth-lim-m", Name: "店", IsEnabled: true}
	if err := db.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	prod := model.Product{
		MerchantID: m.ID, Code: "oauth-app", Name: "授权应用",
		CategoryID: &cat.ID, ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusListed, SpecSnapshot: "{}",
		CoverURL:        "https://cdn.example/cover.png",
		OAuthMaxDevices: maxDevices, GrantToAllRegistered: false,
	}
	if err := db.Create(&prod).Error; err != nil {
		t.Fatal(err)
	}
	pid := prod.ID
	c := model.OAuthClient{
		ClientID: "psc_limit_test", SecretHash: "", Name: "桌面端",
		RedirectURIs: `["http://127.0.0.1:17890/callback"]`,
		ScopeCodes:   `["profile","mall:app-license"]`,
		IsPublic:     true, Status: model.OAuthClientEnabled, ProductID: &pid,
	}
	if err := db.Create(&c).Error; err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "oauth-lim-u", Email: "oauth-lim@example.com", PasswordHash: "x", Status: model.UserStatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	return oauthLimitFixture{
		db: db, svc: NewOAuth(db, config.OAuth{}),
		prod: prod, client: c, user: u, cat: cat, merchant: m,
	}
}

func (f oauthLimitFixture) grant(t *testing.T) model.OAuthGrant {
	t.Helper()
	g := model.OAuthGrant{
		ClientID: f.client.ClientID, UserID: f.user.ID,
		ScopeCodes: `["profile"]`, Status: model.OAuthGrantActive,
	}
	if err := f.db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	return g
}

// login 模拟一次授权码换票：开一个登录会话并签发令牌（不经 Redis 授权码）。
func (f oauthLimitFixture) login(t *testing.T, g *model.OAuthGrant, ua, ip, deviceID string) (*OAuthTokenResult, error) {
	t.Helper()
	return f.svc.openSession(&f.client, g, OAuthDeviceInfo{ID: deviceID}, ua, ip)
}

func (f oauthLimitFixture) activeDevices() int64 {
	return activeSessionCount(f.db, f.client.ClientID, f.user.ID, "")
}

func TestOAuthDeviceSlotExchangeCodeAtMax(t *testing.T) {
	db := newOAuthLimitDB(t)
	f := seedOAuthLimit(t, db, 2)
	g := f.grant(t)
	if _, err := f.login(t, &g, "ua-1", "1.1.1.1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "ua-2", "1.1.1.2", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.login(t, &g, "ua-x", "1.1.1.9", ""); !errors.Is(err, ErrOAuthDeviceLimit) {
		t.Fatalf("third login must hit device limit, got %v", err)
	}
	if err := f.svc.assertDeviceSlot(f.db, &f.client, f.user.ID, ""); !errors.Is(err, ErrOAuthDeviceLimit) {
		t.Fatalf("expected device limit, got %v", err)
	}

	ctx := context.Background()
	payload, _ := json.Marshal(oauthCodeData{
		ClientID: f.client.ClientID, UserID: f.user.ID, GrantID: g.ID,
		RedirectURI: "http://127.0.0.1:17890/callback", Scopes: []string{"profile"},
		CodeChallenge: "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM", CodeChallengeMethod: "S256",
	})
	code := oauthCodePrefix + "limit1"
	redisOK := rds.PutEphemeral(ctx, oauthCodeRedisPrefix+code, string(payload), time.Minute) == nil
	if redisOK {
		_, err := f.svc.ExchangeCode(ctx, f.client.ClientID, "", code,
			"http://127.0.0.1:17890/callback",
			"dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "ua-3", "1.1.1.3", OAuthDeviceInfo{})
		if !errors.Is(err, ErrOAuthDeviceLimit) {
			t.Fatalf("ExchangeCode at max: %v", err)
		}
	}

	var toks []model.OAuthToken
	if err := f.db.Where("grant_id = ? AND revoked = false", g.ID).Order("id ASC").Find(&toks).Error; err != nil {
		t.Fatal(err)
	}
	if len(toks) < 2 {
		t.Fatalf("tokens=%d", len(toks))
	}
	if err := f.svc.RevokeUserToken(f.user.ID, toks[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.assertDeviceSlot(f.db, &f.client, f.user.ID, ""); err != nil {
		t.Fatalf("after revoke: %v", err)
	}
	if redisOK {
		code2 := oauthCodePrefix + "limit2"
		if err := rds.PutEphemeral(ctx, oauthCodeRedisPrefix+code2, string(payload), time.Minute); err != nil {
			t.Fatal(err)
		}
		res, err := f.svc.ExchangeCode(ctx, f.client.ClientID, "", code2,
			"http://127.0.0.1:17890/callback",
			"dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "ua-4", "1.1.1.4", OAuthDeviceInfo{})
		if err != nil {
			t.Fatalf("ExchangeCode after revoke: %v", err)
		}
		if res.AccessToken == "" {
			t.Fatal("missing access token")
		}
	} else {
		if _, err := f.login(t, &g, "ua-4", "1.1.1.4", ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOAuthRefreshDoesNotIncreaseDeviceCount(t *testing.T) {
	db := newOAuthLimitDB(t)
	f := seedOAuthLimit(t, db, 2)
	g := f.grant(t)
	issued, err := f.login(t, &g, "ua", "10.0.0.1", "")
	if err != nil {
		t.Fatal(err)
	}
	before := f.activeDevices()
	if before != 1 {
		t.Fatalf("count=%d", before)
	}
	if _, err := f.svc.RefreshToken(f.client.ClientID, "", issued.RefreshToken, "ua", "10.0.0.1", OAuthDeviceInfo{}); err != nil {
		t.Fatal(err)
	}
	after := f.activeDevices()
	if after != 1 {
		t.Fatalf("refresh must not add a slot: before=%d after=%d", before, after)
	}
}

func TestOAuthUnboundClientCannotAuthorize(t *testing.T) {
	db := newOAuthLimitDB(t)
	f := seedOAuthLimit(t, db, 2)
	if err := f.db.Model(&f.client).Update("product_id", nil).Error; err != nil {
		t.Fatal(err)
	}
	var c model.OAuthClient
	if err := f.db.First(&c, f.client.ID).Error; err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.AuthorizeInfo(c.ClientID, "http://127.0.0.1:17890/callback", "profile", "st", "", f.user.ID)
	if !errors.Is(err, ErrOAuthClientUnbound) {
		t.Fatalf("unbound authorize: %v", err)
	}
	if _, err := f.svc.CreateClient(f.user.ID, OAuthClientInput{Name: "x", RedirectURIs: []string{"http://127.0.0.1/cb"}}); !errors.Is(err, ErrOAuthCreateViaProduct) {
		t.Fatalf("blank create: %v", err)
	}
}

func TestOAuthClientLogoUsesProductCover(t *testing.T) {
	db := newOAuthLimitDB(t)
	f := seedOAuthLimit(t, db, 2)
	if got := f.svc.clientLogo(&f.client); got != f.prod.CoverURL {
		t.Fatalf("logo=%q want cover %q", got, f.prod.CoverURL)
	}
	info, err := f.svc.AuthorizeInfo(f.client.ClientID, "http://127.0.0.1:17890/callback", "profile", "st", "", f.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if info.Client.LogoURL != f.prod.CoverURL {
		t.Fatalf("authorize logo=%q", info.Client.LogoURL)
	}
	g := f.grant(t)
	views := f.svc.buildGrantViews([]model.OAuthGrant{g}, false)
	if len(views) != 1 || views[0].ClientLogo != f.prod.CoverURL {
		t.Fatalf("grant views logo=%+v", views)
	}
}

func TestGrantRegisteredAppLicenseForNewUser(t *testing.T) {
	db := newOAuthLimitDB(t)
	f := seedOAuthLimit(t, db, 2)
	if err := f.db.Model(&f.prod).Update("grant_to_all_registered", true).Error; err != nil {
		t.Fatal(err)
	}
	u := model.User{Username: "auto-grant-u", Email: "auto-grant@example.com", PasswordHash: "x", Status: model.UserStatusActive}
	if err := db.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := GrantRegisteredAppLicenses(db, u.ID); err != nil {
		t.Fatal(err)
	}
	var lic model.ProductAppLicense
	if err := db.Where("user_id = ? AND product_id = ? AND order_id = 0 AND revoked_at IS NULL", u.ID, f.prod.ID).
		First(&lic).Error; err != nil {
		t.Fatalf("auto license: %v", err)
	}
	app := NewMallApp(db, nil, nil)
	view, err := app.OAuthAppLicense(context.Background(), u.ID, f.prod.Code, "")
	if err != nil {
		t.Fatal(err)
	}
	if !view.Purchased || !view.Permanent || !view.Active {
		t.Fatalf("license view %+v", view)
	}
}

func TestSetStatusGrantToAllSkipsInstaller(t *testing.T) {
	db := newAppDB(t)
	prod, _ := seedAppProduct(t, db)
	migrateReadinessTables(t, db)
	setTestCover(t, db, prod.ID)
	svc := NewMallProduct(db)
	if err := svc.SetStatus(prod.ID, model.ProductStatusListed); !errors.Is(err, ErrAppNoInstaller) {
		t.Fatalf("without flag: %v", err)
	}
	if err := db.Model(&prod).Update("grant_to_all_registered", true).Error; err != nil {
		t.Fatal(err)
	}
	if err := svc.SetStatus(prod.ID, model.ProductStatusListed); err != nil {
		t.Fatalf("grant_to_all should skip installer: %v", err)
	}
	var stored model.Product
	if err := db.First(&stored, prod.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != model.ProductStatusListed {
		t.Fatalf("status=%s", stored.Status)
	}
}
