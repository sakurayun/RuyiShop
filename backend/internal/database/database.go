package database

import (
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

var DB *gorm.DB

func Init(cfg *config.Config) (*gorm.DB, error) {
	phoneKey, err := base64.StdEncoding.DecodeString(os.Getenv("PHONE_DATA_KEY"))
	if err != nil {
		return nil, fmt.Errorf("PHONE_DATA_KEY 必须为 Base64 编码")
	}
	phoneProtection, err := model.NewPhoneProtection(phoneKey)
	if err != nil {
		return nil, err
	}
	// SQL 日志：只记慢查询（>300ms）和真正的错误。「查不到记录」(ErrRecordNotFound) 是正常的分支
	// （设置项没保存过、按条件找不到等），默认 logger 会把每一次都打成 error，刷屏且掩盖真正的问题。
	gcfg := &gorm.Config{Logger: gormlogger.New(log.New(os.Stdout, "\r\n", log.LstdFlags), gormlogger.Config{
		SlowThreshold:             300 * time.Millisecond,
		LogLevel:                  gormlogger.Warn,
		IgnoreRecordNotFoundError: true,
		Colorful:                  false,
	})}
	db, err := gorm.Open(postgres.Open(cfg.Database.DSN()), gcfg)
	if err != nil {
		return nil, fmt.Errorf("connect postgres: %w", err)
	}
	if err := db.Use(phoneProtection); err != nil {
		return nil, err
	}
	// 连接池：database/sql 默认只留 2 个空闲连接，并发一上来就不停地新建 / 断开 Postgres 连接（每次都要握手认证），
	// 重启后第一波访问尤其明显。保留一批空闲连接复用。总数不设上限（与原来一样）：有些流程在事务里
	// 还会用另一条连接查询，设硬上限在高并发时可能互相等死。
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxIdleConns(20)
		sqlDB.SetConnMaxIdleTime(5 * time.Minute)
		sqlDB.SetConnMaxLifetime(time.Hour)
	}
	// 注：gorm OpenTelemetry plugin 改由 main 在遥测 Manager 注册全局 TracerProvider 之后挂载，
	// 以支持运行时热重载（见 cmd/server/main.go）。

	DB = db

	// 旧 seed 删掉 admin 用户后，user_roles 等中间表可能留下指向空 id 的行。
	// GORM AutoMigrate 给 many2many 加 FK 时会校验存量数据，孤儿行会直接 23503 把启动打死。
	if err := pruneJoinOrphans(db); err != nil {
		return nil, fmt.Errorf("prune join orphans: %w", err)
	}

	sp := logger.Spinner("AutoMigrate schema")
	if err := db.AutoMigrate(
		&model.User{},
		&model.ApiToken{},
		&model.Role{},
		&model.Permission{},
		&model.UserGroup{},
		&model.Menu{},
		&model.FileScene{},
		&model.File{},
		&model.StorageObject{},
		&model.StorageReplica{},
		&model.StorageReplicaScan{},
		&model.StorageUpload{},
		&model.StorageMigrationJob{},
		&model.StorageMigrationFailure{},
		&model.Currency{},
		&model.CurrencyBalance{},
		&model.CurrencyLedger{},
		&model.PointBatch{},
		&model.PointBatchConsumption{},
		&model.Merchant{},
		&model.MerchantMember{},
		&model.BiliWorkshopAccount{}, &model.BiliWorkshopQR{}, &model.BiliWorkshopBinding{}, &model.BiliWorkshopRedemption{},
		&model.WorkshopRedeemAttempt{}, &model.WorkshopRedeemGuard{},
		&model.ProductAppEntitlement{}, &model.ProductAppEntitlementGrant{},
		&model.ProductCategory{},
		&model.Product{},
		&model.SpecAxis{},
		&model.SpecOption{},
		&model.Sku{},
		&model.SkuOption{},
		&model.SkuPrice{},
		&model.OfflineTradePhrase{},
		&model.PaymentGateway{},
		&model.MerchantPaymentConfig{},
		&model.OnlinePayment{},
		&model.PaymentAllocation{},
		&model.OrderPaymentEvent{},
		&model.ProductMedia{},
		&model.ProductAttribute{},
		&model.ProductDeliveryStep{},
		&model.ProductAttachment{},
		&model.ProductListingReview{},
		&model.ProductGift{},
		&model.ProductDeckPluginRelease{},
		&model.ProductAppRelease{},
		&model.ProductAppRetention{},
		&model.ProductAppAsset{},
		&model.ProductAppDownloadLog{},
		&model.ProductAppLicense{},
		&model.ProductAppBlob{},
		&model.ProductAppBlobUpload{},
		&model.ProductAppBlobChunk{},
		&model.ProductAppManifest{},
		&model.ProductAppManifestBlob{},
		&model.AttachmentDownloadLog{},
		&model.ProductQA{},
		&model.ProductReview{},
		&model.ProductAddon{},
		&model.ProductAddonOption{},
		&model.Order{},
		&model.OrderItem{},
		&model.OrderItemAddon{},
		&model.Announcement{},
		&model.AnnouncementRead{},
		&model.NotificationTemplate{},
		&model.Notification{},
		&model.CartItem{},
		&model.OrderShipment{},
		&model.SystemSetting{},
		&model.SMSDailyCount{},
		&model.FormSchema{},
		&model.FormField{},
		&model.FormAttachment{},
		&model.OrderFormSubmission{},
		&model.OrderFormEntry{},
		// 问卷模板库（预制题目 → 编辑商品问卷时一键导入）
		&model.QuestionnaireTemplate{},
		&model.QuestionnaireTemplateField{},
		&model.UserAddress{},
		&model.UserAddressLabel{},
		&model.OrderAddress{},
		&model.OrderAddressChangeRequest{},
		// 频域盲水印
		&model.WatermarkKey{},
		&model.WatermarkAudit{},
		// 前端全站盲水印（独立于频域水印，用于截图溯源）
		&model.PageWatermarkAudit{},
		// 虚拟礼物：异步打包 + 二进制水印 + 一次性密钥加密 ZIP
		&model.VirtualGiftJob{},
		&model.VirtualGiftFile{},
		// 通用异步任务
		&model.AsyncTask{},
		// 批量派发礼物订单
		&model.BatchOrderTask{},
		&model.BatchOrderRecipient{},
		&model.BatchOrderItem{},
		// OAuth2 授权服务（应用 / 授权 / 令牌 / 个人数据 scope 目录）
		&model.OAuthClient{},
		&model.OAuthGrant{},
		&model.OAuthToken{},
		&model.OAuthSession{},
		&model.OAuthUserDeviceLimit{},
		&model.OAuthScope{},
	); err != nil {
		sp.Fail(err.Error())
		return nil, err
	}
	sp.Success("AutoMigrate done")
	if err := migratePhoneUsernames(db); err != nil {
		return nil, fmt.Errorf("scrub phone identities: %w", err)
	}
	if err := migratePhoneStorage(db); err != nil {
		return nil, fmt.Errorf("migrate phone storage: %w", err)
	}

	// 历史 B 站自动注册账户回填 password_set=false：
	// bili_auth.go 注册的用户邮箱固定形如 "<uid>@bili.local"，借此识别。
	if err := db.Exec(
		`UPDATE users SET password_set = false ` +
			`WHERE bili_uid <> '' AND email LIKE '%@bili.local' AND password_set IS NOT FALSE`,
	).Error; err != nil {
		return nil, fmt.Errorf("backfill password_set for bili users: %w", err)
	}

	// AutoMigrate 不会建复合唯一索引（GORM tag 表达力有限），手工补：
	//   currency_ledgers (ref_type, ref_id, kind) UNIQUE → Apply() 幂等基石
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_ledger_idempotent ` +
		`ON currency_ledgers (ref_type, ref_id, kind)`).Error; err != nil {
		return nil, fmt.Errorf("create idx_ledger_idempotent: %w", err)
	}

	// PointBatch 近过期消费扫描索引；按 (user, currency, status, expires_at ASC) 命中。
	pointIdx := []string{
		`CREATE INDEX IF NOT EXISTS idx_point_batch_consume ` +
			`ON point_batches (user_id, currency_id, status, expires_at ASC NULLS LAST, id ASC)`,
		`CREATE INDEX IF NOT EXISTS idx_point_batch_expire_sweep ` +
			`ON point_batches (status, expires_at) WHERE status = 'active'`,
		`CREATE INDEX IF NOT EXISTS idx_point_consumption_ref ` +
			`ON point_batch_consumptions (ref_type, ref_id)`,
	}
	for _, sql := range pointIdx {
		if err := db.Exec(sql).Error; err != nil {
			return nil, fmt.Errorf("create point batch idx: %w", err)
		}
	}
	// PR-1 / PR-2：mall 复合唯一索引 + 全文检索
	// 工坊多店铺：把三个单列唯一索引换成复合唯一。
	//
	// GORM AutoMigrate 改 uniqueIndex 标签时**不会删除旧索引**，必须显式 DROP。
	// 不删的话：bindings.sku_id 的旧唯一索引会让一个商城SKU只能绑一家店，
	// 整个「多商家代售同一商品」直接失效；accounts/qrs 的则挡住一个商家挂多个B站店。
	wsIdx := []string{
		`DROP INDEX IF EXISTS idx_bili_workshop_accounts_merchant_id`,
		`DROP INDEX IF EXISTS idx_bili_workshop_bindings_sku_id`,
		`DROP INDEX IF EXISTS idx_bili_workshop_qrs_merchant_id`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_workshop_account_shop ` +
			`ON bili_workshop_accounts (merchant_id, shop_id)`,
		// 同一店铺内多个外部规格可以绑同一个商城SKU（如小店首发款与常规款），
		// 原来的 (sku_id, account_id) 唯一索引改为普通索引。
		`DROP INDEX IF EXISTS uk_workshop_sku_account`,
		`CREATE INDEX IF NOT EXISTS idx_workshop_sku_account ` +
			`ON bili_workshop_bindings (sku_id, account_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_workshop_qr_user ` +
			`ON bili_workshop_qrs (merchant_id, user_id)`,
	}
	for _, sql := range wsIdx {
		if err := db.Exec(sql).Error; err != nil {
			return nil, fmt.Errorf("migrate workshop multi-shop idx: %w", err)
		}
	}
	// 删商品 / 删规格以前不清B站兑换绑定，留下的孤儿行占着 uk_workshop_external：
	// 商家删掉导入的商品再导入同一个B站商品会报「已绑定到其它商城规格」，后台又看不到这条绑定无从解除。
	if err := db.Exec(`DELETE FROM bili_workshop_bindings b ` +
		`WHERE NOT EXISTS (SELECT 1 FROM skus s WHERE s.id = b.sku_id) ` +
		`OR NOT EXISTS (SELECT 1 FROM products p WHERE p.id = b.product_id)`).Error; err != nil {
		return nil, fmt.Errorf("prune orphan workshop bindings: %w", err)
	}

	// 应用程序累计授权：uk_app_grant_ref 是叠加的幂等基石 —— 入账一律
	// ON CONFLICT DO NOTHING，重复发放（BuyerBundle 每次打开订单详情都会调）只留一行。
	entIdx := []string{
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_entitlement_user_product ` +
			`ON product_app_entitlements (user_id, product_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_grant_ref ` +
			`ON product_app_entitlement_grants (user_id, product_id, ref_type, ref_id)`,
		`CREATE INDEX IF NOT EXISTS idx_app_grant_fold ` +
			`ON product_app_entitlement_grants (user_id, product_id, effective_at, id) ` +
			`WHERE revoked_at IS NULL`,
	}
	for _, sql := range entIdx {
		if err := db.Exec(sql).Error; err != nil {
			return nil, fmt.Errorf("create app entitlement idx: %w", err)
		}
	}

	// 应用补丁：同一文件同时只允许一个进行中的上传会话。
	if err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_blob_upload_active ` +
		`ON product_app_blob_uploads (blob_id) WHERE state IN ('uploading', 'assembling')`).Error; err != nil {
		return nil, fmt.Errorf("create app blob upload idx: %w", err)
	}

	mallIdx := []string{
		// 商品 code 店内唯一：去掉历史全局 unique（GORM 默认名因版本而异，全部幂等 drop）
		`DROP INDEX IF EXISTS idx_products_code`,
		`DROP INDEX IF EXISTS uni_products_code`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_product_merchant_code ON products (merchant_id, code)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sku_product_combo ON skus (product_id, combo_hash)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_skuprice_sku_currency ON sku_prices (sku_id, currency_id)`,
		// PR-2 §11.5：pg_trgm + tsvector(simple) 双索引
		`CREATE EXTENSION IF NOT EXISTS pg_trgm`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS search_text text ` +
			`GENERATED ALWAYS AS (` +
			`coalesce(name,'') || ' ' || coalesce(subtitle,'') || ' ' || coalesce(brief,'')) STORED`,
		// products 有 GENERATED 列时 GORM AutoMigrate 不会补普通新列，须显式 ALTER。
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS oauth_max_devices integer NOT NULL DEFAULT 2`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS grant_to_all_registered boolean NOT NULL DEFAULT false`,
		`ALTER TABLE products ADD COLUMN IF NOT EXISTS per_user_limit integer NOT NULL DEFAULT 0`,
		`ALTER TABLE oauth_clients ADD COLUMN IF NOT EXISTS product_id bigint`,
		`CREATE INDEX IF NOT EXISTS idx_products_search_trgm ` +
			`ON products USING gin (search_text gin_trgm_ops)`,
		`CREATE INDEX IF NOT EXISTS idx_products_search_tsv ` +
			`ON products USING gin (to_tsvector('simple', search_text))`,
		// PR-2 内容区
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_step_product_no ` +
			`ON product_delivery_steps (product_id, step_no)`,
		// 一笔订单的一个规格每位评价人只能评一次；唯一键带上评价人，别人的行占不了这个位置（NV-36）。
		`DROP INDEX IF EXISTS idx_review_order_sku`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_review_order_sku_reviewer ` +
			`ON product_reviews (order_id, sku_id, reviewer_user_id) ` +
			`WHERE order_id IS NOT NULL AND sku_id IS NOT NULL AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_qa_product_time ` +
			`ON product_qas (product_id, answer_at DESC NULLS LAST, question_at DESC)`,
		// PR-3 增项 + 订单
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_addon_product_code ` +
			`ON product_addons (product_id, code)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_addonopt_addon_code ` +
			`ON product_addon_options (addon_id, code)`,
		`CREATE INDEX IF NOT EXISTS idx_orders_buyer_status ` +
			`ON orders (buyer_user_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_orders_merchant_status ` +
			`ON orders (merchant_id, status)`,
		// Cart：同一用户、同 sku、同币种、同增项、同付款通道 唯一一行
		`DROP INDEX IF EXISTS idx_cart_item_unique`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_cart_item_unique ` +
			`ON cart_items (user_id, sku_id, currency_id, addon_combo_hash, pay_channel)`,
		// 线下交易：每店至多一条默认短语
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_offline_phrase_merchant_default ` +
			`ON offline_trade_phrases (merchant_id) WHERE is_default`,
		`CREATE INDEX IF NOT EXISTS idx_cart_user_updated ` +
			`ON cart_items (user_id, updated_at DESC)`,
		// 物流：批量刷新选取最久未刷新且未终态的发货
		`CREATE INDEX IF NOT EXISTS idx_shipment_status_refreshed ` +
			`ON order_shipments (status, refreshed_at NULLS FIRST)`,
		// 表单：按订单 + 排序拉取所有 entry
		`CREATE INDEX IF NOT EXISTS idx_form_entry_order_sort ` +
			`ON order_form_entries (order_id, sort_order, id)`,
		// 地址：每订单同时仅一条 pending 改址申请
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_order_addr_change_pending ` +
			`ON order_address_change_requests (order_id) WHERE status = 'pending'`,
		// 商品上架审核：每个商品同时仅一条待审核的上架申请
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_listing_review_pending ` +
			`ON product_listing_reviews (product_id) WHERE status = 'pending'`,
		// 应用程序：同一版本、同一平台、同一变体最多一份 updater。
		// 变体用来区分「带哪代显卡 SDK 的包」（空 = 增量包，rtx30/40/50 = 完整包），
		// 同一个版本要同时挂好几份 updater，所以旧的三列唯一索引得换掉。
		`DROP INDEX IF EXISTS uk_app_asset_updater`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_app_asset_updater_variant ` +
			`ON product_app_assets (release_id, target, arch, variant) WHERE kind = 'updater'`,
		// OAuth：一个应用程序商品最多一个客户端；product_id 为 NULL 的未绑定行允许多条
		`CREATE UNIQUE INDEX IF NOT EXISTS uk_oauth_client_product ` +
			`ON oauth_clients (product_id) WHERE product_id IS NOT NULL`,
		// 地址：每用户最多一条 IsDefault=true（部分唯一索引）
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_user_address_default ` +
			`ON user_addresses (user_id) WHERE is_default = true`,
		// 频域水印：任意时刻仅一条 active=true（部分唯一索引）
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_watermark_keys_active ` +
			`ON watermark_keys ((1)) WHERE active = true`,
		// 虚拟礼物：download_token 一次性消费后会置空 ''；用部分唯一索引避免空串撞唯一索引
		// （历史上 GORM AutoMigrate 把它建成了完整唯一索引，第二个被消费的 job 会触发 23505）
		`DROP INDEX IF EXISTS idx_virtual_gift_jobs_download_token`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_virtual_gift_jobs_download_token ` +
			`ON virtual_gift_jobs (download_token) WHERE download_token <> ''`,
		// 批量派单：同一任务内 bili_uid 唯一（防止名单重复导入同一人）。按 user_id 添加的成员不记 B 站 UID（空串，NV-17），
		// 不参与这个唯一约束：旧的完整唯一索引换成部分唯一索引（改名，避免每次启动重建）。
		`DROP INDEX IF EXISTS idx_batch_recipient_task_uid`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_batch_recipient_task_bili_uid ` +
			`ON batch_order_recipients (task_id, bili_uid) WHERE bili_uid <> ''`,
		// 礼物订单按来源 + 任务检索
		`CREATE INDEX IF NOT EXISTS idx_orders_source_batch ` +
			`ON orders (source, batch_task_id)`,
	}
	for _, sql := range mallIdx {
		if err := db.Exec(sql).Error; err != nil {
			return nil, fmt.Errorf("create mall idx: %w", err)
		}
	}
	logger.L.Info("mall indexes ensured", "count", len(mallIdx)+1)

	if err := seed(db, cfg); err != nil {
		return nil, fmt.Errorf("seed: %w", err)
	}

	// 注意：这里曾有一条「把 mall 场景从 public 收紧为 authenticated」的 UPDATE，但它没有完成标记，
	// 每次启动都会执行，把管理员在后台设成「无需登录」的商城图片场景在每次重新部署后改回「需要登录」。
	// 新库的 mall 场景默认就是 authenticated（seed_files.go），老库也早已被它收紧过，所以直接删除；
	// 文件场景的可见性只由管理员在后台设置，启动时不再改动。

	// 一次性迁移：把旧 file_scenes.watermark_enabled 拆到三个新列。
	if err := migrateWatermarkSplit(db); err != nil {
		return nil, fmt.Errorf("split watermark flags: %w", err)
	}

	// 一次性迁移：文件不可枚举 token —— 回填 files.public_id + 切索引 + 全库引用改写。
	if err := migrateFilePublicID(db); err != nil {
		return nil, fmt.Errorf("migrate file public_id: %w", err)
	}

	// 一次性：店铺交付文件按商品引用回填所属店铺（files.merchant_id），有歧义的留空。依赖上面的 public_id 改写。
	if err := migrateFileMerchant(db); err != nil {
		return nil, fmt.Errorf("backfill file merchant: %w", err)
	}

	// 一次性：按来源标记文件哈希是否确认过（files.sha256_verified）；单次 PUT 直传写入的对象保持未确认，不参与去重。
	if err := migrateFileSHA256Verified(db); err != nil {
		return nil, fmt.Errorf("mark file sha256 verified: %w", err)
	}

	// 存量 OAuth 令牌补登录会话（设备数按会话计）。
	if err := backfillOAuthSessions(db); err != nil {
		return nil, fmt.Errorf("backfill oauth sessions: %w", err)
	}

	// 一次性数据修补：把历史 axis#X:option#Y 占位文本翻译成可读规格
	if err := backfillOrderSpecText(db); err != nil {
		return nil, fmt.Errorf("backfill order spec text: %w", err)
	}
	if err := backfillCartSpecText(db); err != nil {
		return nil, fmt.Errorf("backfill cart spec text: %w", err)
	}
	if err := backfillProductCategoryFromLegacyColumn(db); err != nil {
		return nil, fmt.Errorf("backfill product category: %w", err)
	}
	return db, nil
}

// seed 写入：权限节点 + 角色 + 菜单 + 文件场景 + 币种 + 系统设置 + 通知模板。
//
// 注意：本函数不再创建 admin 用户和默认商家 —— 它们改由 "第一个注册用户" 流程
// (service.AuthService.Register → database.BootstrapFirstUser) 接管。这样：
//  1. 部署者不必把管理员密码塞进配置或环境变量
//  2. 服务重启不会把 admin 密码回滚为配置值
//  3. 配置泄露 ≠ 后台被直接接管
func seed(db *gorm.DB, cfg *config.Config) error {
	permMap, err := upsertPermissions(db)
	if err != nil {
		return err
	}

	allPerms := make([]model.Permission, 0, len(permMap))
	for _, p := range permMap {
		allPerms = append(allPerms, p)
	}
	superAdmin, err := upsertRole(db, model.RoleSuperAdmin, "超级管理员", "拥有全部权限", true, allPerms)
	if err != nil {
		return err
	}

	adminPerms := make([]model.Permission, 0, len(adminPermissionCodes))
	for _, code := range adminPermissionCodes {
		if p, ok := permMap[code]; ok {
			adminPerms = append(adminPerms, p)
		}
	}
	admin, err := upsertRole(db, model.RoleAdmin, "管理员", "日常运营管理；不可分配管理类角色，不可改角色/权限/菜单", true, adminPerms)
	if err != nil {
		return err
	}

	if err := upsertMenus(db, superAdmin, admin); err != nil {
		return err
	}
	if err := pruneRemovedMenus(db); err != nil {
		return err
	}
	if err := pruneRemovedPermissions(db); err != nil {
		return err
	}

	// 商城业务角色：mall_operator / mall_merchant_admin
	mallOpPerms := pickPerms(permMap, mallOperatorPermissionCodes)
	if _, err := upsertRole(db, "mall_operator", "商城运营",
		"跨商家查看商品/处理订单/审核评价", false, mallOpPerms); err != nil {
		return err
	}
	mallMerchPerms := pickPerms(permMap, mallMerchantAdminPermissionCodes)
	mallMerchAdmin, err := upsertRole(db, "mall_merchant_admin", "商家管理员",
		"维护自家商品/SKU/增项；数据范围由 MerchantMember 限定", false, mallMerchPerms)
	if err != nil {
		return err
	}
	mallStaffPerms := pickPerms(permMap, mallMerchantStaffPermissionCodes)
	mallMerchStaff, err := upsertRole(db, "mall_merchant_staff", "商家店员",
		"只读查看自家店铺商品与订单；数据范围由 MerchantMember 限定", false, mallStaffPerms)
	if err != nil {
		return err
	}
	if err := bindMerchantRoleMenus(db, mallMerchAdmin, mallMerchStaff); err != nil {
		return err
	}

	if err := upsertFileScenes(db); err != nil {
		return err
	}
	if err := upsertSystemFileScenes(db); err != nil {
		return err
	}
	if err := pruneRemovedFileScenes(db); err != nil {
		return err
	}
	if err := ensureMallSceneAllowsPluginIcon(db); err != nil {
		return err
	}

	// 既有库：把私密文件场景从 authenticated 收紧为 role + read_perm（修复 files/:id 越权读取）。
	// 清洗历史上把手机号写进 username/nickname 的行（隐私泄漏），幂等。
	if err := migratePhoneUsernames(db); err != nil {
		return fmt.Errorf("scrub phone-derived identities: %w", err)
	}
	if err := migrateFileSceneVisibility(db); err != nil {
		return err
	}

	if err := upsertCurrencies(db); err != nil {
		return err
	}

	if err := upsertSystemSettings(db); err != nil {
		return err
	}

	if err := upsertNotificationTemplates(db); err != nil {
		return err
	}

	if err := upsertOAuthScopes(db); err != nil {
		return err
	}
	if err := pruneRemovedOAuthScopes(db); err != nil {
		return err
	}

	if err := upsertOAuthClients(db); err != nil {
		return err
	}

	if err := ensureDeckPluginCategory(db); err != nil {
		return fmt.Errorf("seed deck_plugin category: %w", err)
	}
	if err := ensureApplicationCategory(db); err != nil {
		return fmt.Errorf("seed application category: %w", err)
	}

	// 兼容老部署：若数据库里已经存在 super-admin 用户（旧版 seed 创建的）
	// 则给它顺便补齐默认商家/示例商品，避免升级到本版本后丢失 demo 数据。
	// 全新部署不会进入此分支 —— 默认商家/示例商品由 BootstrapFirstUser 接管。
	var legacyAdmin model.User
	legacyErr := db.Joins("JOIN user_roles ur ON ur.user_id = users.id").
		Joins("JOIN roles r ON r.id = ur.role_id").
		Where("r.code = ?", model.RoleSuperAdmin).
		Order("users.id ASC").
		First(&legacyAdmin).Error
	if legacyErr == nil {
		if err := upsertDefaultMerchant(db, legacyAdmin.ID); err != nil {
			return fmt.Errorf("seed default merchant: %w", err)
		}
		var defMerchant model.Merchant
		if err := db.Where("code = ?", DefaultMerchantCode).First(&defMerchant).Error; err == nil {
			if cny := findCNYID(db); cny != 0 {
				if err := upsertExampleProduct(db, defMerchant.ID, legacyAdmin.ID, cny); err != nil {
					return fmt.Errorf("seed example product: %w", err)
				}
			}
		}
	} else if !errors.Is(legacyErr, gorm.ErrRecordNotFound) {
		return legacyErr
	}

	if err := ensurePlatformAppProducts(db); err != nil {
		return fmt.Errorf("seed platform app products: %w", err)
	}

	_ = superAdmin // 角色已 upsert，等待 BootstrapFirstUser 在首位用户注册时挂载
	return nil
}

// BootstrapFirstUser 由 AuthService.Register 在确认"users 表只此一人"后调用：
//  1. 把 super-admin 角色挂到该用户（拥有全部权限）
//  2. 创建/补齐默认商家（owner = 该用户）
//  3. 种入示例商品（仅当 products 表为空 & CNY 币种存在）
//
// 必须在调用方传入的事务里执行；任何步骤失败应回滚整个注册。
func BootstrapFirstUser(tx *gorm.DB, userID uint) error {
	var superAdmin model.Role
	if err := tx.Where("code = ?", model.RoleSuperAdmin).First(&superAdmin).Error; err != nil {
		return fmt.Errorf("locate super-admin role: %w", err)
	}
	// 用户行已在调用方 TX 中创建好，这里只挂角色（M2M）。
	if err := tx.Exec(
		"INSERT INTO user_roles (user_id, role_id) VALUES (?, ?) ON CONFLICT DO NOTHING",
		userID, superAdmin.ID,
	).Error; err != nil {
		return fmt.Errorf("grant super-admin: %w", err)
	}

	if err := upsertDefaultMerchant(tx, userID); err != nil {
		return fmt.Errorf("seed default merchant: %w", err)
	}

	var defMerchant model.Merchant
	if err := tx.Where("code = ?", DefaultMerchantCode).First(&defMerchant).Error; err == nil {
		if cny := findCNYID(tx); cny != 0 {
			if err := upsertExampleProduct(tx, defMerchant.ID, userID, cny); err != nil {
				return fmt.Errorf("seed example product: %w", err)
			}
		}
	}
	if err := ensurePlatformAppProducts(tx); err != nil {
		return fmt.Errorf("seed platform app products: %w", err)
	}
	return nil
}
