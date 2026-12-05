package service

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 个人访问令牌（PAT，见 model.ApiToken）：商家在后台「AI 助手（MCP）」里生成，接到 Claude Code / Cursor 等
// MCP 客户端上，让 agent 以自己的身份管理商品、订单。也能直接调 REST 接口（如 curl 上传商品图）。
//
// 鉴权（middleware.OAuthOrJWT）：与 OAuth 令牌同一套规则——只能访问带权限节点校验的接口（默认拒绝），
// 有效权限 = 用户角色实际拥有的权限 ∩ 令牌勾选的权限。令牌永远不能访问 /me 个人资料、改密、下单付款。

const (
	// ApiTokenPrefix 明文令牌前缀（中间件据此识别）。
	ApiTokenPrefix = "psk_"
	// MaxApiTokensPerUser 每人最多同时持有的有效令牌数。
	MaxApiTokensPerUser = 20

	// ScopeWorkshopImport PAT 专属：从B站工坊 / 小店浏览并导入商品（店主才有意义）。
	// 不复用 mall:product:write：桌面端的 OAuth 令牌可能持有那个权限，不能顺带打开导入。
	ScopeWorkshopImport = "mall:workshop:import"
	// ScopeCategoryManage PAT 专属：管理商品分类树（只有超管能勾）。
	ScopeCategoryManage = "mall:category:manage"
	// ScopeMCPDestructive MCP 里会删除、整表覆盖、改订单状态、发货等不能撤销的工具（Destructive）只对带这一项的令牌
	// 列出和执行（NV-41）。它不是 RBAC 权限码，只在 MCP 里用；默认预设都不勾。
	ScopeMCPDestructive = "mcp:destructive"
)

var (
	ErrApiTokenInvalid = errors.New("令牌无效、已过期或已吊销")
	ErrApiTokenLimit   = errors.New("令牌数量已达上限（20 个），请先吊销不用的令牌")
	ErrApiTokenName    = errors.New("请给令牌起个名字（最多 60 个字），方便以后认出它")
	ErrApiTokenScopes  = errors.New("请至少选择一项权限")
	ErrApiTokenScope   = errors.New("包含你没有的权限，或令牌不能授予的权限")
	ErrApiTokenExpiry  = errors.New("有效期只能是 30 / 90 / 180 / 365 天或长期")
	ErrApiTokenGone    = errors.New("令牌不存在")
)

// ApiTokenScopeOption 新建令牌时可勾选的一项权限。
type ApiTokenScopeOption struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Desc  string `json:"desc"`
	Group string `json:"group"`
	// Available 当前用户能不能授予（角色里没有的权限不能勾）。
	Available bool `json:"available"`
}

// apiTokenScopeCatalog 令牌能授予的全部权限。不在这里的（个人资料、钱包、下单、OAuth 管理……）永远不能授予。
var apiTokenScopeCatalog = []ApiTokenScopeOption{
	{Code: "mall:enter", Name: "进入商家后台", Desc: "查看后台概览", Group: "基础"},
	{Code: "mall:merchant:read", Name: "查看店铺", Desc: "店铺信息、成员（只读）", Group: "店铺"},
	{Code: "mall:merchant:write", Name: "修改店铺设置", Desc: "店铺名称、介绍、Logo 等", Group: "店铺"},
	{Code: "mall:product:read", Name: "查看商品", Desc: "商品、规格、SKU、上架清单", Group: "商品"},
	{Code: "mall:product:write", Name: "管理商品", Desc: "创建 / 编辑商品、规格、价格库存、上传商品图、提交上架", Group: "商品"},
	{Code: ScopeWorkshopImport, Name: "从B站导入商品", Desc: "浏览已绑定的B站工坊 / 小店商品并导入（仅店主）", Group: "商品"},
	{Code: "mall:order:read", Name: "查看订单", Desc: "订单列表、详情、运营信息", Group: "订单"},
	{Code: "mall:order:write", Name: "处理订单", Desc: "发货、改订单状态", Group: "订单"},
	{Code: ScopeCategoryManage, Name: "管理商品分类", Desc: "新建 / 修改 / 排序分类（仅超管）", Group: "平台"},
	{Code: ScopeMCPDestructive, Name: "允许不可撤销的操作", Desc: "删除、整表覆盖（价格库存、图片、参数、增项等）、提交上架、改订单状态、发货；没勾时 AI 看不到这些工具", Group: "AI 助手"},
}

// ApiTokenExpiryDays 允许的有效期（天），0 = 长期。
var ApiTokenExpiryDays = []int{30, 90, 180, 365, 0}

// ApiTokenView 列表 / 创建结果里的令牌（不含明文）。
type ApiTokenView struct {
	model.ApiToken
	Scopes []string `json:"scopes"`
	// Status active / expired / revoked / stale（改过密码，令牌已失效）。
	Status string `json:"status"`
}

// ApiTokenCreateInput 新建令牌。
type ApiTokenCreateInput struct {
	Name   string   `json:"name"`
	Scopes []string `json:"scopes"`
	// ExpiresInDays 30 / 90 / 180 / 365；0 = 长期。
	ExpiresInDays int `json:"expires_in_days"`
}

// ApiTokenAccess 一个有效令牌对应的身份。
type ApiTokenAccess struct {
	TokenID uint
	UserID  uint
	Scopes  []string
}

type ApiTokenService struct{ db *gorm.DB }

func NewApiToken(db *gorm.DB) *ApiTokenService { return &ApiTokenService{db: db} }

// ScopeOptions 全部可选权限，并标出当前用户能授予哪些。
func (s *ApiTokenService) ScopeOptions(userID uint) ([]ApiTokenScopeOption, error) {
	can, err := s.grantable(userID)
	if err != nil {
		return nil, err
	}
	out := make([]ApiTokenScopeOption, 0, len(apiTokenScopeCatalog))
	for _, o := range apiTokenScopeCatalog {
		o.Available = can[o.Code]
		out = append(out, o)
	}
	return out, nil
}

// grantable 用户能授予的权限：角色实际拥有的权限码；导入 = 某个店铺的店主（或超管）；分类 = 超管。
func (s *ApiTokenService) grantable(userID uint) (map[string]bool, error) {
	var perms []string
	if err := s.db.Table("user_roles ur").
		Joins("JOIN role_permissions rp ON rp.role_id = ur.role_id").
		Joins("JOIN permissions p ON p.id = rp.permission_id").
		Where("ur.user_id = ?", userID).
		Distinct("p.code").Pluck("p.code", &perms).Error; err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for _, c := range perms {
		has[c] = true
	}
	super, err := IsSuperAdmin(s.db, userID)
	if err != nil {
		return nil, err
	}
	owner := super
	if !owner {
		var n int64
		if err := s.db.Model(&model.MerchantMember{}).Where("user_id = ? AND role = ?", userID, model.MerchantRoleOwner).
			Count(&n).Error; err != nil {
			return nil, err
		}
		owner = n > 0
	}
	out := map[string]bool{}
	for _, o := range apiTokenScopeCatalog {
		switch o.Code {
		case ScopeWorkshopImport:
			out[o.Code] = owner && has["mall:product:write"]
		case ScopeCategoryManage:
			out[o.Code] = super
		case ScopeMCPDestructive:
			// 只是给已有的写权限放开不可撤销的工具：有任何一项写权限才能勾。
			out[o.Code] = super || has["mall:product:write"] || has["mall:order:write"] || has["mall:merchant:write"]
		default:
			out[o.Code] = super || has[o.Code]
		}
	}
	return out, nil
}

// Create 新建令牌：返回视图和明文（明文只这一次）。
func (s *ApiTokenService) Create(userID uint, in ApiTokenCreateInput) (*ApiTokenView, string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 60 {
		return nil, "", ErrApiTokenName
	}
	scopes := cleanList(in.Scopes)
	if len(scopes) == 0 {
		return nil, "", ErrApiTokenScopes
	}
	can, err := s.grantable(userID)
	if err != nil {
		return nil, "", err
	}
	for _, c := range scopes {
		if !can[c] {
			return nil, "", ErrApiTokenScope
		}
	}
	validDays := false
	for _, d := range ApiTokenExpiryDays {
		if d == in.ExpiresInDays {
			validDays = true
		}
	}
	if !validDays {
		return nil, "", ErrApiTokenExpiry
	}
	var active int64
	if err := s.db.Model(&model.ApiToken{}).Where("user_id = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)",
		userID, time.Now()).Count(&active).Error; err != nil {
		return nil, "", err
	}
	if active >= MaxApiTokensPerUser {
		return nil, "", ErrApiTokenLimit
	}
	var user model.User
	if err := s.db.Select("id", "token_version").First(&user, userID).Error; err != nil {
		return nil, "", err
	}
	plain := ApiTokenPrefix + randToken(32)
	row := model.ApiToken{UserID: userID, Name: name, TokenHash: sha256Hex(plain), Hint: plain[len(plain)-4:],
		Scopes: marshalCodes(scopes), UserTokenVersion: user.TokenVersion}
	if in.ExpiresInDays > 0 {
		t := time.Now().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
		row.ExpiresAt = &t
	}
	if err := s.db.Create(&row).Error; err != nil {
		return nil, "", err
	}
	v := s.view(row, user.TokenVersion)
	return &v, plain, nil
}

func (s *ApiTokenService) view(t model.ApiToken, tokenVersion int) ApiTokenView {
	v := ApiTokenView{ApiToken: t, Scopes: unmarshalCodes(t.Scopes), Status: "active"}
	switch {
	case t.RevokedAt != nil:
		v.Status = "revoked"
	case t.ExpiresAt != nil && time.Now().After(*t.ExpiresAt):
		v.Status = "expired"
	case t.UserTokenVersion != tokenVersion:
		v.Status = "stale"
	}
	return v
}

// List 当前用户的令牌（新的在前；吊销超过 30 天的不再显示）。
func (s *ApiTokenService) List(userID uint) ([]ApiTokenView, error) {
	var rows []model.ApiToken
	if err := s.db.Where("user_id = ? AND (revoked_at IS NULL OR revoked_at > ?)", userID, time.Now().AddDate(0, 0, -30)).
		Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	var user model.User
	if err := s.db.Select("id", "token_version").First(&user, userID).Error; err != nil {
		return nil, err
	}
	out := make([]ApiTokenView, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.view(r, user.TokenVersion))
	}
	return out, nil
}

// Revoke 吊销自己的令牌（立即生效）。
func (s *ApiTokenService) Revoke(userID, id uint) error {
	res := s.db.Model(&model.ApiToken{}).Where("id = ? AND user_id = ? AND revoked_at IS NULL", id, userID).
		Update("revoked_at", time.Now())
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrApiTokenGone
	}
	return nil
}

// Resolve 校验明文令牌：存在、未吊销、未过期、用户启用、用户没改过密码（token_version 未变）。
// 最近使用时间 / IP 至多每分钟写一次（MCP 一次工具调用会转发好几个内部请求）。
func (s *ApiTokenService) Resolve(raw, ip string) (*ApiTokenAccess, error) {
	if !strings.HasPrefix(raw, ApiTokenPrefix) {
		return nil, ErrApiTokenInvalid
	}
	var t model.ApiToken
	if err := s.db.Where("token_hash = ?", sha256Hex(raw)).First(&t).Error; err != nil {
		return nil, ErrApiTokenInvalid
	}
	now := time.Now()
	if t.RevokedAt != nil || (t.ExpiresAt != nil && now.After(*t.ExpiresAt)) {
		return nil, ErrApiTokenInvalid
	}
	var user model.User
	if err := s.db.Select("id", "status", "token_version").First(&user, t.UserID).Error; err != nil ||
		user.Status != model.UserStatusActive || user.TokenVersion != t.UserTokenVersion {
		return nil, ErrApiTokenInvalid
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) > time.Minute || t.LastUsedIP != ip {
		s.db.Model(&model.ApiToken{}).Where("id = ?", t.ID).
			Updates(map[string]any{"last_used_at": now, "last_used_ip": clip(ip, 64)})
	}
	return &ApiTokenAccess{TokenID: t.ID, UserID: t.UserID, Scopes: unmarshalCodes(t.Scopes)}, nil
}
