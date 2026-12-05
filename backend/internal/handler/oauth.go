package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// OAuthHandler OAuth2 授权服务的 HTTP 层。
// 资源 API（userinfo / wallet / addresses / apps/:code/license）复用既有 service 读取用户个人数据。
type OAuthHandler struct {
	svc      *service.OAuthService
	auth     *service.AuthService
	currency *service.CurrencyService
	addr     *service.UserAddressService
	app      *service.AppService
}

func NewOAuth(
	svc *service.OAuthService,
	auth *service.AuthService,
	currency *service.CurrencyService,
	addr *service.UserAddressService,
	app *service.AppService,
) *OAuthHandler {
	return &OAuthHandler{svc: svc, auth: auth, currency: currency, addr: addr, app: app}
}

// oauthError 把服务层校验错误映射为 HTTP 响应（用于非 RFC 端点）。
// oauthActor 改 OAuth 客户端配置的操作者：官方应用的配置只认网页登录的超管本人，应用令牌不算。
func oauthActor(c *gin.Context) service.OAuthActor {
	return service.OAuthActor{UserID: middleware.CurrentUserID(c), Delegated: middleware.IsOAuthRequest(c)}
}

func oauthError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrOAuthFirstPartySuperOnly):
		response.Forbidden(c, err.Error())
	case errors.Is(err, service.ErrOAuthClientNotFound),
		errors.Is(err, service.ErrOAuthGrantNotFound),
		errors.Is(err, service.ErrOAuthSessionNotFound),
		errors.Is(err, service.ErrUserNotFound),
		errors.Is(err, service.ErrProductNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrOAuthClientNameEmpty),
		errors.Is(err, service.ErrOAuthNoRedirectURI),
		errors.Is(err, service.ErrOAuthBadRedirectURI),
		errors.Is(err, service.ErrOAuthNoScopeSelected),
		errors.Is(err, service.ErrOAuthScopeOutOfRange),
		errors.Is(err, service.ErrOAuthNoGrantableScope),
		errors.Is(err, service.ErrOAuthClientDisabled),
		errors.Is(err, service.ErrOAuthGrantRevoked),
		errors.Is(err, service.ErrOAuthGrantExpired),
		errors.Is(err, service.ErrOAuthTokenInvalid),
		errors.Is(err, service.ErrOAuthCreateViaProduct),
		errors.Is(err, service.ErrOAuthClientUnbound),
		errors.Is(err, service.ErrOAuthDeviceLimit),
		errors.Is(err, service.ErrOAuthDeviceLimitRange),
		errors.Is(err, service.ErrOAuthAppNotBound),
		errors.Is(err, service.ErrOAuthNotApplication),
		errors.Is(err, service.ErrOAuthAlreadyBound),
		errors.Is(err, service.ErrOAuthRedirectURIInvalid),
		errors.Is(err, service.ErrOAuthRedirectURILoopback),
		errors.Is(err, service.ErrOAuthShopScopeNotPersonal):
		response.BadRequest(c, err.Error())
	default:
		response.ServerError(c, err.Error())
	}
}

// oauthTokenError 把错误映射为 RFC 6749 风格的令牌端点错误响应。
func oauthTokenError(c *gin.Context, err error) {
	status, code := http.StatusBadRequest, "invalid_grant"
	switch {
	case errors.Is(err, service.ErrOAuthBadClientSecret),
		errors.Is(err, service.ErrOAuthClientNotFound):
		status, code = http.StatusUnauthorized, "invalid_client"
	case errors.Is(err, service.ErrOAuthClientDisabled):
		status, code = http.StatusBadRequest, "unauthorized_client"
	case errors.Is(err, service.ErrOAuthBadGrantType):
		status, code = http.StatusBadRequest, "unsupported_grant_type"
	case errors.Is(err, service.ErrOAuthCodeInvalid),
		errors.Is(err, service.ErrOAuthBadRedirectURI),
		errors.Is(err, service.ErrOAuthBadPKCE),
		errors.Is(err, service.ErrOAuthTokenInvalid),
		errors.Is(err, service.ErrOAuthGrantRevoked),
		errors.Is(err, service.ErrOAuthGrantExpired),
		errors.Is(err, service.ErrOAuthGrantNotFound),
		errors.Is(err, service.ErrOAuthDeviceLimit),
		errors.Is(err, service.ErrOAuthClientUnbound):
		status, code = http.StatusBadRequest, "invalid_grant"
	default:
		status, code = http.StatusInternalServerError, "server_error"
	}
	c.Header("Cache-Control", "no-store")
	// 已知的令牌错误给原文（都是给用户看的说法）；其它错误（数据库等）走通用说法，原文按编号记日志。
	c.JSON(status, gin.H{"error": code, "error_description": response.UserSafeMessage(c, status, err.Error())})
}

// ============================ Scope 目录 ============================

// ListScopes godoc
// @Summary  OAuth 可申请的权限节点目录
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/scopes [get]
func (h *OAuthHandler) ListScopes(c *gin.Context) {
	items, err := h.svc.ScopeCatalog()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items})
}

// ============================ 应用管理（owner 后台） ============================

// ListClients godoc
// @Summary  OAuth 应用列表
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/clients [get]
func (h *OAuthHandler) ListClients(c *gin.Context) {
	items, err := h.svc.ListClients()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items})
}

// CreateClient godoc
// @Summary  创建 OAuth 应用
// @Tags     oauth
// @Param    body body service.OAuthClientInput true "应用"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/clients [post]
func (h *OAuthHandler) CreateClient(c *gin.Context) {
	var in service.OAuthClientInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.CreateClient(middleware.CurrentUserID(c), in)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// GetClient godoc
// @Summary  OAuth 应用详情
// @Tags     oauth
// @Param    id path int true "应用 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/clients/{id} [get]
func (h *OAuthHandler) GetClient(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	res, err := h.svc.GetClient(id)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// UpdateClient godoc
// @Summary  更新 OAuth 应用
// @Tags     oauth
// @Param    id path int true "应用 ID"
// @Param    body body service.OAuthClientInput true "应用"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/clients/{id} [put]
func (h *OAuthHandler) UpdateClient(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.OAuthClientInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.UpdateClient(oauthActor(c), id, in)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// DeleteClient godoc
// @Summary  删除 OAuth 应用（连带撤销其全部授权）
// @Tags     oauth
// @Param    id path int true "应用 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/clients/{id} [delete]
func (h *OAuthHandler) DeleteClient(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteClient(oauthActor(c), id); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// RegenerateSecret godoc
// @Summary  重置 OAuth 应用密钥
// @Tags     oauth
// @Param    id path int true "应用 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/clients/{id}/secret [post]
func (h *OAuthHandler) RegenerateSecret(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	res, err := h.svc.RegenerateSecret(id)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// ClientGrants godoc
// @Summary  某 OAuth 应用的授权记录
// @Tags     oauth
// @Param    id path int true "应用 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/clients/{id}/grants [get]
func (h *OAuthHandler) ClientGrants(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	client, err := h.svc.GetClient(id)
	if err != nil {
		oauthError(c, err)
		return
	}
	items, err := h.svc.ListAllGrants(client.ClientID, 0)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items})
}

// AllGrants godoc
// @Summary  OAuth 授权记录总览（管理员）
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/grants [get]
func (h *OAuthHandler) AllGrants(c *gin.Context) {
	clientID := c.Query("client_id")
	var userID uint
	if v := c.Query("user_id"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			userID = uint(n)
		}
	}
	items, err := h.svc.ListAllGrants(clientID, userID)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items})
}

// RevokeGrantAdmin godoc
// @Summary  撤销任意授权（管理员）
// @Tags     oauth
// @Param    id path int true "授权 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/grants/{id} [delete]
func (h *OAuthHandler) RevokeGrantAdmin(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.RevokeGrantByID(id); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// GetProductOAuth godoc
// @Summary  应用程序商品绑定的 OAuth 配置
// @Tags     mall-product
// @Router   /api/v1/admin/mall/products/{id}/oauth [get]
func (h *OAuthHandler) GetProductOAuth(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	res, err := h.svc.GetProductOAuth(pid)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// CreateProductOAuth godoc
// @Summary  为应用程序商品创建公共 PKCE 客户端
// @Tags     mall-product
// @Router   /api/v1/admin/mall/products/{id}/oauth [post]
func (h *OAuthHandler) CreateProductOAuth(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	res, err := h.svc.CreateProductOAuth(pid, middleware.CurrentUserID(c))
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// UpdateProductOAuth godoc
// @Summary  更新应用程序商品的设备上限、默认发放与回调
// @Tags     mall-product
// @Router   /api/v1/admin/mall/products/{id}/oauth [put]
func (h *OAuthHandler) UpdateProductOAuth(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in service.ProductOAuthInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.UpdateProductOAuth(oauthActor(c), pid, in)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// ============================ 授权流程 ============================

// AuthorizeInfo godoc
// @Summary  授权同意页所需信息
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/authorize/info [get]
func (h *OAuthHandler) AuthorizeInfo(c *gin.Context) {
	info, err := h.svc.AuthorizeInfo(
		c.Query("client_id"),
		c.Query("redirect_uri"),
		c.Query("scope"),
		c.Query("state"),
		c.Query("device_id"),
		middleware.CurrentUserID(c),
	)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, info)
}

// Approve godoc
// @Summary  提交授权决策
// @Tags     oauth
// @Param    body body service.OAuthApproveInput true "授权决策"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/authorize [post]
func (h *OAuthHandler) Approve(c *gin.Context) {
	var in service.OAuthApproveInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	redirect, err := h.svc.Approve(c.Request.Context(), middleware.CurrentUserID(c), in)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"redirect": redirect})
}

// tokenParams 同时支持 application/x-www-form-urlencoded（OAuth 标准）与 JSON 入参。
func (h *OAuthHandler) tokenParams(c *gin.Context) map[string]string {
	m := map[string]string{}
	if strings.Contains(c.ContentType(), "application/json") {
		var raw map[string]any
		if err := c.ShouldBindJSON(&raw); err == nil {
			for k, v := range raw {
				if s, ok := v.(string); ok {
					m[k] = s
				}
			}
		}
	} else {
		for _, k := range []string{
			"grant_type", "client_id", "client_secret", "code",
			"redirect_uri", "code_verifier", "refresh_token", "token",
			"device_id", "device_name",
		} {
			if v := c.PostForm(k); v != "" {
				m[k] = v
			}
		}
	}
	// HTTP Basic 携带的 client 凭证优先级最高。
	if u, p, ok := c.Request.BasicAuth(); ok {
		m["client_id"], m["client_secret"] = u, p
	}
	return m
}

// Token godoc
// @Summary  OAuth 令牌端点（authorization_code / refresh_token）
// @Tags     oauth
// @Router   /api/v1/oauth/token [post]
func (h *OAuthHandler) Token(c *gin.Context) {
	p := h.tokenParams(c)
	ua, ip := c.Request.UserAgent(), c.ClientIP()
	// 可选：客户端上报设备标识 / 名称，用于设备列表展示与同设备重复登录去重。
	device := service.OAuthDeviceInfo{ID: p["device_id"], Name: p["device_name"]}

	var (
		res *service.OAuthTokenResult
		err error
	)
	switch p["grant_type"] {
	case "authorization_code":
		res, err = h.svc.ExchangeCode(c.Request.Context(),
			p["client_id"], p["client_secret"], p["code"],
			p["redirect_uri"], p["code_verifier"], ua, ip, device)
	case "refresh_token":
		res, err = h.svc.RefreshToken(p["client_id"], p["client_secret"], p["refresh_token"], ua, ip, device)
	default:
		oauthTokenError(c, service.ErrOAuthBadGrantType)
		return
	}
	if err != nil {
		oauthTokenError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, res)
}

// Revoke godoc
// @Summary  OAuth 令牌吊销端点（RFC 7009）
// @Tags     oauth
// @Router   /api/v1/oauth/revoke [post]
func (h *OAuthHandler) Revoke(c *gin.Context) {
	p := h.tokenParams(c)
	err := h.svc.RevokeByToken(p["client_id"], p["client_secret"], p["token"])
	if err != nil && errors.Is(err, service.ErrOAuthBadClientSecret) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_client"})
		return
	}
	c.JSON(http.StatusOK, gin.H{})
}

// ============================ 个人数据资源 API（OAuth 令牌） ============================

// UserInfo godoc
// @Summary  读取授权用户基本资料（scope: profile）
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/userinfo [get]
func (h *OAuthHandler) UserInfo(c *gin.Context) {
	u, err := h.auth.Me(middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{
		"id":       u.ID,
		"username": u.Username,
		"nickname": u.Nickname,
		"avatar":   u.Avatar,
		// 应用据此引导用户完善资料（手机号注册的账号还没有昵称 / 密码）。
		"profile_required": u.ProfileIncomplete(),
		"password_set":     u.PasswordSet,
	})
}

// Wallet godoc
// @Summary  读取授权用户余额（scope: wallet:read）
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/wallet [get]
func (h *OAuthHandler) Wallet(c *gin.Context) {
	balances, err := h.currency.MyBalances(middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"balances": balances})
}

// Addresses godoc
// @Summary  读取授权用户收货地址（scope: address:read）
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/addresses [get]
func (h *OAuthHandler) Addresses(c *gin.Context) {
	list, err := h.addr.List(middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": list})
}

// Identity godoc
// @Summary  读取授权用户的身份：所在商家与角色、是否合作创作者（scope: profile）
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/identity [get]
func (h *OAuthHandler) Identity(c *gin.Context) {
	if h.app == nil {
		response.ServerError(c, "app license service unavailable")
		return
	}
	view, err := h.app.UserIdentity(c.Request.Context(), middleware.CurrentUserID(c))
	if err != nil {
		if errors.Is(err, service.ErrAppLicenseRequired) {
			response.Unauthorized(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, view)
}

// AppLicense godoc
// @Summary  读取授权用户对某一应用程序商品的购买授权期限（scope: mall:app-license）
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/apps/{code}/license [get]
func (h *OAuthHandler) AppLicense(c *gin.Context) {
	if h.app == nil {
		response.ServerError(c, "app license service unavailable")
		return
	}
	view, err := h.app.OAuthAppLicense(
		c.Request.Context(),
		middleware.CurrentUserID(c),
		c.Param("code"),
		requestAPIBase(c),
	)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrProductNotFound):
			response.NotFound(c, err.Error())
		case errors.Is(err, service.ErrProductCodeAmbiguous):
			response.BadRequest(c, err.Error())
		case errors.Is(err, service.ErrAppLicenseRequired):
			response.Unauthorized(c, err.Error())
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	response.OK(c, view)
}

// ============================ 用户自助：我授权的应用 ============================

// MyGrants godoc
// @Summary  我授权的应用列表
// @Tags     oauth
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/my/grants [get]
func (h *OAuthHandler) MyGrants(c *gin.Context) {
	items, err := h.svc.ListUserGrants(middleware.CurrentUserID(c))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items})
}

// UpdateMyGrant godoc
// @Summary  调整某授权的权限范围（部分撤销）
// @Tags     oauth
// @Param    id path int true "授权 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/my/grants/{id} [put]
func (h *OAuthHandler) UpdateMyGrant(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in struct {
		Scopes []string `json:"scopes"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	res, err := h.svc.UpdateUserGrantScopes(middleware.CurrentUserID(c), id, in.Scopes)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// RevokeMyGrant godoc
// @Summary  撤销对某应用的全部授权
// @Tags     oauth
// @Param    id path int true "授权 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/my/grants/{id} [delete]
func (h *OAuthHandler) RevokeMyGrant(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.RevokeUserGrant(middleware.CurrentUserID(c), id); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// MyGrantTokens godoc
// @Summary  某授权下的有效令牌列表
// @Tags     oauth
// @Param    id path int true "授权 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/my/grants/{id}/tokens [get]
func (h *OAuthHandler) MyGrantTokens(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	items, err := h.svc.ListGrantTokens(middleware.CurrentUserID(c), id)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// RevokeMyToken godoc
// @Summary  吊销某个具体令牌
// @Tags     oauth
// @Param    id path int true "令牌 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/my/tokens/{id} [delete]
func (h *OAuthHandler) RevokeMyToken(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.RevokeUserToken(middleware.CurrentUserID(c), id); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// Heartbeat godoc
// @Summary  客户端心跳：运行期间定时上报，用于统计在线；online=false 表示客户端正在退出
// @Tags     oauth
// @Param    body body service.OAuthHeartbeatInput false "心跳"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/heartbeat [post]
func (h *OAuthHandler) Heartbeat(c *gin.Context) {
	var in service.OAuthHeartbeatInput
	// 空请求体也是一次有效心跳。
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&in); err != nil {
			response.BadRequest(c, err.Error())
			return
		}
	}
	res, err := h.svc.Heartbeat(c.Request.Context(), middleware.CurrentRawToken(c), in)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// MyGrantSessions godoc
// @Summary  某授权下的设备（登录会话）；history=1 时含已退出的历史
// @Tags     oauth
// @Param    id path int true "授权 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/my/grants/{id}/sessions [get]
func (h *OAuthHandler) MyGrantSessions(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	items, err := h.svc.ListGrantSessions(middleware.CurrentUserID(c), id, c.Query("history") == "1")
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// RevokeMySession godoc
// @Summary  退出自己的某台设备
// @Tags     oauth
// @Param    id path int true "会话 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/my/sessions/{id} [delete]
func (h *OAuthHandler) RevokeMySession(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.RevokeUserSession(middleware.CurrentUserID(c), id); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// ============================ 应用设备管理（超管 / 商家） ============================

// SetAppDeviceLimit godoc
// @Summary  修改应用全局设备上限
// @Tags     oauth
// @Param    id path int true "商品 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/devices/limit [put]
func (h *OAuthHandler) SetAppDeviceLimit(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in struct {
		MaxDevices *int `json:"max_devices"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.MaxDevices == nil {
		response.BadRequest(c, "max_devices 必填")
		return
	}
	if err := h.svc.SetAppDeviceLimit(pid, *in.MaxDevices); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AppDeviceUsers godoc
// @Summary  应用下的用户及设备数；q 非空时在全部用户中搜索
// @Tags     oauth
// @Param    id path int true "商品 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/devices/users [get]
func (h *OAuthHandler) AppDeviceUsers(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	page, _ := strconv.Atoi(c.Query("page"))
	size, _ := strconv.Atoi(c.Query("size"))
	res, err := h.svc.ListAppDeviceUsers(pid, c.Query("q"), page, size)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, res)
}

// SetUserDeviceLimit godoc
// @Summary  设置 / 清除用户的单独设备上限（max_devices 为 null 时恢复全局上限）
// @Tags     oauth
// @Param    id path int true "商品 ID"
// @Param    userId path int true "用户 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/devices/users/{userId}/limit [put]
func (h *OAuthHandler) SetUserDeviceLimit(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	uid, err := strconv.ParseUint(c.Param("userId"), 10, 64)
	if err != nil || uid == 0 {
		response.BadRequest(c, "无效的用户 ID")
		return
	}
	var in struct {
		MaxDevices *int   `json:"max_devices"`
		Note       string `json:"note"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetUserDeviceLimit(pid, uint(uid), middleware.CurrentUserID(c), in.MaxDevices, in.Note); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// UserDeviceSessions godoc
// @Summary  用户在该应用上的设备：在线与历史登录
// @Tags     oauth
// @Param    id path int true "商品 ID"
// @Param    userId path int true "用户 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/devices/users/{userId}/sessions [get]
func (h *OAuthHandler) UserDeviceSessions(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	uid, err := strconv.ParseUint(c.Param("userId"), 10, 64)
	if err != nil || uid == 0 {
		response.BadRequest(c, "无效的用户 ID")
		return
	}
	items, err := h.svc.ListUserDeviceSessions(pid, uint(uid))
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// AppDeviceUser godoc
// @Summary  应用下的一个用户（超管的用户详情页）：授权状态、设备数与上限
// @Tags     oauth
// @Param    id path int true "商品 ID"
// @Param    userId path int true "用户 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/devices/users/{userId} [get]
func (h *OAuthHandler) AppDeviceUser(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	uid, err := strconv.ParseUint(c.Param("userId"), 10, 64)
	if err != nil || uid == 0 {
		response.BadRequest(c, "无效的用户 ID")
		return
	}
	v, err := h.svc.AppDeviceUser(pid, uint(uid))
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, v)
}

// OnlineDevices godoc
// @Summary  应用当前在线的设备（按客户端心跳）
// @Tags     oauth
// @Param    id path int true "商品 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/devices/online [get]
func (h *OAuthHandler) OnlineDevices(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	items, err := h.svc.ListOnlineDevices(pid)
	if err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"items": items})
}

// EndDeviceSession godoc
// @Summary  撤销某台设备的登录
// @Tags     oauth
// @Param    id path int true "商品 ID"
// @Param    sessionId path int true "会话 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/mall/products/{id}/devices/sessions/{sessionId} [delete]
func (h *OAuthHandler) EndDeviceSession(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	sid, err := strconv.ParseUint(c.Param("sessionId"), 10, 64)
	if err != nil || sid == 0 {
		response.BadRequest(c, "无效的会话 ID")
		return
	}
	if err := h.svc.AdminEndSession(pid, uint(sid), middleware.CurrentUserID(c)); err != nil {
		oauthError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// GrantPreview godoc
// @Summary  预览第三方应用可见的授权数据（管理员）
// @Description 以第三方客户端视角，返回该应用当前能访问到的授权用户全部数据（JSON）。
// @Tags     oauth
// @Param    id path int true "授权 ID"
// @Success  200 {object} response.Body
// @Router   /api/v1/oauth/grants/{id}/preview [get]
func (h *OAuthHandler) GrantPreview(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	meta, err := h.svc.GrantPreviewMeta(id)
	if err != nil {
		oauthError(c, err)
		return
	}
	uid := meta.GrantUserID

	// 个人数据：按已授权的个人 scope 条件取数，与 UserInfo/Wallet/Addresses 三个资源 API 完全一致。
	personal := map[string]bool{}
	for _, code := range meta.PersonalScopeCodes {
		personal[code] = true
	}
	data := gin.H{}
	if personal["profile"] {
		if u, e := h.auth.Me(uid); e == nil {
			data["profile"] = gin.H{
				"id":       u.ID,
				"username": u.Username,
				"nickname": u.Nickname,
				"avatar":   u.Avatar,
			}
		}
	}
	if personal["wallet:read"] {
		if balances, e := h.currency.MyBalances(uid); e == nil {
			data["wallet"] = gin.H{"balances": balances}
		}
	}
	if personal["address:read"] {
		if list, e := h.addr.List(uid); e == nil {
			data["addresses"] = list
		}
	}

	scopeCodes := make([]string, 0, len(meta.Scopes))
	for _, sv := range meta.Scopes {
		scopeCodes = append(scopeCodes, sv.Code)
	}

	// preview：纯粹的「第三方视角」数据快照，前端原样以 JSON 呈现。
	preview := gin.H{
		"client": gin.H{
			"client_id":   meta.ClientID,
			"name":        meta.ClientName,
			"description": meta.ClientDescription,
			"is_public":   meta.IsPublic,
		},
		"authorization": gin.H{
			"granted_at":         meta.GrantedAt,
			"expires_at":         meta.ExpiresAt,
			"scopes":             scopeCodes,
			"active_token_count": meta.ActiveTokenCount,
		},
		"data": data,
	}
	if len(meta.RBACScopeCodes) > 0 {
		preview["operational_access"] = gin.H{
			"rbac_scopes":           meta.RBACScopeCodes,
			"effective_permissions": meta.EffectivePerms,
			"note":                  "持有这些权限节点的令牌可调用对应平台接口；实际可调用范围 = 你本人权限 ∩ 已授权范围。",
		}
	}

	// meta：供页面渲染概览卡的辅助信息（不属于「第三方视角」JSON）。
	response.OK(c, gin.H{
		"meta": gin.H{
			"client_name":        meta.ClientName,
			"client_logo":        meta.ClientLogo,
			"is_public":          meta.IsPublic,
			"user_id":            meta.GrantUserID,
			"username":           meta.Username,
			"user_nickname":      meta.UserNickname,
			"granted_at":         meta.GrantedAt,
			"expires_at":         meta.ExpiresAt,
			"active_token_count": meta.ActiveTokenCount,
			"scopes":             meta.Scopes,
		},
		"preview": preview,
	})
}
