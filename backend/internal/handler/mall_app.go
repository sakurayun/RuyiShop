package handler

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/response"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/service"
)

type MallAppHandler struct {
	svc   *service.AppService
	jwt   *jwt.Manager
	oauth *service.OAuthService
}

func NewMallApp(svc *service.AppService, jm *jwt.Manager, oauth *service.OAuthService) *MallAppHandler {
	return &MallAppHandler{svc: svc, jwt: jm, oauth: oauth}
}

func (h *MallAppHandler) List(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	view, err := h.svc.List(c.Request.Context(), pid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	if view.Endpoint == "" {
		view.Endpoint = requestAPIBase(c) + "/api/v1/mall/apps/" + view.ProductCode +
			"/updates/{{target}}/{{arch}}/{{current_version}}"
	}
	response.OK(c, view)
}

func (h *MallAppHandler) CreateRelease(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AppReleaseInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.svc.CreateRelease(c.Request.Context(), pid, in)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallAppHandler) UpdateRelease(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rid, ok := parseNamedUint(c, "releaseId")
	if !ok {
		return
	}
	var in service.AppReleasePatch
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.svc.UpdateRelease(c.Request.Context(), pid, rid, in)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallAppHandler) DeleteRelease(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rid, ok := parseNamedUint(c, "releaseId")
	if !ok {
		return
	}
	view, err := h.svc.DeleteRelease(c.Request.Context(), pid, rid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallAppHandler) AddAsset(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rid, ok := parseNamedUint(c, "releaseId")
	if !ok {
		return
	}
	var in service.AppAssetInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	view, err := h.svc.AddAsset(c.Request.Context(), pid, rid, in, uid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallAppHandler) DeleteAsset(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	aid, ok := parseNamedUint(c, "assetId")
	if !ok {
		return
	}
	view, err := h.svc.DeleteAsset(c.Request.Context(), pid, aid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

// Retention 应用的旧包清理设置（保留最近几个版本、是否自动清理）。
func (h *MallAppHandler) Retention(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	set, err := h.svc.GetRetention(c.Request.Context(), pid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, set)
}

// UpdateRetention 保存旧包清理设置；自动清理开着时按新设置立即清理一次。
func (h *MallAppHandler) UpdateRetention(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	var in service.AppRetentionSettings
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	set, err := h.svc.UpdateRetention(c.Request.Context(), pid, in)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, set)
}

// PrunePreview 按当前设置会清理哪些旧包（不删除）。
func (h *MallAppHandler) PrunePreview(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	view, err := h.svc.PreviewPrune(c.Request.Context(), pid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

// PruneNow 按当前保留数立即清理旧包（自动清理关着也执行），返回删掉的数量。
func (h *MallAppHandler) PruneNow(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	res, err := h.svc.PruneNow(c.Request.Context(), pid)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, res)
}

// OrphanFiles 超管存储页：等待回收的应用孤儿文件（删掉版本 / 制品后留下、没有任何引用）。
func (h *MallAppHandler) OrphanFiles(c *gin.Context) {
	st, err := h.svc.OrphanFileStats(c.Request.Context())
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, st)
}

// PruneOrphanFiles 超管立即回收应用孤儿文件。
func (h *MallAppHandler) PruneOrphanFiles(c *gin.Context) {
	res, err := h.svc.PruneAllOrphanFiles(c.Request.Context())
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, res)
}

func (h *MallAppHandler) CheckUpdate(c *gin.Context) {
	userID, licenseToken, ok := h.parseUpdaterAuth(c)
	if !ok {
		return
	}
	view, err := h.svc.CheckUpdate(
		c.Request.Context(),
		c.Param("code"),
		c.Param("target"),
		c.Param("arch"),
		c.Param("current_version"),
		c.Query("variant"),
		requestAPIBase(c),
		userID,
		licenseToken,
	)
	if err != nil {
		if errors.Is(err, service.ErrAppNoUpdate) {
			c.Status(http.StatusNoContent)
			return
		}
		h.writeErr(c, err)
		return
	}
	c.JSON(http.StatusOK, view)
}

// LicenseStatus 桌面端查授权期限。Bearer 可以是 psapp_ 许可证（兑换码）、
// 带 mall:app-license 的 OAuth 令牌，或网页 JWT —— 与更新接口同一套鉴权。
//
// @Summary  查询应用程序授权期限
// @Tags     mall-app
// @Produce  json
// @Param    code path string true "商品 code"
// @Success  200 {object} response.Body
// @Router   /mall/apps/{code}/license [get]
func (h *MallAppHandler) LicenseStatus(c *gin.Context) {
	userID, licenseToken, ok := h.parseUpdaterAuth(c)
	if !ok {
		return
	}
	view, err := h.svc.LicenseStatus(
		c.Request.Context(), c.Param("code"), userID, licenseToken, requestAPIBase(c),
	)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

func (h *MallAppHandler) DownloadArtifact(c *gin.Context) {
	aid, ok := parseNamedUint(c, "assetId")
	if !ok {
		return
	}
	expires, _ := strconv.ParseInt(c.Query("expires"), 10, 64)
	f, rc, name, err := h.svc.OpenUpdaterArtifact(
		c.Request.Context(), c.Param("code"), aid, expires, c.Query("sig"),
	)
	if err != nil {
		h.writeErr(c, err)
		return
	}
	defer rc.Close()
	h.serveAppFile(c, f, rc, name)
}

func (h *MallAppHandler) BuyerBundle(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	view, err := h.svc.BuyerBundle(c.Request.Context(), c.Param("code"), uid, requestAPIBase(c))
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

// EntitledInstallers 商品页「下载安装包」：当前用户有有效授权（订单 / 默认发放 / 手动发放）即可下载，
// 不要求订单。没有授权时返回 entitled=false。
func (h *MallAppHandler) EntitledInstallers(c *gin.Context) {
	view, err := h.svc.EntitledInstallers(c.Request.Context(), c.Param("code"),
		middleware.CurrentUserID(c), requestAPIBase(c))
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, view)
}

// EntitledInstallerLink 为有授权的用户签发安装包短期直链。
func (h *MallAppHandler) EntitledInstallerLink(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	aid, ok := parseNamedUint(c, "assetId")
	if !ok {
		return
	}
	url, err := h.svc.EntitledInstallerLink(c.Request.Context(), c.Param("code"),
		middleware.CurrentUserID(c), aid, requestAPIBase(c), service.AppDownloadMeta{IP: c.ClientIP(), UserAgent: c.Request.UserAgent()})
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, gin.H{"url": url})
}

// BuyerDownloadLink 返回一条浏览器可以直接下载的短期直链。
func (h *MallAppHandler) BuyerDownloadLink(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	uid := middleware.CurrentUserID(c)
	aid, ok := parseNamedUint(c, "assetId")
	if !ok {
		return
	}
	url, err := h.svc.BuyerDownloadLink(c.Request.Context(), c.Param("code"), uid, aid, requestAPIBase(c), service.AppDownloadMeta{IP: c.ClientIP(), UserAgent: c.Request.UserAgent()})
	if err != nil {
		h.writeErr(c, err)
		return
	}
	response.OK(c, gin.H{"url": url})
}

func (h *MallAppHandler) BuyerDownload(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	aid, ok := parseNamedUint(c, "assetId")
	if !ok {
		return
	}
	url, err := h.svc.BuyerDownloadLink(c.Request.Context(), c.Param("code"), uid, aid, requestAPIBase(c), service.AppDownloadMeta{IP: c.ClientIP(), UserAgent: c.Request.UserAgent()})
	if err != nil {
		h.writeErr(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Redirect(http.StatusFound, url)
}

func (h *MallAppHandler) parseUpdaterAuth(c *gin.Context) (userID uint, licenseToken string, ok bool) {
	hder := c.GetHeader("Authorization")
	if !strings.HasPrefix(hder, "Bearer ") {
		response.Unauthorized(c, service.ErrAppLicenseRequired.Error())
		return 0, "", false
	}
	token := strings.TrimSpace(strings.TrimPrefix(hder, "Bearer "))
	if jwt.TooLong(token) {
		response.Unauthorized(c, service.ErrAppLicenseRequired.Error())
		return 0, "", false
	}
	if strings.HasPrefix(token, model.AppLicenseTokenPrefix) {
		return 0, token, true
	}
	if strings.HasPrefix(token, service.OAuthAccessPrefix) {
		if h.oauth == nil {
			response.Unauthorized(c, service.ErrAppLicenseRequired.Error())
			return 0, "", false
		}
		userID, _, scopes, err := h.oauth.ResolveAccessToken(token)
		if err != nil {
			response.Unauthorized(c, "invalid or expired oauth token")
			return 0, "", false
		}
		if !oauthScopesInclude(scopes, service.OAuthScopeAppLicense) {
			response.Forbidden(c, "oauth scope not granted: "+service.OAuthScopeAppLicense)
			return 0, "", false
		}
		middleware.MarkDelegated(c)
		return userID, "", true
	}
	if h.jwt == nil {
		response.Unauthorized(c, service.ErrAppLicenseRequired.Error())
		return 0, "", false
	}
	claims, err := h.jwt.Parse(token)
	// 已登出（拉黑）的网页令牌同样不再认。
	if err != nil || claims.Type != jwt.TypeAccess || rds.IsBlacklisted(c.Request.Context(), token) {
		response.Unauthorized(c, service.ErrAppLicenseRequired.Error())
		return 0, "", false
	}
	return claims.UserID, "", true
}

func oauthScopesInclude(scopes []string, code string) bool {
	for _, s := range scopes {
		if s == code {
			return true
		}
	}
	return false
}

func parseNamedUint(c *gin.Context, name string) (uint, bool) {
	id64, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid "+name)
		return 0, false
	}
	return uint(id64), true
}

// serveAppFile 安装包在 S3 上时 302 到签名下载地址（客户端直接从 CDN 下载、可断点续传），否则由服务端转发。
func (h *MallAppHandler) serveAppFile(c *gin.Context, f *model.File, rc io.Reader, name string) {
	if f != nil {
		if u, ok, err := h.svc.SignedFileURL(c.Request.Context(), f, name); err == nil && ok {
			c.Header("Cache-Control", "no-store")
			c.Header("X-Storage-Via", u.Via)
			c.Redirect(http.StatusFound, u.URL)
			return
		}
	}
	streamAppFile(c, f, rc, name)
}

func streamAppFile(c *gin.Context, f *model.File, rc io.Reader, name string) {
	mime := "application/octet-stream"
	size := int64(-1)
	if f != nil {
		if f.Mime != "" {
			mime = f.Mime
		}
		if name == "" {
			name = f.Filename
		}
		if f.Size > 0 {
			size = f.Size
		}
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Disposition", fmtAttachment(name))
	c.DataFromReader(http.StatusOK, size, mime, rc, nil)
}

func fmtAttachment(name string) string {
	return `attachment; filename="` + sanitizeFilename(name) + `"`
}

func (h *MallAppHandler) writeErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAppReleaseNotFound),
		errors.Is(err, service.ErrAppAssetNotFound),
		errors.Is(err, service.ErrFileNotFound),
		errors.Is(err, service.ErrProductNotFound),
		errors.Is(err, service.ErrOrderNotFound):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrAppWrongCategory),
		errors.Is(err, service.ErrAppNoInstaller),
		errors.Is(err, service.ErrAppVersionInvalid),
		errors.Is(err, service.ErrAppVersionTaken),
		errors.Is(err, service.ErrAppPlatformInvalid),
		errors.Is(err, service.ErrAppKindInvalid),
		errors.Is(err, service.ErrAppUpdaterDup),
		errors.Is(err, service.ErrAppUpdaterNeedSig),
		errors.Is(err, service.ErrAppFileInvalid),
		errors.Is(err, service.ErrAppStatusInvalid),
		errors.Is(err, service.ErrAppRetentionInvalid),
		errors.Is(err, service.ErrAppArtifactExpired),
		errors.Is(err, service.ErrAppArtifactBadSig),
		errors.Is(err, service.ErrProductCodeAmbiguous):
		response.BadRequest(c, err.Error())
	case errors.Is(err, service.ErrAppNotPurchased),
		errors.Is(err, service.ErrAppLicenseExpired),
		errors.Is(err, service.ErrAppNotListed),
		errors.Is(err, service.ErrOrderForbidden),
		errors.Is(err, service.ErrUploadForbidden):
		response.Forbidden(c, err.Error())
	case errors.Is(err, service.ErrAppLicenseRequired):
		response.Unauthorized(c, err.Error())
	default:
		response.ServerError(c, err.Error())
	}
}
