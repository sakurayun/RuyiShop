package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/database"
	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
)

// 店铺交付文件归属（S6 / S7 与 NV-21、NV-23、NV-24、NV-25、NV-26）：两家店 A、B，文件在 B 店名下；
// A 店管理员不能引用、不能经 role 场景读、被移出 B 店后不能删；同店流程照常。
// 完整建表 + seed 在 POSTGRES_TEST_DSN 实例上的临时库里跑，测试结束删库。

var scopeTinyPNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func scopePDF(tag string) []byte { return []byte("%PDF-1.4\n% " + tag + "\n") }

func newFileScopeDB(t *testing.T) *gorm.DB {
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
	name := fmt.Sprintf("file_scope_%d", time.Now().UnixNano())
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

type fileScopeFixture struct {
	t      *testing.T
	db     *gorm.DB
	files  *service.FileService
	r      *gin.Engine
	shopA  model.Merchant
	shopB  model.Merchant
	users  map[string]model.User
	tokens map[string]string
	prodA  model.Product
	prodB  model.Product
	seq    int
}

func newFileScopeFixture(t *testing.T) *fileScopeFixture {
	db := newFileScopeDB(t)
	fx := &fileScopeFixture{t: t, db: db, users: map[string]model.User{}, tokens: map[string]string{}}
	fx.shopA = model.Merchant{Code: "scope-a", Name: "A 店", IsEnabled: true}
	fx.shopB = model.Merchant{Code: "scope-b", Name: "B 店", IsEnabled: true}
	fx.mustCreate(&fx.shopA)
	fx.mustCreate(&fx.shopB)

	jm := jwt.New(config.JWT{Secret: "local-file-scope-test-only-secret", AccessTTLMin: 30, RefreshTTLHour: 1})
	type member struct{ shop, role string }
	people := map[string][]member{
		"adminA":   {{"A", model.MerchantRoleAdmin}},
		"staffA":   {{"A", model.MerchantRoleStaff}},
		"ownerB":   {{"B", model.MerchantRoleOwner}},
		"adminB":   {{"B", model.MerchantRoleAdmin}},
		"staffB":   {{"B", model.MerchantRoleStaff}},
		"exB":      {{"B", model.MerchantRoleAdmin}}, // 稍后被移出 B 店
		"demotedB": {{"B", model.MerchantRoleAdmin}}, // 稍后被降为店员
		"multi":    {{"A", model.MerchantRoleAdmin}, {"B", model.MerchantRoleAdmin}},
		"super":    nil,
		"operator": nil,
		"platform": nil,
		"buyer":    nil,
	}
	for who, ms := range people {
		u := model.User{Username: "scope-" + strings.ToLower(who), Nickname: who, Email: "scope-" + strings.ToLower(who) + "@test.local",
			Status: model.UserStatusActive}
		fx.mustCreate(&u)
		for _, m := range ms {
			shop := fx.shopA.ID
			if m.shop == "B" {
				shop = fx.shopB.ID
			}
			fx.mustCreate(&model.MerchantMember{MerchantID: shop, UserID: u.ID, Role: m.role})
		}
		if err := service.SyncMerchantRBAC(db, u.ID); err != nil {
			t.Fatal(err)
		}
		switch who {
		case "super":
			fx.grantRole(u.ID, model.RoleSuperAdmin)
		case "operator":
			fx.grantRole(u.ID, "mall_operator")
		case "platform":
			fx.grantRole(u.ID, model.RoleAdmin)
		}
		fx.users[who] = u
		pair, err := jm.Issue(u.ID, u.Username, 0)
		if err != nil {
			t.Fatal(err)
		}
		fx.tokens[who] = pair.AccessToken
	}
	fx.prodA = model.Product{MerchantID: fx.shopA.ID, Code: "scope-prod-a", Name: "A 商品", ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusListed, SpecSnapshot: "{}"}
	fx.prodB = model.Product{MerchantID: fx.shopB.ID, Code: "scope-prod-b", Name: "B 商品", ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusListed, SpecSnapshot: "{}"}
	fx.mustCreate(&fx.prodA)
	fx.mustCreate(&fx.prodB)

	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fx.files = service.NewFile(db, store, service.NewFileScene(db))
	fh := NewFile(fx.files, jm, nil)
	content := NewMallProductContent(service.NewMallContent(db), service.NewMallAttachmentDownload(db), fx.files)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	secured := r.Group("/api/v1", middleware.AuthRequired(jm, db))
	secured.POST("/files", fh.Upload)
	secured.DELETE("/files/:ref", fh.Delete)
	secured.POST("/file-uploads", fh.InitDirectUpload)
	secured.GET("/mall/attachments/:id/download", content.Download)
	r.GET("/api/v1/files/:ref", fh.Download)
	r.POST("/api/v1/files/urls", fh.SignURLs)
	fx.r = r
	return fx
}

func (fx *fileScopeFixture) mustCreate(v any) {
	fx.t.Helper()
	if err := fx.db.Create(v).Error; err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *fileScopeFixture) grantRole(userID uint, code string) {
	fx.t.Helper()
	var role model.Role
	if err := fx.db.Where("code = ?", code).First(&role).Error; err != nil {
		fx.t.Fatal(err)
	}
	if err := fx.db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", userID, role.ID).Error; err != nil {
		fx.t.Fatal(err)
	}
}

func (fx *fileScopeFixture) uid(who string) uint { return fx.users[who].ID }

// store 以 who 为上传者直接落一份文件；merchantID=0 表示未绑定店铺（旧文件）。
func (fx *fileScopeFixture) store(who, scene, name string, data []byte, merchantID uint) *model.File {
	fx.t.Helper()
	fx.seq++
	data = append(append([]byte{}, data...), []byte(fmt.Sprintf("\n%d", fx.seq))...)
	f, err := fx.files.StoreOwnedBytes(context.Background(), scene, name, data, fx.uid(who), "test", service.ForMerchant(merchantID))
	if err != nil {
		fx.t.Fatalf("store %s/%s: %v", scene, name, err)
	}
	return f
}

func (fx *fileScopeFixture) do(who, method, path string, body []byte, header map[string]string) *httptest.ResponseRecorder {
	fx.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if who != "" {
		req.Header.Set("Authorization", "Bearer "+fx.tokens[who])
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	fx.r.ServeHTTP(w, req)
	return w
}

// upload POST /api/v1/files；merchantHeader 为空时不带 X-Merchant-Id。
func (fx *fileScopeFixture) upload(who, scene, name string, data []byte, merchantHeader string) (int, *model.File) {
	fx.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("scene", scene)
	part, err := mw.CreateFormFile("file", name)
	if err != nil {
		fx.t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = mw.Close()
	h := map[string]string{"Content-Type": mw.FormDataContentType()}
	if merchantHeader != "" {
		h["X-Merchant-Id"] = merchantHeader
	}
	w := fx.do(who, http.MethodPost, "/api/v1/files", body.Bytes(), h)
	if w.Code != http.StatusOK {
		return w.Code, nil
	}
	var resp struct {
		Data model.File `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		fx.t.Fatal(err)
	}
	var row model.File
	if err := fx.db.First(&row, resp.Data.ID).Error; err != nil {
		fx.t.Fatal(err)
	}
	return w.Code, &row
}

func merchantOf(f *model.File) uint {
	if f == nil || f.MerchantID == nil {
		return 0
	}
	return *f.MerchantID
}

func fileURL(f *model.File) string { return "/api/v1/files/" + f.PublicID }

func TestMerchantFileScope(t *testing.T) {
	fx := newFileScopeFixture(t)
	ctx := context.Background()
	a, b := fx.shopA.ID, fx.shopB.ID
	aID, bID := strconv.Itoa(int(a)), strconv.Itoa(int(b))

	// S6：上传时按 X-Merchant-Id 记录店铺，只认该店的写成员。
	t.Run("S6 upload records merchant only for write members", func(t *testing.T) {
		code, f := fx.upload("adminB", "mall-attachment", "b.pdf", scopePDF("b"), bID)
		if code != http.StatusOK || merchantOf(f) != b {
			t.Fatalf("B admin upload under B: status %d merchant %d", code, merchantOf(f))
		}
		var before int64
		fx.db.Model(&model.File{}).Count(&before)
		if code, _ := fx.upload("adminA", "mall-attachment", "x.pdf", scopePDF("x"), bID); code != http.StatusForbidden {
			t.Fatalf("A admin upload under B: status %d, want 403", code)
		}
		if code, _ := fx.upload("staffB", "mall-attachment", "x.pdf", scopePDF("x2"), bID); code != http.StatusForbidden {
			t.Fatalf("B staff upload: status %d, want 403", code)
		}
		var after int64
		fx.db.Model(&model.File{}).Count(&after)
		if after != before {
			t.Fatal("refused upload still created a file row")
		}
		if code, f := fx.upload("adminA", "mall-attachment", "a.pdf", scopePDF("a"), ""); code != http.StatusOK || merchantOf(f) != a {
			t.Fatalf("single-shop admin without header: status %d merchant %d, want shop A", code, merchantOf(f))
		}
		if code, _ := fx.upload("multi", "mall-attachment", "m.pdf", scopePDF("m"), ""); code != http.StatusBadRequest {
			t.Fatalf("multi-shop admin without header: status %d, want 400", code)
		}
		if code, f := fx.upload("multi", "mall-virtual-gift", "m.bin", scopePDF("m2"), bID); code != http.StatusOK || merchantOf(f) != b {
			t.Fatalf("multi-shop admin under B: status %d merchant %d", code, merchantOf(f))
		}
		if code, f := fx.upload("super", "mall-attachment", "s.pdf", scopePDF("s"), ""); code != http.StatusOK || f.MerchantID != nil {
			t.Fatalf("super-admin without header: status %d merchant %v, want NULL", code, f)
		}
		if code, f := fx.upload("super", "mall-attachment", "s2.pdf", scopePDF("s2"), bID); code != http.StatusOK || merchantOf(f) != b {
			t.Fatalf("super-admin under B: status %d merchant %d", code, merchantOf(f))
		}
		if code, _ := fx.upload("super", "mall-attachment", "s3.pdf", scopePDF("s3"), "987654"); code != http.StatusForbidden {
			t.Fatalf("unknown merchant header: status %d, want 403", code)
		}
		// 商品图（mall 场景）不是店铺交付场景：不绑定店铺，请求头也不参与（格式不对也照常上传）。
		if code, f := fx.upload("adminA", "mall", "p.png", scopeTinyPNG, aID); code != http.StatusOK || f.MerchantID != nil {
			t.Fatalf("mall scene upload: status %d file %+v, want unbound", code, f)
		}
		if code, f := fx.upload("adminA", "mall", "p2.png", scopeTinyPNG, "not-a-shop"); code != http.StatusOK || f.MerchantID != nil {
			t.Fatalf("mall scene upload with malformed header: status %d file %+v", code, f)
		}
		if code, _ := fx.upload("adminA", "mall-attachment", "bad.pdf", scopePDF("bad"), "not-a-shop"); code != http.StatusBadRequest {
			t.Fatalf("delivery scene upload with malformed header: status %d, want 400", code)
		}
		// 直传入口同样校验。
		w := fx.do("adminA", http.MethodPost, "/api/v1/file-uploads",
			[]byte(`{"scene":"mall-attachment","filename":"d.pdf","size":10,"mime":"application/pdf"}`),
			map[string]string{"Content-Type": "application/json", "X-Merchant-Id": bID})
		if w.Code != http.StatusForbidden {
			t.Fatalf("direct upload by A admin under B: status %d, want 403", w.Code)
		}
		w = fx.do("adminB", http.MethodPost, "/api/v1/file-uploads",
			[]byte(`{"scene":"mall-attachment","filename":"d.pdf","size":10,"mime":"application/pdf","merchant_id":1}`),
			map[string]string{"Content-Type": "application/json", "X-Merchant-Id": bID})
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"proxy"`) {
			t.Fatalf("direct upload by B admin: status %d body %s", w.Code, w.Body.String())
		}
	})

	// S6：直传（S3 单次 PUT）完成时把开始时校验过的店铺写进文件。
	t.Run("S6 direct upload completion records merchant", func(t *testing.T) {
		srv := httptest.NewServer(gofakes3.New(s3mem.New(), gofakes3.WithAutoBucket(true)).Server())
		t.Cleanup(srv.Close)
		local, err := storage.NewLocal(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		mux := storage.NewMux(local, service.NewStorageRegistry(fx.db))
		settings := service.NewStorageSettings(service.NewSettingService(fx.db), mux, config.Storage{})
		settings.SetSecretKey(bytes.Repeat([]byte{7}, 32))
		policy := service.NewStoragePolicy(fx.db, settings, mux)
		mux.SetResolver(policy.Resolver())
		if _, err := settings.Save(ctx, service.StorageSettings{
			S3: service.StorageS3Settings{Enabled: true, Region: "us-east-1", Bucket: "assets", Endpoint: srv.URL, PathStyle: true,
				AccessKeyID: "AKIDTEST", SecretAccessKey: "test-only-secret", Prefix: "ps"},
			Defaults: service.StorageDefaults{Backend: "s3", SinglePutMax: 1 << 20, PartSize: 5 << 20},
		}, 1); err != nil {
			t.Fatal(err)
		}
		policy.Invalidate()
		s3files := service.NewFile(fx.db, mux, service.NewFileScene(fx.db))
		s3files.AttachStorage(mux, policy)

		data := scopePDF("direct-upload")
		sum := sha256.Sum256(data)
		in := service.DirectUploadInput{Scene: "mall-attachment", Filename: "direct.pdf", Size: int64(len(data)),
			Mime: "application/pdf", SHA256: hex.EncodeToString(sum[:]), RequestedMerchantID: b}
		if _, err := s3files.InitDirectUpload(ctx, fx.uid("adminA"), in); !errors.Is(err, service.ErrUploadMerchantForbidden) {
			t.Fatalf("A admin direct upload under B: err=%v", err)
		}
		v, err := s3files.InitDirectUpload(ctx, fx.uid("adminB"), in)
		if err != nil || v.Mode != "single" {
			t.Fatalf("init = %+v %v", v, err)
		}
		req, _ := http.NewRequest(http.MethodPut, v.URL, bytes.NewReader(data))
		for k, val := range v.Headers {
			req.Header.Set(k, val)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("presigned PUT: %d", resp.StatusCode)
		}
		done, err := s3files.CompleteDirectUpload(ctx, fx.uid("adminB"), v.UploadID)
		if err != nil || done.File == nil {
			t.Fatalf("complete = %+v %v", done, err)
		}
		var row model.File
		if err := fx.db.First(&row, done.File.ID).Error; err != nil || merchantOf(&row) != b {
			t.Fatalf("direct upload file merchant %d, want B (%v)", merchantOf(&row), err)
		}

		// 开始直传之后被降为店员：完成时不再往 B 店落文件。
		late := model.User{Username: "scope-lateb", Nickname: "lateB", Email: "scope-lateb@test.local", Status: model.UserStatusActive}
		fx.mustCreate(&late)
		fx.mustCreate(&model.MerchantMember{MerchantID: b, UserID: late.ID, Role: model.MerchantRoleAdmin})
		if err := service.SyncMerchantRBAC(fx.db, late.ID); err != nil {
			t.Fatal(err)
		}
		data = scopePDF("late-upload")
		sum = sha256.Sum256(data)
		in.Size, in.SHA256 = int64(len(data)), hex.EncodeToString(sum[:])
		v, err = s3files.InitDirectUpload(ctx, late.ID, in)
		if err != nil || v.Mode != "single" {
			t.Fatalf("late init = %+v %v", v, err)
		}
		req, _ = http.NewRequest(http.MethodPut, v.URL, bytes.NewReader(data))
		for k, val := range v.Headers {
			req.Header.Set(k, val)
		}
		if resp, err = http.DefaultClient.Do(req); err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if err := fx.db.Model(&model.MerchantMember{}).Where("merchant_id = ? AND user_id = ?", b, late.ID).
			Update("role", model.MerchantRoleStaff).Error; err != nil {
			t.Fatal(err)
		}
		var before int64
		fx.db.Model(&model.File{}).Count(&before)
		if _, err := s3files.CompleteDirectUpload(ctx, late.ID, v.UploadID); !errors.Is(err, service.ErrUploadMerchantForbidden) {
			t.Fatalf("complete after demotion: err=%v, want ErrUploadMerchantForbidden", err)
		}
		var after int64
		fx.db.Model(&model.File{}).Count(&after)
		if after != before {
			t.Fatal("completion after demotion still created a file row")
		}
	})

	// NV-21：role 场景的原始读取要求是文件所属店铺的成员（或超管 / 平台角色）。
	t.Run("NV-21 role scene read bound to shop", func(t *testing.T) {
		att := fx.store("adminB", "mall-attachment", "paid.pdf", scopePDF("paid"), b)
		gift := fx.store("adminB", "mall-virtual-gift", "gift.bin", []byte("gift"), b)
		legacy := fx.store("adminB", "mall-attachment", "legacy.pdf", scopePDF("legacy"), 0)
		for _, f := range []*model.File{att, gift} {
			_, scene, err := fx.files.Resolve(f.PublicID)
			if err != nil {
				t.Fatal(err)
			}
			for who, want := range map[string]bool{"adminA": false, "staffA": false, "staffB": true, "ownerB": true,
				"multi": true, "super": true, "operator": true, "platform": true} {
				err := fx.files.CheckRead(f, scene, fx.uid(who))
				if (err == nil) != want {
					t.Errorf("%s CheckRead(%s) err=%v, want allowed=%v", who, f.SceneCode, err, want)
				}
			}
		}
		// 未绑定店铺的旧文件（follow-up）：与投递复核同一判定。上传者只属于 B 店 → A 店的人读不到，
		// B 店的人、两店管理员、平台角色照旧可读。
		_, scene, _ := fx.files.Resolve(legacy.PublicID)
		for who, want := range map[string]bool{"adminA": false, "staffA": false, "staffB": true, "ownerB": true,
			"multi": true, "super": true, "operator": true, "platform": true} {
			err := fx.files.CheckRead(legacy, scene, fx.uid(who))
			if (err == nil) != want {
				t.Errorf("%s CheckRead(legacy B file) err=%v, want allowed=%v", who, err, want)
			}
		}
		if w := fx.do("adminA", http.MethodGet, fileURL(legacy), nil, nil); w.Code != http.StatusForbidden {
			t.Fatalf("A admin GET legacy B file: status %d, want 403", w.Code)
		}
		// 上传者不属于任何店铺（超管、已离开的成员）或与读取者同店：维持原判定（有 read_perm 就能读）。
		superLegacy := fx.store("super", "mall-attachment", "super-legacy.pdf", scopePDF("super-legacy"), 0)
		multiLegacy := fx.store("multi", "mall-attachment", "multi-legacy.pdf", scopePDF("multi-legacy"), 0)
		for _, f := range []*model.File{superLegacy, multiLegacy} {
			for _, who := range []string{"adminA", "staffA", "staffB"} {
				if err := fx.files.CheckRead(f, scene, fx.uid(who)); err != nil {
					t.Errorf("%s CheckRead(legacy %s) err=%v, want allowed", who, f.Filename, err)
				}
			}
		}
		// 非店铺交付的 role 场景不受影响：B 店管理员上传到自定义 role 场景的文件，A 店管理员有 read_perm 就能读。
		custom := model.FileScene{Code: "scope-custom-role", Name: "自定义", MaxBytes: 1 << 20,
			Visibility: model.SceneVisibilityRole, ReadPerm: "mall:product:read"}
		fx.mustCreate(&custom)
		other := fx.store("adminB", custom.Code, "other.pdf", scopePDF("other"), 0)
		if err := fx.files.CheckRead(other, &custom, fx.uid("adminA")); err != nil {
			t.Fatalf("non-merchant role scene read: %v", err)
		}
		if w := fx.do("adminA", http.MethodGet, fileURL(att), nil, nil); w.Code != http.StatusForbidden {
			t.Fatalf("A admin GET B file: status %d, want 403", w.Code)
		}
		if w := fx.do("staffB", http.MethodGet, fileURL(att), nil, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "paid") {
			t.Fatalf("B staff GET B file: status %d", w.Code)
		}
		w := fx.do("adminA", http.MethodPost, "/api/v1/files/urls", []byte(`{"refs":["`+att.PublicID+`"]}`),
			map[string]string{"Content-Type": "application/json"})
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":403`) || strings.Contains(w.Body.String(), `"mode":"proxy"`) {
			t.Fatalf("A admin sign B file: %d %s", w.Code, w.Body.String())
		}
	})

	content := service.NewMallContent(fx.db)

	// NV-23：附件 URL 写入时必须指向商品所在店铺的文件；下载时再复核。
	t.Run("NV-23 attachment url bound to shop", func(t *testing.T) {
		foreign := fx.store("adminB", "mall-virtual-gift", "foreign.bin", []byte("foreign"), b)
		for _, u := range []string{fileURL(foreign), "https://cdn.example" + fileURL(foreign)} {
			_, err := content.AddAttachment(fx.prodA.ID, service.AttachmentInput{Name: "x", URL: u,
				Scope: model.AttachmentScopeVirtualGift}, fx.uid("adminA"))
			if !errors.Is(err, service.ErrFileNotFound) {
				t.Fatalf("A admin attaches B file %q: err=%v, want ErrFileNotFound", u, err)
			}
		}
		var n int64
		fx.db.Model(&model.ProductAttachment{}).Where("url LIKE ?", "%"+foreign.PublicID+"%").Count(&n)
		if n != 0 {
			t.Fatal("cross-shop attachment row was written")
		}
		own := fx.store("adminA", "mall-virtual-gift", "own.bin", []byte("own"), a)
		ownAtt, err := content.AddAttachment(fx.prodA.ID, service.AttachmentInput{Name: "own", URL: fileURL(own),
			Scope: model.AttachmentScopeVirtualGift}, fx.uid("adminA"))
		if err != nil {
			t.Fatalf("own-shop attachment: %v", err)
		}
		if _, err := content.UpdateAttachment(fx.prodA.ID, ownAtt.ID, service.AttachmentInput{URL: fileURL(foreign)}, fx.uid("adminA")); !errors.Is(err, service.ErrFileNotFound) {
			t.Fatalf("update to B file: err=%v", err)
		}
		if _, err := content.UpdateAttachment(fx.prodA.ID, ownAtt.ID, service.AttachmentInput{Name: "renamed", URL: fileURL(own)}, fx.uid("adminA")); err != nil {
			t.Fatalf("rename keeping own url: %v", err)
		}
		// 未绑定店铺的旧文件：只有上传者仍是这家店的成员才能引用。
		legacyB := fx.store("adminB", "mall-attachment", "lb.pdf", scopePDF("lb"), 0)
		if _, err := content.AddAttachment(fx.prodA.ID, service.AttachmentInput{Name: "lb", URL: fileURL(legacyB)}, fx.uid("adminA")); !errors.Is(err, service.ErrFileNotFound) {
			t.Fatalf("legacy B file attached to A: err=%v", err)
		}
		legacyA := fx.store("adminA", "mall-attachment", "la.pdf", scopePDF("la"), 0)
		if _, err := content.AddAttachment(fx.prodA.ID, service.AttachmentInput{Name: "la", URL: fileURL(legacyA)}, fx.uid("adminA")); err != nil {
			t.Fatalf("legacy A file attached to A: %v", err)
		}
		// 超管可以跨店引用（S7）。
		superFile := fx.store("adminB", "mall-attachment", "sb.pdf", scopePDF("sb"), b)
		if _, err := content.AddAttachment(fx.prodA.ID, service.AttachmentInput{Name: "sb", URL: fileURL(superFile)}, fx.uid("super")); err != nil {
			t.Fatalf("super-admin cross-shop attachment: %v", err)
		}

		// 下载时复核：历史数据里 A 商品挂着 B 店的文件 → 404；自己的文件照常下载。
		paid := fx.store("adminB", "mall-attachment", "secret.pdf", scopePDF("b-secret"), b)
		legacyRow := model.ProductAttachment{ProductID: fx.prodA.ID, Name: "legacy.pdf", URL: fileURL(paid),
			Scope: model.AttachmentScopeAttachment, RequiresPurchase: false}
		fx.mustCreate(&legacyRow)
		fx.freeAttachment(legacyRow.ID)
		w := fx.do("buyer", http.MethodGet, fmt.Sprintf("/api/v1/mall/attachments/%d/download", legacyRow.ID), nil, nil)
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "b-secret") {
			t.Fatalf("download of foreign file through A attachment: status %d", w.Code)
		}
		ownPDF := fx.store("adminA", "mall-attachment", "free.pdf", scopePDF("a-free"), a)
		ownRow := model.ProductAttachment{ProductID: fx.prodA.ID, Name: "free.pdf", URL: fileURL(ownPDF),
			Scope: model.AttachmentScopeAttachment, RequiresPurchase: false}
		fx.mustCreate(&ownRow)
		fx.freeAttachment(ownRow.ID)
		w = fx.do("buyer", http.MethodGet, fmt.Sprintf("/api/v1/mall/attachments/%d/download", ownRow.ID), nil, nil)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "a-free") {
			t.Fatalf("download of own file: status %d", w.Code)
		}
	})

	// NV-24：交付表单只能挂同一商品的附件；读取时只展开同一商品的附件。
	t.Run("NV-24 form attachments bound to product", func(t *testing.T) {
		skuA := model.Sku{ProductID: fx.prodA.ID, Code: "scope-sku-a"}
		fx.mustCreate(&skuA)
		bFile := fx.store("adminB", "mall-attachment", "bform.pdf", scopePDF("bform"), b)
		attB, err := content.AddAttachment(fx.prodB.ID, service.AttachmentInput{Name: "b-form", URL: fileURL(bFile)}, fx.uid("adminB"))
		if err != nil {
			t.Fatal(err)
		}
		attA, err := content.AddAttachment(fx.prodA.ID, service.AttachmentInput{Name: "a-form", URL: "https://example.test/a.pdf"}, fx.uid("adminA"))
		if err != nil {
			t.Fatal(err)
		}
		forms := service.NewFormSchema(fx.db)
		_, err = forms.Upsert(ctx, fx.prodA.ID, model.FormSubjectSku, skuA.ID, service.FormSchemaInput{Title: "表单", Attachments: []uint{attA.ID, attB.ID}})
		if !errors.Is(err, service.ErrAttachmentNotFound) {
			t.Fatalf("form with B attachment: err=%v, want ErrAttachmentNotFound", err)
		}
		var n int64
		fx.db.Model(&model.FormAttachment{}).Where("attachment_id = ?", attB.ID).Count(&n)
		if n != 0 {
			t.Fatal("cross-product form attachment row was written")
		}
		view, err := forms.Upsert(ctx, fx.prodA.ID, model.FormSubjectSku, skuA.ID, service.FormSchemaInput{Title: "表单", Attachments: []uint{attA.ID}})
		if err != nil || len(view.Attachments) != 1 || view.Attachments[0].AttachmentID != attA.ID {
			t.Fatalf("own attachment form: %+v %v", view, err)
		}
		// 历史数据：表单已关联 B 商品的附件。管理端、匿名预览都不再展开它。
		fx.mustCreate(&model.FormAttachment{SchemaID: view.ID, AttachmentID: attB.ID, SortOrder: 9})
		got, err := forms.GetBySubject(ctx, fx.prodA.ID, model.FormSubjectSku, skuA.ID)
		if err != nil {
			t.Fatal(err)
		}
		preview, err := forms.PreviewByCodes(ctx, fx.shopA.Code, fx.prodA.Code, skuA.Code, nil)
		if err != nil {
			t.Fatal(err)
		}
		for label, v := range map[string]any{"admin view": got, "preview": preview} {
			raw, _ := json.Marshal(v)
			if strings.Contains(string(raw), bFile.PublicID) || strings.Contains(string(raw), "b-form") {
				t.Fatalf("%s exposes the other product's attachment: %s", label, raw)
			}
			if !strings.Contains(string(raw), "a-form") {
				t.Fatalf("%s lost the own attachment: %s", label, raw)
			}
		}
	})

	// NV-25：应用制品的 file_id 必须属于商品所在店铺；下载时再复核。
	t.Run("NV-25 app assets bound to shop", func(t *testing.T) {
		var appCat model.ProductCategory
		if err := fx.db.Where("code = ?", service.ReservedApplicationCategoryCode).First(&appCat).Error; err != nil {
			t.Fatal(err)
		}
		appA := model.Product{MerchantID: a, Code: "scope-app-a", Name: "A 应用", CategoryID: &appCat.ID,
			ProductType: model.ProductTypeVirtual, Status: model.ProductStatusDraft, SpecSnapshot: "{}"}
		fx.mustCreate(&appA)
		apps := service.NewMallApp(fx.db, fx.files, service.NewSettingService(fx.db))
		list, err := apps.CreateRelease(ctx, appA.ID, service.AppReleaseInput{Version: "1.0.0", Status: model.AppReleaseStatusPublished})
		if err != nil {
			t.Fatal(err)
		}
		relID := list.Items[0].ID
		zip := []byte{0x50, 0x4b, 0x03, 0x04, 0x14, 0x00, 0x00, 0x00}
		bApp := fx.store("adminB", "mall-application", "b-setup.zip", zip, b)
		in := service.AppAssetInput{FileID: bApp.ID, Target: model.AppTargetWindows, Arch: model.AppArchX86_64, Kind: model.AppAssetKindInstaller}
		if _, err := apps.AddAsset(ctx, appA.ID, relID, in, fx.uid("adminA")); !errors.Is(err, service.ErrAppFileInvalid) {
			t.Fatalf("A admin adds B installer: err=%v, want ErrAppFileInvalid", err)
		}
		var n int64
		fx.db.Model(&model.ProductAppAsset{}).Where("file_id = ?", bApp.ID).Count(&n)
		if n != 0 {
			t.Fatal("cross-shop app asset row was written")
		}
		aApp := fx.store("adminA", "mall-application", "a-setup.zip", zip, a)
		in.FileID = aApp.ID
		if _, err := apps.AddAsset(ctx, appA.ID, relID, in, fx.uid("adminA")); err != nil {
			t.Fatalf("own installer: %v", err)
		}
		// 历史数据：制品指向 B 店文件 → 买家下载按不存在处理；自己的照常。
		legacyAsset := model.ProductAppAsset{ReleaseID: relID, ProductID: appA.ID, Target: model.AppTargetDarwin, Arch: model.AppArchAArch64,
			Kind: model.AppAssetKindInstaller, FileID: bApp.ID, OriginalFilename: "b-setup.zip"}
		fx.mustCreate(&legacyAsset)
		var ownAsset model.ProductAppAsset
		if err := fx.db.Where("file_id = ?", aApp.ID).First(&ownAsset).Error; err != nil {
			t.Fatal(err)
		}
		appSku := model.Sku{ProductID: appA.ID, Code: "scope-app-sku"}
		fx.mustCreate(&appSku)
		order := fx.paidOrder("SCOPEAPP", appA, appSku)
		if _, rc, _, err := apps.BuyerDownload(ctx, order.Code, fx.uid("buyer"), legacyAsset.ID); !errors.Is(err, service.ErrAppAssetNotFound) {
			if rc != nil {
				rc.Close()
			}
			t.Fatalf("buyer download of foreign installer: err=%v", err)
		}
		_, rc, _, err := apps.BuyerDownload(ctx, order.Code, fx.uid("buyer"), ownAsset.ID)
		if err != nil {
			t.Fatalf("buyer download of own installer: %v", err)
		}
		rc.Close()

	})

	// NV-26：删除按当前店铺写成员资格判定，上传者身份不再单独放行；仍被引用的文件不能删。
	t.Run("NV-26 delete follows current membership and references", func(t *testing.T) {
		removed := fx.store("exB", "mall-attachment", "ex.pdf", scopePDF("ex"), b)
		demoted := fx.store("demotedB", "mall-attachment", "dm.pdf", scopePDF("dm"), b)
		if err := fx.db.Where("merchant_id = ? AND user_id = ?", b, fx.uid("exB")).Delete(&model.MerchantMember{}).Error; err != nil {
			t.Fatal(err)
		}
		if err := fx.db.Model(&model.MerchantMember{}).Where("merchant_id = ? AND user_id = ?", b, fx.uid("demotedB")).
			Update("role", model.MerchantRoleStaff).Error; err != nil {
			t.Fatal(err)
		}
		for _, who := range []string{"exB", "demotedB"} {
			if err := service.SyncMerchantRBAC(fx.db, fx.uid(who)); err != nil {
				t.Fatal(err)
			}
		}
		if err := fx.files.Delete(ctx, removed.ID, fx.uid("exB")); !errors.Is(err, service.ErrFileNotFound) {
			t.Fatalf("removed member deletes own upload: err=%v", err)
		}
		if err := fx.files.Delete(ctx, demoted.ID, fx.uid("demotedB")); !errors.Is(err, service.ErrFileNotFound) {
			t.Fatalf("demoted member deletes own upload: err=%v", err)
		}
		if w := fx.do("exB", http.MethodDelete, fileURL(removed), nil, nil); w.Code != http.StatusNotFound {
			t.Fatalf("removed member DELETE: status %d, want 404", w.Code)
		}
		if w := fx.do("adminA", http.MethodDelete, fileURL(removed), nil, nil); w.Code != http.StatusNotFound {
			t.Fatalf("other shop admin DELETE: status %d, want 404", w.Code)
		}
		for _, f := range []*model.File{removed, demoted} {
			if _, err := fx.files.GetByPublicID(f.PublicID); err != nil {
				t.Fatalf("file %d was deleted: %v", f.ID, err)
			}
		}
		// 店里现在的管理员可以删本店未被引用的文件。
		if err := fx.files.Delete(ctx, demoted.ID, fx.uid("ownerB")); err != nil {
			t.Fatalf("current owner deletes shop file: %v", err)
		}
		// 仍被商品引用：谁都不能删（超管也不行），先在商品里移除。
		used := fx.store("ownerB", "mall-attachment", "used.pdf", scopePDF("used"), b)
		usedAtt, err := content.AddAttachment(fx.prodB.ID, service.AttachmentInput{Name: "used", URL: fileURL(used)}, fx.uid("ownerB"))
		if err != nil {
			t.Fatal(err)
		}
		for _, who := range []string{"ownerB", "super"} {
			if err := fx.files.Delete(ctx, used.ID, fx.uid(who)); !errors.Is(err, service.ErrFileInUse) {
				t.Fatalf("%s deletes referenced file: err=%v, want ErrFileInUse", who, err)
			}
		}
		if w := fx.do("ownerB", http.MethodDelete, fileURL(used), nil, nil); w.Code != http.StatusConflict {
			t.Fatalf("DELETE referenced file: status %d, want 409", w.Code)
		}
		if err := content.DeleteAttachment(fx.prodB.ID, usedAtt.ID); err != nil {
			t.Fatal(err)
		}
		if err := fx.files.Delete(ctx, used.ID, fx.uid("ownerB")); err != nil {
			t.Fatalf("delete after removing the reference: %v", err)
		}
		// 按 file_id 引用的（应用制品）同样受保护。
		var asset model.ProductAppAsset
		if err := fx.db.Order("id asc").First(&asset).Error; err != nil {
			t.Fatal(err)
		}
		if err := fx.files.Delete(ctx, asset.FileID, fx.uid("super")); !errors.Is(err, service.ErrFileInUse) {
			t.Fatalf("delete installer still attached to a release: err=%v", err)
		}
		// SKU 封面（商品图场景、未绑定店铺）：上传者本人也要先在商品里换掉。
		cover := fx.store("adminB", "mall", "sku.png", scopeTinyPNG, 0)
		coverSku := model.Sku{ProductID: fx.prodB.ID, Code: "scope-cover-sku", CoverURL: fileURL(cover)}
		fx.mustCreate(&coverSku)
		if err := fx.files.Delete(ctx, cover.ID, fx.uid("adminB")); !errors.Is(err, service.ErrFileInUse) {
			t.Fatalf("delete SKU cover still in use: err=%v", err)
		}
		// 未绑定店铺的旧文件维持原规则：上传者本人可删、别人不行。
		legacy := fx.store("adminA", "mall-attachment", "old.pdf", scopePDF("old"), 0)
		if err := fx.files.Delete(ctx, legacy.ID, fx.uid("adminB")); !errors.Is(err, service.ErrReadForbidden) {
			t.Fatalf("other user deletes legacy file: err=%v", err)
		}
		if err := fx.files.Delete(ctx, legacy.ID, fx.uid("adminA")); err != nil {
			t.Fatalf("uploader deletes unreferenced legacy file: %v", err)
		}
	})
}

// freeAttachment 设成无需购买（requires_purchase 的 GORM 默认值是 true，Create 时 false 会被当成零值忽略）。
func (fx *fileScopeFixture) freeAttachment(id uint) {
	fx.t.Helper()
	if err := fx.db.Model(&model.ProductAttachment{}).Where("id = ?", id).Update("requires_purchase", false).Error; err != nil {
		fx.t.Fatal(err)
	}
}

// paidOrder 给 buyer 建一笔已完成订单（一个订单项）。
func (fx *fileScopeFixture) paidOrder(code string, p model.Product, sku model.Sku) model.Order {
	fx.t.Helper()
	now := time.Now()
	o := model.Order{Code: code, MerchantID: p.MerchantID, ProductID: p.ID, BuyerUserID: fx.uid("buyer"), Status: model.OrderStatusCompleted,
		Subtotal: "0", TotalAmount: "0", PlacedAt: now, PaidAt: &now}
	fx.mustCreate(&o)
	fx.mustCreate(&model.OrderItem{OrderID: o.ID, SkuID: sku.ID, SkuCode: sku.Code, Qty: 1, UnitBasePrice: "0", UnitPriceFinal: "0", LineTotal: "0"})
	return o
}

func scopeFileHeader(t *testing.T, name string, data []byte) *multipart.FileHeader {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	w.Close()
	req := httptest.NewRequest(http.MethodPost, "/", &body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if err = req.ParseMultipartForm(2 << 20); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { req.MultipartForm.RemoveAll() })
	return req.MultipartForm.File["file"][0]
}
