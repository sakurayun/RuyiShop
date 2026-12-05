package router

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/database"
	"github.com/pointshop/backend/internal/handler"
	"github.com/pointshop/backend/internal/mcp"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/pkg/webfs"
	"github.com/pointshop/backend/internal/service"
	"github.com/pointshop/backend/internal/service/giftbox"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
	wmvisible "github.com/pointshop/backend/internal/service/watermark/visible"
	"github.com/pointshop/backend/internal/telemetry"
	"github.com/pterm/pterm"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"gorm.io/gorm"
)

// SilenceGin 关闭 gin 的 debug 路由打印 + 启动 warning。
// 由 main.go 在初始化前调用，避免 gin.New() 时打出干扰输出。
func SilenceGin() {
	gin.SetMode(gin.ReleaseMode)
	gin.DefaultWriter = io.Discard
	gin.DefaultErrorWriter = io.Discard
	gin.DisableConsoleColor()
}

// PrintRouteSummary 用一张紧凑表代替 [GIN-debug] 几十行
func PrintRouteSummary(r *gin.Engine) {
	groups := map[string]int{}
	for _, rt := range r.Routes() {
		groups[groupOf(rt.Path)]++
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	rows := pterm.TableData{{"Group", "Routes"}}
	total := 0
	for _, k := range keys {
		rows = append(rows, []string{k, strconv.Itoa(groups[k])})
		total += groups[k]
	}
	rows = append(rows, []string{"TOTAL", strconv.Itoa(total)})
	_ = pterm.DefaultTable.WithHasHeader().WithBoxed().WithData(rows).Render()
}

func groupOf(path string) string {
	// /api/v1/users/:id → "users"； /healthz → "system"； /ws → "system"
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case len(parts) >= 3 && parts[0] == "api":
		return parts[2]
	case len(parts) > 0 && (parts[0] == "healthz" || parts[0] == "swagger" || parts[0] == "ws"):
		return "system"
	default:
		if len(parts) > 0 {
			return parts[0]
		}
	}
	return "/"
}

// attachBrowserOTLPProxy 常挂同源反代：POST /otel/v1/{traces,logs,metrics} → 当前 RUM 端点/v1/*。
// 目标地址每请求从 Manager 实时读取（可热更新）；未配置/禁用时返回 503。免鉴权（遥测需登录前也能上报）。
func attachBrowserOTLPProxy(r *gin.Engine, telMgr *telemetry.Manager) {
	proxy := func(outPath string) gin.HandlerFunc {
		rp := &httputil.ReverseProxy{
			Director: func(req *http.Request) {
				base := telMgr.BrowserTarget()
				if base == nil {
					return // 由下方 handler 预检返回 503
				}
				req.URL.Scheme = base.Scheme
				req.URL.Host = base.Host
				req.URL.Path = strings.TrimSuffix(base.Path, "/") + outPath
				req.Host = base.Host
			},
		}
		return func(c *gin.Context) {
			if telMgr.BrowserTarget() == nil {
				c.AbortWithStatus(http.StatusServiceUnavailable)
				return
			}
			// 免鉴权反代：限制请求体大小，避免匿名者用超大 body 刷量/占用带宽。
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20) // 2MB
			rp.ServeHTTP(c.Writer, c.Request)
		}
	}
	g := r.Group("/otel")
	g.POST("/v1/traces", proxy("/v1/traces"))
	g.POST("/v1/logs", proxy("/v1/logs"))
	g.POST("/v1/metrics", proxy("/v1/metrics"))
}

type Deps struct {
	DB         *gorm.DB
	JWT        *jwt.Manager
	Auth       *handler.AuthHandler
	User       *handler.UserHandler
	Role       *handler.RoleHandler
	Permission *handler.PermissionHandler
	Group      *handler.GroupHandler
	Menu       *handler.MenuHandler
	WS         *handler.WSHandler
	FileScene  *handler.FileSceneHandler
	File       *handler.FileHandler
	FileSvc    *service.FileService
	Currency   *handler.CurrencyHandler

	// CurrencySvc 暴露给 main 用于启动到期 sweep daemon
	CurrencySvc *service.CurrencyService

	// LogisticsSvc 暴露给 main 启动物流自动刷新 daemon
	LogisticsSvc *service.LogisticsService

	MallMerchant   *handler.MallMerchantHandler
	MallCategory   *handler.MallCategoryHandler
	MallProduct    *handler.MallProductHandler
	MallSku        *handler.MallSkuHandler
	MallContent    *handler.MallProductContentHandler
	BiliWorkshop   *handler.BiliWorkshopHandler
	Dashboard      *handler.DashboardHandler
	StorageAdmin   *handler.StorageAdminHandler
	MallDeckPlugin *handler.MallDeckPluginHandler
	MallApp        *handler.MallAppHandler
	MallAppPatch   *handler.MallAppPatchHandler
	AppPatchSvc    *service.AppPatchService
	MallQA         *handler.MallQAHandler
	MallAddon      *handler.MallAddonHandler
	MallOrder      *handler.MallOrderHandler
	OnlinePayment  *handler.OnlinePaymentHandler
	MallGift       *handler.MallGiftHandler
	GiftSvc        *service.GiftService
	MallForm       *handler.MallFormHandler
	Questionnaire  *handler.QuestionnaireTemplateHandler
	BatchOrder     *handler.BatchOrderHandler

	Announcement *handler.AnnouncementHandler
	Notification *handler.NotificationHandler

	Cart *handler.CartHandler

	UserAddress  *handler.UserAddressHandler
	OrderAddress *handler.OrderAddressHandler

	SystemSetting *handler.SystemSettingHandler

	// 频域盲水印
	Watermark    *handler.WatermarkHandler
	WatermarkSvc *wmsvc.Service

	// 前端全站盲水印（独立于频域水印；截图溯源用）
	PageWatermark *handler.PageWatermarkHandler

	// 虚拟礼物·一次性加密包
	VirtualGift    *handler.VirtualGiftHandler
	VirtualGiftMgr *giftbox.Manager

	// 通用异步任务（含 SSE 进度推送）
	AsyncTask    *handler.AsyncTaskHandler
	AsyncTaskSvc *service.AsyncTaskService

	// 自更新（GitHub release → 单二进制热替换）
	Update    *handler.UpdateHandler
	UpdateSvc *service.UpdateService

	// OAuth2 授权服务
	OAuth    *handler.OAuthHandler
	OAuthSvc *service.OAuthService
	// 个人访问令牌（商家后台「AI 助手（MCP）」）
	ApiToken    *handler.ApiTokenHandler
	ApiTokenSvc *service.ApiTokenService
	// 应用内登录（第一方桌面端，不经浏览器授权页）
	OAuthNative *handler.OAuthNativeHandler
	// 用户协议与隐私政策（后台可编辑）
	Legal *handler.LegalHandler

	// 手机号登录与短信配置（main 注入落库加密密钥）
	SMSSettingsSvc   *service.SMSSettingsService
	EmailSettingsSvc *service.EmailSettingsService
	// 存储与 CDN（main 注入加密密钥并 Load、启动 COS 复制）
	StorageMux            *storage.Mux
	StorageSettingsSvc    *service.StorageSettingsService
	StorageReplicationSvc *service.StorageReplicationService
	StorageReplication    *handler.StorageReplicationHandler
	StoragePolicySvc      *service.StoragePolicyService
	// StorageMigrationSvc 一键迁移与存储对账（main.go 启动时继续中断的任务、开始每日对账）
	StorageMigrationSvc *service.StorageMigrationService

	// B站工坊（main 启动退款巡检）
	BiliWorkshopSvc *service.BiliWorkshopService
}

func BuildDeps(db *gorm.DB, jm *jwt.Manager, store *storage.Mux, storageCfg config.Storage, oauthCfg config.OAuth, dypnsCfg config.Dypns, telMgr *telemetry.Manager) Deps {
	sceneSvc := service.NewFileScene(db)
	fileSvc := service.NewFile(db, store, sceneSvc)
	productSvc := service.NewMallProduct(db)
	currencySvc := service.NewCurrency(db)
	cartPricing := service.NewMallPricing(db)
	settingSvc := service.NewSettingService(db)
	// 存储与 CDN：设置（热更新 S3 后端）、场景策略（新对象写到哪）。
	storageSettingsSvc := service.NewStorageSettings(settingSvc, store, storageCfg)
	storageReplicationSvc := service.NewStorageReplication(db, settingSvc, store, nil)
	storagePolicySvc := service.NewStoragePolicy(db, storageSettingsSvc, store)
	store.SetResolver(storagePolicySvc.Resolver())
	sceneSvc.OnChange(storagePolicySvc.Invalidate)
	fileSvc.AttachStorage(store, storagePolicySvc)
	// 原来存在数据库里的补丁清单：子系统策略是 S3 时写成对象。
	blobStore := service.NewBlobStore(store, storagePolicySvc.Resolver())
	storageMigrationSvc := service.NewStorageMigration(db, store, storagePolicySvc, blobStore)
	logisticsSvc := service.NewLogisticsService(db, settingSvc)
	notifySvc := service.NewNotification(db)
	productSvc.AttachNotifier(notifySvc)
	logisticsSvc.AttachNotifier(notifySvc)
	formSchemaSvc := service.NewFormSchema(db)
	orderFormSvc := service.NewOrderForm(db, formSchemaSvc)
	orderFormSvc.AttachNotifier(notifySvc)
	pricingSvc := service.NewMallPricing(db)
	mallOrderSvc := service.NewMallOrder(db, pricingSvc, currencySvc)
	mallOrderSvc.AttachOrderForms(orderFormSvc)
	addressParser := service.NewAddressParser(settingSvc)
	userAddressSvc := service.NewUserAddress(db, addressParser)
	mallOrderSvc.AttachAddresses(userAddressSvc)
	orderAddressSvc := service.NewOrderAddress(db, notifySvc, userAddressSvc)
	batchOrderSvc := service.NewBatchOrder(db, notifySvc)
	mallOrderHandler := handler.NewMallOrder(pricingSvc, mallOrderSvc, logisticsSvc)
	mallOrderHandler.AttachAddressChange(orderAddressSvc)
	mallOrderHandler.AttachBatchOrder(batchOrderSvc)
	// 商品赠送：生成赠送订单；撤销 / 到期时收回授权
	giftSvc := service.NewGift(db)
	giftSvc.AttachNotifier(notifySvc)
	mallOrderHandler.AttachGifts(giftSvc)
	authSvc := service.NewAuth(db, jm)
	// 注入"首位用户即超管"装配器：避免 service → database 反向依赖
	authSvc.SetBootstrapFirstUser(database.BootstrapFirstUser)
	// 短信/人机验证参数在后台「系统设置 → 手机号登录与短信」维护；config.yaml 的 dypns 作兜底。
	smsSettingsSvc := service.NewSMSSettings(settingSvc, dypnsCfg)
	emailSettingsSvc := service.NewEmailSettings(settingSvc)
	authSvc.SetEmailSettings(emailSettingsSvc)
	biliWorkshopSvc := service.NewBiliWorkshop(db, mallOrderSvc, fileSvc)
	authSvc.SetSMSSettings(smsSettingsSvc)
	oauthSvc := service.NewOAuth(db, oauthCfg)
	apiTokenSvc := service.NewApiToken(db)
	// 改密 / 找回密码后，其它设备上的应用（OAuth 会话）一并下线。
	authSvc.SetOAuthSessionEnder(oauthSvc)
	// 用户协议与隐私政策：后台编辑；登录时记下用户同意的版本。
	legalSvc := service.NewLegal(settingSvc)
	authSvc.SetLegal(legalSvc)
	asyncTaskSvc := service.NewAsyncTask(db)
	updateSvc := service.NewUpdate(settingSvc, asyncTaskSvc)
	watermarkSvc := wmsvc.New(db, settingSvc)
	// 明水印字体加载器：首选路径由 system_settings.watermark.visible.font_path 在
	// 首次渲染时通过 SetPath 注入；兜底候选中第一条是内嵌 MiSans VF，保证"二进制+config"
	// 即可贴可见水印，无需运维额外投递 .ttf。
	watermarkSvc.AttachVisible(wmvisible.NewLoader("", wmvisible.DefaultFallbacks()...))
	// 启动期幂等预设：把 visible.font_path 默认值写到 DB（仅首启或未自定义时生效）。
	// BuildDeps 没有 ctx 入参，本调用以 Background 起步——预设速度上是单行 upsert，没必要带超时。
	if err := watermarkSvc.EnsureDefaultVisibleFont(context.Background()); err != nil {
		// 预设失败不影响主流程：Loader 仍会用兜底中的 EmbedFontDefault；只是 DB 行里 font_path 为空。
		fmt.Fprintf(os.Stderr, "watermark: 预设默认字体失败（不阻断启动）: %v\n", err)
	}
	fileHandler := handler.NewFile(fileSvc, jm, oauthSvc)
	fileHandler.AttachWatermark(watermarkSvc)
	deckPluginSvc := service.NewMallDeckPlugin(db, fileSvc, settingSvc)
	productSvc.AttachDeckPlugin(deckPluginSvc)
	appSvc := service.NewMallApp(db, fileSvc, settingSvc)
	authHandler := handler.NewAuth(authSvc, jm)
	appPatchSvc := service.NewAppPatch(db, store, settingSvc, appSvc)
	appPatchSvc.AttachStorage(store, storagePolicySvc)
	appPatchSvc.AttachBlobs(blobStore)
	mallAppHandler := handler.NewMallApp(appSvc, jm, oauthSvc)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		n := deckPluginSvc.BackfillAllEmptyCovers(ctx)
		if n > 0 {
			fmt.Fprintf(os.Stderr, "deck plugin: backfilled %d product covers from plugin.json icon\n", n)
		}
		c := deckPluginSvc.BackfillAllEmptyCopy(ctx)
		if c > 0 {
			fmt.Fprintf(os.Stderr, "deck plugin: backfilled %d product briefs from plugin readme\n", c)
		}
	}()

	// 虚拟礼物管理器（异步打包 + 二进制水印 + 一次性密钥加密 ZIP）
	mallAttachDL := service.NewMallAttachmentDownload(db)
	giftMgr := giftbox.New(db, fileSvc, mallAttachDL, settingSvc, "data/tmp/gifts", 0)
	giftMgr.AttachWatermark(watermarkSvc) // 图片附件再嵌一层频域盲水印
	giftMgr.AttachStorage(store, storagePolicySvc)
	return Deps{
		DB:                    db,
		JWT:                   jm,
		Auth:                  authHandler,
		SMSSettingsSvc:        smsSettingsSvc,
		EmailSettingsSvc:      emailSettingsSvc,
		StorageMux:            store,
		StorageSettingsSvc:    storageSettingsSvc,
		StorageReplicationSvc: storageReplicationSvc,
		StorageReplication:    handler.NewStorageReplication(storageReplicationSvc),
		StoragePolicySvc:      storagePolicySvc,
		StorageMigrationSvc:   storageMigrationSvc,
		User:                  handler.NewUser(service.NewUser(db)),
		Role:                  handler.NewRole(service.NewRole(db)),
		Permission:            handler.NewPermission(service.NewPermission(db)),
		Group:                 handler.NewGroup(service.NewGroup(db)),
		Menu:                  handler.NewMenu(service.NewMenu(db)),
		WS:                    handler.NewWS(jm).WithSessionCheck(db),
		FileScene:             handler.NewFileScene(sceneSvc),
		File:                  fileHandler,
		FileSvc:               fileSvc,
		Currency:              handler.NewCurrency(currencySvc),
		CurrencySvc:           currencySvc,
		LogisticsSvc:          logisticsSvc,

		MallMerchant: handler.NewMallMerchant(service.NewMallMerchant(db), service.NewOfflineTrade(db)),
		MallCategory: handler.NewMallCategory(service.NewMallCategory(db)),
		MallProduct:  handler.NewMallProduct(productSvc),
		MallSku:      handler.NewMallSku(service.NewMallSku(db)),
		MallContent: func() *handler.MallProductContentHandler {
			h := handler.NewMallProductContent(service.NewMallContent(db), mallAttachDL, fileSvc)
			h.AttachSettings(settingSvc)
			h.AttachWatermark(watermarkSvc)
			return h
		}(),
		StorageAdmin:    handler.NewStorageAdmin(storageSettingsSvc, storagePolicySvc, sceneSvc, storageMigrationSvc),
		MallDeckPlugin:  handler.NewMallDeckPlugin(deckPluginSvc),
		MallApp:         mallAppHandler,
		MallAppPatch:    handler.NewMallAppPatch(appPatchSvc, mallAppHandler),
		AppPatchSvc:     appPatchSvc,
		MallQA:          handler.NewMallQA(service.NewMallQA(db), productSvc),
		MallAddon:       handler.NewMallAddon(service.NewMallAddon(db), productSvc),
		MallOrder:       mallOrderHandler,
		OnlinePayment:   handler.NewOnlinePayment(service.NewOnlinePayment(db, mallOrderSvc), db),
		MallGift:        handler.NewMallGift(giftSvc),
		GiftSvc:         giftSvc,
		BiliWorkshop:    handler.NewBiliWorkshop(biliWorkshopSvc),
		Dashboard:       handler.NewDashboard(service.NewDashboard(db)),
		BiliWorkshopSvc: biliWorkshopSvc,
		MallForm:        handler.NewMallForm(formSchemaSvc, orderFormSvc, mallOrderSvc),
		Questionnaire:   handler.NewQuestionnaireTemplate(service.NewQuestionnaireTemplate(db)),
		BatchOrder:      handler.NewBatchOrder(batchOrderSvc),

		Announcement: handler.NewAnnouncement(service.NewAnnouncement(db)),
		Notification: handler.NewNotification(notifySvc),

		Cart: handler.NewCart(service.NewCart(db, cartPricing)),

		UserAddress:  handler.NewUserAddress(userAddressSvc),
		OrderAddress: handler.NewOrderAddress(orderAddressSvc),

		SystemSetting: func() *handler.SystemSettingHandler {
			h := handler.NewSystemSetting(settingSvc)
			h.AttachTelemetry(telMgr)
			return h
		}(),

		// 频域盲水印
		Watermark:    handler.NewWatermark(watermarkSvc, authSvc, fileSvc),
		WatermarkSvc: watermarkSvc,

		// 前端全站盲水印（截图溯源）；登记记录保留 90 天，过期的由后台定期删除（NV-63）
		PageWatermark: func() *handler.PageWatermarkHandler {
			svc := service.NewPageWatermark(db)
			svc.StartRetentionSweeper(context.Background())
			return handler.NewPageWatermark(svc, db)
		}(),

		// 通用异步任务（SSE）
		AsyncTask:    handler.NewAsyncTask(asyncTaskSvc),
		AsyncTaskSvc: asyncTaskSvc,

		// 自更新
		Update:    handler.NewUpdate(updateSvc),
		UpdateSvc: updateSvc,

		// 虚拟礼物
		VirtualGift: func() *handler.VirtualGiftHandler {
			h := handler.NewVirtualGift(giftMgr, mallOrderSvc, db)
			h.AttachSettings(settingSvc)
			h.AttachWatermark(watermarkSvc)
			return h
		}(),
		VirtualGiftMgr: giftMgr,

		// OAuth2 授权服务
		OAuth:    handler.NewOAuth(oauthSvc, authSvc, currencySvc, userAddressSvc, appSvc),
		OAuthSvc: oauthSvc,

		ApiToken:    handler.NewApiToken(apiTokenSvc),
		ApiTokenSvc: apiTokenSvc,
		OAuthNative: handler.NewOAuthNative(service.NewOAuthNative(oauthSvc, authSvc)),
		Legal:       handler.NewLegal(legalSvc),
	}
}

func Setup(r *gin.Engine, d Deps, corsCfg config.CORS, telMgr *telemetry.Manager, devMode bool) {
	// MultipartCleanup 紧跟 Recover：otelgin 会换掉 c.Request，表单解析落盘的临时文件要在这里统一删掉（NV-53）。
	r.Use(middleware.Recover(), middleware.MultipartCleanup(), middleware.RequestLog(), sampleClientIP())
	watermarkDecodeGate := newWatermarkDecodeGate()

	// OpenTelemetry：HTTP server span（读入前端 traceparent 续接同一 trace，并把 span 放进
	// c.Request.Context() 向 service/gorm 传播）。**常挂**：遥测禁用时内部 provider 为 noop、
	// 产出 noop span（近零开销），启用/热重载无需重启即生效。放在日志之后、业务中间件之前。
	r.Use(otelgin.Middleware("pointshop"))
	// 把 /api/* 请求头/请求体/返回体写进 span（脱敏+限长）——是否记录由 Manager 实时开关控制。
	// 请求或返回体带凭据的路由（登录、刷新、OAuth 换令牌、应用内登录、创建 PAT、创建 / 重置 client secret、
	// B 站 cookie 等）在路由上挂 middleware.NoBodyCapture()：body 整段不记。挂在该路由处理链的
	// 最前面（限流 / 鉴权之前），这样被限流或鉴权拦下的请求也不记 body。新增此类接口时记得挂上。
	r.Use(middleware.CaptureHTTP(telMgr))

	// 活动跟踪：让自更新 daemon 能判定"持续无访客"。
	// 非流式/非健康检查请求才计入，详见 middleware/track_activity.go 排除清单。
	r.Use(middleware.TrackActivity(d.UpdateSvc))

	r.Use(cors.New(buildCORS(corsCfg, devMode)))

	// 全局安全响应头（nosniff / 防点击劫持 / CSP / 有条件 HSTS）。
	r.Use(middleware.SecurityHeaders())

	r.GET("/healthz", func(c *gin.Context) { c.JSON(200, gin.H{"ok": true}) })

	// 浏览器遥测（RUM）同源反代：前端 sdk-trace-web 把 OTLP/HTTP 打到本机 /otel/v1/*，
	// 后端转发到 Manager 里配置的 RUM 端点（实时读取，可热更新），规避 CORS、隐藏内网地址。免鉴权。
	attachBrowserOTLPProxy(r, telMgr)
	// /swagger UI 仅 dev 构建挂载；release 构建里 attachSwagger 是 noop（见 swagger_*.go）
	attachSwagger(r)

	handler.ConfigureWSOrigin(corsCfg)
	// 实时通道（鉴权在 handler 内完成，token 通过 Sec-WebSocket-Protocol 携带）
	// 握手按 IP 限流（前端断线 3 秒重连一次，多开几个页面也够用）；连接数上限见 ws.Hub.Reserve。
	r.GET("/ws", middleware.RateLimitByIP("ws", 120, time.Minute), d.WS.Connect)

	api := r.Group("/api/v1")
	api.GET("/payments/epay/notify", d.OnlinePayment.Notify)
	api.POST("/payments/epay/notify", d.OnlinePayment.Notify)
	{
		// 公开：《用户协议》《隐私政策》正文（网站 /legal/* 与桌面应用的协议窗口共用；后台可编辑，见 LegalService）
		api.GET("/legal/:doc", d.Legal.Get)

		auth := api.Group("/auth")
		auth.GET("/bootstrap", d.Auth.BootstrapStatus) // 公开：users 表是否非空（signup 页指示首注用户为超管）
		// 敏感入口 IP 限流：缓解在线爆破 / 撞库（Redis 不可用时 fail-open）。
		loginRL := middleware.RateLimitByIP("login", 10, time.Minute)
		smsRL := middleware.RateLimitByIP("sms", 10, time.Minute)
		auth.POST("/register", middleware.NoBodyCapture(), middleware.RateLimitByIP("register", 5, time.Minute), d.Auth.Register)
		auth.POST("/login", middleware.NoBodyCapture(), loginRL, d.Auth.Login)
		auth.GET("/sms/config", d.Auth.SMSConfig)
		auth.GET("/email/config", d.Auth.EmailConfig)
		auth.POST("/email/send", middleware.NoBodyCapture(), smsRL, d.Auth.SendEmailCode)
		auth.POST("/email/register", middleware.NoBodyCapture(), loginRL, d.Auth.RegisterEmail)
		auth.POST("/sms/send", smsRL, d.Auth.SendPublicSMS)
		auth.POST("/sms/login", middleware.NoBodyCapture(), smsRL, d.Auth.LoginBySMS)
		auth.POST("/refresh", middleware.NoBodyCapture(), middleware.RateLimitByIP("refresh", 30, time.Minute),
			middleware.MaxBodyBytes(authRefreshMaxBody), d.Auth.Refresh)
		auth.POST("/password/reset", middleware.NoBodyCapture(), smsRL, d.Auth.ResetPassword)
		auth.POST("/logout", middleware.AuthRequired(d.JWT, d.DB), d.Auth.Logout)
		auth.GET("/me", middleware.AuthRequired(d.JWT, d.DB), d.Auth.Me)

		// Tauri 2 动态更新：Bearer 为 psapp_ 许可证、网页 JWT，或带 mall:app-license 的 OAuth access token；制品下载凭短时 HMAC。
		api.GET("/mall/apps/:code/license", d.MallApp.LicenseStatus)
		api.GET("/mall/apps/:code/updates/:target/:arch/:current_version", d.MallApp.CheckUpdate)
		api.GET("/mall/apps/:code/artifacts/:assetId", d.MallApp.DownloadArtifact)
		// 增量补丁（Unity 桌面端）：检查更新与 Tauri 更新同一套鉴权；文件下载凭短时 HMAC 直链，支持 Range 断点续传。
		appPatchRL := middleware.RateLimitByIP("app-patch", 120, time.Minute)
		api.GET("/mall/apps/:code/patch/:target/:arch", appPatchRL, d.MallAppPatch.CheckPatch)
		api.GET("/mall/apps/:code/blobs/:sha256", d.MallAppPatch.DownloadBlob)
		api.HEAD("/mall/apps/:code/blobs/:sha256", d.MallAppPatch.DownloadBlob)

		// === OAuth2 授权服务 ===
		// 令牌 / 吊销端点：第三方用 client 凭证调用，返回 RFC 6749 / 7009 风格响应。
		oauthPub := api.Group("/oauth")
		// 正常客户端每 2 小时刷新一次；这里只挡对授权码 / refresh token 的批量猜测。
		oauthTokenRL := middleware.RateLimitByIP("oauth-token", 120, time.Minute)
		// 匿名可达：请求体只需几个短字段，限 64 KiB，免得一个请求就让服务端解析大体积表单 / JSON。
		oauthBodyLimit := middleware.MaxBodyBytes(64 << 10)
		oauthPub.POST("/token", middleware.NoBodyCapture(), oauthTokenRL, oauthBodyLimit, d.OAuth.Token)
		oauthPub.POST("/revoke", middleware.NoBodyCapture(), oauthTokenRL, oauthBodyLimit, d.OAuth.Revoke)
		// 应用内登录：第一方桌面端直接用验证码 / 密码换 OAuth 令牌。限流桶与网页登录共用，
		// 换个入口不会多出爆破额度。
		oauthPub.GET("/native/config", d.OAuthNative.Config)
		oauthPub.POST("/native/sms", middleware.NoBodyCapture(), smsRL, d.OAuthNative.LoginSMS)
		oauthPub.POST("/native/password", middleware.NoBodyCapture(), loginRL, d.OAuthNative.LoginPassword)
		oauthPub.POST("/native/resume", middleware.NoBodyCapture(), middleware.RateLimitByIP("oauth-native-resume", 20, time.Minute), d.OAuthNative.Resume)
		// 授权决策：需网页登录（同意页驱动）。
		oauthPub.GET("/authorize/info", middleware.AuthRequired(d.JWT, d.DB), d.OAuth.AuthorizeInfo)
		oauthPub.POST("/authorize", middleware.NoBodyCapture(), middleware.AuthRequired(d.JWT, d.DB), d.OAuth.Approve)
		// 个人数据资源 API：仅 OAuth 令牌可达，逐项校验 scope。
		// GET /oauth/apps/:code/license 按 CurrentUserID 返回该用户对本商品的购买授权期限（C3）。
		oauthRes := api.Group("/oauth")
		oauthRes.Use(middleware.OAuthRequired(d.DB, d.OAuthSvc))
		oauthRes.GET("/userinfo", middleware.RequireScope("profile"), d.OAuth.UserInfo)
		// 身份（商家成员 → 合作创作者），与 userinfo 同属个人资料，沿用 profile scope（已授权的客户端无需重新授权）。
		oauthRes.GET("/identity", middleware.RequireScope("profile"), d.OAuth.Identity)
		oauthRes.GET("/wallet", middleware.RequireScope("wallet:read"), d.OAuth.Wallet)
		oauthRes.GET("/addresses", middleware.RequireScope("address:read"), d.OAuth.Addresses)
		oauthRes.GET("/apps/:code/license", middleware.RequireScope(service.OAuthScopeAppLicense), d.OAuth.AppLicense)
		// 客户端心跳（在线统计）：任何有效的 OAuth 令牌都可以上报自己的在线状态，不需要额外 scope。
		oauthRes.POST("/heartbeat", middleware.NoBodyCapture(), d.OAuth.Heartbeat)

		secured := api.Group("")
		// OAuthOrJWT 同时接受网页 JWT 与 OAuth access token；OAuth 令牌仅能访问
		// 带权限节点校验（RequirePerm）的接口，其余个人接口默认拒绝（详见中间件注释）。
		secured.Use(middleware.OAuthOrJWTWithPAT(d.JWT, d.DB, d.OAuthSvc, d.ApiTokenSvc))
		// 个人访问令牌：只能在网页登录态管理（不挂权限门 → 令牌请求一律被拒）
		secured.GET("/me/api-tokens", d.ApiToken.List)
		secured.POST("/me/api-tokens", middleware.NoBodyCapture(), d.ApiToken.Create)
		secured.DELETE("/me/api-tokens/:id", d.ApiToken.Revoke)
		// 资料未完善的账号只能访问引导本身所需的接口；前端的重定向只是 UI，
		// 不在这里拦一道的话直接调 API 就能绕过整个流程。
		secured.Use(middleware.RequireProfileComplete(d.DB))

		// 我的菜单（任何登录用户可访问，按角色过滤）
		secured.GET("/menu", d.Menu.MyMenus)

		// === OAuth2：scope 目录 / 用户自助 / owner 后台 ===
		// scope 目录（授权页与管理页共用，仅需登录）。
		secured.GET("/oauth/scopes", d.OAuth.ListScopes)
		// 用户自助：我授权的应用（仅需登录，OAuth 令牌不可达本组）。
		oauthMy := secured.Group("/oauth/my")
		oauthMy.GET("/grants", d.OAuth.MyGrants)
		oauthMy.PUT("/grants/:id", d.OAuth.UpdateMyGrant)
		oauthMy.DELETE("/grants/:id", d.OAuth.RevokeMyGrant)
		oauthMy.GET("/grants/:id/tokens", d.OAuth.MyGrantTokens)
		oauthMy.DELETE("/tokens/:id", d.OAuth.RevokeMyToken)
		oauthMy.GET("/grants/:id/sessions", d.OAuth.MyGrantSessions)
		oauthMy.DELETE("/sessions/:id", d.OAuth.RevokeMySession)
		// owner 后台：OAuth 应用与授权记录管理（oauth:manage）。
		oauthAdmin := secured.Group("/oauth")
		oauthAdmin.Use(middleware.RequirePerm(d.DB, "oauth:manage"))
		oauthAdmin.GET("/clients", d.OAuth.ListClients)
		oauthAdmin.POST("/clients", middleware.NoBodyCapture(), d.OAuth.CreateClient)
		oauthAdmin.GET("/clients/:id", d.OAuth.GetClient)
		oauthAdmin.PUT("/clients/:id", d.OAuth.UpdateClient)
		oauthAdmin.DELETE("/clients/:id", d.OAuth.DeleteClient)
		oauthAdmin.POST("/clients/:id/secret", middleware.NoBodyCapture(), d.OAuth.RegenerateSecret)
		oauthAdmin.GET("/clients/:id/grants", d.OAuth.ClientGrants)
		oauthAdmin.GET("/grants", d.OAuth.AllGrants)
		oauthAdmin.GET("/grants/:id/preview", d.OAuth.GrantPreview)
		oauthAdmin.DELETE("/grants/:id", d.OAuth.RevokeGrantAdmin)

		users := secured.Group("/users")
		users.GET("", middleware.RequirePerm(d.DB, "user:read"), d.User.List)
		users.GET("/:id", middleware.RequirePerm(d.DB, "user:read"), d.User.Get)
		users.POST("", middleware.RequirePerm(d.DB, "user:create"), d.User.Create)
		users.PUT("/:id", middleware.RequirePerm(d.DB, "user:update"), d.User.Update)
		users.POST("/:id/roles", middleware.RequirePerm(d.DB, "user:update"), d.User.AssignRoles)

		roles := secured.Group("/roles")
		roles.GET("", middleware.RequirePerm(d.DB, "role:read"), d.Role.List)
		roles.GET("/:id", middleware.RequirePerm(d.DB, "role:read"), d.Role.Get)
		roles.POST("", middleware.RequirePerm(d.DB, "role:create"), d.Role.Create)
		roles.PUT("/:id", middleware.RequirePerm(d.DB, "role:update"), d.Role.Update)
		roles.DELETE("/:id", middleware.RequirePerm(d.DB, "role:delete"), d.Role.Delete)
		roles.POST("/:id/permissions", middleware.RequirePerm(d.DB, "role:update"), d.Role.AssignPermissions)

		perms := secured.Group("/permissions")
		perms.GET("", middleware.RequirePerm(d.DB, "permission:read"), d.Permission.List)

		groups := secured.Group("/groups")
		groups.GET("", middleware.RequirePerm(d.DB, "group:read"), d.Group.List)
		groups.GET("/:id", middleware.RequirePerm(d.DB, "group:read"), d.Group.Get)
		groups.POST("", middleware.RequirePerm(d.DB, "group:create"), d.Group.Create)
		groups.PUT("/:id", middleware.RequirePerm(d.DB, "group:update"), d.Group.Update)
		groups.DELETE("/:id", middleware.RequirePerm(d.DB, "group:delete"), d.Group.Delete)
		groups.POST("/:id/users", middleware.RequirePerm(d.DB, "group:update"), d.Group.AssignUsers)
		groups.POST("/:id/roles", middleware.RequirePerm(d.DB, "group:update"), d.Group.AssignRoles)

		// 菜单管理（需要 menu:manage，仅 super-admin 默认拥有）
		menus := secured.Group("/menus")
		menus.GET("", middleware.RequirePerm(d.DB, "menu:manage"), d.Menu.List)
		menus.GET("/:id", middleware.RequirePerm(d.DB, "menu:manage"), d.Menu.Get)
		menus.POST("", middleware.RequirePerm(d.DB, "menu:manage"), d.Menu.Create)
		menus.PUT("/:id", middleware.RequirePerm(d.DB, "menu:manage"), d.Menu.Update)
		menus.DELETE("/:id", middleware.RequirePerm(d.DB, "menu:manage"), d.Menu.Delete)
		menus.POST("/:id/roles", middleware.RequirePerm(d.DB, "menu:manage"), d.Menu.AssignRoles)

		// 文件场景（rule 配置）
		scenes := secured.Group("/file-scenes")
		scenes.GET("", middleware.RequirePerm(d.DB, "file:scene:read"), d.FileScene.List)
		scenes.GET("/:id", middleware.RequirePerm(d.DB, "file:scene:read"), d.FileScene.Get)
		scenes.POST("", middleware.RequirePerm(d.DB, "file:scene:manage"), d.FileScene.Create)
		scenes.PUT("/:id", middleware.RequirePerm(d.DB, "file:scene:manage"), d.FileScene.Update)
		scenes.DELETE("/:id", middleware.RequirePerm(d.DB, "file:scene:manage"), d.FileScene.Delete)

		// 币种 / 余额 / 流水
		secured.GET("/currencies", d.Currency.ListEnabled)
		secured.GET("/me/balances", d.Currency.MyBalances)
		secured.GET("/me/ledger", d.Currency.MyLedger)
		secured.GET("/me/point-batches", d.Currency.MyPointBatches)
		secured.GET("/me/expiring-soon", d.Currency.MyExpiringSoon)
		// 资料与密码：应用（OAuth）需 profile:write；应用侧的额外限制（头像只认本人文件、
		// 资料只能完善一次、首次设密要求刚登录）在 service 里按 ProfileAuth / PasswordAuth 判断。
		profileWrite := []gin.HandlerFunc{
			middleware.RequireScopeIfOAuth("profile:write"),
			middleware.RateLimitByUser("profile-write", 30, 10*time.Minute),
		}
		secured.PUT("/me/password", append(profileWrite, d.Auth.ChangePassword)...)
		secured.PUT("/me/profile", append(profileWrite, d.Auth.UpdateProfile)...)
		secured.GET("/me/profile/status", middleware.RequireScopeIfOAuth("profile"), d.Auth.ProfileSetupStatus)
		secured.POST("/me/profile/setup", append(profileWrite, d.Auth.CompleteProfileSetup)...)
		secured.POST("/me/phone/send", middleware.RateLimitByIP("sms-me", 10, time.Minute), d.Auth.SendMeSMS)
		secured.POST("/me/phone/bind", d.Auth.BindPhone)
		secured.POST("/me/phone/rebind", d.Auth.RebindPhone)
		secured.POST("/me/phone/unbind", d.Auth.UnbindPhone)

		adminCur := secured.Group("/admin/currencies")
		adminCur.GET("", middleware.RequirePerm(d.DB, "currency:read"), d.Currency.AdminList)
		adminCur.POST("", middleware.RequirePerm(d.DB, "currency:manage"), d.Currency.AdminCreate)
		adminCur.PUT("/:id", middleware.RequirePerm(d.DB, "currency:manage"), d.Currency.AdminUpdate)
		adminCur.DELETE("/:id", middleware.RequirePerm(d.DB, "currency:manage"), d.Currency.AdminDelete)

		secured.POST("/admin/users/:id/balances/adjust",
			middleware.RequirePerm(d.DB, "currency:adjust"),
			d.Currency.AdminAdjust)
		// 单用户清零（可选 currency_code，省略则清零全部启用币种）
		secured.POST("/admin/users/:id/balances/reset",
			middleware.RequirePerm(d.DB, "currency:adjust"),
			d.Currency.AdminResetBalance)
		// 批量清零：body 含 user_ids
		secured.POST("/admin/balances/reset",
			middleware.RequirePerm(d.DB, "currency:adjust"),
			d.Currency.AdminBatchReset)

		// 单用户钱包后台聚合
		secured.GET("/admin/users/:id/wallet/summary",
			middleware.RequirePerm(d.DB, "currency:read"),
			d.Currency.AdminUserSummary)
		secured.GET("/admin/users/:id/wallet/ledger",
			middleware.RequirePerm(d.DB, "currency:read"),
			d.Currency.AdminUserLedger)
		secured.GET("/admin/users/:id/wallet/batches",
			middleware.RequirePerm(d.DB, "currency:read"),
			d.Currency.AdminUserBatches)

		// 维护：手动触发积分到期回收（cron 每日自动跑，本接口便于补偿/测试）
		secured.POST("/admin/maintenance/point-expire-sweep",
			middleware.RequirePerm(d.DB, "currency:adjust"),
			d.Currency.RunExpireSweep)

		// 维护：手动触发文件存量去重（合并内容相同的历史 blob 释放磁盘；幂等）
		secured.POST("/admin/maintenance/file-dedup-sweep",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.File.DedupSweep)

		// 手动过期单个积分批次
		secured.POST("/admin/point-batches/:batchId/expire",
			middleware.RequirePerm(d.DB, "currency:adjust"),
			d.Currency.AdminExpireBatch)

		// === Mall: 公共浏览（登录后即可） ===
		// 网页 JWT 不额外要权限码。OAuth 拆成两个可勾选个人 scope：
		//   mall:shop  商品（浏览 / 下单 / 自己的订单）
		//   mall:files 商品文件（已购附件与虚拟礼物包）
		mallPub := secured.Group("/mall")
		// 工坊 / 小店兑换：桌面端用带 mall:shop 的 OAuth 令牌调用。
		// 必须显式挂 scope 门禁，否则 OAuthOrJWT 会把 OAuth 令牌整体拒掉。
		mallPub.GET("/products/:code/workshop", middleware.RequireScopeIfOAuth("mall:shop"), d.BiliWorkshop.Availability)
		mallPub.POST("/products/:code/workshop/redeem", middleware.RequireScopeIfOAuth("mall:shop"), d.BiliWorkshop.Redeem)
		secured.GET("/me/workshop-redemptions", middleware.RequireScopeIfOAuth("mall:shop"), d.BiliWorkshop.MyRedemptions)
		// 全局订单兑换：只输订单号，在全部已接入的B站店铺里查单；两个入口共用连续失败 5 次禁用的防刷。
		mallPub.POST("/workshop/redeem", middleware.RequireScopeIfOAuth("mall:shop"), d.BiliWorkshop.RedeemAny)
		secured.GET("/me/workshop-redeem-status", middleware.RequireScopeIfOAuth("mall:shop"), d.BiliWorkshop.MyRedeemStatus)
		// 存储与 CDN（超管）：S3 / CloudFront 设置、测试连接、AWS 配置模板、各场景生效策略
		storageAdmin := secured.Group("/admin/storage", middleware.RequireSuperAdmin(d.DB))
		storageAdmin.GET("/settings", d.StorageAdmin.GetSettings)
		storageAdmin.GET("/cos", d.StorageReplication.Get)
		storageAdmin.PUT("/cos", middleware.NoBodyCapture(), d.StorageReplication.Save)
		storageAdmin.POST("/cos/retry", d.StorageReplication.Retry)
		storageAdmin.PUT("/settings", d.StorageAdmin.SaveSettings)
		storageAdmin.POST("/settings/test", d.StorageAdmin.TestSettings)
		storageAdmin.GET("/settings/templates", d.StorageAdmin.Templates)
		storageAdmin.GET("/policies", d.StorageAdmin.Policies)
		// 一键迁移（本地 / 数据库 → S3、删除本地副本）与对账
		storageAdmin.GET("/migration", d.StorageAdmin.MigrationOverview)
		storageAdmin.GET("/migration/estimate", d.StorageAdmin.MigrationEstimate)
		storageAdmin.POST("/migration", d.StorageAdmin.StartMigration)
		storageAdmin.POST("/migration/:id/:action", d.StorageAdmin.MigrationAction)
		storageAdmin.GET("/migration/:id/failures", d.StorageAdmin.MigrationFailures)
		storageAdmin.GET("/orphans", d.StorageAdmin.Orphans)
		// 应用孤儿文件：删掉版本 / 制品后留下、没有任何引用的安装包 / 更新包
		storageAdmin.GET("/app-orphans", d.MallApp.OrphanFiles)
		storageAdmin.POST("/app-orphans/prune", d.MallApp.PruneOrphanFiles)
		// 后台概览：店铺成员看自己店铺，超管看全局（权限在服务层判定）。
		secured.GET("/admin/dashboard", middleware.RequireScopeIfOAuth("mall:enter"), d.Dashboard.Get)
		// 工坊配置只允许该店铺owner；处理器从商品反查店铺归属。
		workshop := secured.Group("/admin/bili-workshop")
		workshop.GET("/merchants/:merchantID", middleware.RequireScopeIfPAT(service.ScopeWorkshopImport), d.BiliWorkshop.Account)
		workshop.DELETE("/merchants/:merchantID", d.BiliWorkshop.Disconnect)
		workshop.POST("/merchants/:merchantID/qr", middleware.NoBodyCapture(), d.BiliWorkshop.CreateQR)
		workshop.POST("/merchants/:merchantID/poll", middleware.NoBodyCapture(), d.BiliWorkshop.PollQR)
		workshop.POST("/merchants/:merchantID/select", d.BiliWorkshop.SelectShop)
		workshop.POST("/merchants/:merchantID/cookie/inspect", middleware.NoBodyCapture(), d.BiliWorkshop.InspectCookie)
		workshop.PUT("/merchants/:merchantID/cookie", middleware.NoBodyCapture(), d.BiliWorkshop.SaveCookie)
		workshop.POST("/merchants/:merchantID/probe", d.BiliWorkshop.Probe)
		workshop.POST("/merchants/:merchantID/sample", d.BiliWorkshop.Sample)
		// 跨商家账号池与绑定：仅超管。商家不能把自己的商品挂到别人的店上，
		// 也看不到别人账号的商品目录。RequireSuperAdmin 连 OAuth 授权也绕不过。
		// 进程内存诊断（超管）：Go 堆 + 容器的进程内存 / 文件缓存；?free=1 先把空闲内存还给系统
		secured.GET("/admin/system/runtime", middleware.RequireSuperAdmin(d.DB), handler.RuntimeStats)
		// 上架审核（超管）：全部店铺的上架申请，通过 / 驳回（驳回需写原因）
		lr := secured.Group("/admin/mall/listing-reviews", middleware.RequireSuperAdmin(d.DB))
		lr.GET("", d.MallProduct.ListListingReviews)
		lr.GET("/:id", d.MallProduct.GetListingReview)
		lr.POST("/:id/approve", d.MallProduct.DecideListingReview(true))
		lr.POST("/:id/reject", d.MallProduct.DecideListingReview(false))
		wsAdmin := secured.Group("/admin/bili-workshop/super", middleware.RequireSuperAdmin(d.DB))
		wsAdmin.GET("/accounts", d.BiliWorkshop.AdminAccounts)
		wsAdmin.PUT("/accounts/:accountID", d.BiliWorkshop.AdminUpdateAccount)
		wsAdmin.DELETE("/accounts/:accountID", d.BiliWorkshop.AdminDeleteAccount)
		wsAdmin.POST("/accounts/:accountID/check", d.BiliWorkshop.AdminCheckAccount)
		wsAdmin.GET("/products/:productID/bindings", d.BiliWorkshop.AdminProductBindings)
		wsAdmin.PUT("/products/:productID/bindings", d.BiliWorkshop.AdminBind)
		wsAdmin.DELETE("/bindings/:bindingID", d.BiliWorkshop.AdminUnbind)
		wsAdmin.POST("/refund-sweep", d.BiliWorkshop.AdminRefundSweep)
		wsAdmin.GET("/accounts/:accountID/items", d.BiliWorkshop.AdminAccountItems)
		wsAdmin.GET("/accounts/:accountID/items/:itemID", d.BiliWorkshop.AdminAccountItemDetail)
		wsAdmin.POST("/accounts/:accountID/order-lines", d.BiliWorkshop.AdminAccountOrderLines)
		wsAdmin.GET("/products/:productID/skus", d.BiliWorkshop.AdminMallSkus)
		wsAdmin.PUT("/products/:productID/bindings/item", d.BiliWorkshop.AdminBindItem)
		// 兑换统计：全部兑换输入 / 被禁用用户 / 解除与禁用（仅超管）。
		wsAdmin.GET("/redeem/stats", d.BiliWorkshop.AdminRedeemStats)
		wsAdmin.GET("/redeem/attempts", d.BiliWorkshop.AdminRedeemAttempts)
		wsAdmin.GET("/redeem/guards", d.BiliWorkshop.AdminRedeemGuards)
		wsAdmin.POST("/redeem/guards/:userID/reset", d.BiliWorkshop.AdminRedeemReset)
		wsAdmin.POST("/redeem/guards/:userID/block", d.BiliWorkshop.AdminRedeemBlock)
		// 订单兑换管理：全局兑换记录与单条兑换的完整流程。
		wsAdmin.GET("/redemptions", d.BiliWorkshop.AdminRedemptions)
		wsAdmin.GET("/redemptions/:id", d.BiliWorkshop.AdminRedemption)
		wsAdmin.GET("/binding-counts", d.BiliWorkshop.AdminBindingCounts)
		// MCP（个人访问令牌 + mall:workshop:import）可以浏览、预览、导入；会拿商家的B站登录去请求B站，按用户限流。
		wsImport := middleware.RequireScopeIfPAT(service.ScopeWorkshopImport)
		wsLimit := middleware.RateLimitByUser("bili-workshop-browse", 60, time.Minute)
		workshop.GET("/merchants/:merchantID/sources", wsImport, d.BiliWorkshop.Sources)
		workshop.GET("/merchants/:merchantID/items", wsImport, wsLimit, d.BiliWorkshop.Items)
		workshop.GET("/merchants/:merchantID/items/:itemID", wsImport, wsLimit, d.BiliWorkshop.ItemDetail)
		workshop.GET("/merchants/:merchantID/items/:itemID/import-preview", wsImport, wsLimit, d.BiliWorkshop.ImportPreview)
		workshop.POST("/merchants/:merchantID/import", wsImport, d.BiliWorkshop.Import)
		workshop.GET("/merchants/:merchantID/redemptions", d.BiliWorkshop.MerchantRedemptions)
		// 商家自助绑定：店主 / 管理员只能用本店登记的B站店铺绑定本店商品，员工只读（校验在 service）。
		// 跨店代售绑定仍只走上面的 /super。
		bind := workshop.Group("/products/:productID/bind")
		bind.GET("", d.BiliWorkshop.MerchantBindContext)
		bind.GET("/bindings", d.BiliWorkshop.MerchantProductBindings)
		bind.GET("/skus", d.BiliWorkshop.MerchantMallSkus)
		bind.PUT("/item", d.BiliWorkshop.MerchantBindItem)
		bind.DELETE("/bindings/:bindingID", d.BiliWorkshop.MerchantUnbind)
		bind.GET("/accounts/:accountID/items", d.BiliWorkshop.MerchantAccountItems)
		bind.GET("/accounts/:accountID/items/:itemID", d.BiliWorkshop.MerchantAccountItemDetail)
		bind.POST("/accounts/:accountID/order-lines", d.BiliWorkshop.MerchantAccountOrderLines)
		bind.POST("/accounts/:accountID/check", d.BiliWorkshop.MerchantCheckAccount)
		mallShop := mallPub.Group("")
		mallShop.Use(middleware.RequireScopeIfOAuth("mall:shop"))
		// 商城浏览免登录：这些只读接口与当前用户无关（商品、分类、店铺、FAQ、评价、
		// 增项、表单预览、价格试算），挂在不经过登录中间件的分组上，访客也能逛。
		// 加购物车、下单、兑换、写评价等仍留在 secured 分组，必须登录。
		mallGuest := api.Group("/mall")
		mallGuest.GET("/shop", d.MallMerchant.PublicShop)
		mallGuest.GET("/merchants", d.MallMerchant.PublicList)
		shopProd := mallGuest.Group("/merchants/:shopCode/products")
		shopProd.GET("/:code", d.MallProduct.PublicGet)
		shopProd.GET("/:code/full", d.MallProduct.PublicFull)
		shopProd.GET("/:code/bili-qr", d.MallProduct.PublicBiliQR)
		shopProd.GET("/:code/qa", d.MallQA.PublicListByCode)
		shopProd.GET("/:code/reviews", d.MallQA.PublicListReviewsByCode)
		mallShop.POST("/merchants/:shopCode/products/:code/reviews", d.MallQA.Submit)
		// 当前用户与商品：每人限购、已买件数、已有的规格（商品页「已达限购」「已领取」）
		mallShop.GET("/merchants/:shopCode/products/:code/my-purchase", d.MallProduct.MyPurchase)
		shopProd.GET("/:code/forms-preview", d.MallForm.PreviewByCodes)
		shopProd.GET("/:code/addons", d.MallAddon.PublicListByProductCode)
		mallGuest.GET("/merchants/:shopCode", d.MallMerchant.PublicGetByCode)
		mallGuest.GET("/categories", d.MallCategory.PublicList)
		mallGuest.GET("/products", d.MallProduct.PublicList)
		mallGuest.GET("/products/by-id/:id", d.MallProduct.PublicGetByID)
		mallGuest.GET("/products/:code", d.MallProduct.PublicGet)
		mallGuest.GET("/products/:code/full", d.MallProduct.PublicFull)
		// 绑定了B站商品的商品：B站购买二维码（开了「仅在B站购买」时商品页不显示付款）
		mallGuest.GET("/products/:code/bili-qr", d.MallProduct.PublicBiliQR)
		mallShop.GET("/products/:code/my-purchase", d.MallProduct.MyPurchase)

		mallGuest.GET("/products/:code/qa", d.MallQA.PublicListByCode)
		mallGuest.GET("/products/:code/reviews", d.MallQA.PublicListReviewsByCode)
		mallShop.POST("/products/:code/reviews", d.MallQA.Submit)
		mallShop.DELETE("/reviews/:reviewId", d.MallQA.DeleteAsAuthor)
		mallGuest.GET("/products/:code/forms-preview", d.MallForm.PreviewByCodes)
		mallGuest.GET("/products/:code/addons", d.MallAddon.PublicListByProductCode)
		mallGuest.POST("/orders/preview", d.MallOrder.Preview)
		mallShop.POST("/orders", d.MallOrder.Create)
		mallShop.POST("/orders/batch", d.MallOrder.CreateBatch)
		mallShop.GET("/online-payment/options", d.OnlinePayment.Options)
		secured.GET("/mall/online-payment/access", middleware.RequireScopeIfOAuth("mall:shop"), d.OnlinePayment.Access)
		secured.GET("/admin/mall/online-payment/settings", middleware.RequireSuperAdmin(d.DB), d.OnlinePayment.Settings)
		secured.PUT("/admin/mall/online-payment/settings", middleware.RequireSuperAdmin(d.DB), d.OnlinePayment.SaveSettings)
		mallShop.POST("/online-payments", d.OnlinePayment.Create)
		mallShop.GET("/online-payments/:code", d.OnlinePayment.Get)
		mallShop.POST("/online-payments/:code/refresh", d.OnlinePayment.Refresh)
		mallShop.POST("/online-payments/:code/cancel", d.OnlinePayment.Cancel)
		secured.GET("/mall/orders/:code/online-payment", middleware.RequireScopeIfOAuth("mall:shop"), d.OnlinePayment.OrderRecord)
		paymentAdmin := secured.Group("/admin/mall/payment-gateways", middleware.RequireSuperAdmin(d.DB))
		paymentAdmin.GET("", d.OnlinePayment.Gateways)
		paymentAdmin.POST("", d.OnlinePayment.SaveGateway)
		paymentAdmin.PUT("/:id", d.OnlinePayment.SaveGateway)
		secured.PUT("/admin/mall/merchants/:id/online-payment", middleware.RequireSuperAdmin(d.DB), d.OnlinePayment.Authorize)
		// 免费领取：0 元规格一键下单
		mallShop.POST("/orders/free-claim", middleware.RateLimitByUser("mall-free-claim", 30, time.Minute), d.MallOrder.ClaimFree)
		secured.GET("/me/orders", middleware.RequireScopeIfOAuth("mall:shop"), d.MallOrder.MyList)
		mallShop.GET("/orders/:code", d.MallOrder.Get)

		mallFiles := mallPub.Group("")
		mallFiles.Use(middleware.RequireScopeIfOAuth("mall:files"))
		// 虚拟礼物附件由服务端逐次嵌水印后流式输出：按用户限流，并发由 handler 内的闸门控制（NV-64）。
		mallFiles.GET("/attachments/:id/download",
			middleware.RateLimitByUser("mall-attachment-download", attachmentDownloadPerMinute, time.Minute),
			d.MallContent.Download)
		mallFiles.GET("/orders/:code/assets", d.MallOrder.ListAssets)
		mallFiles.POST("/orders/:code/gift/prepare", middleware.RateLimitByUser("mall-gift-prepare", 10, time.Minute), d.VirtualGift.Prepare)
		mallFiles.GET("/orders/:code/gift/status", d.VirtualGift.Status)
		mallFiles.GET("/gift/download", d.VirtualGift.Download)
		mallFiles.GET("/orders/:code/apps", d.MallApp.BuyerBundle)
		mallFiles.GET("/orders/:code/apps/assets/:assetId/download", d.MallApp.BuyerDownload)
		// 大安装包按点击签发短期 S3 链接并记账；本地文件走商城 artifacts 地址。
		mallFiles.GET("/orders/:code/apps/assets/:assetId/link", d.MallApp.BuyerDownloadLink)
		mallFiles.POST("/orders/:code/apps/assets/:assetId/link", d.MallApp.BuyerDownloadLink)
		// 按授权下载（商品页）：有有效授权即可，不要求订单——后台手动发放的用户也能拿到安装包。
		mallFiles.GET("/apps/:code/installers", d.MallApp.EntitledInstallers)
		mallFiles.GET("/apps/:code/installers/:assetId/link", d.MallApp.EntitledInstallerLink)
		mallFiles.POST("/apps/:code/installers/:assetId/link", d.MallApp.EntitledInstallerLink)
		deckClient := mallFiles.Group("")
		deckClient.Use(middleware.RequireVtubeDeckDesktopClient())
		deckClient.GET("/me/deck-plugins", d.MallDeckPlugin.ListBuyer)
		deckClient.POST("/me/deck-plugins/verify", d.MallDeckPlugin.Verify)
		deckClient.GET("/orders/:code/deck-plugin", d.MallDeckPlugin.BuyerDownload)
		// 管理员侧：水印解析（取文件末尾 64KB 即可还原 payload + 关联用户/订单）
		// 解码会把上传的整张图 / 整段视频读进内存再做多路校验：按用户限流 + 全站并发闸门（NV-52、NV-65）。
		secured.POST("/admin/virtual-gift/decode",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			middleware.RateLimitByUser("virtual-gift-decode", watermarkDecodePerMinute, time.Minute),
			watermarkDecodeGate.Middleware(),
			d.VirtualGift.DecodeWatermark)
		// 解析能力查询（ffmpeg 是否可用、上传上限等）
		secured.GET("/admin/virtual-gift/capabilities",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			d.VirtualGift.Capabilities)
		// 物流（用户侧）：缓存读取 + 手动刷新（带冷却）
		mallShop.GET("/orders/:code/shipment", d.MallOrder.GetShipment)
		mallShop.POST("/orders/:code/shipment/refresh", d.MallOrder.UserRefreshShipment)

		mallShop.GET("/orders/:code/forms", d.MallForm.MyListEntries)
		mallShop.GET("/orders/:code/forms/summary", d.MallForm.MySummary)
		mallShop.PUT("/orders/:code/forms/:entryId", d.MallForm.SubmitEntry)

		mallShop.GET("/orders/:code/address-changes", d.OrderAddress.MyList)
		mallShop.POST("/orders/:code/address-changes", d.OrderAddress.MyCreate)
		mallShop.POST("/orders/:code/address-changes/:id/cancel", d.OrderAddress.MyCancel)
		mallShop.PUT("/orders/:code/address", d.OrderAddress.MySetAddress)
		mallShop.PUT("/orders/:code/gift-address", d.OrderAddress.MyGiftSetAddress)

		// 用户侧：地址簿 + 标签
		addrMe := secured.Group("/me/addresses")
		addrMe.GET("", d.UserAddress.List)
		addrMe.POST("", d.UserAddress.Create)
		addrMe.PUT("/:id", d.UserAddress.Update)
		addrMe.DELETE("/:id", d.UserAddress.Delete)
		addrMe.POST("/:id/default", d.UserAddress.SetDefault)
		addrMe.POST("/parse", d.UserAddress.Parse)

		labelMe := secured.Group("/me/address-labels")
		labelMe.GET("", d.UserAddress.ListLabels)
		labelMe.POST("", d.UserAddress.CreateLabel)
		labelMe.PUT("/:id", d.UserAddress.UpdateLabel)
		labelMe.DELETE("/:id", d.UserAddress.DeleteLabel)

		// === 购物车（用户侧：仅鉴权；OAuth 需 mall:shop） ===
		cartMe := secured.Group("/me/cart")
		cartMe.Use(middleware.RequireScopeIfOAuth("mall:shop"))
		cartMe.GET("", d.Cart.MyList)
		cartMe.POST("/items", d.Cart.Add)
		cartMe.PUT("/payment", d.Cart.SetPayment)
		cartMe.PUT("/items/:id", d.Cart.SetQty)
		cartMe.DELETE("/items/:id", d.Cart.Remove)
		cartMe.DELETE("", d.Cart.Clear)

		// === 购物车（管理员：cart:admin:read） ===
		cartAdmin := secured.Group("/admin/carts")
		cartAdmin.Use(middleware.RequirePerm(d.DB, "cart:admin:read"))
		cartAdmin.GET("", d.Cart.AdminListUsers)
		cartAdmin.GET("/users/:userId", d.Cart.AdminGetUserCart)
		cartAdmin.DELETE("/items/:id", d.Cart.AdminRemoveItem)

		// === Mall: 管理后台 ===
		// 当前店铺（需 X-Merchant-Id）
		shopAdmin := secured.Group("/admin/mall/shop")
		shopAdmin.GET("/online-payment", middleware.RequirePerm(d.DB, "mall:merchant:read"), d.OnlinePayment.ShopConfig)
		shopAdmin.PUT("/online-payment", middleware.RequirePerm(d.DB, "mall:merchant:write"), d.OnlinePayment.SaveShopConfig)
		shopAdmin.GET("/online-payment/settlements", middleware.RequirePerm(d.DB, "mall:merchant:read"), d.OnlinePayment.Settlements)
		shopAdmin.GET("",
			middleware.RequirePerm(d.DB, "mall:merchant:read"),
			d.MallMerchant.AdminGetShop)
		shopAdmin.PUT("",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			d.MallMerchant.AdminUpdateShop)
		shopAdmin.GET("/members",
			middleware.RequirePerm(d.DB, "mall:merchant:read"),
			d.MallMerchant.AdminListShopMembers)
		shopAdmin.POST("/members",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			d.MallMerchant.AdminAddShopMember)
		shopAdmin.DELETE("/members/:userId",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			d.MallMerchant.AdminRemoveShopMember)
		shopAdmin.GET("/offline-phrases",
			middleware.RequirePerm(d.DB, "mall:merchant:read"),
			d.MallMerchant.ListOfflinePhrases)
		shopAdmin.POST("/offline-phrases",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			d.MallMerchant.CreateOfflinePhrase)
		shopAdmin.PATCH("/offline-phrases/:phraseId",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			d.MallMerchant.UpdateOfflinePhrase)
		shopAdmin.DELETE("/offline-phrases/:phraseId",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			d.MallMerchant.DeleteOfflinePhrase)

		merchAdmin := secured.Group("/admin/mall/merchants")
		merchAdmin.GET("",
			middleware.RequirePerm(d.DB, "mall:merchant:read"),
			d.MallMerchant.AdminList)
		merchAdmin.POST("",
			middleware.RequireSuperAdmin(d.DB),
			d.MallMerchant.AdminCreate)
		merchAdmin.GET("/:id",
			middleware.RequirePerm(d.DB, "mall:merchant:read"),
			middleware.MallMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallMerchant.AdminGet)
		merchAdmin.PUT("/:id",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			middleware.MallMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallMerchant.AdminUpdate)
		merchAdmin.PUT("/:id/enabled",
			middleware.RequireSuperAdmin(d.DB),
			d.MallMerchant.AdminSetEnabled)
		// 前台隐藏：店铺照常营业，只是不出现在店铺列表 / 大厅 / 搜索 / 分类里。
		merchAdmin.PUT("/:id/hidden",
			middleware.RequireSuperAdmin(d.DB),
			d.MallMerchant.AdminSetHidden)
		merchAdmin.GET("/:id/members",
			middleware.RequirePerm(d.DB, "mall:merchant:read"),
			middleware.MallMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallMerchant.ListMembers)
		merchAdmin.POST("/:id/members",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			middleware.MallMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallMerchant.AddMember)
		merchAdmin.DELETE("/:id/members/:userId",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			middleware.MallMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallMerchant.RemoveMember)
		merchAdmin.POST("/:id/transfer",
			middleware.RequirePerm(d.DB, "mall:merchant:write"),
			middleware.MallMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallMerchant.Transfer)

		// 商品分类（全局）：读任意商城权限；写仅超管
		catAdmin := secured.Group("/admin/mall/categories")
		catAdmin.GET("",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			d.MallCategory.AdminList)
		catAdmin.POST("",
			middleware.RequireScopeIfPAT(service.ScopeCategoryManage),
			middleware.RequireSuperAdmin(d.DB),
			d.MallCategory.AdminCreate)
		catAdmin.PUT("/:id",
			middleware.RequireScopeIfPAT(service.ScopeCategoryManage),
			middleware.RequireSuperAdmin(d.DB),
			d.MallCategory.AdminUpdate)
		catAdmin.PUT("/:id/status",
			middleware.RequireScopeIfPAT(service.ScopeCategoryManage),
			middleware.RequireSuperAdmin(d.DB),
			d.MallCategory.AdminSetStatus)
		catAdmin.PUT("/:id/super-only",
			middleware.RequireScopeIfPAT(service.ScopeCategoryManage),
			middleware.RequireSuperAdmin(d.DB),
			d.MallCategory.AdminSetSuperOnly)
		catAdmin.POST("/reorder",
			middleware.RequireScopeIfPAT(service.ScopeCategoryManage),
			middleware.RequireSuperAdmin(d.DB),
			d.MallCategory.AdminReorder)
		catAdmin.DELETE("/:id",
			middleware.RequireScopeIfPAT(service.ScopeCategoryManage),
			middleware.RequireSuperAdmin(d.DB),
			d.MallCategory.AdminDelete)

		// 商品 + 规格树 + SKU：用 ProductMerchantGuard 通过 product 反查 merchant

		pAdmin := secured.Group("/admin/mall/products")
		pAdmin.GET("",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			d.MallProduct.AdminList)
		pAdmin.POST("",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			d.MallProduct.AdminCreate)
		pAdmin.GET("/:id",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallProduct.AdminGet)
		pAdmin.PUT("/:id",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.AdminUpdate)
		pAdmin.PUT("/:id/hidden",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.AdminSetHidden)
		pAdmin.PUT("/:id/status",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.AdminSetStatus)
		// 上架清单：还差什么才能上架、每个 SKU 能不能卖（商品页清单卡、上架对话框、MCP listing_check）
		pAdmin.GET("/:id/readiness",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallProduct.AdminReadiness)
		// 上架审核：商家查看最近一次申请（含驳回原因）、撤回待审核的申请
		pAdmin.GET("/:id/listing-review",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallProduct.AdminListingReview)
		pAdmin.POST("/:id/listing-review/withdraw",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.AdminWithdrawListing)
		pAdmin.DELETE("/:id",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.AdminDelete)

		// 规格轴
		pAdmin.GET("/:id/spec-axes",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallProduct.ListAxes)
		pAdmin.POST("/:id/spec-axes",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.AddAxis)
		pAdmin.PUT("/:id/spec-axes/:axisId",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.UpdateAxis)
		pAdmin.PUT("/:id/spec-axes/:axisId/enabled",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.SetAxisEnabled)
		pAdmin.DELETE("/:id/spec-axes/:axisId",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.DeleteAxis)

		// 规格选项
		pAdmin.GET("/:id/spec-axes/:axisId/options",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallProduct.ListOptions)
		pAdmin.POST("/:id/spec-axes/:axisId/options",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.AddOption)
		pAdmin.PUT("/:id/spec-axes/:axisId/options/:optionId",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.UpdateOption)
		pAdmin.PUT("/:id/spec-axes/:axisId/options/:optionId/enabled",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.SetOptionEnabled)
		pAdmin.DELETE("/:id/spec-axes/:axisId/options/:optionId",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallProduct.DeleteOption)

		// SKU
		pAdmin.GET("/:id/skus",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallSku.ListByProduct)
		pAdmin.POST("/:id/skus",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.Create)
		pAdmin.POST("/:id/skus/rebuild",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.Rebuild)
		pAdmin.PUT("/:id/skus/bulk",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.BulkUpdateRows)
		pAdmin.PUT("/:id/skus/bulk-status",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.BulkSetStatus)
		pAdmin.PUT("/:id/skus/bulk-stock",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.BulkSetStock)
		pAdmin.PUT("/:id/skus/bulk-prices",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.BulkSetPrices)
		pAdmin.GET("/:id/skus/:skuId",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallSku.Get)
		pAdmin.PUT("/:id/skus/:skuId",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.Update)
		pAdmin.PUT("/:id/skus/:skuId/stock",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.SetStock)
		pAdmin.PUT("/:id/skus/:skuId/prices",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.SetPrices)
		pAdmin.PUT("/:id/skus/:skuId/offline-trade",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.SetOfflineTrade)
		pAdmin.DELETE("/:id/skus/:skuId",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallSku.Delete)

		// SKU 表单 schema
		pAdmin.GET("/:id/skus/:skuId/form",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallForm.AdminGetSkuForm)
		pAdmin.PUT("/:id/skus/:skuId/form",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallForm.AdminPutSkuForm)
		pAdmin.DELETE("/:id/skus/:skuId/form",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallForm.AdminDeleteSkuForm)
		// 增项选项表单 schema
		pAdmin.GET("/:id/addons/:addonId/options/:optionId/form",
			middleware.RequirePerm(d.DB, "mall:product:read"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionRead),
			d.MallForm.AdminGetAddonForm)
		pAdmin.PUT("/:id/addons/:addonId/options/:optionId/form",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallForm.AdminPutAddonForm)
		pAdmin.DELETE("/:id/addons/:addonId/options/:optionId/form",
			middleware.RequirePerm(d.DB, "mall:product:write"),
			middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			d.MallForm.AdminDeleteAddonForm)

		// === 内容区：媒体 / 参数 / 交付 / 附件 ===
		mallContent := func(action string) []gin.HandlerFunc {
			return []gin.HandlerFunc{
				middleware.RequirePerm(d.DB, "mall:product:"+contentPermAction(action)),
				middleware.MallProductMerchantGuard(d.DB, "id", action),
			}
		}
		// 媒体
		pAdmin.GET("/:id/media", append(mallContent(middleware.MallActionRead), d.MallContent.ListMedia)...)
		pAdmin.POST("/:id/media", append(mallContent(middleware.MallActionWrite), d.MallContent.AddMedia)...)
		pAdmin.PUT("/:id/media/:mediaId", append(mallContent(middleware.MallActionWrite), d.MallContent.UpdateMedia)...)
		pAdmin.DELETE("/:id/media/:mediaId", append(mallContent(middleware.MallActionWrite), d.MallContent.DeleteMedia)...)
		// 参数
		pAdmin.GET("/:id/attributes", append(mallContent(middleware.MallActionRead), d.MallContent.ListAttributes)...)
		pAdmin.POST("/:id/attributes", append(mallContent(middleware.MallActionWrite), d.MallContent.AddAttribute)...)
		pAdmin.PUT("/:id/attributes/:attrId", append(mallContent(middleware.MallActionWrite), d.MallContent.UpdateAttribute)...)
		pAdmin.DELETE("/:id/attributes/:attrId", append(mallContent(middleware.MallActionWrite), d.MallContent.DeleteAttribute)...)
		// 交付流程
		pAdmin.GET("/:id/delivery-steps", append(mallContent(middleware.MallActionRead), d.MallContent.ListSteps)...)
		pAdmin.POST("/:id/delivery-steps", append(mallContent(middleware.MallActionWrite), d.MallContent.AddStep)...)
		pAdmin.PUT("/:id/delivery-steps/:stepId", append(mallContent(middleware.MallActionWrite), d.MallContent.UpdateStep)...)
		pAdmin.DELETE("/:id/delivery-steps/:stepId", append(mallContent(middleware.MallActionWrite), d.MallContent.DeleteStep)...)
		// 附件
		pAdmin.GET("/:id/attachments", append(mallContent(middleware.MallActionRead), d.MallContent.ListAttachments)...)
		pAdmin.POST("/:id/attachments", append(mallContent(middleware.MallActionWrite), d.MallContent.AddAttachment)...)
		pAdmin.PUT("/:id/attachments/:attId", append(mallContent(middleware.MallActionWrite), d.MallContent.UpdateAttachment)...)
		pAdmin.DELETE("/:id/attachments/:attId", append(mallContent(middleware.MallActionWrite), d.MallContent.DeleteAttachment)...)
		pAdmin.GET("/:id/deck-plugin", append(mallContent(middleware.MallActionRead), d.MallDeckPlugin.List)...)
		pAdmin.POST("/:id/deck-plugin", append(mallContent(middleware.MallActionWrite), d.MallDeckPlugin.Upload)...)
		pAdmin.POST("/:id/deck-plugin/cover", append(mallContent(middleware.MallActionWrite), d.MallDeckPlugin.SyncCover)...)
		pAdmin.DELETE("/:id/deck-plugin", append(mallContent(middleware.MallActionWrite), d.MallDeckPlugin.Delete)...)
		pAdmin.GET("/:id/app-releases", append(mallContent(middleware.MallActionRead), d.MallApp.List)...)
		pAdmin.POST("/:id/app-releases", append(mallContent(middleware.MallActionWrite), d.MallApp.CreateRelease)...)
		pAdmin.PUT("/:id/app-releases/:releaseId", append(mallContent(middleware.MallActionWrite), d.MallApp.UpdateRelease)...)
		pAdmin.DELETE("/:id/app-releases/:releaseId", append(mallContent(middleware.MallActionWrite), d.MallApp.DeleteRelease)...)
		pAdmin.POST("/:id/app-releases/:releaseId/assets", append(mallContent(middleware.MallActionWrite), d.MallApp.AddAsset)...)
		pAdmin.DELETE("/:id/app-assets/:assetId", append(mallContent(middleware.MallActionWrite), d.MallApp.DeleteAsset)...)
		// 旧包清理：保留最近几个版本、是否自动清理；预览会删哪些；立即清理
		pAdmin.GET("/:id/app-retention", append(mallContent(middleware.MallActionRead), d.MallApp.Retention)...)
		pAdmin.PUT("/:id/app-retention", append(mallContent(middleware.MallActionWrite), d.MallApp.UpdateRetention)...)
		pAdmin.GET("/:id/app-retention/preview", append(mallContent(middleware.MallActionRead), d.MallApp.PrunePreview)...)
		pAdmin.POST("/:id/app-retention/prune", append(mallContent(middleware.MallActionWrite), d.MallApp.PruneNow)...)
		// 增量补丁发布（Unity 发布工具）：需要 mall:app-publish；文件分块上传（16 MiB / 块，避开 CDN 单请求上限）。
		appPublish := func(extra ...gin.HandlerFunc) []gin.HandlerFunc {
			return append([]gin.HandlerFunc{
				middleware.RequirePerm(d.DB, "mall:app-publish"),
				middleware.MallProductMerchantGuard(d.DB, "id", middleware.MallActionWrite),
			}, extra...)
		}
		appChunkRL := middleware.RateLimitByUser("app-patch-chunk", 600, time.Minute)
		pAdmin.POST("/:id/app-blobs/missing", appPublish(d.MallAppPatch.MissingBlobs)...)
		pAdmin.POST("/:id/app-blobs/uploads", appPublish(d.MallAppPatch.InitBlobUpload)...)
		pAdmin.GET("/:id/app-blobs/uploads/:uploadId", appPublish(d.MallAppPatch.GetBlobUpload)...)
		pAdmin.PUT("/:id/app-blobs/uploads/:uploadId/chunks/:idx", appPublish(appChunkRL, d.MallAppPatch.PutBlobChunk)...)
		pAdmin.POST("/:id/app-blobs/uploads/:uploadId/complete", appPublish(d.MallAppPatch.CompleteBlobUpload)...)
		pAdmin.POST("/:id/app-blobs/uploads/:uploadId/urls", appPublish(d.MallAppPatch.SignBlobChunks)...)
		pAdmin.PUT("/:id/app-releases/:releaseId/manifests/:target/:arch", appPublish(d.MallAppPatch.PutManifest)...)
		pAdmin.POST("/:id/app-releases/:releaseId/assets/from-blob", appPublish(d.MallAppPatch.AddAssetFromBlob)...)
		// 商品赠送：店铺所有者 / 管理员（本店商品）与超管把商品送给某个用户（永久 / 按时长），生成赠送订单，可撤销。
		giftRoute := func(action string) []gin.HandlerFunc {
			return []gin.HandlerFunc{
				middleware.RequirePerm(d.DB, "mall:gift:"+contentPermAction(action)),
				middleware.MallProductMerchantGuard(d.DB, "id", action),
			}
		}
		pAdmin.GET("/:id/gifts", append(giftRoute(middleware.MallActionRead), d.MallGift.List)...)
		pAdmin.GET("/:id/gifts/users", append(giftRoute(middleware.MallActionWrite), d.MallGift.Users)...)
		pAdmin.POST("/:id/gifts", append(giftRoute(middleware.MallActionWrite), d.MallGift.Create)...)
		pAdmin.POST("/:id/gifts/:giftId/revoke", append(giftRoute(middleware.MallActionWrite), d.MallGift.Revoke)...)
		// 授权发放：授权用户列表 / 入账流水 / 手动发放与收回（仅应用程序分类商品）。
		pAdmin.GET("/:id/app-entitlements", append(mallContent(middleware.MallActionRead), d.MallApp.ListAppEntitlements)...)
		pAdmin.GET("/:id/app-entitlements/users", append(mallContent(middleware.MallActionWrite), d.MallApp.SearchAppGrantUsers)...)
		pAdmin.GET("/:id/app-entitlements/:userId/grants", append(mallContent(middleware.MallActionRead), d.MallApp.ListAppGrants)...)
		pAdmin.POST("/:id/app-entitlements/grants", append(mallContent(middleware.MallActionWrite), d.MallApp.ManualAppGrant)...)
		pAdmin.DELETE("/:id/app-entitlements/grants/:grantId", append(mallContent(middleware.MallActionWrite), d.MallApp.RevokeManualAppGrant)...)
		// 撤销 / 恢复通过下单获得的授权（订单本身不变）
		pAdmin.POST("/:id/app-entitlements/grants/:grantId/suspend", append(mallContent(middleware.MallActionWrite), d.MallApp.SuspendOrderAppGrant)...)
		pAdmin.POST("/:id/app-entitlements/grants/:grantId/restore", append(mallContent(middleware.MallActionWrite), d.MallApp.RestoreOrderAppGrant)...)
		pAdmin.GET("/:id/oauth", append(mallContent(middleware.MallActionRead), d.OAuth.GetProductOAuth)...)
		pAdmin.POST("/:id/oauth", append(mallContent(middleware.MallActionWrite), d.OAuth.CreateProductOAuth)...)
		pAdmin.PUT("/:id/oauth", append(mallContent(middleware.MallActionWrite), d.OAuth.UpdateProductOAuth)...)
		// 应用设备管理：全局 / 单用户设备上限、设备列表与撤销登录。超管全部，商家成员限本商家商品。
		pAdmin.PUT("/:id/devices/limit", append(mallContent(middleware.MallActionWrite), d.OAuth.SetAppDeviceLimit)...)
		// 应用的用户、设备与占用只给超管：商家与应用店主看不到自己应用的用户（2026-10-11）；全局上限仍由商家设置。
		superOnly := middleware.RequireSuperAdmin(d.DB)
		pAdmin.GET("/:id/devices/users", superOnly, d.OAuth.AppDeviceUsers)
		pAdmin.GET("/:id/devices/users/:userId", superOnly, d.OAuth.AppDeviceUser)
		pAdmin.GET("/:id/devices/online", superOnly, d.OAuth.OnlineDevices)
		pAdmin.PUT("/:id/devices/users/:userId/limit", superOnly, d.OAuth.SetUserDeviceLimit)
		pAdmin.GET("/:id/devices/users/:userId/sessions", superOnly, d.OAuth.UserDeviceSessions)
		pAdmin.DELETE("/:id/devices/sessions/:sessionId", superOnly, d.OAuth.EndDeviceSession)
		// QA 商家作答（mall:product:write 即可，不另开权限）
		// FAQ：管理员预设问答（不再支持用户提问）
		pAdmin.GET("/:id/qa", append(mallContent(middleware.MallActionRead), d.MallQA.AdminListFAQ)...)
		pAdmin.POST("/:id/qa", append(mallContent(middleware.MallActionWrite), d.MallQA.CreateFAQ)...)
		pAdmin.PUT("/:id/qa/:qaId", append(mallContent(middleware.MallActionWrite), d.MallQA.UpdateFAQ)...)
		pAdmin.DELETE("/:id/qa/:qaId", append(mallContent(middleware.MallActionWrite), d.MallQA.DeleteQA)...)
		// 评价：商家回复（write）
		pAdmin.POST("/:id/reviews/:reviewId/reply", append(mallContent(middleware.MallActionWrite), d.MallQA.Reply)...)

		// 增项组 / 选项（管理）
		pAdmin.GET("/:id/addons", append(mallContent(middleware.MallActionRead), d.MallAddon.AdminList)...)
		pAdmin.POST("/:id/addons", append(mallContent(middleware.MallActionWrite), d.MallAddon.AdminAddAddon)...)
		pAdmin.PUT("/:id/addons/:addonId", append(mallContent(middleware.MallActionWrite), d.MallAddon.AdminUpdateAddon)...)
		pAdmin.DELETE("/:id/addons/:addonId", append(mallContent(middleware.MallActionWrite), d.MallAddon.AdminDeleteAddon)...)
		pAdmin.GET("/:id/addons/:addonId/options", append(mallContent(middleware.MallActionRead), d.MallAddon.AdminListOptions)...)
		pAdmin.POST("/:id/addons/:addonId/options", append(mallContent(middleware.MallActionWrite), d.MallAddon.AdminAddOption)...)
		pAdmin.PUT("/:id/addons/:addonId/options/:optionId", append(mallContent(middleware.MallActionWrite), d.MallAddon.AdminUpdateOption)...)
		pAdmin.DELETE("/:id/addons/:addonId/options/:optionId", append(mallContent(middleware.MallActionWrite), d.MallAddon.AdminDeleteOption)...)

		// 订单管理（即时扣款，无报价/退款流程）
		secured.GET("/admin/mall/orders",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			d.MallOrder.AdminList)
		secured.GET("/admin/mall/orders/export.csv",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			d.MallOrder.AdminExportCSV)
		secured.GET("/admin/mall/orders/:code",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			d.MallOrder.AdminGet)
		secured.PUT("/admin/mall/orders/:code/status",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.MallOrder.AdminSetStatus)

		// 管理员发货 / 物流刷新
		secured.POST("/admin/mall/orders/:code/dispatch",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.MallOrder.AdminDispatch)
		secured.GET("/admin/mall/orders/:code/forms",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			d.MallForm.AdminListEntries)
		secured.PUT("/admin/mall/orders/:code/shipment",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.MallOrder.AdminUpdateShipment)
		secured.POST("/admin/mall/orders/:code/shipment/refresh",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.MallOrder.AdminRefreshShipment)
		secured.POST("/admin/mall/orders/shipment/refresh-batch",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.MallOrder.AdminBatchRefresh)
		secured.GET("/admin/mall/shipments",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			d.MallOrder.AdminListShipments)
		secured.POST("/admin/mall/shipments/import",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.MallOrder.AdminImportShipments)

		// 管理员/商家：审批改址申请
		secured.GET("/admin/mall/orders/:code/address-changes",
			middleware.RequirePerm(d.DB, "mall:order:read"),
			d.OrderAddress.AdminList)
		// 管理员后台：直接修改订单收货地址（仅此订单生效）
		secured.PUT("/admin/mall/orders/:code/address",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.OrderAddress.AdminSetAddress)
		secured.POST("/admin/mall/orders/:code/address-changes/:id/approve",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.OrderAddress.AdminApprove)
		secured.POST("/admin/mall/orders/:code/address-changes/:id/reject",
			middleware.RequirePerm(d.DB, "mall:order:write"),
			d.OrderAddress.AdminReject)
		secured.POST("/admin/mall/logistics/test",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.MallOrder.AdminTestLogistics)

		// 批量派发礼物订单（管理端）
		giftRead := middleware.RequirePerm(d.DB, "mall:gift:read")
		giftWrite := middleware.RequirePerm(d.DB, "mall:gift:write")
		secured.GET("/admin/mall/gift-batches", giftRead, d.BatchOrder.List)
		secured.POST("/admin/mall/gift-batches", giftWrite, d.BatchOrder.Create)
		secured.GET("/admin/mall/gift-batches/:id", giftRead, d.BatchOrder.Get)
		secured.PUT("/admin/mall/gift-batches/:id", giftWrite, d.BatchOrder.Update)
		secured.DELETE("/admin/mall/gift-batches/:id", giftWrite, d.BatchOrder.Delete)
		secured.POST("/admin/mall/gift-batches/:id/recipients", giftWrite, d.BatchOrder.ImportRecipients)
		secured.PUT("/admin/mall/gift-batches/:id/recipients/:rid", giftWrite, d.BatchOrder.UpdateRecipient)
		secured.DELETE("/admin/mall/gift-batches/:id/recipients/:rid", giftWrite, d.BatchOrder.RemoveRecipient)
		secured.POST("/admin/mall/gift-batches/:id/items", giftWrite, d.BatchOrder.AddItems)
		secured.PUT("/admin/mall/gift-batches/:id/items/:itemId", giftWrite, d.BatchOrder.UpdateItemQty)
		secured.DELETE("/admin/mall/gift-batches/:id/items/:itemId", giftWrite, d.BatchOrder.RemoveItem)
		secured.POST("/admin/mall/gift-batches/:id/publish", giftWrite, d.BatchOrder.Publish)

		// 手机号登录注册 + 阿里云短信认证 + 人机验证（含 AccessKey，专用脱敏接口）。
		// 仅超管本人（NV-08）：服务商账号决定所有账号（含超管）的短信登录与找回；不接受 OAuth / 个人访问令牌。
		secured.GET("/admin/system/settings/sms-auth",
			middleware.RequireSuperAdmin(d.DB),
			d.Auth.GetSMSSettings)
		secured.GET("/admin/system/settings/email-auth", middleware.RequireSuperAdmin(d.DB), d.Auth.GetEmailSettings)
		secured.POST("/admin/system/settings/email-auth/test", middleware.RequireSuperAdmin(d.DB), middleware.NoBodyCapture(), d.Auth.TestEmailSettings)
		secured.PUT("/admin/system/settings/email-auth", middleware.RequireSuperAdmin(d.DB), middleware.NoBodyCapture(), d.Auth.PutEmailSettings)
		secured.PUT("/admin/system/settings/sms-auth",
			middleware.RequireSuperAdmin(d.DB),
			d.Auth.PutSMSSettings)

		// 用户协议与隐私政策：后台编辑，保存即生效（网站与桌面应用读 /legal/:doc）
		secured.GET("/admin/system/legal/:doc", middleware.RequirePerm(d.DB, "setting:read"), d.Legal.AdminGet)
		secured.PUT("/admin/system/legal/:doc", middleware.RequirePerm(d.DB, "setting:write"), d.Legal.AdminPut)
		secured.POST("/admin/system/legal-preview", middleware.RequirePerm(d.DB, "setting:read"), d.Legal.Preview)

		// 系统设置：通用 KV + 物流强类型
		secured.GET("/admin/system/settings/logistics",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.SystemSetting.GetLogistics)
		secured.PUT("/admin/system/settings/logistics",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.SystemSetting.PutLogistics)
		// 地址智能识别（阿里云市场）：凭据打码回显；通用 :key 接口不再开放 address.parser
		secured.GET("/admin/system/settings/address-parser",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.SystemSetting.GetAddressParser)
		secured.PUT("/admin/system/settings/address-parser",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.SystemSetting.PutAddressParser)

		// === 系统自更新（GitHub release → 单二进制热替换） ===
		// 查询走 setting:read；force-check / apply 走 setting:write；
		// 修改策略（含下载镜像地址、自动更新开关）与镜像测速仅超管本人（NV-11）。
		secured.GET("/admin/system/update/status",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.Update.Status)
		secured.POST("/admin/system/update/check",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.Update.Check)
		secured.POST("/admin/system/update/apply",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.Update.Apply)
		secured.GET("/admin/system/update/settings",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.Update.GetSettings)
		secured.PUT("/admin/system/update/settings",
			middleware.RequireSuperAdmin(d.DB),
			d.Update.PutSettings)
		// 国内下载加速：测速选定的 GitHub 镜像源（主动发外网请求；与镜像设置同级，仅超管）
		secured.POST("/admin/system/update/mirror/test",
			middleware.RequireSuperAdmin(d.DB),
			d.Update.TestMirror)

		// === 通用异步任务（SSE 进度推送） ===
		// 读接口：currency:read（admin 角色即可观察进度）；写接口（取消）：currency:adjust（super-admin）
		secured.GET("/admin/tasks",
			middleware.RequirePerm(d.DB, "currency:read"),
			d.AsyncTask.List)
		secured.GET("/admin/tasks/:id",
			middleware.RequirePerm(d.DB, "currency:read"),
			d.AsyncTask.Get)
		secured.GET("/admin/tasks/:id/stream",
			middleware.RequirePerm(d.DB, "currency:read"),
			d.AsyncTask.Stream)
		secured.POST("/admin/tasks/:id/cancel",
			middleware.RequirePerm(d.DB, "currency:adjust"),
			d.AsyncTask.Cancel)

		secured.GET("/admin/system/settings/:key",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.SystemSetting.Get)
		secured.PUT("/admin/system/settings/:key",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.SystemSetting.Put)

		// 评价审核：mall:review:moderate（不限商家）
		secured.PUT("/admin/mall/reviews/:reviewId/status",
			middleware.RequirePerm(d.DB, "mall:review:moderate"),
			d.MallQA.SetStatus)
		secured.DELETE("/admin/mall/reviews/:reviewId",
			middleware.RequirePerm(d.DB, "mall:review:moderate"),
			d.MallQA.DeleteAsModerator)

		// === 公告系统（管理 + 我的） ===
		ann := secured.Group("/announcements")
		ann.GET("", middleware.RequirePerm(d.DB, "announcement:read"), d.Announcement.AdminList)
		ann.GET("/:id", middleware.RequirePerm(d.DB, "announcement:read"), d.Announcement.AdminGet)
		ann.POST("", middleware.RequirePerm(d.DB, "announcement:create"), d.Announcement.Create)
		ann.PUT("/:id", middleware.RequirePerm(d.DB, "announcement:update"), d.Announcement.Update)
		ann.POST("/:id/publish", middleware.RequirePerm(d.DB, "announcement:publish"), d.Announcement.Publish)
		ann.POST("/:id/withdraw", middleware.RequirePerm(d.DB, "announcement:publish"), d.Announcement.Withdraw)
		ann.DELETE("/:id", middleware.RequirePerm(d.DB, "announcement:delete"), d.Announcement.Delete)

		myAnn := secured.Group("/me/announcements")
		myAnn.GET("", d.Announcement.MineList)
		myAnn.GET("/popups", d.Announcement.MinePopups)
		myAnn.GET("/unread-count", d.Announcement.MineUnreadCount)
		myAnn.POST("/:id/read", d.Announcement.MarkRead)

		// === 通知系统 ===
		secured.POST("/notifications/send",
			middleware.RequirePerm(d.DB, "notification:send"),
			d.Notification.Send)

		tpl := secured.Group("/notification-templates")
		tpl.GET("", middleware.RequirePerm(d.DB, "notification:template"), d.Notification.TemplateList)
		tpl.POST("", middleware.RequirePerm(d.DB, "notification:template"), d.Notification.TemplateCreate)
		tpl.PUT("/:id", middleware.RequirePerm(d.DB, "notification:template"), d.Notification.TemplateUpdate)
		tpl.DELETE("/:id", middleware.RequirePerm(d.DB, "notification:template"), d.Notification.TemplateDelete)

		// === 问卷模板库 ===
		qtpl := secured.Group("/mall/questionnaire-templates")
		qtPerm := middleware.RequirePerm(d.DB, "mall:questionnaire:template")
		qtpl.GET("", qtPerm, d.Questionnaire.List)
		qtpl.GET("/:id", qtPerm, d.Questionnaire.Get)
		qtpl.POST("", qtPerm, d.Questionnaire.Create)
		qtpl.PUT("/:id", qtPerm, d.Questionnaire.Update)
		qtpl.DELETE("/:id", qtPerm, d.Questionnaire.Delete)

		myNtf := secured.Group("/me/notifications")
		myNtf.GET("", d.Notification.MineList)
		myNtf.GET("/unread-count", d.Notification.MineUnreadCount)
		myNtf.POST("/read-all", d.Notification.MarkAllRead)
		myNtf.POST("/:id/read", d.Notification.MarkRead)
		myNtf.DELETE("/:id", d.Notification.Delete)

		// 主题外观：首页 Hero 渐变 / 背景图 / 全站主品牌色
		secured.GET("/admin/system/settings/appearance",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.SystemSetting.GetAppearance)
		secured.PUT("/admin/system/settings/appearance",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.SystemSetting.PutAppearance)

		// === 遥测（OpenTelemetry → SigNoz）：可视化配置 + 测试连接（保存即热重载） ===
		// 仅超管本人（NV-05）：能改导出地址的人就能读到采集的数据；测试连接会带上已保存的令牌发往提交的地址。
		secured.GET("/admin/system/settings/telemetry",
			middleware.RequireSuperAdmin(d.DB),
			d.SystemSetting.GetTelemetry)
		secured.PUT("/admin/system/settings/telemetry",
			middleware.RequireSuperAdmin(d.DB),
			d.SystemSetting.PutTelemetry)
		secured.POST("/admin/system/settings/telemetry/test",
			middleware.RequireSuperAdmin(d.DB),
			d.SystemSetting.TestTelemetry)

		// === 频域盲水印（密钥绝不出库；轮换/查询走 setting:write） ===
		secured.GET("/admin/system/settings/watermark",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.Watermark.GetConfig)
		secured.PUT("/admin/system/settings/watermark",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.Watermark.PutConfig)
		secured.GET("/admin/watermark/keys",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.Watermark.ListKeys)
		secured.POST("/admin/watermark/keys/rotate",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.Watermark.RotateKey)
		secured.POST("/admin/watermark/keys/switch-provider",
			middleware.RequirePerm(d.DB, "setting:write"),
			d.Watermark.SwitchProvider)
		secured.POST("/admin/watermark/verify",
			middleware.RequirePerm(d.DB, "setting:read"),
			watermarkDecodeGate.Middleware(),
			d.Watermark.VerifyImage)
		secured.POST("/admin/watermark/verify-aligned",
			middleware.RequirePerm(d.DB, "setting:read"),
			watermarkDecodeGate.Middleware(),
			d.Watermark.VerifyAlignedImage)
		secured.GET("/admin/watermark/audits/:id",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.Watermark.AuditDetail)
		// 明水印预览：传入 VisibleConfig，在合成的渐变图上即时叠水印并以 PNG 返回。
		secured.POST("/admin/watermark/visible/preview",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.Watermark.VisiblePreview)
		// 固定文字水印预览：传入 FixedConfig，在合成渐变图上即时叠水印并以 PNG 返回。
		secured.POST("/admin/watermark/fixed/preview",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.Watermark.FixedPreview)

		// === 前端全站盲水印（截图溯源；与频域水印解耦） ===
		// 登记接口：登录/未登录均可调，用 optional_auth 中间件。
		pwReg := api.Group("/watermark/page")
		pwReg.Use(middleware.OptionalAuth(d.JWT, d.DB))
		// 匿名可调、每个新 token 写一行：按 IP 限流 + 请求体上限（记录保留 90 天，见 PageWatermarkService）（NV-63）。
		pwReg.POST("/register",
			middleware.RateLimitByIP("watermark-page-register", pageWatermarkRegisterPerMinute, time.Minute),
			middleware.MaxBodyBytes(pageWatermarkRegisterMaxBody),
			d.PageWatermark.Register)
		// 后台反查接口：需要 setting:read 权限。
		secured.GET("/admin/watermark/page/lookup",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.PageWatermark.Lookup)
		secured.GET("/admin/watermark/page/audits",
			middleware.RequirePerm(d.DB, "setting:read"),
			d.PageWatermark.ListAudits)

		// 文件元数据 / 上传 / 删除（受登录限制；细粒度由 service 内 scene 配置决定）
		files := secured.Group("/files")
		files.GET("", middleware.RequirePerm(d.DB, "file:read"), d.File.List)
		// 元信息：文件管理员（file:read）或能读这个文件的人（上传组件回显已上传文件）；OAuth 应用仍要 file:read。
		files.GET("/:ref/meta", middleware.RequireScopeIfOAuth("file:read"), d.File.Meta)
		// 应用（OAuth + profile:write）只能上传头像，见 FileHandler.Upload。
		// 个人访问令牌（mall:product:write）能传商品图，见 tokenMayUpload。
		files.POST("", middleware.RequireScopeIfOAuthAny("profile:write", "mall:product:write"), d.File.Upload)
		files.DELETE("/:ref", d.File.Delete)
		// 上传组件的预检规则：任何登录用户都能读自己要上传的场景的类型 / 大小限制（不要求「文件场景」管理权限）。
		secured.GET("/file-upload-rules/:scene", d.File.UploadRules)

		// 客户端直传：签名地址直传 S3（单次 / 分片），完成后登记成文件（见 service/storage_upload.go）。
		uploads := secured.Group("/file-uploads", middleware.RequireScopeIfOAuthAny("profile:write", "mall:product:write"))
		uploads.POST("", d.File.InitDirectUpload)
		uploads.GET("/:id", d.File.GetDirectUpload)
		uploads.DELETE("/:id", d.File.AbortDirectUpload)
		uploads.POST("/:id/parts", d.File.SignUploadParts)
		uploads.PUT("/:id/parts/:n", middleware.RateLimitByUser("file-upload-part", 600, time.Minute), d.File.UploadPartProxy)
		uploads.POST("/:id/complete", d.File.CompleteDirectUpload)
	}

	// 文件下载/预览：放在 secured 之外，鉴权由 scene.Visibility 决定（public 允许匿名）。
	// 路径参数是不可枚举 token（public_id），数值 id 一律 404（见 fileRefValid）。
	api.GET("/files/:ref", d.File.Download)
	// 网页图片批量换签名地址（同下载接口的读权限，按 IP 限流）
	api.POST("/files/urls", middleware.RateLimitByIP("files-sign", 600, time.Minute), d.File.SignURLs)

	// 公开主题外观（首页加载 CSS 变量用，无需鉴权）
	api.GET("/public/appearance", d.SystemSetting.GetPublicAppearance)

	// 桌面端应用内登录的人机验证页：独立小页面（不加载 SPA），见 handler/app_captcha.go。
	r.GET("/app/captcha", d.Auth.CaptchaPage)

	// 商城 MCP（AI agent 用个人访问令牌管理商品 / 订单，见 internal/mcp）：工具在进程内转发给上面这些接口，
	// 所以要在业务路由之后、SPA 兜底之前挂载。目录接口只给网页登录态（商家后台「AI 助手（MCP）」页面）。
	mcpSrv := mcp.New(r, d.DB, d.ApiTokenSvc)
	mcpSrv.Mount(api)
	api.GET("/me/mcp/catalog", middleware.AuthRequired(d.JWT, d.DB), mcpSrv.CatalogHandler)

	// 最后挂载 SPA：业务路由全部注册完后，剩余路径走 NoRoute 兜底
	// （内部对 /api、/swagger、/ws、/healthz 仍返回 404）。
	webfs.MountSPA(r)
}

// buildCORS 把 config.CORS 翻译成 gin-cors 的配置；
// AllowOrigins 走精确匹配，AllowOriginPatterns 走通配符（* 表示任意字符串，不跨越 :// 分隔）。
func buildCORS(c config.CORS, devMode bool) cors.Config {
	methods := c.AllowMethods
	if len(methods) == 0 {
		methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	}
	headers := c.AllowHeaders
	if len(headers) == 0 {
		headers = []string{"Origin", "Content-Type", "Authorization"}
	}
	expose := c.ExposeHeaders
	if len(expose) == 0 {
		expose = []string{"Content-Length"}
	}
	maxAge := time.Duration(c.MaxAgeHour) * time.Hour
	if maxAge <= 0 {
		maxAge = 12 * time.Hour
	}

	cfg := cors.Config{
		AllowMethods:     methods,
		AllowHeaders:     headers,
		ExposeHeaders:    expose,
		AllowCredentials: c.AllowCredentials,
		MaxAge:           maxAge,
	}

	exact := make(map[string]struct{}, len(c.AllowOrigins))
	for _, o := range c.AllowOrigins {
		exact[o] = struct{}{}
	}
	patterns := append([]string{}, c.AllowOriginPatterns...)

	if len(exact) > 0 || len(patterns) > 0 {
		cfg.AllowOriginFunc = func(origin string) bool {
			if _, ok := exact[origin]; ok {
				return true
			}
			for _, p := range patterns {
				if matchOriginPattern(p, origin) {
					return true
				}
			}
			return false
		}
	} else if devMode {
		// dev 且未配置白名单：放行本机调试端口，避免本地开发翻车。
		cfg.AllowOriginFunc = func(origin string) bool {
			return strings.HasPrefix(origin, "http://localhost:") ||
				strings.HasPrefix(origin, "http://127.0.0.1:")
		}
	} else {
		// 生产且未配置白名单：全部拒绝（不回退放行 localhost，避免本机恶意页面
		// 或 DNS rebinding 携带 credentials 访问 API）。请显式配置 cors.allow_origins。
		cfg.AllowOriginFunc = func(origin string) bool { return false }
	}
	return cfg
}

// contentPermAction：MallActionRead → "read"; MallActionWrite → "write"
func contentPermAction(action string) string {
	if action == middleware.MallActionWrite {
		return "write"
	}
	return "read"
}

// matchOriginPattern: 简单 glob，* 匹配任意字符（不含 /）。
// 仅用于 origin 维度（scheme://host[:port]），不需要支持复杂正则。
func matchOriginPattern(pattern, s string) bool {
	pi, si := 0, 0
	star := -1
	match := 0
	for si < len(s) {
		if pi < len(pattern) && (pattern[pi] == s[si]) {
			pi++
			si++
		} else if pi < len(pattern) && pattern[pi] == '*' {
			star = pi
			match = si
			pi++
		} else if star != -1 {
			pi = star + 1
			match++
			si = match
		} else {
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}
