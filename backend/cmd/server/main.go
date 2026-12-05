// Package main PointShop backend entrypoint.
//
// @title           PointShop API
// @version         1.1
// @description     积分商城后端 API（dev 自动启动前端）
// @BasePath        /
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/database"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/pkg/frontend"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/memstat"
	"github.com/pointshop/backend/internal/pkg/selfupdate"
	"github.com/pointshop/backend/internal/pkg/storage"
	pkgversion "github.com/pointshop/backend/internal/pkg/version"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/router"
	"github.com/pointshop/backend/internal/service"
	"github.com/pointshop/backend/internal/telemetry"
	"gorm.io/plugin/opentelemetry/tracing"
	// 副作用导入 `_ "github.com/pointshop/backend/docs"` 与 swagger 自检统一搬到
	// swagger_dev.go（build tag !release）。`go build -tags release` 时 docs 包不会
	// 被引用，swag init 也无需在 CI 中执行，正式发布不暴露 /swagger UI。
)

// 以下四个包级变量由 `go build -ldflags "-X main.version=... -X main.commit=... ..."`
// 在 CI 中注入。dev 构建保持空字符串 → version.Init 会保留默认值 "dev"。
var (
	version   string
	commit    string
	buildDate string
	repo      string
)

func init() {
	pkgversion.Init(version, commit, buildDate, repo)

	// Windows 自更新通过 rename trick 留下的旧二进制文件（pointshop.exe.old）
	// 在新进程启动时做 best-effort 清理。失败忽略。
	selfupdate.CleanupOldBinary()
}

func main() {
	cfgPath := flag.String("config", "", "config file path（留空时按 PointShop 内置优先级自动查找）")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	// `pointshop --version` 给外部脚本/运维探测当前版本用，不需要起服务。
	// 输出与 strings 模式匹配的稳定单行（service.sh 会解析）：
	//   pointshop <version> <commit> <buildDate> <repo>
	if *showVersion {
		fmt.Printf("pointshop %s %s %s %s\n",
			pkgversion.Version(),
			pkgversion.Commit(),
			pkgversion.BuildDate(),
			pkgversion.Repo(),
		)
		return
	}

	// 自适应配置查找（兼容 dev 与 release 单二进制场景）：
	//   1. -config 显式指定
	//   2. $POINTSHOP_CONFIG
	//   3. ./config.yaml（release 发布形态：与二进制同目录或 cwd）
	//   4. ./config.dev.yaml（dev 默认）
	//   5. ./backend/config.dev.yaml（从项目根运行）
	//   6. <exe-dir>/config.yaml（双击启动 release 包）
	//   7. 都没有但有 DATABASE_URL / POSTGRES_URI → 纯环境变量启动（容器部署）
	resolved, chdirTo := resolveConfig(*cfgPath)
	if resolved == "" && config.EnvOnly() {
		fmt.Fprintln(os.Stderr, "未发现配置文件，使用环境变量启动（DATABASE_URL / POSTGRES_URI）")
	} else if resolved == "" {
		// 找不到任何配置 → 在二进制旁生成一份带随机 JWT secret 的默认 config.yaml，
		// 让首次部署者无需手抄模板就能起步。生成失败才退出。
		genPath, err := autoGenerateConfig(*cfgPath)
		if err != nil {
			panic(fmt.Errorf("config not found, and auto-generate failed: %w", err))
		}
		fmt.Fprintf(os.Stderr, "\n"+
			"════════════════════════════════════════════════════════════════════\n"+
			"  未发现配置文件，已自动生成：\n"+
			"    %s\n"+
			"\n"+
			"  JWT secret 已为本次部署随机生成。请编辑该文件：\n"+
			"    · 填入 database.password / redis.password\n"+
			"    · 如需启用 dev 模式，把 app.env 改成 dev\n"+
			"\n"+
			"  然后重启本进程，访问 http://localhost:8080/signup\n"+
			"  注册第一个账号——它将自动获得超级管理员权限。\n"+
			"════════════════════════════════════════════════════════════════════\n\n",
			genPath,
		)
		// 沿用刚生成的文件继续启动；DB 密码为空时会在 database.Init 处给出明确错误。
		resolved = genPath
		if abs, err := filepath.Abs(genPath); err == nil {
			if dir := filepath.Dir(abs); dir != "" {
				chdirTo = dir
			}
		}
	}
	if chdirTo != "" {
		_ = os.Chdir(chdirTo)
	}

	// jwt.secret 是公开占位值且来自可写的配置文件时，rotation 非空：连上数据库后自动轮换（见下方）。
	cfg, rotation, err := config.LoadForStartup(resolved)
	if err != nil {
		panic(err)
	}

	logger.Init(cfg.App.Env)
	logger.Banner(cfg.App.Name, cfg.App.Env, cfg.App.HTTPAddr)
	// 软内存上限（GOMEMLIMIT 未设置时 2 GiB）：接近时 GC 更积极并把空闲内存还给系统；超过不会崩溃。
	logger.L.Info("memory soft limit", "bytes", memstat.ApplySoftLimit())

	// 数据库（仅 open + AutoMigrate；gorm otel plugin 待遥测 Manager 注册全局后再挂）
	logger.Section("Database")
	db, err := database.Init(cfg)
	if err != nil {
		logger.L.Fatal("init database", "err", err)
	}
	// 公开占位 jwt.secret：换成随机密钥、迁移后台加密设置并写回配置文件。必须在任何用到 jwt.secret
	// （JWT 签名、SettingsSecret）的地方之前完成；失败则拒绝启动。
	if rotation != nil {
		if err := database.RotatePlaceholderJWTSecret(context.Background(), db, rotation); err != nil {
			logger.L.Fatal("rotate placeholder jwt.secret", "err", err)
		}
	}

	// 遥测 Manager：注册 rotating 全局 TracerProvider（一次），从 DB 读运行时配置并应用（可热重载）。
	// DB 首启无记录时用 config 文件 telemetry 段作种子迁移进 DB；env TELEMETRY_TOKEN 仍可覆盖。
	telMgr := telemetry.NewManager(cfg.App.Env)
	{
		sSvc := service.NewSettingService(db)
		telCfg, terr := sSvc.GetTelemetryConfig(context.Background())
		if errors.Is(terr, service.ErrSettingNotFound) {
			seed := telemetry.FromBootstrap(cfg.Telemetry)
			_ = sSvc.SetTelemetryConfig(context.Background(), &seed, 0)
			telCfg = &seed
		} else if terr != nil {
			logger.L.Warn("load telemetry config", "err", terr)
			d := telemetry.Defaults()
			telCfg = &d
		}
		if err := telMgr.Start(context.Background(), *telCfg); err != nil {
			logger.L.Error("telemetry start", "err", err)
		}
	}
	// gorm SQL 追踪：绑定全局 rotating TracerProvider（禁用内部 noop，启用/热重载自动生效）。
	if err := db.Use(tracing.NewPlugin(tracing.WithoutMetrics())); err != nil {
		logger.L.Warn("gorm otel plugin", "err", err)
	}

	// Redis
	logger.Section("Redis")
	if _, err := rds.Init(cfg.Redis); err != nil {
		logger.L.Fatal("init redis", "err", err)
	}

	// JWT
	jm := jwt.New(cfg.JWT)

	// Storage（默认本地磁盘 ./data/uploads）
	storeRoot := cfg.Storage.LocalRoot
	if storeRoot == "" {
		storeRoot = "./data/uploads"
	}
	localStore, err := storage.NewLocal(storeRoot)
	if err != nil {
		logger.L.Fatal("init storage", "err", err)
	}
	// 多后端路由：改造前的文件都在本地；S3 / CloudFront 由后台「存储与 CDN」或配置文件启用（见下方 StorageSettingsSvc.Load）。
	store := storage.NewMux(localStore, service.NewStorageRegistry(db))

	// 路由（即使 dev 也不打 [GIN-debug] 大段路由表）
	logger.Section("Router")
	router.SilenceGin()
	r := gin.New()
	if err := router.ConfigureClientIP(r, cfg.App); err != nil {
		logger.L.Fatal("trusted proxies", "err", err)
	}
	deps := router.BuildDeps(db, jm, store, cfg.Storage, cfg.OAuth, cfg.Dypns, telMgr)
	deps.Auth.SetSMTP(cfg.SMTP)
	deps.EmailSettingsSvc.SetSecretKey(cfg.SettingsSecret())
	deps.SMSSettingsSvc.SetSecretKey(cfg.SettingsSecret())
	deps.StorageSettingsSvc.SetSecretKey(cfg.SettingsSecret())
	deps.StorageReplicationSvc.SetSecretKey(cfg.SettingsSecret())
	if err := deps.StorageSettingsSvc.Load(context.Background()); err != nil {
		// 不阻止启动：S3 不可用时读写退回本地，后台「存储与 CDN」页显示原因。
		logger.L.Warn("storage settings", "err", err)
	}
	// COS 在后台循环启动前完成配置加载，避免首批上传漏登记。
	if err := deps.StorageReplicationSvc.Load(context.Background()); err != nil {
		logger.L.Warn("COS replication settings", "err", err)
	}
	if cfg.Dypns.Fake {
		// 只在 dev 生效：生产配置误填 fake 也不会让任意验证码登录任意手机号。
		if cfg.IsDev() {
			deps.SMSSettingsSvc.UseFakeSMS()
			logger.L.Warn("dypns.fake: SMS is faked, every code is 000000 (dev only)")
		} else {
			logger.L.Warn("dypns.fake ignored outside dev")
		}
	}
	router.Setup(r, deps, cfg.CORS, telMgr, cfg.IsDev())
	router.PrintRouteSummary(r)

	// 自更新：注入"优雅重启"钩子。selfupdate 成功 spawn 新进程后，
	// 这个回调会触发 sigterm 路径走 graceful shutdown + os.Exit(0)。
	// 真正的信号在下面 signal.NotifyContext 之后才能用，所以这里先用闭包延迟绑定。
	var restartHook func()
	if deps.Update != nil {
		deps.Update.AttachRestart(func() {
			if restartHook != nil {
				restartHook()
			}
		})
	}

	// 启动子进程：前端 / 后台任务（context 见下方 signal.NotifyContext）

	// Swagger 自检（dev 仅，release 构建里 swaggerSelfCheck 为 noop）
	if cfg.IsDev() {
		wd, _ := filepath.Abs(".")
		swaggerSelfCheck(wd)
	}

	// 启动子进程：前端
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// 自更新触发"优雅重启" → 等价于收到 sigterm；现有 shutdown 路径接管。
	restartHook = func() {
		logger.L.Warn("self-update: new binary spawned, initiating graceful shutdown")
		stop()
	}

	// 启动时把 AsyncTask 表里残留的 running/pending 翻为 failed
	// （进程重启后这些任务不可能再继续，留着会让前端永远等不到结果）
	if deps.AsyncTaskSvc != nil {
		_ = deps.AsyncTaskSvc.ResetStuck(ctx)
	}

	// 后台任务：COS 副本复制
	go deps.StorageReplicationSvc.Run(ctx)
	// 存储迁移：继续重启前没跑完的任务；每天清理一次没有引用的内容寻址对象
	deps.StorageMigrationSvc.ResumeInterrupted(ctx)
	deps.StorageMigrationSvc.StartReconciler(ctx)

	// 后台任务：积分到期回收（每日 03:00 本地时区）
	deps.CurrencySvc.StartExpireSweepDaemon(ctx, 3, 0)

	// 后台任务：应用补丁清理（过期上传会话、没有清单引用的文件），并继续合并重启前被打断的上传
	if deps.AppPatchSvc != nil {
		deps.AppPatchSvc.StartSweeper(ctx, time.Hour)
	}
	// 后台任务：过期的文件直传会话（放弃分片、删掉没登记的对象）
	if deps.FileSvc != nil {
		deps.FileSvc.StartUploadSweeper(ctx, 15*time.Minute)
	}

	// 后台任务：OAuth 登录会话清理（启动时一次，之后每小时；结束被新登录取代的旧版客户端会话）
	if deps.OAuthSvc != nil {
		deps.OAuthSvc.StartSessionSweeper(ctx, time.Hour)
	}

	// 后台任务：B站工坊退款巡检（每小时一轮；兑换后B站订单退款的，关闭商城订单并撤销授权）
	if deps.BiliWorkshopSvc != nil {
		deps.BiliWorkshopSvc.StartRefundWatcher(ctx, time.Hour)
	}

	// 后台任务：按时长赠送的商品到期后自动收回（每 5 分钟）
	if deps.GiftSvc != nil {
		deps.GiftSvc.StartExpirySweeper(ctx, 5*time.Minute)
	}

	// 后台任务：物流自动巡检（每 30 分钟扫描未签收的发货并刷新）
	deps.LogisticsSvc.StartRefreshDaemon(ctx, 30)

	// 后台任务：虚拟礼物·一次性加密包（worker 池 + cleaner）
	if deps.VirtualGiftMgr != nil {
		deps.VirtualGiftMgr.Start()
		defer deps.VirtualGiftMgr.Shutdown()
	}

	// 自更新：周期性拉取 GitHub release（受 settings.update.policy 控制）。
	// dev 构建（version.Repo()==""）会被 UpdateService 自动跳过。
	if deps.UpdateSvc != nil {
		deps.UpdateSvc.StartAutoCheckDaemon(ctx)
	}

	// 内存诊断：每小时一行（Go 堆 + 容器的进程内存 anon / 文件缓存 file），内存曲线再涨时能看出是哪一部分。
	memstat.StartLogger(ctx, time.Hour, func(m memstat.Snapshot) {
		logger.L.Info("runtime memory",
			"heap_alloc_mb", int(memstat.MB(m.HeapAlloc)), "heap_idle_mb", int(memstat.MB(m.HeapIdle)),
			"heap_released_mb", int(memstat.MB(m.HeapReleased)), "sys_mb", int(memstat.MB(m.Sys)),
			"goroutines", m.Goroutines, "cgroup_mb", m.CgroupCurrent>>20,
			"cgroup_anon_mb", m.CgroupAnon>>20, "cgroup_file_mb", m.CgroupFile>>20, "oom_kills", m.OOMKills)
	})

	// 历史图片维度 backfill：扫一遍 files(image/*) + products.cover_url，
	// 把 width/height/cover_width/cover_height 为 0 的记录补齐。
	// 异步执行，不阻塞启动；幂等，对已有维度的记录跳过。
	if deps.FileSvc != nil {
		go func() {
			fu, pu := deps.FileSvc.BackfillImageDims(ctx)
			if fu > 0 || pu > 0 {
				logger.L.Info("image dims backfilled", "files", fu, "products", pu)
			}
		}()
	}

	if cfg.IsDev() {
		logger.Section("Frontend")
		fe := frontend.New(cfg.Frontend)
		if err := fe.Start(ctx); err != nil {
			logger.L.Warn("frontend start failed", "err", err)
		}
	}

	// HTTP Server
	logger.Section("HTTP Server")
	srv := &http.Server{
		Addr:              cfg.App.HTTPAddr,
		Handler:           r,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		fields := []any{"addr", cfg.App.HTTPAddr}
		if swaggerEnabled {
			fields = append(fields, "swagger",
				"http://localhost"+cfg.App.HTTPAddr+"/swagger/index.html")
		}
		logger.L.Info("listening", fields...)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.L.Fatal("listen", "err", err)
		}
	}()

	<-ctx.Done()
	logger.L.Warn("shutting down ...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.L.Error("server shutdown", "err", err)
	}
	// flush 缓冲的 span/metric/log
	if err := telMgr.Shutdown(shutdownCtx); err != nil {
		logger.L.Error("telemetry shutdown", "err", err)
	}
	logger.L.Info("bye")
}

// resolveConfig 按文档化的优先级寻找配置文件。
// 返回 (实际使用的路径, 需要 chdir 到的目录) —— chdirTo 为空表示不切换工作目录。
func resolveConfig(explicit string) (string, string) {
	candidates := []string{}
	if explicit != "" {
		candidates = append(candidates, explicit)
	}
	if env := os.Getenv("POINTSHOP_CONFIG"); env != "" {
		candidates = append(candidates, env)
	}
	candidates = append(candidates,
		"config.yaml",
		"config.dev.yaml",
		filepath.Join("backend", "config.dev.yaml"),
	)
	// 二进制旁的 config.yaml：双击 release 包时 cwd 不一定对，但 exe 旁边一定有
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "config.yaml"),
			filepath.Join(exeDir, "config.dev.yaml"),
		)
	}

	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			// 若命中 backend/config.dev.yaml，chdir 到 backend 保持原 dev 行为
			if p == filepath.Join("backend", "config.dev.yaml") {
				return "config.dev.yaml", "backend"
			}
			// 若命中 exe 目录下的配置，chdir 到 exe 目录（让 ./data/uploads 等相对路径基于二进制旁）
			if filepath.IsAbs(p) {
				return filepath.Base(p), filepath.Dir(p)
			}
			return p, ""
		}
	}
	return "", ""
}

// autoGenerateConfig 在找不到任何配置文件时调用。
// 写入位置优先级：
//  1. -config 显式指定的路径（即使不存在）
//  2. $POINTSHOP_CONFIG
//  3. <exe-dir>/config.yaml（release 部署形态——配置与二进制同目录最自然）
//  4. ./config.yaml（兜底；exe 路径不可知时用当前目录）
//
// 已存在则不覆盖，直接返回该路径。
func autoGenerateConfig(explicit string) (string, error) {
	target := ""
	switch {
	case explicit != "":
		target = explicit
	case os.Getenv("POINTSHOP_CONFIG") != "":
		target = os.Getenv("POINTSHOP_CONFIG")
	default:
		if exe, err := os.Executable(); err == nil {
			target = filepath.Join(filepath.Dir(exe), "config.yaml")
		} else {
			target = "config.yaml"
		}
	}
	path, _, err := config.Generate(target)
	return path, err
}
