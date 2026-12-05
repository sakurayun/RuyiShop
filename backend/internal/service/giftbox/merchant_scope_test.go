package giftbox

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/database"
	applog "github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
)

// NV-23：礼包打包只读属于商品所在店铺的文件。A 店商品上（历史数据）挂着指向 B 店文件的虚拟礼物附件时，
// 打包跳过它，加密包和审计记录里都没有 B 店的文件；A 店自己的文件照常打包。
func TestGiftPackSkipsFilesOfOtherShops(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("POSTGRES_TEST_DSN unset")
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
	name := fmt.Sprintf("gift_scope_%d", time.Now().UnixNano())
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
		if s, err := db.DB(); err == nil {
			s.Close()
		}
		admin.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		if s, err := admin.DB(); err == nil {
			s.Close()
		}
	})
	mustCreate := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}

	shopA := model.Merchant{Code: "gift-a", Name: "A", IsEnabled: true}
	shopB := model.Merchant{Code: "gift-b", Name: "B", IsEnabled: true}
	mustCreate(&shopA)
	mustCreate(&shopB)
	users := map[string]*model.User{}
	for _, who := range []string{"adminA", "adminB", "buyer"} {
		u := &model.User{Username: "gift-" + strings.ToLower(who), Nickname: who, Email: "gift-" + strings.ToLower(who) + "@test.local",
			Status: model.UserStatusActive}
		mustCreate(u)
		users[who] = u
	}
	mustCreate(&model.MerchantMember{MerchantID: shopA.ID, UserID: users["adminA"].ID, Role: model.MerchantRoleAdmin})
	mustCreate(&model.MerchantMember{MerchantID: shopB.ID, UserID: users["adminB"].ID, Role: model.MerchantRoleAdmin})

	// 打包只看归属，不测水印：关掉场景的水印开关。
	if err := db.Model(&model.FileScene{}).Where("code = ?", "mall-virtual-gift").
		Updates(map[string]any{"watermark_blind_enabled": false, "watermark_binary_enabled": false}).Error; err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := service.NewFile(db, store, service.NewFileScene(db))
	ctx := context.Background()
	own, err := files.StoreOwnedBytes(ctx, "mall-virtual-gift", "own.txt", []byte("A shop material"), users["adminA"].ID, "test",
		service.ForMerchant(shopA.ID))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := files.StoreOwnedBytes(ctx, "mall-virtual-gift", "foreign.txt", []byte("B shop paid material"), users["adminB"].ID, "test",
		service.ForMerchant(shopB.ID))
	if err != nil {
		t.Fatal(err)
	}

	p := model.Product{MerchantID: shopA.ID, Code: "gift-prod", Name: "礼物", ProductType: model.ProductTypeVirtual,
		Status: model.ProductStatusListed, SpecSnapshot: "{}"}
	mustCreate(&p)
	sku := model.Sku{ProductID: p.ID, Code: "gift-sku"}
	mustCreate(&sku)
	ownAtt := model.ProductAttachment{ProductID: p.ID, Name: "own.txt", URL: "/api/v1/files/" + own.PublicID,
		Scope: model.AttachmentScopeVirtualGift, SortOrder: 1}
	foreignAtt := model.ProductAttachment{ProductID: p.ID, Name: "foreign.txt", URL: "/api/v1/files/" + foreign.PublicID,
		Scope: model.AttachmentScopeVirtualGift, SortOrder: 2}
	mustCreate(&ownAtt)
	mustCreate(&foreignAtt)
	now := time.Now()
	order := model.Order{Code: "GIFTSCOPE1", MerchantID: shopA.ID, ProductID: p.ID, BuyerUserID: users["buyer"].ID,
		Status: model.OrderStatusCompleted, Subtotal: "0", TotalAmount: "0", PlacedAt: now, PaidAt: &now}
	mustCreate(&order)
	mustCreate(&model.OrderItem{OrderID: order.ID, SkuID: sku.ID, SkuCode: sku.Code, Qty: 1, UnitBasePrice: "0", UnitPriceFinal: "0", LineTotal: "0"})

	m := New(db, files, service.NewMallAttachmentDownload(db), nil, t.TempDir(), 1)
	job := model.VirtualGiftJob{OrderID: order.ID, OrderCode: order.Code, UserID: users["buyer"].ID,
		State: model.VirtualGiftStateQueued, TotalFiles: 2, ExpiresAt: now.Add(time.Hour)}
	mustCreate(&job)
	if err := m.runJob(&job); err != nil {
		t.Fatalf("runJob: %v", err)
	}
	var packed []model.VirtualGiftFile
	if err := db.Where("job_id = ?", job.ID).Find(&packed).Error; err != nil {
		t.Fatal(err)
	}
	got := map[uint]bool{}
	for _, f := range packed {
		got[f.OriginalFileID] = true
	}
	if got[foreign.ID] {
		t.Fatal("gift pack included a file owned by another shop")
	}
	if !got[own.ID] || len(packed) != 1 {
		t.Fatalf("gift pack should contain only the own file, got %+v", got)
	}
	var reloaded model.VirtualGiftJob
	if err := db.First(&reloaded, job.ID).Error; err != nil {
		t.Fatal(err)
	}
	if reloaded.State != model.VirtualGiftStateReady || reloaded.ProcessedFiles != 1 {
		t.Fatalf("job state %s processed %d", reloaded.State, reloaded.ProcessedFiles)
	}
	if reloaded.ArchivePath != "" {
		_ = os.Remove(reloaded.ArchivePath)
	}
}
