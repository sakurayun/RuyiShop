package handler

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/pkg/storage"
	rds "github.com/pointshop/backend/internal/redis"
	"github.com/pointshop/backend/internal/service"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
)

type FileHandler struct {
	svc      *service.FileService
	jm       *jwt.Manager
	oauthSvc *service.OAuthService
	wm       *wmsvc.Service // 可选：未注入则跳过水印
}

func NewFile(svc *service.FileService, jm *jwt.Manager, oauthSvc *service.OAuthService) *FileHandler {
	return &FileHandler{svc: svc, jm: jm, oauthSvc: oauthSvc}
}

// AttachWatermark 由 main 装配；nil 表示不启用水印链路。
func (h *FileHandler) AttachWatermark(wm *wmsvc.Service) { h.wm = wm }

// Upload godoc
// @Summary  上传文件
// @Tags     file
// @Security BearerAuth
// @Accept   multipart/form-data
// @Param    scene formData string true "场景 code"
// @Param    file  formData file   true "文件"
// @Param    owner_type formData string false "可选业务标识"
// @Success  200 {object} response.Body
// @Router   /api/v1/files [post]
// tokenMayUpload 令牌请求能不能往这个场景上传：OAuth 应用只能传头像（要 profile:write）；
// 个人访问令牌只能传商品图（mall 场景，要 mall:product:write）。网页登录态不受限制（场景权限由 service 判）。
func tokenMayUpload(c *gin.Context, scene string) bool {
	if !middleware.IsOAuthRequest(c) {
		return true
	}
	if middleware.IsPATRequest(c) {
		return scene == "mall" && middleware.HasScope(c, "mall:product:write")
	}
	return scene == "avatar" && middleware.HasScope(c, "profile:write")
}

// UploadRules GET /file-upload-rules/:scene：上传组件的客户端预检规则（类型、大小、能否上传）。
func (h *FileHandler) UploadRules(c *gin.Context) {
	v, err := h.svc.UploadRules(strings.TrimSpace(c.Param("scene")), middleware.CurrentUserID(c))
	if err != nil {
		if errors.Is(err, service.ErrSceneNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}

func (h *FileHandler) Upload(c *gin.Context) {
	scene := strings.TrimSpace(c.PostForm("scene"))
	if scene == "" {
		response.BadRequest(c, "scene is required")
		return
	}
	// 应用（OAuth 令牌）只用这个接口传头像；其它场景（商品图、附件……）一律走网页。
	// 个人访问令牌（MCP / 脚本）可以传商品图：mall 场景 + mall:product:write。
	if !tokenMayUpload(c, scene) {
		response.Forbidden(c, "this upload scene is not accessible via OAuth token")
		return
	}
	header, err := c.FormFile("file")
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	merchantID, ok := uploadMerchantHeader(c, scene)
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	row, err := h.svc.UploadScoped(c.Request.Context(), scene, header, uid, c.PostForm("owner_type"), merchantID)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrSceneNotFound):
			response.NotFound(c, err.Error())
		case errors.Is(err, service.ErrFileTooLarge),
			errors.Is(err, service.ErrMimeNotAllowed),
			errors.Is(err, service.ErrExtNotAllowed),
			errors.Is(err, service.ErrUploadMerchantRequired):
			response.BadRequest(c, err.Error())
		case errors.Is(err, service.ErrUploadForbidden):
			response.Forbidden(c, err.Error())
		case errors.Is(err, service.ErrAuthRequired):
			response.Unauthorized(c, err.Error())
		case errors.Is(err, service.ErrUploadQuotaExceeded):
			response.TooManyRequests(c, err.Error())
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	response.OK(c, row)
}

// uploadMerchantHeader 上传请求说明的店铺：X-Merchant-Id（网页每个请求都带当前店铺），没有时看 ?merchant_id；
// 都没有返回 0。只是「请求的店铺」，是否可用由 service 校验（S6）。格式不对时已写 400，返回 ok=false。
// 只有店铺交付场景才看它：其它场景（头像、商品图、问卷）不按店铺归属，请求头怎么带都不影响上传。
func uploadMerchantHeader(c *gin.Context, scene string) (uint, bool) {
	if !service.MerchantScopedScene(scene) {
		return 0, true
	}
	raw := strings.TrimSpace(c.GetHeader("X-Merchant-Id"))
	if raw == "" {
		raw = strings.TrimSpace(c.Query("merchant_id"))
	}
	if raw == "" {
		return 0, true
	}
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "invalid merchant id")
		return 0, false
	}
	return uint(id), true
}

// List godoc
// @Summary  文件列表（管理）
// @Tags     file
// @Security BearerAuth
// @Param    page  query int false "page"
// @Param    size  query int false "size"
// @Param    scene query string false "scene code"
// @Param    owner query int false "owner id"
// @Success  200 {object} response.Body
// @Router   /api/v1/files [get]
func (h *FileHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	owner, _ := strconv.Atoi(c.DefaultQuery("owner", "0"))
	rows, total, err := h.svc.List(service.ListFilesQuery{
		Page:      page,
		Size:      size,
		SceneCode: c.Query("scene"),
		OwnerID:   uint(owner),
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// fileRefValid 校验对外文件 token：必须恰为 32 位 base62。
// 硬切换：自增 id 远短于 32 位，故「长度==32 + base62 字符集」即可杜绝按序号枚举；
// 非 32 位 / 非 base62 一律视为不存在。不再额外排除「全数字」——避免与 token 生成器的取值集不一致
// （32 位全数字 token 概率 ~1e-26，且即便出现也是合法 public_id，应可正常访问/删除）。
func fileRefValid(ref string) bool {
	if len(ref) != 32 {
		return false
	}
	for i := 0; i < len(ref); i++ {
		c := ref[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'A' && c <= 'Z':
		case c >= 'a' && c <= 'z':
		default:
			return false
		}
	}
	return true
}

// Meta godoc
// @Summary  文件元数据
// @Tags     file
// @Security BearerAuth
// @Param    ref path string true "public_id token"
// @Success  200 {object} response.Body
// @Router   /api/v1/files/{ref}/meta [get]
func (h *FileHandler) Meta(c *gin.Context) {
	ref := c.Param("ref")
	if !fileRefValid(ref) {
		response.NotFound(c, "file not found")
		return
	}
	// 第三方应用（OAuth）仍要 file:read；网页登录态下能读这个文件的人也能看它的元信息（上传组件回显）。
	row, err := h.svc.MetaFor(ref, middleware.CurrentUserID(c), !middleware.IsOAuthRequest(c))
	if err != nil {
		if errors.Is(err, service.ErrFileNotFound) || errors.Is(err, service.ErrSceneNotFound) {
			response.NotFound(c, "file not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, row)
}

// Delete godoc
// @Summary  删除文件
// @Tags     file
// @Security BearerAuth
// @Param    ref path string true "public_id token"
// @Success  200 {object} response.Body
// @Router   /api/v1/files/{ref} [delete]
func (h *FileHandler) Delete(c *gin.Context) {
	ref := c.Param("ref")
	if !fileRefValid(ref) {
		response.NotFound(c, "file not found")
		return
	}
	f, err := h.svc.GetByPublicID(ref)
	if err != nil {
		response.NotFound(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.svc.Delete(c.Request.Context(), f.ID, uid); err != nil {
		switch {
		case errors.Is(err, service.ErrFileNotFound):
			response.NotFound(c, err.Error())
		case errors.Is(err, service.ErrReadForbidden):
			response.Forbidden(c, err.Error())
		case errors.Is(err, service.ErrFileInUse):
			response.Fail(c, http.StatusConflict, http.StatusConflict, err.Error())
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// DedupSweep godoc
// @Summary  存量去重：合并内容相同的历史文件 blob（手动一次性，setting:write）
// @Tags     file
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/maintenance/file-dedup-sweep [post]
func (h *FileHandler) DedupSweep(c *gin.Context) {
	rep, err := h.svc.SweepDuplicateBlobs(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rep)
}

// Download godoc
// @Summary  下载/预览文件（按 scene 鉴权）
// @Tags     file
// @Param    ref path string true "public_id token"
// @Success  200 {file} binary
// @Router   /api/v1/files/{ref} [get]
func (h *FileHandler) Download(c *gin.Context) {
	ref := c.Param("ref")
	if !fileRefValid(ref) {
		response.NotFound(c, "file not found")
		return
	}
	// 解析可选 Authorization: Bearer；禁止 query token，避免令牌进入日志、历史记录和 Referer。
	// /api/v1/files/:ref 在 secured 组之外（公开 scene 允许匿名访问），但当 token 合法时
	// 必须把 user_id / username 同步写回 gin ctx，以便后续的水印审计 helper 拿到真实身份。
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		uid = h.bindOptionalBearer(c)
	}

	// 先查权限再碰内容：对象可能在 S3 上，没权限的请求不该产生存储读取。
	f, scene, err := h.svc.Resolve(ref)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrFileNotFound), errors.Is(err, service.ErrSceneNotFound):
			response.NotFound(c, err.Error())
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	if err := h.svc.CheckRead(f, scene, uid); err != nil {
		switch {
		case errors.Is(err, service.ErrAuthRequired):
			response.Unauthorized(c, err.Error())
		default:
			response.Forbidden(c, err.Error())
		}
		return
	}
	if middleware.IsOAuthRequest(c) {
		if err := service.CheckOAuthFileRead(scene, middleware.OAuthScopes(c)); err != nil {
			response.Forbidden(c, err.Error())
			return
		}
	}

	// 文件在 S3 上且不需要加水印：302 到 CloudFront / S3 签名地址，客户端直接从 CDN 拉。
	download := c.Query("download") == "1"
	if h.wm == nil || !h.wm.WouldEmbed(c.Request.Context(), f, scene) {
		if u, ok, err := h.svc.DownloadURL(c.Request.Context(), f, scene, download); err != nil {
			logger.L.Warn("sign download url", "file", f.PublicID, "err", err)
		} else if ok {
			redirectSigned(c, u, scene.Visibility == model.SceneVisibilityPublic)
			return
		}
	}

	rc, err := h.svc.OpenForProxy(c.Request.Context(), f, scene)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			response.NotFound(c, "file not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	// rc 的关闭权交给 watermark 链路或本函数 defer
	defer func() {
		if rc != nil {
			_ = rc.Close()
		}
	}()

	// 水印链路：若启用且场景配置开启，将 rc 替换为带水印图的 reader（rc 在内部被关闭）。
	out := io.ReadCloser(rc)
	mime := f.Mime
	embedded := false
	cacheable := false // 仅固定文字水印（产物与访问者无关）时为 true
	etag := ""
	if h.wm != nil {
		acc := wmsvc.Accessor{
			UserID:    uid,
			Username:  middleware.CurrentUsername(c),
			BiliUID:   middleware.CurrentBiliUID(c, h.svc.DB()),
			IP:        c.ClientIP(),
			UserAgent: c.Request.UserAgent(),
		}
		extra := parseExtraQuery(c)
		newOut, newMime, ok, cdnOK, et, werr := h.wm.MaybeEmbed(c.Request.Context(), f, scene, acc, extra, rc)
		if werr != nil {
			logger.L.Warn("watermark embed", "file_id", f.ID, "err", werr.Error())
		}
		out = newOut
		mime = newMime
		embedded = ok
		cacheable = cdnOK
		etag = et
		// 上面调用已经接管了 rc 的生命周期
		rc = nil
	}
	defer out.Close()

	c.Header("Content-Type", mime)
	disposition := "inline"
	if download {
		disposition = "attachment"
	}
	if !service.InlineSafeMIME(mime) {
		// 能执行脚本（SVG / HTML / XML 等）或未知的类型：本站域名下也只下载、不在浏览器里打开；
		// 即使被直接打开，也在沙箱里（不能跑脚本、拿不到本站存储）。<img> 不看这两个头，图片照常显示。
		disposition = "attachment"
		c.Header("Content-Security-Policy", "sandbox; default-src 'none'")
	}
	c.Header("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disposition, sanitizeFilename(f.Filename)))

	switch {
	case embedded && cacheable && etag != "":
		// 固定文字水印：产物字节与访问者无关 → 可被 CDN/浏览器缓存并支持 304。
		c.Header("ETag", etag)
		c.Header("X-Watermark", "fixed")
		switch scene.Visibility {
		case model.SceneVisibilityPublic:
			// 字节与访问者无关且公开 → 允许共享 CDN 长缓存。
			c.Header("Cache-Control", "public, max-age=86400")
		case model.SceneVisibilityRole:
			// 权限可读：撤权须即时生效 → 每次都回源校验（CheckRead 在前置），但 ETag/304 仍省带宽。
			// Vary 让任何按凭据键化的缓存区分用户，作为禁止共享缓存之外的纵深防御。
			c.Header("Cache-Control", "private, no-cache")
			c.Header("Vary", "Authorization")
		default: // authenticated
			// 登录可读：浏览器私有缓存数分钟；禁止共享 CDN 越权。
			c.Header("Cache-Control", "private, max-age=600")
			c.Header("Vary", "Authorization")
		}
		if inm := c.GetHeader("If-None-Match"); inm != "" && etagMatches(inm, etag) {
			// out 由上面的 defer 关闭；304 不写 body、不设 Content-Length。
			c.Status(http.StatusNotModified)
			return
		}
	case embedded:
		// per-user 产物（暗水印 / 动态明水印）：禁止任何缓存。
		c.Header("Cache-Control", "private, no-store, max-age=0")
		c.Header("X-Watermark", "1")
	case scene.Visibility == model.SceneVisibilityPublic:
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
		c.Header("Cache-Control", "public, max-age=86400")
	default:
		c.Header("Content-Length", strconv.FormatInt(f.Size, 10))
		c.Header("Cache-Control", "private, max-age=60")
	}
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, out)
}

// redirectSigned 302 到签名地址。浏览器可以把这次跳转缓存到签名过期前一分钟（最多 5 分钟），
// 公开场景允许共享缓存，其余只给本人缓存。
func redirectSigned(c *gin.Context, u storage.SignedURL, public bool) {
	ttl := int(time.Until(u.ExpiresAt).Seconds()) - 60
	if ttl > 300 {
		ttl = 300
	}
	switch {
	case ttl <= 0:
		c.Header("Cache-Control", "no-store")
	case public:
		c.Header("Cache-Control", fmt.Sprintf("public, max-age=%d", ttl))
	default:
		c.Header("Cache-Control", fmt.Sprintf("private, max-age=%d", ttl))
		c.Header("Vary", "Authorization")
	}
	c.Header("X-Storage-Via", u.Via)
	c.Redirect(http.StatusFound, u.URL)
}

// signURLsMax 一次最多签多少个文件。
const signURLsMax = 200

type signedFileItem struct {
	Ref       string `json:"ref"`
	Mode      string `json:"mode"` // direct：url 可直接用；proxy：走 /api/v1/files/{ref}；error：没有权限 / 不存在
	URL       string `json:"url,omitempty"`
	ExpiresIn int    `json:"expires_in,omitempty"`
	Status    int    `json:"status,omitempty"`
	Mime      string `json:"mime,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
}

// SignURLs POST /api/v1/files/urls {refs: [], download?: bool}：网页图片批量换成可直接放进 <img> 的签名地址。
// 与下载接口同样的读权限检查；需要服务端处理（本地文件、加水印、转发策略）的返回 mode=proxy。
func (h *FileHandler) SignURLs(c *gin.Context) {
	var in struct {
		Refs     []string `json:"refs"`
		Download bool     `json:"download"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.Refs) == 0 {
		response.BadRequest(c, "refs 不能为空")
		return
	}
	if len(in.Refs) > signURLsMax {
		response.BadRequest(c, fmt.Sprintf("一次最多 %d 个文件", signURLsMax))
		return
	}
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		uid = h.bindOptionalBearer(c)
	}
	ctx := c.Request.Context()
	out := make([]signedFileItem, 0, len(in.Refs))
	seen := map[string]bool{}
	for _, ref := range in.Refs {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		item := signedFileItem{Ref: ref, Mode: "error", Status: http.StatusNotFound}
		if !fileRefValid(ref) {
			out = append(out, item)
			continue
		}
		f, scene, err := h.svc.Resolve(ref)
		if err != nil {
			out = append(out, item)
			continue
		}
		if err := h.svc.CheckRead(f, scene, uid); err != nil {
			item.Status = http.StatusForbidden
			if errors.Is(err, service.ErrAuthRequired) {
				item.Status = http.StatusUnauthorized
			}
			out = append(out, item)
			continue
		}
		if middleware.IsOAuthRequest(c) {
			if err := service.CheckOAuthFileRead(scene, middleware.OAuthScopes(c)); err != nil {
				item.Status = http.StatusForbidden
				out = append(out, item)
				continue
			}
		}
		item = signedFileItem{Ref: ref, Mode: "proxy", Mime: f.Mime, Size: f.Size, Width: f.Width, Height: f.Height}
		if h.wm == nil || !h.wm.WouldEmbed(ctx, f, scene) {
			if u, ok, err := h.svc.DownloadURL(ctx, f, scene, in.Download); err == nil && ok {
				item.Mode, item.URL, item.ExpiresIn = "direct", u.URL, int(time.Until(u.ExpiresAt).Seconds())
			}
		}
		out = append(out, item)
	}
	response.OK(c, gin.H{"items": out})
}

// etagMatches 判断 If-None-Match 头是否命中给定的强 ETag（支持逗号列表、* 通配、W/ 弱前缀）。
func etagMatches(ifNoneMatch, etag string) bool {
	ifNoneMatch = strings.TrimSpace(ifNoneMatch)
	if ifNoneMatch == "*" {
		return true
	}
	for _, part := range strings.Split(ifNoneMatch, ",") {
		p := strings.TrimSpace(part)
		p = strings.TrimPrefix(p, "W/")
		if p == etag {
			return true
		}
	}
	return false
}

// parseExtraQuery 把 ?ctx=order_code:XXX,product:YYY 解析成 map[string]any。
// 仅做白名单 + 长度限制以防垃圾数据写库。
func parseExtraQuery(c *gin.Context) map[string]any {
	raw := c.Query("ctx")
	if raw == "" {
		return nil
	}
	if len(raw) > 256 {
		raw = raw[:256]
	}
	out := make(map[string]any, 4)
	for _, kv := range strings.Split(raw, ",") {
		eq := strings.IndexByte(kv, ':')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(kv[:eq])
		v := strings.TrimSpace(kv[eq+1:])
		if k == "" || v == "" {
			continue
		}
		switch k {
		case "order", "order_code", "product", "product_code", "ref":
			out[k] = v
		}
		if len(out) >= 8 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, `"`, "")
	return url.PathEscape(name)
}

func bearerToken(header string) string {
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
}

// bindOptionalBearer 识别网页 JWT 或 OAuth access token（pso_at_）。无效令牌视为未登录。
func (h *FileHandler) bindOptionalBearer(c *gin.Context) uint {
	t := bearerToken(c.GetHeader("Authorization"))
	if t == "" || jwt.TooLong(t) {
		return 0
	}
	if strings.HasPrefix(t, service.OAuthAccessPrefix) {
		if h.oauthSvc == nil {
			return 0
		}
		userID, clientID, scopes, err := h.oauthSvc.ResolveAccessToken(t)
		if err != nil {
			return 0
		}
		var user model.User
		if err := h.svc.DB().Select("id", "status", "username").First(&user, userID).Error; err != nil ||
			user.Status != model.UserStatusActive {
			return 0
		}
		c.Set(middleware.CtxUserID, userID)
		c.Set(middleware.CtxUsername, user.Username)
		c.Set(middleware.CtxRawToken, t)
		c.Set(middleware.CtxOAuthScopes, scopes)
		c.Set(middleware.CtxOAuthClientID, clientID)
		c.Set(middleware.CtxIsOAuth, true)
		middleware.MarkDelegated(c)
		return userID
	}
	if rds.IsBlacklisted(c.Request.Context(), t) {
		return 0
	}
	claims, err := h.jm.Parse(t)
	if err != nil || claims.Type != jwt.TypeAccess {
		return 0
	}
	c.Set(middleware.CtxUserID, claims.UserID)
	c.Set(middleware.CtxUsername, claims.Username)
	c.Set(middleware.CtxRawToken, t)
	return claims.UserID
}
