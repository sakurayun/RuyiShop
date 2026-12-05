package database

import (
	"encoding/json"
	"errors"

	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

// defaultOAuthScopes 个人数据范围目录默认值。
//
// 这些 scope 与 RBAC 权限节点不同：每个用户天生可访问自己的数据，授权与否完全由用户在
// 授权页决定，因此不与「用户角色权限」取交集。RBAC 权限节点直接复用 permissions 表，
// 不在此重复登记。
var defaultOAuthScopes = []model.OAuthScope{
	{Code: "profile", Name: "基本资料", GroupName: "个人数据",
		Description: "读取你的用户名、昵称、头像等基本资料", SortOrder: 1},
	{Code: "wallet:read", Name: "积分与余额", GroupName: "个人数据",
		Description: "读取你在各币种下的余额", SortOrder: 2},
	{Code: "address:read", Name: "收货地址", GroupName: "个人数据",
		Description: "读取你的收货地址簿", SortOrder: 3},
	{Code: "mall:shop", Name: "商品", GroupName: "个人数据",
		Description: "浏览商品、下单、查看自己的订单与购物车", SortOrder: 4},
	{Code: "mall:files", Name: "商品文件", GroupName: "个人数据",
		Description: "下载已购商品附件与虚拟礼物包", SortOrder: 5},
	{Code: "mall:app-license", Name: "应用授权期限", GroupName: "个人数据",
		Description: "读取你已购应用程序的授权许可期限（不含许可证明文）", SortOrder: 6},
	{Code: "profile:write", Name: "修改资料", GroupName: "个人数据",
		Description: "修改你的头像、昵称，设置或修改登录密码", SortOrder: 8},
}

// upsertOAuthScopes 种入个人数据 scope 目录。缺失则创建；已存在则同步名称 / 分组 / 说明 / 排序
// （产品文案以代码为准）。不删除管理员另外新增的条目。
func upsertOAuthScopes(db *gorm.DB) error {
	for i := range defaultOAuthScopes {
		s := defaultOAuthScopes[i]
		var existing model.OAuthScope
		err := db.Where("code = ?", s.Code).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&s).Error; err != nil {
				return err
			}
		case err == nil:
			// 目录文案由产品定义，启动时同步名称/说明/排序；不删管理员另增的 scope。
			if err := db.Model(&existing).Updates(map[string]any{
				"name":        s.Name,
				"group_name":  s.GroupName,
				"description": s.Description,
				"sort_order":  s.SortOrder,
			}).Error; err != nil {
				return err
			}
		default:
			return err
		}
	}
	return nil
}

// removedOAuthScopeCodes 已拆除模块残留的个人数据 scope。
var removedOAuthScopeCodes = []string{"checkin:write", "owl:sync"}

func pruneRemovedOAuthScopes(db *gorm.DB) error {
	return db.Where("code IN ?", removedOAuthScopeCodes).Delete(&model.OAuthScope{}).Error
}

// VUPNewsOAuthClientID 是 VUPNews 桌面端「在线直播助手」固定使用的 OAuth client_id。
// 每套 PointShop 部署都会 seed 这同一个公共客户端，使桌面端无需管理员手工注册即可开箱接入。
const VUPNewsOAuthClientID = service.VUPNewsOAuthClientID

// VtubeDeckOAuthClientID 是 VtubeDeck 桌面端登录固定使用的 OAuth client_id。
const VtubeDeckOAuthClientID = service.VtubeDeckOAuthClientID

// 以上都是官方客户端（service.IsFirstPartyClient）：回调只允许本机回环地址，配置只有超管能改。

// seededPublicOAuthClient 描述一个随部署种入的公共（无 secret、PKCE）桌面客户端。
type seededPublicOAuthClient struct {
	ClientID     string
	Name         string
	Description  string
	RedirectURIs []string
	ScopeCodes   []string
	// Merge：已存在时与库里的回调 / scope 取并集，而不是覆盖（客户端由管理员在商品页创建过，
	// 可能改过设备上限、回调或加过 scope）。不改名称与简介。库里的非本机回调在合并时丢弃。
	Merge bool
	// ProductCode：客户端尚未绑定商品时，绑定到该编码的应用程序商品（商品不存在则不绑）。
	ProductCode string
	// NativeLogin：第一方客户端，允许应用内短信 / 密码登录。只会被种子打开，不会被种子关掉。
	NativeLogin bool
}

// seededPublicOAuthClients 固定公共客户端清单。回调为 loopback，实际端口由桌面端选择 ——
// 见 service.redirectURIAllowed 的 loopback 放宽（仅端口可变，path 必须一致）。
var seededPublicOAuthClients = []seededPublicOAuthClient{
	{
		ClientID:     VUPNewsOAuthClientID,
		Name:         "VUPNews 直播助手",
		Description:  "VUPNews 桌面端 · 在线直播助手集成",
		RedirectURIs: []string{"http://127.0.0.1:17872/oauth/callback"},
		ScopeCodes:   []string{"profile"},
	},
	{
		ClientID:    VtubeDeckOAuthClientID,
		Name:        "VtubeDeck",
		Description: "VtubeDeck 桌面端 · 商城登录、已购插件校验与下载",
		// path 必须是 /auth/callback；端口可变（桌面 loopback 默认 :18653）。
		RedirectURIs: []string{"http://127.0.0.1:18653/auth/callback"},
		ScopeCodes:   []string{"profile", "mall:shop", "mall:files"},
	},
}

// upsertOAuthClients 种入固定公共客户端。
// 不存在则创建；已存在则自愈关键字段（公共客户端标记、启用状态、回调白名单、权限节点），
// 但保留管理员可能改动的名称 / 简介 / Logo。
func upsertOAuthClients(db *gorm.DB) error {
	for _, spec := range seededPublicOAuthClients {
		if err := upsertPublicOAuthClient(db, spec); err != nil {
			return err
		}
	}
	warnNonCompliantOAuthClients(db)
	return nil
}

// warnNonCompliantOAuthClients 启动自检：库里已有的不合规回调（授权时会被拒绝）和第三方应用预设的
// profile:write（授权时会被剔除）逐条记警告，等管理员在商品页 / 应用管理里改正。不自动删除。
func warnNonCompliantOAuthClients(db *gorm.DB) {
	issues, err := service.AuditOAuthClientConfig(db)
	if logger.L == nil {
		return
	}
	if err != nil {
		logger.L.Warn("[SECURITY] OAuth 客户端配置自检失败", "err", err)
		return
	}
	for _, it := range issues {
		logger.L.Warn("[SECURITY] OAuth 客户端配置不符合现行规则，已在运行时拒绝 / 剔除，请改正",
			"client_id", it.ClientID, "field", it.Field, "value", it.Value, "reason", it.Reason)
	}
}

// loopbackRedirectsOnly 官方客户端的回调只保留本机回环地址；丢弃的记警告。
func loopbackRedirectsOnly(clientID string, uris []string) []string {
	out := make([]string, 0, len(uris))
	for _, u := range uris {
		if err := service.ValidateRedirectURI(u, true); err != nil {
			if logger.L != nil {
				logger.L.Warn("[SECURITY] 官方 OAuth 客户端的非本机回调已在种子合并时丢弃", "client_id", clientID, "redirect_uri", u)
			}
			continue
		}
		out = append(out, u)
	}
	return out
}

func upsertPublicOAuthClient(db *gorm.DB, spec seededPublicOAuthClient) error {
	redirects, err := json.Marshal(spec.RedirectURIs)
	if err != nil {
		return err
	}
	scopes, err := json.Marshal(spec.ScopeCodes)
	if err != nil {
		return err
	}

	var existing model.OAuthClient
	err = db.Where("client_id = ?", spec.ClientID).First(&existing).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c := model.OAuthClient{
			ClientID:     spec.ClientID,
			SecretHash:   "", // 公共客户端无 secret
			Name:         spec.Name,
			Description:  spec.Description,
			RedirectURIs: string(redirects),
			ScopeCodes:   string(scopes),
			IsPublic:     true,
			NativeLogin:  spec.NativeLogin,
			Status:       model.OAuthClientEnabled,
		}
		if err := db.Create(&c).Error; err != nil {
			return err
		}
		if spec.ProductCode != "" {
			return bindSeededClientProduct(db, c.ID, spec.ProductCode)
		}
		return nil
	case err == nil:
		if spec.Merge {
			redirects, err = json.Marshal(loopbackRedirectsOnly(spec.ClientID, unionCodes(existing.RedirectURIs, spec.RedirectURIs)))
			if err != nil {
				return err
			}
			scopes, err = json.Marshal(unionCodes(existing.ScopeCodes, spec.ScopeCodes))
			if err != nil {
				return err
			}
		}
		updates := map[string]any{
			"is_public":     true,
			"status":        model.OAuthClientEnabled,
			"redirect_uris": string(redirects),
			"scope_codes":   string(scopes),
		}
		if spec.NativeLogin {
			updates["native_login"] = true
		}
		if err := db.Model(&existing).Updates(updates).Error; err != nil {
			return err
		}
		if spec.ProductCode != "" && existing.ProductID == nil {
			return bindSeededClientProduct(db, existing.ID, spec.ProductCode)
		}
		return nil
	default:
		return err
	}
}

// unionCodes 库里已有的（JSON 数组）在前，缺的补在后，保持顺序、去重。
func unionCodes(storedJSON string, add []string) []string {
	var out []string
	_ = json.Unmarshal([]byte(storedJSON), &out)
	seen := make(map[string]bool, len(out)+len(add))
	merged := make([]string, 0, len(out)+len(add))
	for _, v := range append(out, add...) {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		merged = append(merged, v)
	}
	return merged
}

// bindSeededClientProduct 把尚未绑定商品的客户端绑到指定编码的应用程序商品。
// 商品不存在、编码重名或该商品已绑了别的客户端时不动（管理员的绑定优先）。
func bindSeededClientProduct(db *gorm.DB, clientPK uint, productCode string) error {
	var prods []model.Product
	if err := db.Select("id").Where("code = ?", productCode).Limit(2).Find(&prods).Error; err != nil {
		return err
	}
	if len(prods) != 1 {
		return nil
	}
	var taken int64
	if err := db.Model(&model.OAuthClient{}).Where("product_id = ?", prods[0].ID).Count(&taken).Error; err != nil {
		return err
	}
	if taken > 0 {
		return nil
	}
	return db.Model(&model.OAuthClient{}).Where("id = ? AND product_id IS NULL", clientPK).
		Update("product_id", prods[0].ID).Error
}
