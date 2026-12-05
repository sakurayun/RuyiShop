package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/hash"
	rds "github.com/pointshop/backend/internal/redis"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// OAuthService OAuth2 授权服务：应用注册、授权码流程、令牌签发 / 刷新 / 撤销、
// 用户与管理员侧的授权管理。
type OAuthService struct {
	db  *gorm.DB
	cfg config.OAuth
}

// NewOAuth 构造 OAuthService。配置项 <=0 时兜底默认值，使老配置文件无需 oauth 段也能启动。
func NewOAuth(db *gorm.DB, cfg config.OAuth) *OAuthService {
	if cfg.AccessTTLHour <= 0 {
		cfg.AccessTTLHour = 2
	}
	if cfg.RefreshTTLDay <= 0 {
		cfg.RefreshTTLDay = 30
	}
	if cfg.CodeTTLMin <= 0 {
		cfg.CodeTTLMin = 10
	}
	if cfg.MaxGrantDays <= 0 {
		cfg.MaxGrantDays = 365
	}
	return &OAuthService{db: db, cfg: cfg}
}

// === 错误 ===
var (
	ErrOAuthClientNotFound   = errors.New("OAuth 应用不存在")
	ErrOAuthClientDisabled   = errors.New("OAuth 应用已被禁用")
	ErrOAuthClientNameEmpty  = errors.New("应用名称不能为空")
	ErrOAuthNoRedirectURI    = errors.New("至少配置一个 redirect_uri")
	ErrOAuthBadRedirectURI   = errors.New("redirect_uri 与应用注册的不匹配")
	ErrOAuthBadClientSecret  = errors.New("client_id 或 client_secret 校验失败")
	ErrOAuthNoScopeSelected  = errors.New("至少选择一个授权权限节点")
	ErrOAuthScopeOutOfRange  = errors.New("请求的权限节点超出应用预设范围")
	ErrOAuthNoGrantableScope = errors.New("你的账号不具备该应用请求的任何权限节点")
	ErrOAuthCodeInvalid      = errors.New("授权码无效或已过期")
	ErrOAuthBadPKCE          = errors.New("PKCE code_verifier 校验失败")
	ErrOAuthBadGrantType     = errors.New("不支持的 grant_type")
	ErrOAuthTokenInvalid     = errors.New("令牌无效或已过期")
	ErrOAuthGrantNotFound    = errors.New("授权记录不存在")
	ErrOAuthGrantRevoked     = errors.New("授权已被撤销")
	ErrOAuthGrantExpired     = errors.New("授权已过期")
	ErrOAuthCreateViaProduct = errors.New("请在商品详情创建")
	ErrOAuthClientUnbound    = errors.New("这个应用暂时不能授权登录（应用还没有配置好）")
	ErrOAuthDeviceLimit      = errors.New("设备数量已达上限")
	ErrUserNotFound          = errors.New("用户不存在")
	ErrOAuthNotApplication   = errors.New("仅应用程序分类商品可绑定 OAuth")
	ErrOAuthAlreadyBound     = errors.New("该商品已绑定 OAuth 客户端")
)

// === token / id 前缀 ===
const (
	oauthClientIDPrefix = "psc_"    // OAuth 应用 client_id
	oauthSecretPrefix   = "pss_"    // OAuth 应用 client_secret
	OAuthAccessPrefix   = "pso_at_" // OAuth access token（导出：中间件据此识别 OAuth 令牌）
	oauthRefreshPrefix  = "pso_rt_" // OAuth refresh token
	oauthCodePrefix     = "pso_ac_" // OAuth 授权码

	oauthCodeRedisPrefix = "pointshop:oauth:code:"
)

// scope 类型：rbac 与「用户角色权限」取交集；personal 完全由用户授权决定。
const (
	OAuthScopeKindRBAC     = "rbac"
	OAuthScopeKindPersonal = "personal"
)

// ============================ 内部辅助 ============================

// randToken 生成 url-safe 的随机串。
func randToken(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// sha256Hex 计算字符串的 SHA-256 十六进制摘要（token 入库只存哈希）。
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func marshalCodes(codes []string) string {
	if codes == nil {
		codes = []string{}
	}
	b, _ := json.Marshal(codes)
	return string(b)
}

func unmarshalCodes(s string) []string {
	out := []string{}
	if strings.TrimSpace(s) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(s), &out)
	return out
}

// cleanList 去空白、去重、保持顺序。
func cleanList(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// intersect 返回 a 中同时存在于 b 的元素，保持 a 的顺序。
func intersect(a, b []string) []string {
	set := map[string]bool{}
	for _, v := range b {
		set[v] = true
	}
	out := make([]string, 0, len(a))
	for _, v := range a {
		if set[v] {
			out = append(out, v)
		}
	}
	return out
}

// verifyPKCE 校验 PKCE code_verifier。method 为空视作 plain。
func verifyPKCE(challenge, method, verifier string) bool {
	if verifier == "" {
		return false
	}
	switch strings.ToUpper(method) {
	case "", "PLAIN":
		return subtle.ConstantTimeCompare([]byte(challenge), []byte(verifier)) == 1
	case "S256":
		sum := sha256.Sum256([]byte(verifier))
		computed := base64.RawURLEncoding.EncodeToString(sum[:])
		return subtle.ConstantTimeCompare([]byte(challenge), []byte(computed)) == 1
	default:
		return false
	}
}

// ============================ Scope 目录 ============================

// OAuthScopeView 授权页 / 管理页展示用的 scope 视图。
type OAuthScopeView struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	Group       string `json:"group"`
	Description string `json:"description"`
	Kind        string `json:"kind"` // rbac | personal
}

// ScopeCatalog 返回全部可申请的 scope：RBAC 权限节点（permissions 表）+ 个人数据范围（oauth_scopes 表）。
func (s *OAuthService) ScopeCatalog() ([]OAuthScopeView, error) {
	var perms []model.Permission
	if err := s.db.Order("id").Find(&perms).Error; err != nil {
		return nil, err
	}
	var scopes []model.OAuthScope
	if err := s.db.Order("sort_order, id").Find(&scopes).Error; err != nil {
		return nil, err
	}
	out := make([]OAuthScopeView, 0, len(perms)+len(scopes))
	for _, sc := range scopes {
		out = append(out, OAuthScopeView{
			Code: sc.Code, Name: sc.Name, Group: sc.GroupName,
			Description: sc.Description, Kind: OAuthScopeKindPersonal,
		})
	}
	for _, p := range perms {
		out = append(out, OAuthScopeView{
			Code: p.Code, Name: p.Name, Group: p.Group,
			Description: p.Description, Kind: OAuthScopeKindRBAC,
		})
	}
	return out, nil
}

// resolveScopes 把一组 scope code 解析成带名称 / 分组 / 类型的视图，保持输入顺序。
func (s *OAuthService) resolveScopes(codes []string) []OAuthScopeView {
	out := make([]OAuthScopeView, 0, len(codes))
	if len(codes) == 0 {
		return out
	}
	var perms []model.Permission
	s.db.Where("code IN ?", codes).Find(&perms)
	permByCode := map[string]model.Permission{}
	for _, p := range perms {
		permByCode[p.Code] = p
	}
	var scopes []model.OAuthScope
	s.db.Where("code IN ?", codes).Find(&scopes)
	scopeByCode := map[string]model.OAuthScope{}
	for _, sc := range scopes {
		scopeByCode[sc.Code] = sc
	}
	for _, code := range codes {
		switch {
		case scopeByCode[code].Code != "":
			sc := scopeByCode[code]
			out = append(out, OAuthScopeView{
				Code: code, Name: sc.Name, Group: sc.GroupName,
				Description: sc.Description, Kind: OAuthScopeKindPersonal,
			})
		case permByCode[code].Code != "":
			p := permByCode[code]
			out = append(out, OAuthScopeView{
				Code: code, Name: p.Name, Group: p.Group,
				Description: p.Description, Kind: OAuthScopeKindRBAC,
			})
		default:
			out = append(out, OAuthScopeView{Code: code, Name: code, Group: "其他", Kind: OAuthScopeKindRBAC})
		}
	}
	return out
}

// grantableScopeFilter 从一组 scope code 中剔除「当前用户无权授予的 RBAC 权限节点」，保持输入顺序。
//
// 个人数据 scope（oauth_scopes 表，如 profile / wallet:read）人人天生可授予；
// RBAC 权限节点（permissions 表，如 song:write / checkin:read）仅当用户经角色实际拥有时才可授予
// —— 用户不能把自己都没有的权限授权给第三方应用。
// profile:write 只给官方应用（IsFirstPartyClient）：第三方应用拿到它就能替无密码账号设密码。
func (s *OAuthService) grantableScopeFilter(c *model.OAuthClient, userID uint, codes []string) ([]string, error) {
	if !IsFirstPartyClient(c) {
		codes = withoutScope(codes, OAuthScopeProfileWrite)
	}
	if len(codes) == 0 {
		return codes, nil
	}
	// 这批 code 里属于「个人数据 scope」的集合。
	var personal []model.OAuthScope
	if err := s.db.Where("code IN ?", codes).Find(&personal).Error; err != nil {
		return nil, err
	}
	isPersonal := make(map[string]bool, len(personal))
	for _, p := range personal {
		isPersonal[p.Code] = true
	}
	// 用户经角色实际拥有的全部权限码。
	var userPerms []string
	if err := s.db.Table("user_roles ur").
		Joins("JOIN role_permissions rp ON rp.role_id = ur.role_id").
		Joins("JOIN permissions p ON p.id = rp.permission_id").
		Where("ur.user_id = ?", userID).
		Distinct("p.code").Pluck("p.code", &userPerms).Error; err != nil {
		return nil, err
	}
	hasPerm := make(map[string]bool, len(userPerms))
	for _, c := range userPerms {
		hasPerm[c] = true
	}
	out := make([]string, 0, len(codes))
	for _, code := range codes {
		// 个人数据 scope 放行；RBAC 节点须用户本人持有；既非个人数据又非用户持有的一律剔除。
		if isPersonal[code] || hasPerm[code] {
			out = append(out, code)
		}
	}
	return out, nil
}

// ============================ 应用管理（owner 后台） ============================

// OAuthClientInput 创建 / 更新应用的入参。
type OAuthClientInput struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	LogoURL      string   `json:"logo_url"`
	RedirectURIs []string `json:"redirect_uris"`
	ScopeCodes   []string `json:"scope_codes"`
	Status       int      `json:"status"`
}

// OAuthClientView 应用视图（不含 secret）。
type OAuthClientView struct {
	ID           uint             `json:"id"`
	ClientID     string           `json:"client_id"`
	Name         string           `json:"name"`
	Description  string           `json:"description"`
	LogoURL      string           `json:"logo_url"`
	RedirectURIs []string         `json:"redirect_uris"`
	ScopeCodes   []string         `json:"scope_codes"`
	Scopes       []OAuthScopeView `json:"scopes"`
	IsPublic     bool             `json:"is_public"`
	Status       int              `json:"status"`
	GrantCount   int64            `json:"grant_count"`
	ProductID    *uint            `json:"product_id,omitempty"`
	ProductName  string           `json:"product_name,omitempty"`
	CreatedAt    time.Time        `json:"created_at"`
	UpdatedAt    time.Time        `json:"updated_at"`
}

// OAuthClientSecret 创建 / 重置密钥时一次性返回的明文 secret。
type OAuthClientSecret struct {
	Client *OAuthClientView `json:"client"`
	Secret string           `json:"secret"`
}

func (s *OAuthService) clientToView(c *model.OAuthClient, grantCount int64) *OAuthClientView {
	codes := unmarshalCodes(c.ScopeCodes)
	v := &OAuthClientView{
		ID:           c.ID,
		ClientID:     c.ClientID,
		Name:         c.Name,
		Description:  c.Description,
		LogoURL:      s.clientLogo(c),
		RedirectURIs: unmarshalCodes(c.RedirectURIs),
		ScopeCodes:   codes,
		Scopes:       s.resolveScopes(codes),
		IsPublic:     c.IsPublic,
		Status:       c.Status,
		GrantCount:   grantCount,
		ProductID:    c.ProductID,
		CreatedAt:    c.CreatedAt,
		UpdatedAt:    c.UpdatedAt,
	}
	if c.ProductID != nil && *c.ProductID != 0 {
		var p model.Product
		if s.db.Select("name").First(&p, *c.ProductID).Error == nil {
			v.ProductName = p.Name
		}
	}
	return v
}

// CreateClient 已禁止从 owner 空白创建；请在应用程序商品详情创建。
func (s *OAuthService) CreateClient(operatorID uint, in OAuthClientInput) (*OAuthClientSecret, error) {
	_ = operatorID
	_ = in
	return nil, ErrOAuthCreateViaProduct
}

// UpdateClient 更新应用资料 / 状态（不动 secret）。回调地址须过 ValidateRedirectURI；
// 官方应用只有超管本人能改，且回调只能是本机回环地址；第三方应用的 profile:write 被剔除。
func (s *OAuthService) UpdateClient(actor OAuthActor, id uint, in OAuthClientInput) (*OAuthClientView, error) {
	var c model.OAuthClient
	if err := s.db.First(&c, id).Error; err != nil {
		return nil, ErrOAuthClientNotFound
	}
	first := IsFirstPartyClient(&c)
	if first {
		if err := s.assertFirstPartyEditor(actor); err != nil {
			return nil, err
		}
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, ErrOAuthClientNameEmpty
	}
	uris := cleanList(in.RedirectURIs)
	if len(uris) == 0 {
		return nil, ErrOAuthNoRedirectURI
	}
	if err := validateRedirectURIs(uris, first); err != nil {
		return nil, err
	}
	scopes := cleanList(in.ScopeCodes)
	if !first {
		scopes = withoutScope(scopes, OAuthScopeProfileWrite)
	}
	c.Name = name
	c.Description = strings.TrimSpace(in.Description)
	c.LogoURL = strings.TrimSpace(in.LogoURL)
	c.RedirectURIs = marshalCodes(uris)
	c.ScopeCodes = marshalCodes(scopes)
	if in.Status == model.OAuthClientDisabled {
		c.Status = model.OAuthClientDisabled
	} else {
		c.Status = model.OAuthClientEnabled
	}
	if err := s.db.Save(&c).Error; err != nil {
		return nil, err
	}
	return s.clientToView(&c, s.activeGrantCount(c.ClientID)), nil
}

// ListClients 列出全部应用（按创建时间倒序）。
func (s *OAuthService) ListClients() ([]OAuthClientView, error) {
	var clients []model.OAuthClient
	if err := s.db.Order("id DESC").Find(&clients).Error; err != nil {
		return nil, err
	}
	counts := s.grantCountsByClient()
	out := make([]OAuthClientView, 0, len(clients))
	for i := range clients {
		out = append(out, *s.clientToView(&clients[i], counts[clients[i].ClientID]))
	}
	return out, nil
}

// GetClient 取单个应用视图。
func (s *OAuthService) GetClient(id uint) (*OAuthClientView, error) {
	var c model.OAuthClient
	if err := s.db.First(&c, id).Error; err != nil {
		return nil, ErrOAuthClientNotFound
	}
	return s.clientToView(&c, s.activeGrantCount(c.ClientID)), nil
}

// DeleteClient 删除应用，并撤销其全部授权与令牌。官方应用只有超管本人能删。
func (s *OAuthService) DeleteClient(actor OAuthActor, id uint) error {
	var c model.OAuthClient
	if err := s.db.First(&c, id).Error; err != nil {
		return ErrOAuthClientNotFound
	}
	if IsFirstPartyClient(&c) {
		if err := s.assertFirstPartyEditor(actor); err != nil {
			return err
		}
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.OAuthToken{}).
			Where("client_id = ? AND revoked = false", c.ClientID).
			Update("revoked", true).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.OAuthGrant{}).
			Where("client_id = ?", c.ClientID).
			Update("status", model.OAuthGrantRevoked).Error; err != nil {
			return err
		}
		return tx.Delete(&model.OAuthClient{}, id).Error
	})
}

// ProductOAuthView 应用程序商品「登录与授权」面板。
type ProductOAuthView struct {
	Bound                bool             `json:"bound"`
	ProductID            uint             `json:"product_id"`
	OAuthMaxDevices      int              `json:"oauth_max_devices"`
	GrantToAllRegistered bool             `json:"grant_to_all_registered"`
	ClientID             string           `json:"client_id,omitempty"`
	ClientPK             uint             `json:"client_pk,omitempty"`
	Name                 string           `json:"name,omitempty"`
	RedirectURIs         []string         `json:"redirect_uris"`
	ScopeCodes           []string         `json:"scope_codes"`
	Scopes               []OAuthScopeView `json:"scopes,omitempty"`
	IsPublic             bool             `json:"is_public"`
	Status               int              `json:"status,omitempty"`
}

type ProductOAuthInput struct {
	OAuthMaxDevices      *int     `json:"oauth_max_devices"`
	GrantToAllRegistered *bool    `json:"grant_to_all_registered"`
	RedirectURIs         []string `json:"redirect_uris"`
	ScopeCodes           []string `json:"scope_codes"`
}

func (s *OAuthService) loadApplicationProduct(productID uint) (*model.Product, error) {
	if productID == 0 {
		return nil, ErrProductNotFound
	}
	var p model.Product
	if err := s.db.First(&p, productID).Error; err != nil {
		return nil, ErrProductNotFound
	}
	ok, err := ProductInApplicationCategory(s.db, p.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrOAuthNotApplication
	}
	return &p, nil
}

func (s *OAuthService) clientByProductID(productID uint) (*model.OAuthClient, error) {
	var c model.OAuthClient
	err := s.db.Where("product_id = ?", productID).First(&c).Error
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *OAuthService) productOAuthView(p *model.Product, c *model.OAuthClient) *ProductOAuthView {
	v := &ProductOAuthView{
		ProductID:            p.ID,
		OAuthMaxDevices:      p.OAuthMaxDevices,
		GrantToAllRegistered: p.GrantToAllRegistered,
		RedirectURIs:         []string{},
		ScopeCodes:           []string{},
	}
	if c == nil {
		return v
	}
	codes := unmarshalCodes(c.ScopeCodes)
	v.Bound = true
	v.ClientID = c.ClientID
	v.ClientPK = c.ID
	v.Name = c.Name
	v.RedirectURIs = unmarshalCodes(c.RedirectURIs)
	v.ScopeCodes = codes
	v.Scopes = s.resolveScopes(codes)
	v.IsPublic = c.IsPublic
	v.Status = c.Status
	return v
}

// GetProductOAuth 按路由 :id 读取应用程序商品的 OAuth 配置（C1）。
func (s *OAuthService) GetProductOAuth(productID uint) (*ProductOAuthView, error) {
	p, err := s.loadApplicationProduct(productID)
	if err != nil {
		return nil, err
	}
	c, err := s.clientByProductID(productID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return s.productOAuthView(p, nil), nil
	}
	if err != nil {
		return nil, err
	}
	return s.productOAuthView(p, c), nil
}

// CreateProductOAuth 为应用程序商品创建公共 PKCE 客户端并绑定（C1：productID 来自路由）。
func (s *OAuthService) CreateProductOAuth(productID, operatorID uint) (*ProductOAuthView, error) {
	p, err := s.loadApplicationProduct(productID)
	if err != nil {
		return nil, err
	}
	existing, err := s.clientByProductID(productID)
	if err == nil && existing != nil {
		return nil, ErrOAuthAlreadyBound
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	scopes := []string{"profile", OAuthScopeAppLicense}
	pid := productID
	c := model.OAuthClient{
		ClientID:     oauthClientIDPrefix + randToken(12),
		SecretHash:   "",
		Name:         p.Name,
		Description:  strings.TrimSpace(p.Brief),
		RedirectURIs: marshalCodes([]string{}),
		ScopeCodes:   marshalCodes(scopes),
		IsPublic:     true,
		ProductID:    &pid,
		Status:       model.OAuthClientEnabled,
		CreatedBy:    operatorID,
	}
	if err := s.db.Create(&c).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, ErrOAuthAlreadyBound
		}
		return nil, err
	}
	return s.productOAuthView(p, &c), nil
}

// UpdateProductOAuth 更新设备上限、默认发放、回调与可选 scope（C1）。
//
// 回调地址须过 ValidateRedirectURI。挂着官方客户端（IsFirstPartyClient）时，回调与 scope 有变化
// 就要求 actor 是超管本人，且回调只能是本机回环地址；设备上限与默认发放照常由店铺修改。
// 店铺自建的客户端只能预设个人数据 scope：后台权限节点拒绝，profile:write 剔除。
func (s *OAuthService) UpdateProductOAuth(actor OAuthActor, productID uint, in ProductOAuthInput) (*ProductOAuthView, error) {
	p, err := s.loadApplicationProduct(productID)
	if err != nil {
		return nil, err
	}
	// 先校验客户端那部分，免得商品字段已经写进去了才被拒。
	c, err := s.clientByProductID(productID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		if in.RedirectURIs != nil || in.ScopeCodes != nil {
			return nil, ErrOAuthClientNotFound
		}
		c = nil
	} else if err != nil {
		return nil, err
	}
	clientUpdates := map[string]any{}
	if c != nil {
		if clientUpdates, err = s.productClientUpdates(actor, c, in); err != nil {
			return nil, err
		}
	}

	prodUpdates := map[string]any{}
	enableGrant := false
	if in.OAuthMaxDevices != nil {
		max := *in.OAuthMaxDevices
		if max < 0 {
			max = 0
		}
		prodUpdates["oauth_max_devices"] = max
		p.OAuthMaxDevices = max
	}
	if in.GrantToAllRegistered != nil {
		prodUpdates["grant_to_all_registered"] = *in.GrantToAllRegistered
		if *in.GrantToAllRegistered && !p.GrantToAllRegistered {
			enableGrant = true
		}
		p.GrantToAllRegistered = *in.GrantToAllRegistered
	}
	if len(prodUpdates) > 0 {
		if err := s.db.Model(p).Updates(prodUpdates).Error; err != nil {
			return nil, err
		}
	}
	if enableGrant {
		if err := BackfillGrantToAllLicenses(s.db); err != nil {
			return nil, err
		}
	}

	if c == nil {
		return s.productOAuthView(p, nil), nil
	}
	if len(clientUpdates) > 0 {
		if err := s.db.Model(c).Updates(clientUpdates).Error; err != nil {
			return nil, err
		}
		if v, ok := clientUpdates["redirect_uris"].(string); ok {
			c.RedirectURIs = v
		}
		if v, ok := clientUpdates["scope_codes"].(string); ok {
			c.ScopeCodes = v
		}
	}
	return s.productOAuthView(p, c), nil
}

// productClientUpdates 校验商品页提交的回调与 scope，返回要写入客户端的字段（没有变化的不写）。
func (s *OAuthService) productClientUpdates(actor OAuthActor, c *model.OAuthClient, in ProductOAuthInput) (map[string]any, error) {
	first := IsFirstPartyClient(c)
	updates := map[string]any{}
	if in.RedirectURIs != nil {
		uris := cleanList(in.RedirectURIs)
		if v := marshalCodes(uris); v != marshalCodes(unmarshalCodes(c.RedirectURIs)) {
			if err := validateRedirectURIs(uris, first); err != nil {
				return nil, err
			}
			updates["redirect_uris"] = v
		}
	}
	if in.ScopeCodes != nil {
		codes := cleanList(in.ScopeCodes)
		if !first {
			codes = withoutScope(codes, OAuthScopeProfileWrite)
		}
		if v := marshalCodes(codes); v != marshalCodes(unmarshalCodes(c.ScopeCodes)) {
			if !first {
				personal, err := s.personalScopeCodes(codes)
				if err != nil {
					return nil, err
				}
				if len(personal) != len(codes) {
					return nil, fmt.Errorf("%w：%s", ErrOAuthShopScopeNotPersonal, strings.Join(withoutAll(codes, personal), ", "))
				}
			}
			updates["scope_codes"] = v
		}
	}
	if first && len(updates) > 0 {
		if err := s.assertFirstPartyEditor(actor); err != nil {
			return nil, err
		}
	}
	return updates, nil
}

// withoutAll 返回 a 中不在 b 里的元素，保持 a 的顺序。
func withoutAll(a, b []string) []string {
	set := make(map[string]bool, len(b))
	for _, v := range b {
		set[v] = true
	}
	out := make([]string, 0, len(a))
	for _, v := range a {
		if !set[v] {
			out = append(out, v)
		}
	}
	return out
}

func disableOAuthForDeletedProduct(tx *gorm.DB, productID uint) error {
	if tx == nil || productID == 0 {
		return nil
	}
	var clients []model.OAuthClient
	if err := tx.Where("product_id = ?", productID).Find(&clients).Error; err != nil {
		return err
	}
	for i := range clients {
		c := &clients[i]
		if err := tx.Model(c).Update("status", model.OAuthClientDisabled).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.OAuthToken{}).
			Where("client_id = ? AND revoked = false", c.ClientID).
			Update("revoked", true).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.OAuthGrant{}).
			Where("client_id = ?", c.ClientID).
			Update("status", model.OAuthGrantRevoked).Error; err != nil {
			return err
		}
	}
	return nil
}

// RegenerateSecret 重置应用的 client_secret，返回一次性明文。
func (s *OAuthService) RegenerateSecret(id uint) (*OAuthClientSecret, error) {
	var c model.OAuthClient
	if err := s.db.First(&c, id).Error; err != nil {
		return nil, ErrOAuthClientNotFound
	}
	secret := oauthSecretPrefix + randToken(24)
	secretHash, err := hash.Password(secret)
	if err != nil {
		return nil, err
	}
	if err := s.db.Model(&c).Update("secret_hash", secretHash).Error; err != nil {
		return nil, err
	}
	return &OAuthClientSecret{Client: s.clientToView(&c, s.activeGrantCount(c.ClientID)), Secret: secret}, nil
}

func (s *OAuthService) activeGrantCount(clientID string) int64 {
	var n int64
	s.db.Model(&model.OAuthGrant{}).
		Where("client_id = ? AND status = ?", clientID, model.OAuthGrantActive).
		Count(&n)
	return n
}

func (s *OAuthService) grantCountsByClient() map[string]int64 {
	type row struct {
		ClientID string
		N        int64
	}
	var rows []row
	s.db.Model(&model.OAuthGrant{}).
		Select("client_id, count(*) as n").
		Where("status = ?", model.OAuthGrantActive).
		Group("client_id").Scan(&rows)
	out := map[string]int64{}
	for _, r := range rows {
		out[r.ClientID] = r.N
	}
	return out
}

// ============================ 授权流程 ============================

// OAuthAuthorizeInfo 授权同意页所需的展示信息。
type OAuthAuthorizeInfo struct {
	Client           OAuthClientBrief `json:"client"`
	Scopes           []OAuthScopeView `json:"scopes"`
	ExistingGrant    *OAuthGrantBrief `json:"existing_grant"`
	RedirectURI      string           `json:"redirect_uri"`
	State            string           `json:"state"`
	MaxDevices       int              `json:"max_devices"`
	ActiveTokenCount int64            `json:"active_token_count"` // 在线设备数（不含本设备的旧会话）
	GrantID          uint             `json:"grant_id,omitempty"`
	// Devices 当前在线的设备，超限时供用户勾选退出。
	Devices []OAuthSessionView `json:"devices"`
}

type OAuthClientBrief struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	LogoURL     string `json:"logo_url"`
}

type OAuthGrantBrief struct {
	ScopeCodes []string   `json:"scope_codes"`
	ExpiresAt  *time.Time `json:"expires_at"`
}

// AuthorizeInfo 校验授权请求并返回同意页展示数据。
// scopeParam 为请求的 scope（空格分隔，可空 → 取应用预设的全部）。
// deviceID 为客户端在授权链接上带的 device_id（可空）：同一设备重新登录不占新名额。
func (s *OAuthService) AuthorizeInfo(clientID, redirectURI, scopeParam, state, deviceID string, userID uint) (*OAuthAuthorizeInfo, error) {
	c, err := s.loadEnabledClient(clientID)
	if err != nil {
		return nil, err
	}
	if !redirectURIAllowed(c, redirectURI) {
		return nil, ErrOAuthBadRedirectURI
	}
	preset := unmarshalCodes(c.ScopeCodes)
	requested := preset
	if strings.TrimSpace(scopeParam) != "" {
		requested = intersect(cleanList(strings.Fields(scopeParam)), preset)
	}
	if len(requested) == 0 {
		return nil, ErrOAuthScopeOutOfRange
	}
	// 只展示当前用户「有权授予」的节点：个人数据 scope 人人可授；RBAC 权限节点须用户本人持有。
	requested, err = s.grantableScopeFilter(c, userID, requested)
	if err != nil {
		return nil, err
	}
	if len(requested) == 0 {
		return nil, ErrOAuthNoGrantableScope
	}
	info := &OAuthAuthorizeInfo{
		Client:      OAuthClientBrief{Name: c.Name, Description: c.Description, LogoURL: s.clientLogo(c)},
		Scopes:      s.resolveScopes(requested),
		RedirectURI: redirectURI,
		State:       state,
		MaxDevices:  s.deviceLimitFor(s.db, c, userID),
		Devices:     []OAuthSessionView{},
	}
	deviceID = cleanDeviceText(deviceID, 128)
	var g model.OAuthGrant
	if err := s.db.Where("client_id = ? AND user_id = ? AND status = ?",
		clientID, userID, model.OAuthGrantActive).First(&g).Error; err == nil {
		info.ExistingGrant = &OAuthGrantBrief{
			ScopeCodes: unmarshalCodes(g.ScopeCodes),
			ExpiresAt:  g.ExpiresAt,
		}
		info.GrantID = g.ID
	}
	_, _ = s.sweepSupersededSessions(s.db, c.ClientID, userID)
	info.ActiveTokenCount = activeSessionCount(s.db, c.ClientID, userID, deviceID)
	q := activeSessions(s.db).Where("client_id = ? AND user_id = ?", c.ClientID, userID)
	if deviceID != "" {
		q = q.Where("device_id <> ?", deviceID)
	}
	var rows []model.OAuthSession
	if err := q.Order("id DESC").Find(&rows).Error; err == nil {
		info.Devices = sessionViews(rows)
	}
	return info, nil
}

// OAuthApproveInput 用户在同意页提交的授权决策。
type OAuthApproveInput struct {
	ClientID            string   `json:"client_id"`
	RedirectURI         string   `json:"redirect_uri"`
	State               string   `json:"state"`
	Scopes              []string `json:"scopes"`        // 用户勾选的子集
	DurationDays        int      `json:"duration_days"` // 0 = 长期有效
	CodeChallenge       string   `json:"code_challenge"`
	CodeChallengeMethod string   `json:"code_challenge_method"`
	Approved            bool     `json:"approved"`
	// DeviceID 授权链接上的 device_id（可空），与令牌端点上报的一致时不占新名额。
	DeviceID string `json:"device_id"`
}

// oauthCodeData Redis 中暂存的授权码上下文。
type oauthCodeData struct {
	ClientID            string   `json:"client_id"`
	UserID              uint     `json:"user_id"`
	GrantID             uint     `json:"grant_id"`
	RedirectURI         string   `json:"redirect_uri"`
	Scopes              []string `json:"scopes"`
	CodeChallenge       string   `json:"code_challenge"`
	CodeChallengeMethod string   `json:"code_challenge_method"`
}

// Approve 处理授权决策，返回应跳转回第三方的最终 URL。
// 用户拒绝时返回带 error=access_denied 的 URL。
func (s *OAuthService) Approve(ctx context.Context, userID uint, in OAuthApproveInput) (string, error) {
	c, err := s.loadEnabledClient(in.ClientID)
	if err != nil {
		return "", err
	}
	if !redirectURIAllowed(c, in.RedirectURI) {
		return "", ErrOAuthBadRedirectURI
	}
	if !in.Approved {
		return buildRedirect(in.RedirectURI, map[string]string{
			"error":             "access_denied",
			"error_description": "user denied the request",
			"state":             in.State,
		}), nil
	}
	preset := unmarshalCodes(c.ScopeCodes)
	selected := intersect(cleanList(in.Scopes), preset)
	// 后端拦截：剔除用户无权授予的 RBAC 权限节点 —— 普通用户即便提交也不会被授权。
	selected, err = s.grantableScopeFilter(c, userID, selected)
	if err != nil {
		return "", err
	}
	if len(selected) == 0 {
		return "", ErrOAuthNoScopeSelected
	}
	if err := s.assertDeviceSlot(s.db, c, userID, cleanDeviceText(in.DeviceID, 128)); err != nil {
		return "", err
	}

	var expiresAt *time.Time
	if in.DurationDays > 0 {
		days := in.DurationDays
		if days > s.cfg.MaxGrantDays {
			days = s.cfg.MaxGrantDays
		}
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		expiresAt = &t
	}

	grant, err := s.upsertGrant(in.ClientID, userID, selected, expiresAt)
	if err != nil {
		return "", err
	}

	code := oauthCodePrefix + randToken(32)
	payload, _ := json.Marshal(oauthCodeData{
		ClientID:            in.ClientID,
		UserID:              userID,
		GrantID:             grant.ID,
		RedirectURI:         in.RedirectURI,
		Scopes:              selected,
		CodeChallenge:       strings.TrimSpace(in.CodeChallenge),
		CodeChallengeMethod: strings.TrimSpace(in.CodeChallengeMethod),
	})
	if err := rds.PutEphemeral(ctx, oauthCodeRedisPrefix+code, string(payload),
		time.Duration(s.cfg.CodeTTLMin)*time.Minute); err != nil {
		return "", err
	}
	return buildRedirect(in.RedirectURI, map[string]string{
		"code":  code,
		"state": in.State,
	}), nil
}

func (s *OAuthService) upsertGrant(clientID string, userID uint, scopes []string, expiresAt *time.Time) (*model.OAuthGrant, error) {
	var g model.OAuthGrant
	err := s.db.Where("client_id = ? AND user_id = ?", clientID, userID).First(&g).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		g = model.OAuthGrant{
			ClientID:   clientID,
			UserID:     userID,
			ScopeCodes: marshalCodes(scopes),
			ExpiresAt:  expiresAt,
			Status:     model.OAuthGrantActive,
		}
		if err := s.db.Create(&g).Error; err != nil {
			return nil, err
		}
	case err == nil:
		g.ScopeCodes = marshalCodes(scopes)
		g.ExpiresAt = expiresAt
		g.Status = model.OAuthGrantActive
		if err := s.db.Save(&g).Error; err != nil {
			return nil, err
		}
	default:
		return nil, err
	}
	return &g, nil
}

// ============================ 令牌签发 / 刷新 / 撤销 ============================

// OAuthTokenResult 令牌端点的返回体（明文 token 仅此一次）。
type OAuthTokenResult struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	Scope        string `json:"scope"`
}

// ExchangeCode 用授权码换取令牌对（grant_type=authorization_code）。
// 每次换票开启一个新的登录会话（一台设备）；device.ID 与已有活跃会话相同时接替旧会话。
func (s *OAuthService) ExchangeCode(ctx context.Context, clientID, clientSecret, code, redirectURI, codeVerifier, ua, ip string, device OAuthDeviceInfo) (*OAuthTokenResult, error) {
	c, err := s.authClient(clientID, clientSecret)
	if err != nil {
		return nil, err
	}
	raw, ok := rds.TakeEphemeral(ctx, oauthCodeRedisPrefix+code)
	if !ok {
		return nil, ErrOAuthCodeInvalid
	}
	var data oauthCodeData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return nil, ErrOAuthCodeInvalid
	}
	if data.ClientID != c.ClientID {
		return nil, ErrOAuthCodeInvalid
	}
	if data.RedirectURI != redirectURI {
		return nil, ErrOAuthBadRedirectURI
	}
	// 公共客户端必须使用 PKCE —— 没有 secret，PKCE 是它唯一的身份证明。
	if c.IsPublic && data.CodeChallenge == "" {
		return nil, ErrOAuthBadPKCE
	}
	if data.CodeChallenge != "" && !verifyPKCE(data.CodeChallenge, data.CodeChallengeMethod, codeVerifier) {
		return nil, ErrOAuthBadPKCE
	}
	grant, err := s.loadActiveGrant(data.GrantID)
	if err != nil {
		return nil, err
	}
	return s.openSession(c, grant, device, ua, ip)
}

// openSession 开启一个登录会话并签发首对令牌：校验设备名额（锁授权行防并发突破），
// 同一 device_id 的旧会话被接替。
func (s *OAuthService) openSession(c *model.OAuthClient, grant *model.OAuthGrant, device OAuthDeviceInfo, ua, ip string) (*OAuthTokenResult, error) {
	res, _, err := s.openSessionAs(c, grant, device, "", ua, ip)
	return res, err
}

// openSessionAs 同 openSession，记下登录方式（应用内登录为 sms / password），并返回新会话 ID。
func (s *OAuthService) openSessionAs(c *model.OAuthClient, grant *model.OAuthGrant, device OAuthDeviceInfo, method, ua, ip string) (*OAuthTokenResult, uint, error) {
	dev := device.clean()
	var sessionID uint
	var res *OAuthTokenResult
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// 锁授权行，串行化同一用户的并发登录，避免同时换票突破设备上限。
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&model.OAuthGrant{}, grant.ID).Error; err != nil {
			return err
		}
		// 先清掉已被新登录取代的旧会话，免得它们占着名额把这次登录挡住。
		if _, err := s.sweepSupersededSessions(tx, c.ClientID, grant.UserID); err != nil {
			return err
		}
		if err := s.assertDeviceSlot(tx, c, grant.UserID, dev.ID); err != nil {
			return err
		}
		if dev.ID != "" {
			if _, err := endSessions(tx, func(q *gorm.DB) *gorm.DB {
				return q.Where("client_id = ? AND user_id = ? AND device_id = ?", c.ClientID, grant.UserID, dev.ID)
			}, model.OAuthSessionEndReplaced, 0); err != nil {
				return err
			}
		}
		sess := model.OAuthSession{
			GrantID: grant.ID, ClientID: grant.ClientID, UserID: grant.UserID,
			DeviceID: dev.ID, DeviceName: dev.Name, FirstIP: truncate(ip, 64),
			AuthMethod: truncate(method, 16),
		}
		if err := tx.Create(&sess).Error; err != nil {
			return err
		}
		sessionID = sess.ID
		var err error
		res, err = s.issueToken(tx, grant, &sess, ua, ip)
		return err
	})
	if err != nil {
		return nil, 0, err
	}
	// 这次登录可能刚好取代了本机（未上报 device_id 的）旧会话；尽力清理，失败不影响登录。
	_, _ = s.sweepSupersededSessions(s.db, c.ClientID, grant.UserID)
	return res, sessionID, nil
}

// personalScopeCodes 取 codes 里属于个人数据范围（oauth_scopes）的部分，保持顺序；RBAC 节点被剔除。
func (s *OAuthService) personalScopeCodes(codes []string) ([]string, error) {
	if len(codes) == 0 {
		return codes, nil
	}
	var personal []string
	if err := s.db.Model(&model.OAuthScope{}).Where("code IN ?", codes).Pluck("code", &personal).Error; err != nil {
		return nil, err
	}
	return intersect(codes, personal), nil
}

// upsertNativeGrant 应用内登录的授权：授予该应用预设的全部个人数据 scope，长期有效。
//
// 与授权页的 upsertGrant 不同，这里**合并**而不是替换已有 scope：同一个客户端可能还经授权页
// 拿过 RBAC 节点（如桌面端发布工具用同一个 client 申请 mall:app-publish），应用内登录不能把它们冲掉。
// 已撤销的授权视为重新授权，scope 直接替换。
func (s *OAuthService) upsertNativeGrant(c *model.OAuthClient, userID uint) (*model.OAuthGrant, error) {
	scopes, err := s.personalScopeCodes(unmarshalCodes(c.ScopeCodes))
	if err != nil {
		return nil, err
	}
	if len(scopes) == 0 {
		return nil, ErrOAuthNoScopeSelected
	}
	var g model.OAuthGrant
	err = s.db.Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("client_id = ? AND user_id = ?", c.ClientID, userID).First(&g).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			g = model.OAuthGrant{
				ClientID: c.ClientID, UserID: userID,
				ScopeCodes: marshalCodes(scopes), Status: model.OAuthGrantActive,
			}
			return tx.Create(&g).Error
		case err != nil:
			return err
		}
		merged := scopes
		if g.Status == model.OAuthGrantActive {
			merged = cleanList(append(unmarshalCodes(g.ScopeCodes), scopes...))
		}
		g.ScopeCodes = marshalCodes(merged)
		g.ExpiresAt = nil
		g.Status = model.OAuthGrantActive
		return tx.Model(&model.OAuthGrant{}).Where("id = ?", g.ID).Updates(map[string]any{
			"scope_codes": g.ScopeCodes, "expires_at": nil, "status": g.Status,
		}).Error
	})
	if err != nil {
		// 并发的首次登录可能同时插入：唯一约束挡住后一个，读回已建好的那行即可。
		if isUniqueViolation(err) {
			if e := s.db.Where("client_id = ? AND user_id = ?", c.ClientID, userID).First(&g).Error; e == nil {
				return &g, nil
			}
		}
		return nil, err
	}
	return &g, nil
}

// RefreshToken 用 refresh token 轮换出新的令牌对（grant_type=refresh_token）。
// 新令牌沿用原登录会话；device.Name 非空时顺带更新设备名。
func (s *OAuthService) RefreshToken(clientID, clientSecret, refreshToken, ua, ip string, device OAuthDeviceInfo) (*OAuthTokenResult, error) {
	c, err := s.authClient(clientID, clientSecret)
	if err != nil {
		return nil, err
	}
	var tok model.OAuthToken
	if err := s.db.Where("refresh_token_hash = ?", sha256Hex(refreshToken)).First(&tok).Error; err != nil {
		return nil, ErrOAuthTokenInvalid
	}
	if tok.ClientID != c.ClientID || time.Now().After(tok.RefreshExpiresAt) {
		return nil, ErrOAuthTokenInvalid
	}
	grant, err := s.loadActiveGrant(tok.GrantID)
	if err != nil {
		return nil, err
	}
	dev := device.clean()
	var res *OAuthTokenResult
	err = s.db.Transaction(func(tx *gorm.DB) error {
		// 轮换：旧令牌对整体作废。条件更新保证同一 refresh token 只能用一次。
		r := tx.Model(&model.OAuthToken{}).Where("id = ? AND revoked = false", tok.ID).Update("revoked", true)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			// 已作废：只有「上次轮换的新令牌没送到客户端」这一种情况可以再换一次。
			ok, err := revokeUndeliveredSuccessor(tx, &tok)
			if err != nil {
				return err
			}
			if !ok {
				return ErrOAuthTokenInvalid
			}
			if logger.L != nil {
				logger.L.Info("oauth: 上次轮换的新令牌未送达，用旧 refresh token 重新签发",
					"user_id", tok.UserID, "client_id", tok.ClientID, "session_id", tok.SessionID)
			}
		}
		var sess model.OAuthSession
		if tok.SessionID != 0 {
			if err := tx.First(&sess, tok.SessionID).Error; err != nil {
				return ErrOAuthTokenInvalid
			}
			if sess.EndedAt != nil {
				return ErrOAuthTokenInvalid
			}
		} else {
			// 启动回填之后仍无会话的令牌理论上不存在；兜底补一个会话。
			sess = model.OAuthSession{GrantID: grant.ID, ClientID: grant.ClientID, UserID: grant.UserID, FirstIP: truncate(tok.IP, 64)}
			if err := tx.Create(&sess).Error; err != nil {
				return err
			}
		}
		updates := map[string]any{}
		if dev.Name != "" && dev.Name != sess.DeviceName {
			updates["device_name"] = dev.Name
		}
		if dev.ID != "" && sess.DeviceID == "" {
			updates["device_id"] = dev.ID
		}
		if len(updates) > 0 {
			if err := tx.Model(&sess).Updates(updates).Error; err != nil {
				return err
			}
		}
		var err error
		res, err = s.issueToken(tx, grant, &sess, ua, ip)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// revokeUndeliveredSuccessor 轮换签发的新令牌对只在那一次响应里出现。响应在路上丢了（网络中断、超时）时，客户端
// 手里只剩刚作废的旧 refresh token，下一次刷新就被当成登录失效 —— 桌面端因此强制退出登录，丢掉内存里还没同步的
// 修改。所以：tok 是同一会话里唯一一个后继令牌的直接前一个（会话里的新令牌只来自轮换，登录总是开新会话），而这个
// 后继从来没被用过（没有请求用过它的 access token，也没拿它刷新过），就认定它没送到：把它作废，由调用方重新签发。
// 后继一旦用过，旧令牌照样失效。会话已结束（退出登录、撤销设备、被新登录取代）时调用方随后拒绝，整个事务回滚。
// 作废的后继把到期时间设为签发时刻（从未有效）：它自己不能再拿来换，也不算后继 —— 响应连续丢几次也能接上。
func revokeUndeliveredSuccessor(tx *gorm.DB, tok *model.OAuthToken) (bool, error) {
	if tok.SessionID == 0 {
		return false, nil
	}
	var next []model.OAuthToken
	if err := tx.Where("session_id = ? AND id > ? AND refresh_expires_at > created_at", tok.SessionID, tok.ID).
		Order("id").Limit(2).Find(&next).Error; err != nil {
		return false, err
	}
	if len(next) != 1 { // 没有后继（例如被单独吊销），或后继已经又轮换过
		return false, nil
	}
	n := next[0]
	if n.Revoked || n.LastUsedAt != nil || n.GrantID != tok.GrantID || time.Now().After(n.RefreshExpiresAt) {
		return false, nil
	}
	r := tx.Model(&model.OAuthToken{}).Where("id = ? AND revoked = false AND last_used_at IS NULL", n.ID).
		Updates(map[string]any{"revoked": true, "refresh_expires_at": gorm.Expr("created_at")})
	if r.Error != nil {
		return false, r.Error
	}
	return r.RowsAffected == 1, nil
}

// issueToken 在会话下签发一对新令牌并落库，同时刷新会话的环境与到期时间。
func (s *OAuthService) issueToken(tx *gorm.DB, grant *model.OAuthGrant, sess *model.OAuthSession, ua, ip string) (*OAuthTokenResult, error) {
	access := OAuthAccessPrefix + randToken(32)
	refresh := oauthRefreshPrefix + randToken(32)
	now := time.Now()
	accessExp := now.Add(time.Duration(s.cfg.AccessTTLHour) * time.Hour)
	refreshExp := now.Add(time.Duration(s.cfg.RefreshTTLDay) * 24 * time.Hour)
	// 令牌有效期不得超过授权本身的有效期。
	if grant.ExpiresAt != nil {
		if grant.ExpiresAt.Before(accessExp) {
			accessExp = *grant.ExpiresAt
		}
		if grant.ExpiresAt.Before(refreshExp) {
			refreshExp = *grant.ExpiresAt
		}
	}
	tok := model.OAuthToken{
		GrantID:          grant.ID,
		ClientID:         grant.ClientID,
		UserID:           grant.UserID,
		SessionID:        sess.ID,
		AccessTokenHash:  sha256Hex(access),
		RefreshTokenHash: sha256Hex(refresh),
		AccessExpiresAt:  accessExp,
		RefreshExpiresAt: refreshExp,
		UserAgent:        truncate(ua, 300),
		IP:               truncate(ip, 64),
	}
	if err := tx.Create(&tok).Error; err != nil {
		return nil, err
	}
	if err := tx.Model(sess).Updates(map[string]any{
		"user_agent": tok.UserAgent, "ip": tok.IP, "expires_at": refreshExp,
	}).Error; err != nil {
		return nil, err
	}
	return &OAuthTokenResult{
		AccessToken:  access,
		RefreshToken: refresh,
		TokenType:    "Bearer",
		ExpiresIn:    int64(time.Until(accessExp).Seconds()),
		Scope:        strings.Join(unmarshalCodes(grant.ScopeCodes), " "),
	}, nil
}

// RevokeByToken 第三方主动吊销自己的令牌（RFC 7009）。token 可为 access 或 refresh。
func (s *OAuthService) RevokeByToken(clientID, clientSecret, token string) error {
	c, err := s.authClient(clientID, clientSecret)
	if err != nil {
		return err
	}
	h := sha256Hex(token)
	var tok model.OAuthToken
	err = s.db.Where("client_id = ? AND (access_token_hash = ? OR refresh_token_hash = ?)", c.ClientID, h, h).First(&tok).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // RFC 7009：未知令牌也视为成功
	}
	if err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.OAuthToken{}).Where("id = ?", tok.ID).Update("revoked", true).Error; err != nil {
			return err
		}
		// 客户端退出登录 = 这台设备下线，释放设备名额。
		_, err := endSessions(tx, func(q *gorm.DB) *gorm.DB { return q.Where("id = ?", tok.SessionID) },
			model.OAuthSessionEndLogout, tok.UserID)
		return err
	})
}

// ResolveAccessToken 校验 OAuth access token，返回授权用户、应用与「当前」已授权 scope。
// 中间件每次请求调用 —— grant 实时读取，因此撤销 / 改权限下一次请求即生效。
func (s *OAuthService) ResolveAccessToken(raw string) (userID uint, clientID string, scopes []string, err error) {
	a, err := s.ResolveAccess(raw)
	if err != nil {
		return 0, "", nil, err
	}
	return a.UserID, a.ClientID, a.Scopes, nil
}

// OAuthAccess 一个有效 access token 对应的授权上下文。
type OAuthAccess struct {
	UserID   uint
	ClientID string
	Scopes   []string
	// SessionID 令牌所属的登录会话（一台设备）；改密时据此保留发起方这台设备。
	SessionID uint
}

// ResolveAccess 同 ResolveAccessToken，另外带出令牌所属的登录会话。
func (s *OAuthService) ResolveAccess(raw string) (*OAuthAccess, error) {
	var tok model.OAuthToken
	if e := s.db.Where("access_token_hash = ?", sha256Hex(raw)).First(&tok).Error; e != nil {
		return nil, ErrOAuthTokenInvalid
	}
	if tok.Revoked || time.Now().After(tok.AccessExpiresAt) {
		return nil, ErrOAuthTokenInvalid
	}
	var grant model.OAuthGrant
	if e := s.db.First(&grant, tok.GrantID).Error; e != nil {
		return nil, ErrOAuthGrantNotFound
	}
	if grant.Status != model.OAuthGrantActive {
		return nil, ErrOAuthGrantRevoked
	}
	if grant.ExpiresAt != nil && time.Now().After(*grant.ExpiresAt) {
		return nil, ErrOAuthGrantExpired
	}
	now := time.Now()
	s.db.Model(&model.OAuthToken{}).Where("id = ?", tok.ID).Update("last_used_at", now)
	s.db.Model(&model.OAuthGrant{}).Where("id = ?", grant.ID).Update("last_used_at", now)
	if tok.SessionID != 0 {
		s.db.Model(&model.OAuthSession{}).Where("id = ?", tok.SessionID).Update("last_used_at", now)
	}
	return &OAuthAccess{
		UserID:    grant.UserID,
		ClientID:  grant.ClientID,
		Scopes:    unmarshalCodes(grant.ScopeCodes),
		SessionID: tok.SessionID,
	}, nil
}

// ============================ 授权管理（用户 / 管理员） ============================

// OAuthGrantView 授权记录视图。
type OAuthGrantView struct {
	ID         uint             `json:"id"`
	ClientID   string           `json:"client_id"`
	ClientName string           `json:"client_name"`
	ClientLogo string           `json:"client_logo"`
	ClientDesc string           `json:"client_description"`
	UserID     uint             `json:"user_id"`
	Username   string           `json:"username,omitempty"`
	UserNick   string           `json:"user_nickname,omitempty"`
	Scopes     []OAuthScopeView `json:"scopes"`
	ExpiresAt  *time.Time       `json:"expires_at"`
	Status     int              `json:"status"`
	TokenCount int64            `json:"active_token_count"`
	LastUsedAt *time.Time       `json:"last_used_at"`
	CreatedAt  time.Time        `json:"created_at"`
}

// OAuthTokenView 令牌视图（不含明文）。
type OAuthTokenView struct {
	ID               uint       `json:"id"`
	UserAgent        string     `json:"user_agent"`
	IP               string     `json:"ip"`
	AccessExpiresAt  time.Time  `json:"access_expires_at"`
	RefreshExpiresAt time.Time  `json:"refresh_expires_at"`
	Revoked          bool       `json:"revoked"`
	LastUsedAt       *time.Time `json:"last_used_at"`
	CreatedAt        time.Time  `json:"created_at"`
}

// buildGrantViews 把授权记录批量装配成视图（补全应用与用户信息）。
func (s *OAuthService) buildGrantViews(grants []model.OAuthGrant, withUser bool) []OAuthGrantView {
	if len(grants) == 0 {
		return []OAuthGrantView{}
	}
	clientIDs := map[string]bool{}
	userIDs := map[uint]bool{}
	grantIDs := make([]uint, 0, len(grants))
	for _, g := range grants {
		clientIDs[g.ClientID] = true
		userIDs[g.UserID] = true
		grantIDs = append(grantIDs, g.ID)
	}
	clientByID := map[string]model.OAuthClient{}
	{
		ids := make([]string, 0, len(clientIDs))
		for id := range clientIDs {
			ids = append(ids, id)
		}
		var clients []model.OAuthClient
		s.db.Where("client_id IN ?", ids).Find(&clients)
		for _, c := range clients {
			clientByID[c.ClientID] = c
		}
	}
	userByID := map[uint]model.User{}
	if withUser {
		ids := make([]uint, 0, len(userIDs))
		for id := range userIDs {
			ids = append(ids, id)
		}
		var users []model.User
		s.db.Select("id", "username", "nickname").Where("id IN ?", ids).Find(&users)
		for _, u := range users {
			userByID[u.ID] = u
		}
	}
	// 各授权的在线设备数（活跃登录会话）。
	tokenCounts := map[uint]int64{}
	{
		type row struct {
			GrantID uint
			N       int64
		}
		var rows []row
		activeSessions(s.db).
			Select("grant_id, count(*) as n").
			Where("grant_id IN ?", grantIDs).
			Group("grant_id").Scan(&rows)
		for _, r := range rows {
			tokenCounts[r.GrantID] = r.N
		}
	}
	out := make([]OAuthGrantView, 0, len(grants))
	for _, g := range grants {
		v := OAuthGrantView{
			ID:         g.ID,
			ClientID:   g.ClientID,
			UserID:     g.UserID,
			Scopes:     s.resolveScopes(unmarshalCodes(g.ScopeCodes)),
			ExpiresAt:  g.ExpiresAt,
			Status:     g.Status,
			TokenCount: tokenCounts[g.ID],
			LastUsedAt: g.LastUsedAt,
			CreatedAt:  g.CreatedAt,
		}
		if c, ok := clientByID[g.ClientID]; ok {
			v.ClientName = c.Name
			v.ClientLogo = s.clientLogo(&c)
			v.ClientDesc = c.Description
		}
		if u, ok := userByID[g.UserID]; ok {
			v.Username = u.Username
			v.UserNick = u.Nickname
		}
		out = append(out, v)
	}
	return out
}

// ListUserGrants 用户「我授权的应用」列表（仅生效中的）。
func (s *OAuthService) ListUserGrants(userID uint) ([]OAuthGrantView, error) {
	var grants []model.OAuthGrant
	if err := s.db.Where("user_id = ? AND status = ?", userID, model.OAuthGrantActive).
		Order("id DESC").Find(&grants).Error; err != nil {
		return nil, err
	}
	return s.buildGrantViews(grants, false), nil
}

// ListAllGrants 管理员侧授权记录总览，可按应用 / 用户筛选。
func (s *OAuthService) ListAllGrants(clientID string, userID uint) ([]OAuthGrantView, error) {
	q := s.db.Model(&model.OAuthGrant{}).Order("id DESC")
	if clientID != "" {
		q = q.Where("client_id = ?", clientID)
	}
	if userID > 0 {
		q = q.Where("user_id = ?", userID)
	}
	var grants []model.OAuthGrant
	if err := q.Find(&grants).Error; err != nil {
		return nil, err
	}
	return s.buildGrantViews(grants, true), nil
}

// UpdateUserGrantScopes 用户部分撤销：把已授权 scope 收窄为一个子集（只能减少）。
func (s *OAuthService) UpdateUserGrantScopes(userID, grantID uint, scopes []string) (*OAuthGrantView, error) {
	g, err := s.loadUserGrant(userID, grantID)
	if err != nil {
		return nil, err
	}
	current := unmarshalCodes(g.ScopeCodes)
	next := intersect(current, cleanList(scopes)) // 只允许是现有 scope 的子集
	if len(next) == 0 {
		return nil, ErrOAuthNoScopeSelected
	}
	if err := s.db.Model(g).Update("scope_codes", marshalCodes(next)).Error; err != nil {
		return nil, err
	}
	g.ScopeCodes = marshalCodes(next)
	views := s.buildGrantViews([]model.OAuthGrant{*g}, false)
	return &views[0], nil
}

// RevokeUserGrant 用户撤销整个授权（连带吊销该授权的全部令牌）。
func (s *OAuthService) RevokeUserGrant(userID, grantID uint) error {
	g, err := s.loadUserGrant(userID, grantID)
	if err != nil {
		return err
	}
	return s.revokeGrant(g.ID)
}

// RevokeGrantByID 管理员撤销任意授权。
func (s *OAuthService) RevokeGrantByID(grantID uint) error {
	var g model.OAuthGrant
	if err := s.db.First(&g, grantID).Error; err != nil {
		return ErrOAuthGrantNotFound
	}
	return s.revokeGrant(g.ID)
}

func (s *OAuthService) revokeGrant(grantID uint) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.OAuthGrant{}).Where("id = ?", grantID).
			Update("status", model.OAuthGrantRevoked).Error; err != nil {
			return err
		}
		if _, err := endSessions(tx, func(q *gorm.DB) *gorm.DB { return q.Where("grant_id = ?", grantID) },
			model.OAuthSessionEndGrant, 0); err != nil {
			return err
		}
		return tx.Model(&model.OAuthToken{}).
			Where("grant_id = ? AND revoked = false", grantID).
			Update("revoked", true).Error
	})
}

// ListGrantTokens 列出某授权下尚有效的令牌（用户侧查看「设备 / 会话」）。
func (s *OAuthService) ListGrantTokens(userID, grantID uint) ([]OAuthTokenView, error) {
	if _, err := s.loadUserGrant(userID, grantID); err != nil {
		return nil, err
	}
	var toks []model.OAuthToken
	if err := s.db.Where("grant_id = ? AND revoked = false AND refresh_expires_at > ?",
		grantID, time.Now()).Order("id DESC").Find(&toks).Error; err != nil {
		return nil, err
	}
	out := make([]OAuthTokenView, 0, len(toks))
	for _, t := range toks {
		out = append(out, OAuthTokenView{
			ID:               t.ID,
			UserAgent:        t.UserAgent,
			IP:               t.IP,
			AccessExpiresAt:  t.AccessExpiresAt,
			RefreshExpiresAt: t.RefreshExpiresAt,
			Revoked:          t.Revoked,
			LastUsedAt:       t.LastUsedAt,
			CreatedAt:        t.CreatedAt,
		})
	}
	return out, nil
}

// RevokeUserToken 用户吊销自己某个具体令牌。
func (s *OAuthService) RevokeUserToken(userID, tokenID uint) error {
	var tok model.OAuthToken
	if err := s.db.First(&tok, tokenID).Error; err != nil {
		return ErrOAuthTokenInvalid
	}
	if tok.UserID != userID {
		return ErrOAuthTokenInvalid
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.OAuthToken{}).Where("id = ?", tokenID).Update("revoked", true).Error; err != nil {
			return err
		}
		_, err := endSessions(tx, func(q *gorm.DB) *gorm.DB { return q.Where("id = ?", tok.SessionID) },
			model.OAuthSessionEndUser, userID)
		return err
	})
}

// ============================ 授权数据预览 ============================

// OAuthGrantPreviewMeta 「授权数据预览」的结构化元信息（handler 据此装配最终响应）。
type OAuthGrantPreviewMeta struct {
	GrantUserID        uint // 授权所属用户（handler 据此取该用户的个人数据）
	Username           string
	UserNickname       string
	ClientID           string
	ClientName         string
	ClientDescription  string
	ClientLogo         string
	IsPublic           bool
	Scopes             []OAuthScopeView // 已解析的全部已授权 scope
	GrantedAt          time.Time
	ExpiresAt          *time.Time
	ActiveTokenCount   int64
	PersonalScopeCodes []string // kind=personal 的 scope code
	RBACScopeCodes     []string // kind=rbac 的 scope code
	EffectivePerms     []string // RBAC scope ∩ 授权用户角色实际拥有的权限
}

// GrantPreviewMeta 为「授权数据预览」装配元信息（管理员侧，按授权 ID 直接加载）：
// 解析 scope、拆成「个人数据」与「RBAC 操作」两组，RBAC 组再与授权用户的角色权限取交集。
func (s *OAuthService) GrantPreviewMeta(grantID uint) (*OAuthGrantPreviewMeta, error) {
	var g model.OAuthGrant
	if err := s.db.First(&g, grantID).Error; err != nil {
		return nil, ErrOAuthGrantNotFound
	}
	var c model.OAuthClient
	if err := s.db.Where("client_id = ?", g.ClientID).First(&c).Error; err != nil {
		return nil, ErrOAuthClientNotFound
	}
	var u model.User
	s.db.Select("id", "username", "nickname").First(&u, g.UserID)

	scopeViews := s.resolveScopes(unmarshalCodes(g.ScopeCodes))
	personal := []string{}
	rbac := []string{}
	for _, sv := range scopeViews {
		if sv.Kind == OAuthScopeKindPersonal {
			personal = append(personal, sv.Code)
		} else {
			rbac = append(rbac, sv.Code)
		}
	}

	// 有效 RBAC 权限 = 已授权 RBAC 节点 ∩ 用户经角色实际拥有的权限。
	effective := []string{}
	if len(rbac) > 0 {
		var owned []string
		s.db.Table("user_roles ur").
			Joins("JOIN role_permissions rp ON rp.role_id = ur.role_id").
			Joins("JOIN permissions p ON p.id = rp.permission_id").
			Where("ur.user_id = ? AND p.code IN ?", g.UserID, rbac).
			Distinct().
			Pluck("p.code", &owned)
		effective = intersect(rbac, owned)
	}

	var tokenCount int64
	activeSessions(s.db).Where("grant_id = ?", g.ID).Count(&tokenCount)

	return &OAuthGrantPreviewMeta{
		GrantUserID:        g.UserID,
		Username:           u.Username,
		UserNickname:       u.Nickname,
		ClientID:           c.ClientID,
		ClientName:         c.Name,
		ClientDescription:  c.Description,
		ClientLogo:         s.clientLogo(&c),
		IsPublic:           c.IsPublic,
		Scopes:             scopeViews,
		GrantedAt:          g.CreatedAt,
		ExpiresAt:          g.ExpiresAt,
		ActiveTokenCount:   tokenCount,
		PersonalScopeCodes: personal,
		RBACScopeCodes:     rbac,
		EffectivePerms:     effective,
	}, nil
}

// ============================ 共用加载 / 校验 ============================

// clientLogo 同意页 / 应用列表上那张图标。
//
// OAuth 客户端是「某个应用程序商品的登录入口」，本身一般没人单独配图，
// 所以按「离这个商品最近」的顺序取：商品封面 → 商品图（封面图优先，其次画廊图）
// → 店铺 logo → 客户端自己填的 logo_url。全都没有时返回空串，
// 由前端显示首字母占位块。
func (s *OAuthService) clientLogo(c *model.OAuthClient) string {
	if c == nil {
		return ""
	}
	if c.ProductID != nil && *c.ProductID != 0 {
		if u := s.productLogo(*c.ProductID); u != "" {
			return u
		}
	}
	return strings.TrimSpace(c.LogoURL)
}

// productLogo 取一个商品最能代表它的那张图。
func (s *OAuthService) productLogo(productID uint) string {
	var p model.Product
	if err := s.db.Select("id", "cover_url", "merchant_id").First(&p, productID).Error; err != nil {
		return ""
	}
	if u := strings.TrimSpace(p.CoverURL); u != "" {
		return u
	}
	// 没设封面就退而求其次用商品图：cover 类排在 gallery 前面，同类按后台的排序。
	var media model.ProductMedia
	err := s.db.Where("product_id = ? AND scope = ? AND kind IN ?",
		p.ID, model.MediaScopeProduct, []string{model.MediaKindCover, model.MediaKindGallery}).
		Order("CASE WHEN kind = '" + model.MediaKindCover + "' THEN 0 ELSE 1 END, sort_order, id").
		First(&media).Error
	if err == nil {
		if u := strings.TrimSpace(media.URL); u != "" {
			return u
		}
	}
	if p.MerchantID != 0 {
		var m model.Merchant
		if s.db.Select("logo_url").First(&m, p.MerchantID).Error == nil {
			return strings.TrimSpace(m.LogoURL)
		}
	}
	return ""
}

func (s *OAuthService) requireBoundApplication(c *model.OAuthClient) error {
	if c == nil || c.ProductID == nil || *c.ProductID == 0 {
		return ErrOAuthClientUnbound
	}
	var p model.Product
	if err := s.db.First(&p, *c.ProductID).Error; err != nil {
		return ErrOAuthClientUnbound
	}
	ok, err := ProductInApplicationCategory(s.db, p.ID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOAuthClientUnbound
	}
	return nil
}

func (s *OAuthService) loadEnabledClient(clientID string) (*model.OAuthClient, error) {
	var c model.OAuthClient
	if err := s.db.Where("client_id = ?", clientID).First(&c).Error; err != nil {
		return nil, ErrOAuthClientNotFound
	}
	if c.Status != model.OAuthClientEnabled {
		return nil, ErrOAuthClientDisabled
	}
	if err := s.requireBoundApplication(&c); err != nil {
		return nil, err
	}
	return &c, nil
}

// authClient 校验 client 凭据。
// 机密客户端校验 client_secret；公共客户端（IsPublic）跳过 secret —— 其身份由 PKCE 保证。
func (s *OAuthService) authClient(clientID, clientSecret string) (*model.OAuthClient, error) {
	var c model.OAuthClient
	if err := s.db.Where("client_id = ?", clientID).First(&c).Error; err != nil {
		return nil, ErrOAuthBadClientSecret
	}
	if !c.IsPublic && !hash.Verify(c.SecretHash, clientSecret) {
		return nil, ErrOAuthBadClientSecret
	}
	if c.Status != model.OAuthClientEnabled {
		return nil, ErrOAuthClientDisabled
	}
	if err := s.requireBoundApplication(&c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *OAuthService) loadActiveGrant(grantID uint) (*model.OAuthGrant, error) {
	var g model.OAuthGrant
	if err := s.db.First(&g, grantID).Error; err != nil {
		return nil, ErrOAuthGrantNotFound
	}
	if g.Status != model.OAuthGrantActive {
		return nil, ErrOAuthGrantRevoked
	}
	if g.ExpiresAt != nil && time.Now().After(*g.ExpiresAt) {
		return nil, ErrOAuthGrantExpired
	}
	return &g, nil
}

func (s *OAuthService) loadUserGrant(userID, grantID uint) (*model.OAuthGrant, error) {
	var g model.OAuthGrant
	if err := s.db.First(&g, grantID).Error; err != nil {
		return nil, ErrOAuthGrantNotFound
	}
	if g.UserID != userID {
		return nil, ErrOAuthGrantNotFound
	}
	return &g, nil
}

// redirectURIAllowed 校验回调地址是否落在白名单内。
// 默认精确匹配；对 loopback 地址（127.0.0.1 / [::1] / localhost）放宽端口号 ——
// 原生客户端常无法固定端口，RFC 8252 §7.3 允许 loopback 回调使用任意端口。
// 地址本身还须符合 ValidateRedirectURI（官方应用只认本机回环）：修复前存进库的不合规回调同样拒绝。
func redirectURIAllowed(c *model.OAuthClient, uri string) bool {
	uri = strings.TrimSpace(uri)
	if uri == "" || ValidateRedirectURI(uri, IsFirstPartyClient(c)) != nil {
		return false
	}
	for _, allowed := range unmarshalCodes(c.RedirectURIs) {
		if allowed == uri {
			return true
		}
		if loopbackRedirectMatch(allowed, uri) {
			return true
		}
	}
	return false
}

// loopbackRedirectMatch 判断两个 redirect_uri 是否为「同一 loopback 回调、仅端口不同」。
// 两者 scheme、path 须一致，host 均为回环地址。
func loopbackRedirectMatch(registered, uri string) bool {
	a, err1 := url.Parse(registered)
	b, err2 := url.Parse(uri)
	if err1 != nil || err2 != nil {
		return false
	}
	if !isLoopbackHost(a.Hostname()) || !isLoopbackHost(b.Hostname()) {
		return false
	}
	return a.Scheme == b.Scheme && a.Path == b.Path
}

// isLoopbackHost 判断 host 是否为回环地址。
func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "::1", "localhost":
		return true
	default:
		return false
	}
}

// buildRedirect 把参数拼到 redirect_uri 的 query 上（保留原有 query），空值参数跳过。
func buildRedirect(redirectURI string, params map[string]string) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return redirectURI
	}
	q := u.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}
