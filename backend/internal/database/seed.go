package database

import (
	"errors"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// menuSeed 默认菜单定义。Parent 非空表示挂到对应 code 的父节点下（形成树）。
// Path 为空：业务域 / 子分组，不作为路由入口。
// Section 仅对根节点有意义：侧栏分区标签（空=默认业务区，如「管理」）。
// NavKind: "label"=纯文本分组注释（不可折叠）；"folder"=可折叠；""=自动。
// 顺序决定默认 Sort（(i+1)*10）；admin 拥有 OnlySuper=false 的项，super-admin 全部。
var defaultMenus = []struct {
	Code, Title, Path, Icon, Perm, Parent, Section, NavKind string
	OnlySuper                                               bool
}{
	// ── 概览 ──
	{"dashboard", "概览", "/owner", "Gauge", "", "", "", "", false},

	// ── 组织与权限（侧栏「管理」分区）──
	{"nav-org", "组织与权限", "", "Users", "", "", "管理", "folder", false},
	{"users", "用户", "/owner/users", "Users", "user:read", "nav-org", "", "", false},
	{"roles", "角色", "/owner/roles", "KeyRound", "role:read", "nav-org", "", "", true},
	{"permissions", "权限", "/owner/permissions", "Layers", "permission:read", "nav-org", "", "", true},
	{"groups", "用户组", "/owner/groups", "Users2", "group:read", "nav-org", "", "", false},

	// ── 商城运营（label 纯文本注释 + 多个可折叠子分组）──
	{"nav-mall", "商城运营", "", "Store", "", "", "", "label", false},
	{"mall-catalog", "商品与店铺", "", "Package", "", "nav-mall", "", "folder", false},
	{"mall-shops", "店铺管理", "/owner/mall/shops", "Building2", "mall:merchant:read", "mall-catalog", "", "", true},
	{"mall-shop", "店铺设置", "/owner/mall/shop", "Store", "mall:merchant:read", "mall-catalog", "", "", false},
	{"mall-products", "商品", "/owner/mall/products", "Package", "mall:product:read", "mall-catalog", "", "", false},
	{"mall-listing-review", "上架审核", "/owner/mall/listing-review", "ClipboardCheck", "", "mall-catalog", "", "", true},
	{"mall-categories", "商品分类", "/owner/mall/categories", "Tag", "mall:product:read", "mall-catalog", "", "", false},
	{"mall-fulfillment", "订单履约", "", "ScrollText", "", "nav-mall", "", "folder", false},
	{"mall-orders", "订单", "/owner/mall/orders", "ScrollText", "mall:order:read", "mall-fulfillment", "", "", false},
	{"admin-carts", "购物车", "/owner/carts", "ShoppingCart", "cart:admin:read", "mall-fulfillment", "", "", false},
	{"mall-logistics", "物流管理", "/owner/mall/logistics", "Truck", "mall:order:read", "mall-fulfillment", "", "", false},
	{"mall-gift-batches", "礼物派单", "/owner/mall/gift-batches", "Send", "mall:gift:read", "mall-fulfillment", "", "", false},
	{"mall-tools", "运营工具", "", "ClipboardList", "", "nav-mall", "", "folder", false},
	{"currencies", "币种字典", "/owner/mall/currencies", "Coins", "currency:manage", "mall-tools", "", "", true},
	{"questionnaire-templates", "问卷模板", "/owner/questionnaire-templates", "ClipboardList", "mall:questionnaire:template", "mall-tools", "", "", false},
	{"mall-virtual-gift-decode", "水印解析", "/owner/mall/virtual-gift-decode", "FileSearch2", "mall:gift:read", "mall-tools", "", "", false},
	// AI 助手（MCP）：生成个人访问令牌，把商城接到 Claude Code / Cursor 等 agent 上。
	{"mall-mcp", "AI 助手（MCP）", "/owner/mall/mcp", "Bot", "mall:enter", "mall-tools", "", "", false},

	// ── 公告与通知（侧栏「站点运营」分区）──
	{"nav-announce", "公告与通知", "", "Megaphone", "", "", "站点运营", "folder", false},
	{"announcements", "公告", "/owner/announcements", "Megaphone", "announcement:read", "nav-announce", "", "", false},
	{"notifications", "发送通知", "/owner/notifications", "Bell", "notification:send", "nav-announce", "", "", false},
	{"notification-templates", "通知模板", "/owner/notification-templates", "FileText", "notification:template", "nav-announce", "", "", true},

	// ── 文件资源（侧栏「管理」分区）──
	{"nav-files", "文件资源", "", "File", "", "", "管理", "folder", false},
	{"files", "文件", "/owner/files", "File", "file:read", "nav-files", "", "", false},
	{"file-scenes", "文件场景", "/owner/file-scenes", "FileCog", "file:scene:read", "nav-files", "", "", false},

	// ── 开放平台（侧栏「管理」分区）──
	{"nav-oauth", "开放平台", "", "KeyRound", "", "", "管理", "folder", true},
	{"oauth-clients", "OAuth 应用", "/owner/oauth/clients", "KeyRound", "oauth:manage", "nav-oauth", "", "", true},
	{"oauth-grants", "授权记录", "/owner/oauth/grants", "ShieldCheck", "oauth:manage", "nav-oauth", "", "", true},
	{"oauth-data-preview", "数据预览", "/owner/oauth/data-preview", "ScanEye", "oauth:manage", "nav-oauth", "", "", true},

	// ── 系统设置（侧栏「管理」分区）──
	{"nav-system", "系统设置", "", "Settings2", "", "", "管理", "folder", true},
	{"menus", "菜单管理", "/owner/menus", "ListTree", "menu:manage", "nav-system", "", "", true},
	{"system-logistics", "物流配置", "/owner/system/logistics", "Truck", "setting:read", "nav-system", "", "", true},
	{"system-sms-auth", "手机号登录与短信", "/owner/system/sms-auth", "Smartphone", "setting:read", "nav-system", "", "", true},
	{"system-email-auth", "邮箱注册与邮件", "/owner/system/email-auth", "Mail", "", "nav-system", "", "", true},
	{"system-legal", "用户协议与隐私政策", "/owner/system/legal", "ScrollText", "setting:read", "nav-system", "", "", true},
	{"system-watermark", "频域水印", "/owner/system/watermark", "ShieldCheck", "setting:write", "nav-system", "", "", true},
	{"system-page-watermark", "页面盲水印溯源", "/owner/system/page-watermark", "ScanSearch", "setting:write", "nav-system", "", "", true},
	{"system-appearance", "外观设置", "/owner/system/appearance", "Palette", "setting:read", "nav-system", "", "", true},
	{"system-update", "系统更新", "/owner/system/update", "DownloadCloud", "setting:write", "nav-system", "", "", true},
	{"system-telemetry", "遥测设置", "/owner/system/telemetry", "RadioTower", "setting:read", "nav-system", "", "", true},
	{"system-storage", "存储与 CDN", "/owner/system/storage", "DownloadCloud", "", "nav-system", "", "", true},
	{"system-workshop-shops", "B站店铺与跨店绑定", "/owner/system/workshop-shops", "Store", "", "nav-system", "", "", true},
	{"system-workshop-redeem", "兑换统计", "/owner/system/workshop-redeem", "ShieldAlert", "", "nav-system", "", "", true},
	{"system-workshop-redemptions", "订单兑换管理", "/owner/system/workshop-redemptions", "Ticket", "", "nav-system", "", "", true},
}

// adminPermissionCodes 是 admin 角色默认拥有的权限：日常运营，但不可改 role/permission/menu
var adminPermissionCodes = []string{
	"user:read", "user:create", "user:update",
	"role:read", "permission:read",
	"group:read", "group:create", "group:update", "group:delete",
	"file:read", "file:upload", "file:delete", "file:scene:read",
	"currency:read",
	"mall:enter", "mall:merchant:read", "mall:product:read",
	"mall:order:read", "mall:order:write",
	"mall:gift:read", "mall:gift:write",
	"mall:questionnaire:template",
	"announcement:read", "announcement:create", "announcement:update",
	"announcement:publish", "announcement:delete",
	"notification:send", "notification:template",
	"cart:admin:read",
	"setting:read", "setting:write",
}

// mallOperatorPermissionCodes 商城运营：跨商家查看 + 订单处理 + 评价审核
var mallOperatorPermissionCodes = []string{
	"mall:enter",
	"mall:merchant:read",
	"mall:product:read",
	"mall:order:read",
	"mall:order:write",
	"mall:gift:read",
	"mall:gift:write",
	"mall:review:moderate",
	"mall:questionnaire:template",
	"cart:admin:read",
}

// mallMerchantAdminPermissionCodes 商家管理员：自家商家 + 商品全权（数据范围由 MerchantMember 限定）
var mallMerchantAdminPermissionCodes = []string{
	"mall:enter",
	"mall:merchant:read",
	"mall:merchant:write",
	"mall:product:read",
	"mall:product:write",
	"mall:app-publish",
	"mall:order:read",
	"mall:order:write",
	"mall:gift:read",
	"mall:gift:write",
}

var mallMerchantStaffPermissionCodes = []string{
	"mall:enter",
	"mall:merchant:read",
	"mall:product:read",
	"mall:order:read",
	"mall:gift:read",
}

// 全部权限节点（包括 menu:manage）
var allPermissions = []model.Permission{
	{Code: "user:read", Name: "查看用户", Group: "user"},
	{Code: "user:create", Name: "创建用户", Group: "user"},
	{Code: "user:update", Name: "更新用户", Group: "user"},
	{Code: "role:read", Name: "查看角色", Group: "role"},
	{Code: "role:create", Name: "创建角色", Group: "role"},
	{Code: "role:update", Name: "更新角色", Group: "role"},
	{Code: "role:delete", Name: "删除角色", Group: "role"},
	{Code: "permission:read", Name: "查看权限", Group: "permission"},
	{Code: "group:read", Name: "查看用户组", Group: "group"},
	{Code: "group:create", Name: "创建用户组", Group: "group"},
	{Code: "group:update", Name: "更新用户组", Group: "group"},
	{Code: "group:delete", Name: "删除用户组", Group: "group"},
	{Code: "menu:manage", Name: "管理菜单", Group: "menu"},
	{Code: "owner:enter", Name: "进入 Owner 管理后台", Group: "owner"},
	{Code: "file:read", Name: "查看文件", Group: "file"},
	{Code: "file:upload", Name: "上传文件", Group: "file"},
	{Code: "file:delete", Name: "删除文件", Group: "file"},
	{Code: "file:scene:read", Name: "查看文件场景", Group: "file"},
	{Code: "file:scene:manage", Name: "管理文件场景", Group: "file"},
	// 币种 / 余额
	{Code: "currency:read", Name: "查看币种字典", Group: "currency"},
	{Code: "currency:manage", Name: "管理币种字典", Group: "currency"},
	{Code: "currency:adjust", Name: "调整用户余额", Group: "currency"},
	// 商城（PR-0 仅 seed，handler 在 PR-1 起接通）
	{Code: "mall:enter", Name: "进入商城后台", Group: "mall"},
	{Code: "mall:merchant:read", Name: "查看商家", Group: "mall"},
	{Code: "mall:merchant:write", Name: "维护商家", Group: "mall"},
	{Code: "mall:product:read", Name: "查看商品", Group: "mall"},
	{Code: "mall:product:write", Name: "维护商品", Group: "mall"},
	{Code: "mall:order:read", Name: "查看订单", Group: "mall"},
	{Code: "mall:order:write", Name: "处理订单", Group: "mall"},
	{Code: "mall:gift:read", Name: "查看礼物派单", Group: "mall"},
	{Code: "mall:gift:write", Name: "管理礼物派单", Group: "mall"},
	{Code: "mall:review:moderate", Name: "评价审核", Group: "mall"},
	{Code: "mall:questionnaire:template", Name: "管理问卷模板", Group: "mall"},
	{Code: "mall:app-publish", Name: "发布应用版本（增量补丁）", Group: "mall"},
	// 公告 / 通知
	{Code: "announcement:read", Name: "查看公告", Group: "announcement"},
	{Code: "announcement:create", Name: "创建公告", Group: "announcement"},
	{Code: "announcement:update", Name: "更新公告", Group: "announcement"},
	{Code: "announcement:publish", Name: "发布/撤回公告", Group: "announcement"},
	{Code: "announcement:delete", Name: "删除公告", Group: "announcement"},
	{Code: "notification:send", Name: "发送通知", Group: "notification"},
	{Code: "notification:template", Name: "管理通知模板", Group: "notification"},
	// 购物车（仅管理员侧需要权限码；用户操作自己的购物车不需要）
	{Code: "cart:admin:read", Name: "查看所有用户购物车", Group: "cart"},
	// 系统设置（敏感项，如物流第三方密钥）
	{Code: "setting:read", Name: "查看系统设置", Group: "setting"},
	{Code: "setting:write", Name: "维护系统设置", Group: "setting"},
	// OAuth2 授权服务（敏感：仅 super-admin 默认拥有，不并入 admin 角色）
	{Code: "oauth:manage", Name: "管理 OAuth 应用", Group: "oauth"},
}

// pickPerms 从 permMap 中按 code 列表抽取，缺失项跳过（不阻塞 seed）
func pickPerms(permMap map[string]model.Permission, codes []string) []model.Permission {
	out := make([]model.Permission, 0, len(codes))
	for _, code := range codes {
		if p, ok := permMap[code]; ok {
			out = append(out, p)
		}
	}
	return out
}

// upsertPermissions 写入 / 取回全部权限并按 code 索引
func upsertPermissions(db *gorm.DB) (map[string]model.Permission, error) {
	out := make(map[string]model.Permission, len(allPermissions))
	for i := range allPermissions {
		p := allPermissions[i]
		var existing model.Permission
		err := db.Where("code = ?", p.Code).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&p).Error; err != nil {
				return nil, err
			}
			out[p.Code] = p
		case err == nil:
			out[p.Code] = existing
		default:
			return nil, err
		}
	}
	return out, nil
}

// upsertRole 创建或同步一个角色（含权限完整覆盖）；返回最新对象
func upsertRole(db *gorm.DB, code, name, desc string, sensitive bool, perms []model.Permission) (*model.Role, error) {
	var r model.Role
	err := db.Preload("Permissions").Where("code = ?", code).First(&r).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		r = model.Role{Code: code, Name: name, Description: desc, Sensitive: sensitive, Permissions: perms}
		if err := db.Create(&r).Error; err != nil {
			return nil, err
		}
	case err == nil:
		r.Name = name
		r.Description = desc
		r.Sensitive = sensitive
		if err := db.Save(&r).Error; err != nil {
			return nil, err
		}
		if err := db.Model(&r).Association("Permissions").Replace(&perms); err != nil {
			return nil, err
		}
	default:
		return nil, err
	}
	return &r, nil
}

// removedMenuCodes 已拆除模块的历史菜单 code。upsertMenus 只增改不删，必须按 code prune。
var removedMenuCodes = []string{
	"nav-bili", "bili-finance", "bili-revenue", "bili-guardship", "bili-payout-cycles",
	"bili-giftbook", "bili-gifts", "bili-benefits", "bili-benefit-guard",
	"bili-benefit-lucky-bag", "bili-benefit-lucky-journey",
	"bili-overview",
	"system-bili", "system-bili-payout", "system-bili-gift-fetcher",
	"system-bili-open", "system-bili-revenue", "system-bili-guardship",
	"nav-live", "live-calendar", "live-performers", "live-streams",
	"live-organizations", "live-channels",
	"nav-song", "songs", "song-dicts", "music-accounts", "playlist-monitor",
	"nav-qabox", "qabox-categories", "qabox-questions", "qabox-announcements", "qabox-attachments",
	"nav-showcase", "guard-gifts", "showcase-groups", "fanworks",
	"checkin-overview", "system-live",
	"qq-bot",
	// Owl 客户端相关模块（已拆除）
	"mall-owl-lite", "mall-owl-review", "mall-owl-shares", "mall-owl-materials", "mall-owl-miniapps",
	"mall-owl-storage", "mall-owl-codes", "mall-owl-redeem-codes", "mall-app-devices",
	"system-owl-lite-records",
	// 存储监控、对象存储转存看板（已拆除）
	"system-storage-monitor", "system-storage-transfer",
}

// removedPermissionCodes 已拆除模块的权限节点。
var removedPermissionCodes = []string{
	"live:read", "live:write",
	"song:read", "song:write",
	"qabox:read", "qabox:write",
	"checkin:read", "checkin:write",
	"guard-gift:read", "guard-gift:write",
	"showcase:read", "showcase:write",
	"fanwork:read", "fanwork:write",
}

// pruneRemovedMenus 按 code 清掉已拆除菜单及其角色关联。不碰管理员自建菜单。
func pruneRemovedMenus(db *gorm.DB) error {
	var stale []model.Menu
	if err := db.Where("code IN ?", removedMenuCodes).Find(&stale).Error; err != nil {
		return err
	}
	for i := range stale {
		if err := db.Model(&stale[i]).Association("Roles").Clear(); err != nil {
			return err
		}
		if err := db.Delete(&stale[i]).Error; err != nil {
			return err
		}
	}
	return nil
}

// pruneRemovedPermissions 按 code 清掉已拆除权限及其角色关联。不碰管理员自建节点。
func pruneRemovedPermissions(db *gorm.DB) error {
	var stale []model.Permission
	if err := db.Where("code IN ?", removedPermissionCodes).Find(&stale).Error; err != nil {
		return err
	}
	if len(stale) == 0 {
		return nil
	}
	ids := make([]uint, len(stale))
	for i, p := range stale {
		ids[i] = p.ID
	}
	if err := db.Table("role_permissions").Where("permission_id IN ?", ids).Delete(nil).Error; err != nil {
		return err
	}
	return db.Where("id IN ?", ids).Delete(&model.Permission{}).Error
}

// upsertMenus 同步默认菜单树到 super-admin / admin。
//   - 缺失项：创建（含 Parent / Path / Icon / Sort / Section / NavKind / Perm）
//   - 已存在：同步 ParentID、Path、Icon、Sort、Section、NavKind、PermCode（结构与路由以 seed 为准）
//     Title 仅在仍为历史默认名时更新，避免覆盖管理员手工改名
//   - 始终保证 super-admin 持有关联；OnlySuper=false 时补 admin
func upsertMenus(db *gorm.DB, superAdmin, admin *model.Role) error {
	// 第一遍：按 code 创建/更新主体字段（先不解析 parent，避免顺序依赖）
	byCode := make(map[string]model.Menu, len(defaultMenus))
	for i, m := range defaultMenus {
		sort := (i + 1) * 10
		var existing model.Menu
		err := db.Where("code = ?", m.Code).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			roles := []model.Role{*superAdmin}
			if !m.OnlySuper {
				roles = append(roles, *admin)
			}
			menu := model.Menu{
				Code: m.Code, Title: m.Title, Path: m.Path,
				Icon: m.Icon, Sort: sort, Section: m.Section, NavKind: m.NavKind,
				PermCode: m.Perm, Roles: roles,
			}
			if err := db.Create(&menu).Error; err != nil {
				return err
			}
			byCode[m.Code] = menu
		case err == nil:
			// 结构字段以 seed 为准；Title 保留管理员自定义（仅当为空时回填）
			updates := map[string]any{
				"path":      m.Path,
				"icon":      m.Icon,
				"sort":      sort,
				"section":   m.Section,
				"nav_kind":  m.NavKind,
				"perm_code": m.Perm,
			}
			if existing.Title == "" {
				updates["title"] = m.Title
			}
			// 历史扁平 seed 的常见旧标题 → 新 IA 标题（仅精确匹配时覆盖）
			if legacyTitleNeedsSync(existing.Title, m.Title, m.Code) {
				updates["title"] = m.Title
			}
			if err := db.Model(&existing).Updates(updates).Error; err != nil {
				return err
			}
			if err := db.Model(&existing).Association("Roles").Append(superAdmin); err != nil {
				return err
			}
			if !m.OnlySuper {
				if err := db.Model(&existing).Association("Roles").Append(admin); err != nil {
					return err
				}
			}
			// 重新读回以拿最新字段
			if err := db.Where("code = ?", m.Code).First(&existing).Error; err != nil {
				return err
			}
			byCode[m.Code] = existing
		default:
			return err
		}
	}

	// 第二遍：解析 Parent code → parent_id
	for _, m := range defaultMenus {
		menu, ok := byCode[m.Code]
		if !ok {
			continue
		}
		var parentID *uint
		if m.Parent != "" {
			p, ok := byCode[m.Parent]
			if !ok {
				// 父节点可能已在 DB 但不在本轮 map（理论不应发生）
				var pRow model.Menu
				if err := db.Where("code = ?", m.Parent).First(&pRow).Error; err != nil {
					return err
				}
				parentID = &pRow.ID
			} else {
				id := p.ID
				parentID = &id
			}
		}
		// 显式写 parent_id（含置 NULL）。UpdateColumn 跳过钩子且能写入 nil。
		if parentID == nil {
			if err := db.Model(&menu).UpdateColumn("parent_id", nil).Error; err != nil {
				return err
			}
		} else {
			if err := db.Model(&menu).UpdateColumn("parent_id", *parentID).Error; err != nil {
				return err
			}
		}
	}

	// 隐藏已废弃的扁平时代入口（若仍存在且未被新 seed 复用）
	// 旧扁平/合并入口：隐藏，避免侧栏与菜单管理里残留
	obsolete := []string{"mall", "nav-content"}
	for _, code := range obsolete {
		if _, kept := byCode[code]; kept {
			continue
		}
		if err := db.Model(&model.Menu{}).Where("code = ?", code).Update("hidden", true).Error; err != nil {
			return err
		}
	}
	return nil
}

var mallMerchantMenuCodes = []string{
	"dashboard",
	"nav-mall",
	"mall-catalog",
	"mall-shop",
	"mall-products",
	"mall-fulfillment",
	"mall-orders",
	"mall-logistics",
	"mall-gift-batches",
	"mall-tools",
	"mall-virtual-gift-decode",
	"mall-mcp",
}

func bindMerchantRoleMenus(db *gorm.DB, roles ...*model.Role) error {
	var menus []model.Menu
	if err := db.Where("code IN ?", mallMerchantMenuCodes).Find(&menus).Error; err != nil {
		return err
	}
	for i := range menus {
		for _, r := range roles {
			if r == nil {
				continue
			}
			if err := db.Model(&menus[i]).Association("Roles").Append(r); err != nil {
				return err
			}
		}
	}
	return nil
}

// legacyTitleNeedsSync 判断已有 Title 是否属于 seed 历史默认名，可安全同步为新标题。
func legacyTitleNeedsSync(current, next, code string) bool {
	if current == next {
		return false
	}
	// 精确匹配：这些是旧 seed / 旧侧栏里用过的名字
	legacy := map[string][]string{
		"dashboard":         {"仪表盘", "概览"},
		"permissions":       {"权限节点", "权限"},
		"menus":             {"菜单管理", "菜单"},
		"notifications":     {"通知", "发送通知"},
		"oauth-clients":     {"OAuth·应用", "OAuth 应用", "应用"},
		"oauth-grants":      {"OAuth·授权记录", "授权记录"},
		"system-telemetry":  {"遥测设置"},
		"mall-gift-batches": {"礼物派单"},
		"nav-content":       {"内容与互动"},
		"currencies":        {"币种字典"},
	}
	cands, ok := legacy[code]
	if !ok {
		// 无历史别名：仅当 current 与 seed 标题不一致且 current 看起来仍是「占位」时不强制
		return false
	}
	for _, c := range cands {
		if current == c {
			return current != next
		}
	}
	return false
}
