package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"github.com/pointshop/backend/internal/service/giftbox"
	wmsvc "github.com/pointshop/backend/internal/service/watermark"
	"github.com/pointshop/backend/internal/service/watermark/binarytag"
	"gorm.io/gorm"
)

// VirtualGiftHandler 虚拟礼物·一次性加密包下载链路。
type VirtualGiftHandler struct {
	mgr       *giftbox.Manager
	orders    *service.OrderService
	db        *gorm.DB
	settings  *service.SettingService // 解析端点用：从 setting 读 HMAC secret 验签
	watermark *wmsvc.Service          // 解析端点用：图片走 freq 校验
}

func NewVirtualGift(mgr *giftbox.Manager, orders *service.OrderService, db *gorm.DB) *VirtualGiftHandler {
	return &VirtualGiftHandler{mgr: mgr, orders: orders, db: db}
}

// AttachSettings 注入 setting 服务，启用水印签名校验。
func (h *VirtualGiftHandler) AttachSettings(s *service.SettingService) {
	h.settings = s
}

// AttachWatermark 注入频域水印服务，启用 freq 验签。
func (h *VirtualGiftHandler) AttachWatermark(w *wmsvc.Service) {
	h.watermark = w
}

// Prepare POST /mall/orders/:code/gift/prepare → {job_id}
func (h *VirtualGiftHandler) Prepare(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	code := c.Param("code")
	var order model.Order
	if err := h.db.Where("code = ?", code).First(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "order not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	if order.BuyerUserID != uid {
		response.NotFound(c, "order not found") // 不暴露存在性
		return
	}

	job, err := h.mgr.Submit(c.Request.Context(), giftbox.SubmitInput{
		Order:  &order,
		UserID: uid,
	})
	if err != nil {
		switch {
		case errors.Is(err, giftbox.ErrForbidden):
			response.Forbidden(c, "forbidden")
		case errors.Is(err, giftbox.ErrNotPaid):
			response.BadRequest(c, "订单还没有付款")
		case errors.Is(err, giftbox.ErrNoAssets):
			response.BadRequest(c, "这个订单没有可以下载的文件")
		case errors.Is(err, giftbox.ErrTooManyJobs):
			response.TooManyRequests(c, "正在打包的礼包太多了，请等当前的打包完成后再试")
		case errors.Is(err, service.ErrDeckPluginClientOnly):
			response.Forbidden(c, err.Error())
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	response.OK(c, gin.H{"job_id": job.ID, "expires_at": job.ExpiresAt})
}

// Status GET /mall/orders/:code/gift/status?job=...
//
// 首次进入 ready 时一次性返回 {state, key, token, filename}；之后仅返回 state（不再泄露密钥）。
func (h *VirtualGiftHandler) Status(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	jobIDStr := c.Query("job")
	jobID64, err := strconv.ParseUint(jobIDStr, 10, 64)
	if err != nil || jobID64 == 0 {
		response.BadRequest(c, "打包任务不存在")
		return
	}
	view, err := h.mgr.Status(uint(jobID64), uid)
	if err != nil {
		switch {
		case errors.Is(err, giftbox.ErrJobNotFound):
			response.NotFound(c, "job not found")
		case errors.Is(err, giftbox.ErrForbidden):
			response.Forbidden(c, "forbidden")
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	response.OK(c, view)
}

// Download GET /mall/gift/download?token=...
//
// 校验 token + buyer，流式回传归档；defer 触发 archive 异步删除。
func (h *VirtualGiftHandler) Download(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	token := c.Query("token")
	job, f, remote, err := h.mgr.Consume(token, uid)
	if err != nil {
		switch {
		case errors.Is(err, giftbox.ErrTokenInvalid):
			response.NotFound(c, "token invalid")
		case errors.Is(err, giftbox.ErrForbidden):
			response.Forbidden(c, "forbidden")
		case errors.Is(err, giftbox.ErrJobNotReady):
			response.BadRequest(c, "文件还没有打包好，请稍后再试")
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	if remote != "" {
		// 加密包在 S3 上：跳转到短时效的签名地址（网页端 fetch 跟随跳转、自己给文件命名）。
		h.mgr.MarkDownloaded(job.ID)
		c.Header("Cache-Control", "private, no-store, max-age=0")
		c.Redirect(http.StatusFound, remote)
		return
	}
	defer f.Close()
	defer h.mgr.MarkDownloaded(job.ID)

	c.Header("Content-Type", "application/zip")
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, job.ArchiveFilename))
	if job.ArchiveSize > 0 {
		c.Header("Content-Length", strconv.FormatInt(job.ArchiveSize, 10))
	}
	c.Header("Cache-Control", "private, no-store, max-age=0")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, f)
}

// ============================================================
// 管理员侧：水印解析（forensic）
// ============================================================

// DecodeRequest 表单字段：
//   - tail (推荐 ≤ 64 KiB)：用于解析尾部 trailer。前端 file.slice(-65536) 切片即可。
//   - image (可选 ≤ 25 MiB)：图片整张上传，跑 trailer + 频域盲水印校验。
//   - video (可选 ≤ 200 MiB)：视频整段上传，跑 trailer + pHash 视频签名校验。
//
// 服务端会自动按字段类型分流；都不传则只做 payload_json 联表查询。
const (
	decodeMaxTailBytes  = 1 * 1024 * 1024
	decodeMaxImageBytes = 25 * 1024 * 1024
	decodeMaxVideoBytes = 200 * 1024 * 1024
)

// VideoVerifyHitView 单条视频签名命中（与 freq 命中不同，多了匹配率）。
type VideoVerifyHitView = wmsvc.VideoVerifyHit

// ImageRegionalHitView 单条图像 4×4 区域 pHash 命中（带 mask，可视化伪造区）。
type ImageRegionalHitView = wmsvc.ImageRegionalHit

// PRNUHitView PRNU-lite 噪声互相关命中。
type PRNUHitView = wmsvc.PRNUHit

// FeatureHitView ORB 特征点签名命中（仅 gocv 可用时）。
type FeatureHitView = wmsvc.FeatureHit

// DecodedView 解析结果。匹配到的用户 / 关联 job / 同 sha256 历史下载都会附带返回。
type DecodedView struct {
	Found   bool               `json:"found"`
	Payload *binarytag.Payload `json:"payload,omitempty"`
	// TrailerVersion 1=明文（无签名），2=带 HMAC 签名。
	TrailerVersion int `json:"trailer_version,omitempty"`
	// SignaturePresent 文件里是否有签名字段（v2 才会 true）。
	SignaturePresent bool `json:"signature_present,omitempty"`
	// SignatureValid 用当前服务器密钥重算 HMAC 后是否一致。
	//   - true：水印从签发到现在未被篡改
	//   - false 且 SignaturePresent=true：被篡改 / 伪造 / 服务器密钥已轮换
	//   - false 且 SignaturePresent=false：v1 历史水印或无水印，无法判定
	SignatureValid bool                 `json:"signature_valid,omitempty"`
	User           *DecodedUserSummary  `json:"user,omitempty"`
	Order          *DecodedOrderSummary `json:"order,omitempty"`
	Job            *DecodedJobSummary   `json:"job,omitempty"`
	HitsBySha      int64                `json:"hits_by_sha,omitempty"`
	Note           string               `json:"note,omitempty"`
	// === 频域盲水印（图片专属，剪裁/转码后大概率仍可解出）===
	FreqAttempted bool              `json:"freq_attempted,omitempty"` // 上传里有没有可用的图片字节
	FreqHits      []wmsvc.VerifyHit `json:"freq_hits,omitempty"`      // 命中的审计行

	// === 视频频域感知指纹（pHash 视频签名）===
	VideoAttempted bool                 `json:"video_attempted,omitempty"` // 上传里识别为视频且 ffmpeg 可用
	VideoHits      []VideoVerifyHitView `json:"video_hits,omitempty"`      // fuzzy 匹配命中

	// === 图像 4×4 区域 pHash（截图+拼接 / 局部重组）===
	RegionalAttempted bool                   `json:"regional_attempted,omitempty"`
	RegionalHits      []ImageRegionalHitView `json:"regional_hits,omitempty"`

	// === PRNU-lite 互相关（强抗 JPEG / 模糊 / 加噪）===
	PRNUAttempted bool         `json:"prnu_attempted,omitempty"`
	PRNUHit       *PRNUHitView `json:"prnu_hit,omitempty"`

	// === ORB 特征点签名（gocv 启用时；强抗几何变形）===
	FeatureAttempted bool             `json:"feature_attempted,omitempty"`
	FeatureHits      []FeatureHitView `json:"feature_hits,omitempty"`
}

// DecodedUserSummary 水印对应的买家：只给 ID 与昵称（店铺成员都能调解析接口，不能借此看到邮箱等账号资料）。
type DecodedUserSummary struct {
	ID       uint   `json:"id"`
	Nickname string `json:"nickname,omitempty"`
}

type DecodedOrderSummary struct {
	ID        uint   `json:"id"`
	Code      string `json:"code"`
	Status    string `json:"status"`
	ProductID uint   `json:"product_id"`
}

type DecodedJobSummary struct {
	ID         uint   `json:"id"`
	State      string `json:"state"`
	OrderCode  string `json:"order_code,omitempty"`
	UserID     uint   `json:"user_id"`
	TotalFiles int    `json:"total_files"`
}

// fillDecodedEntities 按验签通过的载荷补全订单 / 任务 / 买家。解析接口对所有店铺成员开放，
// 所以订单和任务必须属于调用者能管理的店铺（超管不限）；买家只在命中本人可见的订单或任务时给出，
// 且只给 ID 与昵称。不在范围内的一律当作没查到，不暴露是否存在。
func (h *VirtualGiftHandler) fillDecodedEntities(c *gin.Context, view *DecodedView) error {
	scope, err := service.MerchantScopeForUser(h.db, middleware.CurrentUserID(c), service.MerchantActionRead)
	if err != nil {
		return err
	}
	inScope := func(merchantID uint) bool {
		if scope.Super {
			return true
		}
		for _, id := range scope.MerchantIDs {
			if id == merchantID && id != 0 {
				return true
			}
		}
		return false
	}
	p := view.Payload
	buyers := map[uint]bool{}
	if p.OrderID > 0 {
		var o model.Order
		if err := h.db.First(&o, p.OrderID).Error; err == nil && inScope(o.MerchantID) {
			view.Order = &DecodedOrderSummary{ID: o.ID, Code: o.Code, Status: o.Status, ProductID: o.ProductID}
			buyers[o.BuyerUserID] = true
		}
	}
	if p.JobID > 0 {
		var j model.VirtualGiftJob
		if err := h.db.First(&j, p.JobID).Error; err == nil {
			var o model.Order
			if err := h.db.Select("id", "merchant_id").First(&o, j.OrderID).Error; err == nil && inScope(o.MerchantID) {
				view.Job = &DecodedJobSummary{ID: j.ID, State: j.State, OrderCode: j.OrderCode, UserID: j.UserID, TotalFiles: j.TotalFiles}
				buyers[j.UserID] = true
			}
		}
	}
	if p.UID > 0 && (scope.Super || buyers[p.UID]) {
		var u model.User
		if err := h.db.Select("id", "nickname").First(&u, p.UID).Error; err == nil {
			view.User = &DecodedUserSummary{ID: u.ID, Nickname: u.Nickname}
		}
	}
	return nil
}

// CapabilitiesView 暴露给前端：当前节点能做哪些水印解析。
type CapabilitiesView struct {
	VideoBackendAvailable   bool  `json:"video_backend_available"`
	AudioBackendAvailable   bool  `json:"audio_backend_available"`
	AlignBackendAvailable   bool  `json:"align_backend_available"`
	FeatureBackendAvailable bool  `json:"feature_backend_available"` // ORB 特征点签名（同 gocv tag）
	MaxImageBytes           int64 `json:"max_image_bytes"`
	MaxVideoBytes           int64 `json:"max_video_bytes"`
	MaxTailBytes            int64 `json:"max_tail_bytes"`
}

// Capabilities GET /admin/virtual-gift/capabilities
func (h *VirtualGiftHandler) Capabilities(c *gin.Context) {
	view := CapabilitiesView{
		VideoBackendAvailable:   h.watermark != nil && h.watermark.VideoBackendAvailable(),
		AudioBackendAvailable:   h.watermark != nil && h.watermark.AudioBackendAvailable(),
		AlignBackendAvailable:   h.watermark != nil && h.watermark.AlignAvailable(),
		FeatureBackendAvailable: h.watermark != nil && h.watermark.FeatureBackendAvailable(),
		MaxImageBytes:           decodeMaxImageBytes,
		MaxVideoBytes:           decodeMaxVideoBytes,
		MaxTailBytes:            decodeMaxTailBytes,
	}
	response.OK(c, view)
}

// DecodeWatermark POST /admin/virtual-gift/decode
// 表单字段（按 desc 字段说明上传）。
func (h *VirtualGiftHandler) DecodeWatermark(c *gin.Context) {
	var raw []byte       // trailer 解析用：tail / image / video 的末尾
	var fullImage []byte // 图片 freq 解析用：仅当 image 字段提供时填充
	var fullVideo []byte // 视频 pHash 解析用：仅当 video 字段提供时填充

	if hdr, err := c.FormFile("video"); err == nil {
		if hdr.Size > 0 && hdr.Size > decodeMaxVideoBytes {
			response.BadRequest(c, "video too large; please upload only the file (≤200 MB) or use tail field")
			return
		}
		f, oerr := hdr.Open()
		if oerr != nil {
			response.BadRequest(c, "open video: "+oerr.Error())
			return
		}
		defer f.Close()
		buf, rerr := io.ReadAll(io.LimitReader(f, decodeMaxVideoBytes))
		if rerr != nil {
			response.ServerError(c, rerr.Error())
			return
		}
		fullVideo = buf
		if len(buf) > decodeMaxTailBytes {
			raw = buf[len(buf)-decodeMaxTailBytes:]
		} else {
			raw = buf
		}
	} else if hdr, err := c.FormFile("image"); err == nil {
		if hdr.Size > 0 && hdr.Size > decodeMaxImageBytes {
			response.BadRequest(c, "image too large; please upload only the file (≤25 MB) or use tail field")
			return
		}
		f, oerr := hdr.Open()
		if oerr != nil {
			response.BadRequest(c, "open image: "+oerr.Error())
			return
		}
		defer f.Close()
		buf, rerr := io.ReadAll(io.LimitReader(f, decodeMaxImageBytes))
		if rerr != nil {
			response.ServerError(c, rerr.Error())
			return
		}
		fullImage = buf
		// trailer 用 image 的末尾段
		if len(buf) > decodeMaxTailBytes {
			raw = buf[len(buf)-decodeMaxTailBytes:]
		} else {
			raw = buf
		}
	} else if hdr, err := c.FormFile("tail"); err == nil {
		if hdr.Size > 0 && hdr.Size > decodeMaxTailBytes {
			response.BadRequest(c, "tail too large; please upload only the last 64KB-1MB")
			return
		}
		f, oerr := hdr.Open()
		if oerr != nil {
			response.BadRequest(c, "open tail: "+oerr.Error())
			return
		}
		defer f.Close()
		buf, rerr := io.ReadAll(io.LimitReader(f, decodeMaxTailBytes))
		if rerr != nil {
			response.ServerError(c, rerr.Error())
			return
		}
		raw = buf
	}

	view := &DecodedView{}
	if len(raw) > 0 {
		var secret []byte
		if h.settings != nil {
			if s, serr := h.settings.GetVirtualGiftSecret(c.Request.Context()); serr == nil {
				secret = s
			}
		}
		ext, perr := binarytag.ExtractTrailerAuto(raw, secret)
		if perr == nil && ext != nil && ext.Payload != nil {
			view.Found = true
			view.Payload = ext.Payload
			view.TrailerVersion = ext.Version
			view.SignaturePresent = ext.SignaturePresent
			view.SignatureValid = ext.SignatureValid
		} else if perr != nil && !errors.Is(perr, binarytag.ErrNoTrailer) {
			view.Note = "trailer 解析失败：" + perr.Error()
		}
	}

	// 用 payload.UID / OrderID / JobID 补全数据库实体，便于运营定位。
	// 只信任用当前密钥验签通过的 v2 载荷：v1 没有签名、v2 签名不对的载荷谁都能自己拼，
	// 拿来当主键查库等于让调用方任意枚举用户 / 订单（NV-19）。
	if view.Payload != nil {
		if view.TrailerVersion == 2 && view.SignaturePresent && view.SignatureValid {
			if err := h.fillDecodedEntities(c, view); err != nil {
				response.ServerError(c, err.Error())
				return
			}
		} else {
			view.Note = "水印无法验证（旧版无签名或签名不符），未查询对应的用户与订单"
		}
	}

	// 反查 sha256：调用方提供，或从 payload 推导
	sha := c.PostForm("sha256")
	if sha != "" {
		var c64 int64
		_ = h.db.Model(&model.VirtualGiftFile{}).Where("watermarked_sha256 = ?", sha).Count(&c64).Error
		view.HitsBySha = c64
	}

	// 频域盲水印：仅当上传里携带完整图片字节时才有意义
	if h.watermark != nil && len(fullImage) > 0 {
		view.FreqAttempted = true
		hits, herr := h.watermark.VerifyBytes(c.Request.Context(), fullImage)
		if herr == nil && len(hits) > 0 {
			view.FreqHits = hits
			// 若 trailer 解析未命中，但 freq 命中 → 也算"已识别"
			if !view.Found {
				view.Found = true
				view.Note = "trailer 缺失，但频域盲水印命中"
			}
		}
	}

	// 局部 pHash 区域签名：处理"截图+拼接"——频域水印解码失败时仍能反查 + 标出伪造区域
	if h.watermark != nil && len(fullImage) > 0 {
		view.RegionalAttempted = true
		rhits, rerr := h.watermark.VerifyImageRegional(c.Request.Context(), fullImage)
		if rerr == nil && len(rhits) > 0 {
			view.RegionalHits = rhits
			if !view.Found {
				view.Found = true
				if view.Note == "" {
					view.Note = "频域水印未命中，但局部 pHash 在原始区域中命中"
				}
			}
		}
	}

	// PRNU-lite 噪声互相关：软判决 + 高鲁棒性，对常见后处理仍能命中
	if h.watermark != nil && len(fullImage) > 0 {
		view.PRNUAttempted = true
		if ph, perr := h.watermark.VerifyImagePRNU(c.Request.Context(), fullImage); perr == nil && ph != nil {
			view.PRNUHit = ph
			if !view.Found {
				view.Found = true
				if view.Note == "" {
					view.Note = "靠 PRNU 噪声互相关命中"
				}
			}
		}
	}

	// 特征点签名（gocv 启用时）：极强抗几何变形
	if h.watermark != nil && h.watermark.FeatureBackendAvailable() && len(fullImage) > 0 {
		view.FeatureAttempted = true
		if fhits, ferr := h.watermark.VerifyImageFeature(c.Request.Context(), fullImage); ferr == nil && len(fhits) > 0 {
			view.FeatureHits = fhits
			if !view.Found {
				view.Found = true
				if view.Note == "" {
					view.Note = "靠 ORB 特征点签名命中"
				}
			}
		}
	}

	// 视频频域感知指纹（pHash）：仅当上传 video 字段且 ffmpeg 可用
	if h.watermark != nil && len(fullVideo) > 0 {
		if h.watermark.VideoBackendAvailable() {
			view.VideoAttempted = true
			vhits, verr := h.watermark.VerifyVideoBytes(c.Request.Context(), fullVideo)
			if errors.Is(verr, wmsvc.ErrUnsupportedVideo) && view.Note == "" {
				view.Note = "视频格式不支持（只支持 mp4 / mov / webm / mkv），视频签名校验已跳过"
			}
			if verr == nil && len(vhits) > 0 {
				view.VideoHits = vhits
				if !view.Found {
					view.Found = true
					view.Note = "trailer 缺失，但视频签名命中"
				}
			}
		} else if view.Note == "" {
			view.Note = "服务端未安装 ffmpeg，视频签名校验已跳过；trailer 仍可用"
		}
	}

	if !view.Found && view.Note == "" {
		view.Note = "未在文件末尾找到水印 trailer。请确认文件来自虚拟礼物下载链路（单文件或加密包内）。"
	}

	// 也允许调用方仅传 payload 字段（手工粘贴 JSON）做后续补充查询
	if !view.Found {
		if pj := c.PostForm("payload_json"); pj != "" {
			var p binarytag.Payload
			if err := json.Unmarshal([]byte(pj), &p); err == nil {
				view.Payload = &p
				view.Found = true
				view.Note = "由 payload_json 直接解析（未读取文件）"
			}
		}
	}

	response.OK(c, view)
}
