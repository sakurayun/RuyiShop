package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/database"
	"github.com/pointshop/backend/internal/handler"
	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/service"
	"github.com/pointshop/backend/internal/service/watermark/binarytag"
)

// 店铺范围（NV-19 水印解析、NV-20 订单表单）：走完整路由与中间件，
// 在 POSTGRES_TEST_DSN 实例上建一个临时库（完整建表 + seed），测试结束删库。

func newRouterTestDB(t *testing.T, prefix string) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset; skipping integration test")
	}
	kv := map[string]string{}
	for _, part := range strings.Fields(dsn) {
		if k, v, ok := strings.Cut(part, "="); ok {
			kv[k] = v
		}
	}
	port, _ := strconv.Atoi(kv["port"])
	applog.Init("test")
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Database: config.Database{Host: kv["host"], Port: port, User: kv["user"], Password: kv["password"],
		DBName: name, SSLMode: kv["sslmode"], Timezone: "Asia/Shanghai"}}
	db, err := database.Init(cfg)
	if err != nil {
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			sqlDB.Close()
		}
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		if sqlDB, err := admin.DB(); err == nil {
			sqlDB.Close()
		}
	})
	return db
}

type scopeRouterFixture struct {
	t        *testing.T
	db       *gorm.DB
	r        *gin.Engine
	jm       *jwt.Manager
	settings *service.SettingService
	pats     *service.ApiTokenService
	shop1    model.Merchant
	shop2    model.Merchant
	users    map[string]model.User
	seq      int
}

func newScopeRouterFixture(t *testing.T) *scopeRouterFixture {
	db := newRouterTestDB(t, "router_scope")
	fx := &scopeRouterFixture{t: t, db: db, users: map[string]model.User{}}
	fx.jm = jwt.New(config.JWT{Secret: "local-router-scope-test-only-secret", AccessTTLMin: 30, RefreshTTLHour: 1})
	fx.shop1 = model.Merchant{Code: "scope-one", Name: "一号店", IsEnabled: true}
	fx.shop2 = model.Merchant{Code: "scope-two", Name: "二号店", IsEnabled: true}
	fx.create(&fx.shop1)
	fx.create(&fx.shop2)
	members := map[string]struct {
		shop *model.Merchant
		role string
	}{
		"owner1": {&fx.shop1, model.MerchantRoleOwner},
		"staff1": {&fx.shop1, model.MerchantRoleStaff},
		"staff2": {&fx.shop2, model.MerchantRoleStaff},
		"super":  {nil, ""},
		"victim": {nil, ""},
	}
	for who, m := range members {
		u := model.User{Username: "rs-" + who, Nickname: "昵称" + who, Email: who + "@example.test", Status: model.UserStatusActive}
		fx.create(&u)
		if m.shop != nil {
			fx.create(&model.MerchantMember{MerchantID: m.shop.ID, UserID: u.ID, Role: m.role})
		}
		if err := service.SyncMerchantRBAC(db, u.ID); err != nil {
			t.Fatal(err)
		}
		if who == "super" {
			var role model.Role
			if err := db.Where("code = ?", model.RoleSuperAdmin).First(&role).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", u.ID, role.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
		fx.users[who] = u
	}

	fx.settings = service.NewSettingService(db)
	fx.pats = service.NewApiToken(db)
	pricing := service.NewMallPricing(db)
	orders := service.NewMallOrder(db, pricing, service.NewCurrency(db))
	forms := service.NewFormSchema(db)
	vg := handler.NewVirtualGift(nil, orders, db)
	vg.AttachSettings(fx.settings)
	d := Deps{
		DB: db, JWT: fx.jm,
		OAuthSvc:     service.NewOAuth(db, config.OAuth{}),
		ApiTokenSvc:  fx.pats,
		MallMerchant: handler.NewMallMerchant(service.NewMallMerchant(db), nil),
		MallForm:     handler.NewMallForm(forms, service.NewOrderForm(db, forms), orders),
		VirtualGift:  vg,
		MallQA:       handler.NewMallQA(service.NewMallQA(db), service.NewMallProduct(db)),
	}
	gin.SetMode(gin.TestMode)
	fx.r = gin.New()
	Setup(fx.r, d, config.CORS{}, nil, false)
	return fx
}

func (fx *scopeRouterFixture) create(v any) {
	fx.t.Helper()
	if err := fx.db.Create(v).Error; err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *scopeRouterFixture) jwtFor(who string) string {
	fx.t.Helper()
	u := fx.users[who]
	pair, err := fx.jm.Issue(u.ID, u.Username, 0)
	if err != nil {
		fx.t.Fatal(err)
	}
	return pair.AccessToken
}

func (fx *scopeRouterFixture) do(token, method, path string, body []byte, header map[string]string) *httptest.ResponseRecorder {
	fx.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	fx.r.ServeHTTP(w, req)
	return w
}

func (fx *scopeRouterFixture) order(shop model.Merchant, buyer uint) model.Order {
	fx.t.Helper()
	fx.seq++
	now := time.Now()
	prod := model.Product{MerchantID: shop.ID, Code: fmt.Sprintf("rs-prod-%d", fx.seq), Name: "商品",
		ProductType: model.ProductTypeVirtual, Status: model.ProductStatusListed, SpecSnapshot: "{}"}
	fx.create(&prod)
	o := model.Order{Code: fmt.Sprintf("RS%d-%d", fx.seq, now.UnixNano()%1e9), MerchantID: shop.ID, ProductID: prod.ID, BuyerUserID: buyer,
		CurrencyID: 1, CurrencyCode: "CNY", Subtotal: "1", TotalAmount: "1", Status: model.OrderStatusCompleted,
		PlacedAt: now, PaidAt: &now}
	fx.create(&o)
	return o
}

// decode 以 who 身份上传一段 trailer 到水印解析接口，返回原始响应体。
func (fx *scopeRouterFixture) decode(who string, trailer []byte) string {
	fx.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("tail", "tail.bin")
	if err != nil {
		fx.t.Fatal(err)
	}
	_, _ = part.Write(trailer)
	_ = mw.Close()
	w := fx.do(fx.jwtFor(who), http.MethodPost, "/api/v1/admin/virtual-gift/decode", body.Bytes(),
		map[string]string{"Content-Type": mw.FormDataContentType()})
	if w.Code != http.StatusOK {
		fx.t.Fatalf("decode as %s: %d %s", who, w.Code, w.Body.String())
	}
	return w.Body.String()
}

type decodedResp struct {
	Data struct {
		Found bool `json:"found"`
		User  *struct {
			ID       uint   `json:"id"`
			Nickname string `json:"nickname"`
		} `json:"user"`
		Order *struct {
			Code string `json:"code"`
		} `json:"order"`
		Job *struct {
			ID uint `json:"id"`
		} `json:"job"`
	} `json:"data"`
}

func parseDecoded(t *testing.T, raw string) decodedResp {
	t.Helper()
	var r decodedResp
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatalf("decode body %s: %v", raw, err)
	}
	return r
}

// NV-19：未签名 / 签名不符的载荷不查库；验签通过的载荷只返回调用者店铺内的订单 / 任务 / 买家，且不带邮箱。
func TestDecodeWatermarkTrustsOnlySignedInScopePayloads(t *testing.T) {
	fx := newScopeRouterFixture(t)
	victim := fx.users["victim"]
	o2 := fx.order(fx.shop2, victim.ID)
	o1 := fx.order(fx.shop1, victim.ID)
	job := model.VirtualGiftJob{OrderID: o2.ID, OrderCode: o2.Code, UserID: victim.ID, State: "done", TotalFiles: 1}
	fx.create(&job)
	secret, err := fx.settings.GetVirtualGiftSecret(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	payload := binarytag.Payload{UID: victim.ID, OrderID: o2.ID, JobID: job.ID}

	assertNothing := func(label, raw string) {
		t.Helper()
		if strings.Contains(raw, "example.test") {
			t.Fatalf("%s: response leaks email: %s", label, raw)
		}
		r := parseDecoded(t, raw)
		if r.Data.User != nil || r.Data.Order != nil || r.Data.Job != nil {
			t.Fatalf("%s: lookup must not happen: %s", label, raw)
		}
	}
	v1, _ := binarytag.BuildTrailer(payload)
	assertNothing("v1 unsigned", fx.decode("staff1", v1))
	assertNothing("v1 unsigned as super", fx.decode("super", v1))
	forged, _ := binarytag.BuildSignedTrailer(payload, []byte("another-secret-that-is-not-the-servers"))
	assertNothing("v2 wrong signature", fx.decode("staff1", forged))
	signed, _ := binarytag.BuildSignedTrailer(payload, secret)
	assertNothing("signed but other shop", fx.decode("staff1", signed))

	// 超管：验签通过即可查到，但买家只有 ID 与昵称。
	raw := fx.decode("super", signed)
	if strings.Contains(raw, "example.test") || strings.Contains(raw, "rs-victim") {
		t.Fatalf("super response leaks email/username: %s", raw)
	}
	r := parseDecoded(t, raw)
	if r.Data.Order == nil || r.Data.Order.Code != o2.Code || r.Data.Job == nil || r.Data.User == nil || r.Data.User.ID != victim.ID {
		t.Fatalf("super lookup = %s", raw)
	}
	// 本店订单：店员能查到订单与买家。
	own, _ := binarytag.BuildSignedTrailer(binarytag.Payload{UID: victim.ID, OrderID: o1.ID}, secret)
	r = parseDecoded(t, fx.decode("staff1", own))
	if r.Data.Order == nil || r.Data.Order.Code != o1.Code || r.Data.User == nil || r.Data.User.Nickname != victim.Nickname {
		t.Fatalf("own-shop lookup = %+v", r.Data)
	}
	// 载荷里的 UID 不是这笔订单的买家：不给出这个用户。
	other, _ := binarytag.BuildSignedTrailer(binarytag.Payload{UID: fx.users["staff2"].ID, OrderID: o1.ID}, secret)
	if r = parseDecoded(t, fx.decode("staff1", other)); r.Data.User != nil {
		t.Fatalf("unrelated uid must not be resolved: %+v", r.Data.User)
	}
}

// NV-20：订单表单条目只给订单所在店铺的成员（与超管）。
func TestAdminOrderFormsScopedToMerchant(t *testing.T) {
	fx := newScopeRouterFixture(t)
	o := fx.order(fx.shop2, fx.users["victim"].ID)
	fx.create(&model.OrderFormEntry{OrderID: o.ID, OrderItemID: 1, SchemaID: 1, SubjectType: "sku", SubjectID: 1,
		Title: "联系方式", Status: model.FormResponseStatusSubmitted, SchemaSnapshot: "{}", Response: `{"note":"dummy-secret"}`})
	path := "/api/v1/admin/mall/orders/" + o.Code + "/forms"

	w := fx.do(fx.jwtFor("staff1"), http.MethodGet, path, nil, nil)
	if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "dummy-secret") {
		t.Fatalf("other shop staff: %d %s", w.Code, w.Body.String())
	}
	for _, who := range []string{"staff2", "super"} {
		w := fx.do(fx.jwtFor(who), http.MethodGet, path, nil, nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "dummy-secret") {
			t.Fatalf("%s: %d %s", who, w.Code, w.Body.String())
		}
	}
}

// NV-28：公开评价列表（匿名访问，店铺维度路由同一处理）对匿名评价不返回评价人 ID；所有评价都不返回订单 ID。
func TestPublicReviewsHideAnonymousReviewer(t *testing.T) {
	fx := newScopeRouterFixture(t)
	victim := fx.users["victim"]
	o := fx.order(fx.shop1, victim.ID)
	var prod model.Product
	if err := fx.db.First(&prod, o.ProductID).Error; err != nil {
		t.Fatal(err)
	}
	oid := o.ID
	anon := model.ProductReview{ProductID: prod.ID, OrderID: &oid, ReviewerUserID: victim.ID, Rating: 5, Content: "匿名的评价内容",
		Media: "[]", IsAnonymous: true, ReviewStatus: model.ReviewStatusPublished}
	named := model.ProductReview{ProductID: prod.ID, OrderID: &oid, ReviewerUserID: fx.users["staff2"].ID, Rating: 4, Content: "署名的评价内容",
		Media: "[]", ReviewStatus: model.ReviewStatusPublished}
	fx.create(&anon)
	fx.create(&named)
	for _, path := range []string{"/api/v1/mall/products/" + prod.Code + "/reviews",
		"/api/v1/mall/merchants/" + fx.shop1.Code + "/products/" + prod.Code + "/reviews"} {
		w := fx.do("", http.MethodGet, path, nil, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		var resp struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Data.Items) != 2 {
			t.Fatalf("%s items = %v", path, resp.Data.Items)
		}
		for _, it := range resp.Data.Items {
			if _, ok := it["order_id"]; ok {
				t.Fatalf("%s: order_id exposed: %v", path, it)
			}
			if _, ok := it["reply_by_user_id"]; ok {
				t.Fatalf("%s: reply_by_user_id exposed: %v", path, it)
			}
			_, hasReviewer := it["reviewer_user_id"]
			if it["is_anonymous"] == true && hasReviewer {
				t.Fatalf("%s: anonymous review exposes reviewer: %v", path, it)
			}
			if it["is_anonymous"] == false && !hasReviewer {
				t.Fatalf("%s: named review should keep reviewer id: %v", path, it)
			}
		}
	}
}
