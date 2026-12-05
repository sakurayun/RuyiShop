package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/service"
)

// scopeEnv 礼品批次 / 成员管理测试共用：独立临时库（完整建表 + seed）、用户与登录令牌、gin 路由。
type scopeEnv struct {
	t      *testing.T
	db     *gorm.DB
	jm     *jwt.Manager
	r      *gin.Engine
	tokens map[uint]string
	seq    int
}

func newScopeEnv(t *testing.T) *scopeEnv {
	db := newFileScopeDB(t)
	gin.SetMode(gin.TestMode)
	return &scopeEnv{t: t, db: db, r: gin.New(), tokens: map[uint]string{},
		jm: jwt.New(config.JWT{Secret: "local-scope-env-test-only-secret", AccessTTLMin: 30, RefreshTTLHour: 1})}
}

func (e *scopeEnv) create(v any) {
	e.t.Helper()
	if err := e.db.Create(v).Error; err != nil {
		e.t.Fatal(err)
	}
}

// user 建用户并签发登录令牌；bili 为空表示没绑 B 站 UID。
func (e *scopeEnv) user(name, bili string) model.User {
	e.t.Helper()
	u := model.User{Username: "env-" + name, Nickname: name, Email: "env-" + name + "@test.local", BiliUID: bili,
		Status: model.UserStatusActive}
	e.create(&u)
	pair, err := e.jm.Issue(u.ID, u.Username, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	e.tokens[u.ID] = pair.AccessToken
	return u
}

func (e *scopeEnv) member(userID, merchantID uint, role string) {
	e.t.Helper()
	e.create(&model.MerchantMember{MerchantID: merchantID, UserID: userID, Role: role, Permissions: "[]"})
	if err := service.SyncMerchantRBAC(e.db, userID); err != nil {
		e.t.Fatal(err)
	}
}

func (e *scopeEnv) grant(userID uint, roleCode string) {
	e.t.Helper()
	var role model.Role
	if err := e.db.Where("code = ?", roleCode).First(&role).Error; err != nil {
		e.t.Fatal(err)
	}
	if err := e.db.Exec("INSERT INTO user_roles (user_id, role_id) VALUES (?, ?)", userID, role.ID).Error; err != nil {
		e.t.Fatal(err)
	}
}

func (e *scopeEnv) shop(code string) model.Merchant {
	e.t.Helper()
	m := model.Merchant{Code: code, Name: code, IsEnabled: true}
	e.create(&m)
	return m
}

// product 在店铺下建一个上架的虚拟商品和一个 SKU（编码 skuCode）。
func (e *scopeEnv) product(merchantID uint, skuCode string) (model.Product, model.Sku) {
	e.t.Helper()
	p := model.Product{MerchantID: merchantID, Code: "p-" + skuCode, Name: "商品 " + skuCode, ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusListed, SpecSnapshot: "{}"}
	e.create(&p)
	sku := model.Sku{ProductID: p.ID, Code: skuCode, Status: "on_sale"}
	e.create(&sku)
	return p, sku
}

// order 给 buyer 在店铺下建一张订单。
func (e *scopeEnv) order(buyer uint, p model.Product, status, source string, paid bool) {
	e.t.Helper()
	e.seq++
	o := model.Order{Code: fmt.Sprintf("ENVORD%06d", e.seq), MerchantID: p.MerchantID, ProductID: p.ID, BuyerUserID: buyer,
		Status: status, Source: source, Subtotal: "1", TotalAmount: "1", PlacedAt: time.Now()}
	if paid {
		now := time.Now()
		o.PaidAt = &now
	}
	e.create(&o)
}

func (e *scopeEnv) do(userID uint, method, path string, body any, header map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			e.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if userID != 0 {
		req.Header.Set("Authorization", "Bearer "+e.tokens[userID])
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	e.r.ServeHTTP(w, req)
	return w
}

// 礼品批次（NV-15 / NV-17 / NV-18）：A 店的管理员只能送 A 店的商品；按 user_id 选人只对平台用户管理权限或
// 本店买家开放、不把账号的 B 站 UID 写进名单；导入不改平台用户，占位账号在发布时按个人资料规则创建。
func TestGiftBatchShopScope(t *testing.T) {
	e := newScopeEnv(t)
	shopA, shopB := e.shop("gift-a"), e.shop("gift-b")
	adminA := e.user("adminA", "")
	e.member(adminA.ID, shopA.ID, model.MerchantRoleAdmin)
	opA := e.user("opA", "") // A 店管理员，同时是平台管理员（有 user:read）
	e.member(opA.ID, shopA.ID, model.MerchantRoleAdmin)
	e.grant(opA.ID, model.RoleAdmin)
	super := e.user("super", "")
	e.grant(super.ID, model.RoleSuperAdmin)

	prodA, skuA := e.product(shopA.ID, "gift-a-sku")
	prodB, skuB := e.product(shopB.ID, "gift-b-sku")

	svc := service.NewBatchOrder(e.db, nil)
	h := NewBatchOrder(svc)
	secured := e.r.Group("/api/v1", middleware.AuthRequired(e.jm, e.db))
	giftWrite := middleware.RequirePerm(e.db, "mall:gift:write")
	secured.POST("/admin/mall/gift-batches/:id/recipients", giftWrite, h.ImportRecipients)
	secured.POST("/admin/mall/gift-batches/:id/items", giftWrite, h.AddItems)

	newTask := func(name string) model.BatchOrderTask {
		t.Helper()
		task, err := svc.CreateTask(adminA.ID, service.CreateTaskInput{Name: name, MerchantID: shopA.ID})
		if err != nil {
			t.Fatal(err)
		}
		return *task
	}
	recipients := func(taskID uint) []service.RecipientDetail {
		t.Helper()
		d, err := svc.GetTask(taskID)
		if err != nil {
			t.Fatal(err)
		}
		return d.Recipients
	}
	importOK := func(taskID uint, rows []service.RecipientInput, actor uint) *service.RecipientImportReport {
		t.Helper()
		rep, err := svc.ImportRecipients(taskID, rows, true, actor)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	countOrders := func(merchantID uint) int64 {
		var n int64
		e.db.Model(&model.Order{}).Where("merchant_id = ? AND source = ?", merchantID, model.OrderSourceGiftBatch).Count(&n)
		return n
	}

	t.Run("NV-15 items must belong to the task's shop", func(t *testing.T) {
		e.user("winner", "1001")
		task := newTask("nv15")
		importOK(task.ID, []service.RecipientInput{{BiliUID: "1001"}}, adminA.ID)
		rid := recipients(task.ID)[0].ID
		add := func(code string, actor uint) error {
			_, err := svc.AddItems(task.ID, service.AddItemsInput{RecipientIDs: []uint{rid},
				Items: []service.AddItemSku{{SkuCode: code, Qty: 1}}}, actor)
			return err
		}
		errForeign := add(skuB.Code, adminA.ID)
		errMissing := add("no-such-sku", adminA.ID)
		if !errors.Is(errForeign, service.ErrBatchSkuNotFound) || errForeign.Error() != errMissing.Error() {
			t.Fatalf("foreign SKU err=%v, missing SKU err=%v; want the same not-found error", errForeign, errMissing)
		}
		var items int64
		e.db.Model(&model.BatchOrderItem{}).Where("task_id = ?", task.ID).Count(&items)
		if items != 0 {
			t.Fatal("foreign SKU was added to the draft")
		}
		w := e.do(adminA.ID, http.MethodPost, fmt.Sprintf("/api/v1/admin/mall/gift-batches/%d/items", task.ID),
			map[string]any{"recipient_ids": []uint{rid}, "items": []map[string]any{{"sku_code": skuB.Code, "qty": 1}}}, nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("HTTP add foreign SKU: %d %s", w.Code, w.Body.String())
		}
		if err := add(skuA.Code, adminA.ID); err != nil {
			t.Fatalf("own SKU: %v", err)
		}
		if _, err := svc.Publish(task.ID); err != nil {
			t.Fatal(err)
		}
		// 已发布任务：加别家 SKU 同样拒绝，不会给 B 店生成礼物订单。
		if err := add(skuB.Code, adminA.ID); !errors.Is(err, service.ErrBatchSkuNotFound) {
			t.Fatalf("published task foreign SKU: %v", err)
		}
		if n := countOrders(shopB.ID); n != 0 {
			t.Fatalf("shop B gift orders = %d", n)
		}
		if n := countOrders(shopA.ID); n != 1 {
			t.Fatalf("shop A gift orders = %d, want 1", n)
		}
		// 超管不受限。
		if err := add(skuB.Code, super.ID); err != nil {
			t.Fatalf("super-admin foreign SKU: %v", err)
		}
	})

	t.Run("NV-17 user_id rows need user:read or a shop buyer", func(t *testing.T) {
		stranger := e.user("stranger", "2001")
		unbound := e.user("unbound", "")
		buyerA := e.user("buyerA", "2002")
		e.order(buyerA.ID, prodA, model.OrderStatusCompleted, "", true)
		buyerB := e.user("buyerB", "2003")
		e.order(buyerB.ID, prodB, model.OrderStatusCompleted, "", true)
		closedA := e.user("closedA", "2004")
		e.order(closedA.ID, prodA, model.OrderStatusClosed, "", true)
		giftA := e.user("giftA", "2005")
		e.order(giftA.ID, prodA, model.OrderStatusCompleted, model.OrderSourceGiftBatch, true)

		task := newTask("nv17")
		rows := []service.RecipientInput{{UserID: stranger.ID}, {UserID: unbound.ID}, {UserID: 99999999},
			{UserID: buyerA.ID}, {UserID: buyerB.ID}, {UserID: closedA.ID}, {UserID: giftA.ID}}
		rep := importOK(task.ID, rows, adminA.ID)
		if rep.Imported != 1 || rep.Skipped != 6 {
			t.Fatalf("report %+v, want 1 imported (shop buyer) and 6 skipped", rep)
		}
		prefix := regexp.MustCompile(`^第 \d+ 行：用户 #\d+ `)
		reason := ""
		for _, msg := range rep.Errors {
			r := prefix.ReplaceAllString(msg, "")
			if r == msg {
				t.Fatalf("unexpected skip message %q", msg)
			}
			if reason == "" {
				reason = r
			} else if r != reason {
				t.Fatalf("skip reasons differ: %q vs %q", reason, r)
			}
		}
		list := recipients(task.ID)
		if len(list) != 1 || list[0].UserID != buyerA.ID || list[0].BiliUID != "" {
			t.Fatalf("recipients %+v, want only buyer A without bili_uid", list)
		}
		for _, r := range list {
			if r.BiliUID == stranger.BiliUID || r.UserID == stranger.ID {
				t.Fatal("stranger leaked into the recipient list")
			}
		}

		// 有 user:read 的调用者可以选任意平台用户，但名单里同样不记 B 站 UID；未绑定的照样跳过（同一说法）。
		rep = importOK(task.ID, []service.RecipientInput{{UserID: stranger.ID}, {UserID: unbound.ID}}, opA.ID)
		if rep.Imported != 1 || rep.Skipped != 1 || prefix.ReplaceAllString(rep.Errors[0], "") != reason {
			t.Fatalf("user:read import %+v", rep)
		}
		for _, r := range recipients(task.ID) {
			if r.BiliUID != "" {
				t.Fatalf("recipient %d carries bili_uid %q before delivery", r.ID, r.BiliUID)
			}
		}
		// 重复：同一用户再加一次要二次确认，确认后跳过。
		dup, err := svc.ImportRecipients(task.ID, []service.RecipientInput{{UserID: stranger.ID}}, false, opA.ID)
		if err != nil || !dup.RequiresConfirm || len(dup.Duplicates) != 1 {
			t.Fatalf("duplicate check %+v %v", dup, err)
		}
		if rep := importOK(task.ID, []service.RecipientInput{{UserID: stranger.ID}}, opA.ID); rep.Imported != 0 || rep.Skipped != 1 {
			t.Fatalf("confirmed duplicate %+v", rep)
		}

		// 每次最多 500 行。
		many := make([]service.RecipientInput, 501)
		for i := range many {
			many[i] = service.RecipientInput{BiliUID: fmt.Sprintf("9%05d", i)}
		}
		if _, err := svc.ImportRecipients(task.ID, many, true, adminA.ID); !errors.Is(err, service.ErrRecipientImportTooMany) {
			t.Fatalf("501 rows: err=%v", err)
		}
		w := e.do(adminA.ID, http.MethodPost, fmt.Sprintf("/api/v1/admin/mall/gift-batches/%d/recipients", task.ID),
			map[string]any{"recipients": many, "confirm": true}, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("HTTP 501 rows: %d", w.Code)
		}

		// 发布：按 user_id 添加的成员直接成为订单买家。
		var rids []uint
		for _, r := range recipients(task.ID) {
			rids = append(rids, r.ID)
		}
		if _, err := svc.AddItems(task.ID, service.AddItemsInput{RecipientIDs: rids,
			Items: []service.AddItemSku{{SkuCode: skuA.Code, Qty: 1}}}, adminA.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Publish(task.ID); err != nil {
			t.Fatal(err)
		}
		for _, r := range recipients(task.ID) {
			var o model.Order
			if err := e.db.First(&o, r.OrderID).Error; err != nil {
				t.Fatal(err)
			}
			if o.BuyerUserID != r.UserID || r.UserID == 0 {
				t.Fatalf("recipient %d order buyer %d", r.UserID, o.BuyerUserID)
			}
		}
	})

	t.Run("NV-18 import never writes platform users", func(t *testing.T) {
		existing := e.user("existing", "3001")
		task := newTask("nv18")
		var usersBefore int64
		e.db.Model(&model.User{}).Count(&usersBefore)
		rep := importOK(task.ID, []service.RecipientInput{
			{BiliUID: "3001", Nickname: "改名", Avatar: "https://example.invalid/e.png"},
			{BiliUID: "3002", Nickname: "13800138000"},
			{BiliUID: "abc"},
			{BiliUID: "3003", Avatar: "data:image/png;base64,AAAA"},
			{BiliUID: "3005", Avatar: "javascript:alert(1)"},
			{BiliUID: "3004", Nickname: "新朋友", Avatar: "http://example.invalid/n.png"},
		}, adminA.ID)
		if rep.Imported != 2 || rep.Skipped != 4 || rep.CreatedUsers != 0 {
			t.Fatalf("report %+v, want 2 imported, 4 skipped, no users created", rep)
		}
		var usersAfter int64
		e.db.Model(&model.User{}).Count(&usersAfter)
		if usersAfter != usersBefore {
			t.Fatalf("import created %d users", usersAfter-usersBefore)
		}
		var cur model.User
		e.db.First(&cur, existing.ID)
		if cur.Avatar != "" || cur.Nickname != existing.Nickname {
			t.Fatalf("import changed the existing account: avatar %q nickname %q", cur.Avatar, cur.Nickname)
		}
		byUID := map[string]service.RecipientDetail{}
		for _, r := range recipients(task.ID) {
			byUID[r.BiliUID] = r
		}
		if r := byUID["3001"]; r.Avatar != "https://example.invalid/e.png" || r.UserID != 0 {
			t.Fatalf("recipient 3001 = %+v", r.BatchOrderRecipient)
		}

		var rids []uint
		for _, r := range byUID {
			rids = append(rids, r.ID)
		}
		if _, err := svc.AddItems(task.ID, service.AddItemsInput{RecipientIDs: rids,
			Items: []service.AddItemSku{{SkuCode: skuA.Code, Qty: 1}}}, adminA.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Publish(task.ID); err != nil {
			t.Fatal(err)
		}
		e.db.First(&cur, existing.ID)
		if cur.Avatar != "" {
			t.Fatalf("publish changed the existing account's avatar to %q", cur.Avatar)
		}
		byUID = map[string]service.RecipientDetail{}
		for _, r := range recipients(task.ID) {
			byUID[r.BiliUID] = r
		}
		if byUID["3001"].UserID != existing.ID {
			t.Fatalf("recipient 3001 user %d, want existing %d", byUID["3001"].UserID, existing.ID)
		}
		var placeholder model.User
		if err := e.db.Where("bili_uid = ?", "3004").First(&placeholder).Error; err != nil {
			t.Fatalf("placeholder not created at publish: %v", err)
		}
		if placeholder.Nickname != "新朋友" || placeholder.Avatar != "https://example.invalid/n.png" || placeholder.PasswordSet ||
			byUID["3004"].UserID != placeholder.ID || !strings.HasPrefix(placeholder.Username, "bili_3004") {
			t.Fatalf("placeholder %+v / recipient user %d", placeholder, byUID["3004"].UserID)
		}
	})
}
