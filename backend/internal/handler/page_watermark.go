package handler

import (
	"regexp"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

// hexTokenRe token 合法性校验：16~64 位十六进制字符。
var hexTokenRe = regexp.MustCompile(`^[0-9a-fA-F]{16,64}$`)

// PageWatermarkHandler 前端全站盲水印登记与后台反查接口。
type PageWatermarkHandler struct {
	svc *service.PageWatermarkService
	db  *gorm.DB // 用于 lookup 时联表查 users
}

func NewPageWatermark(svc *service.PageWatermarkService, db *gorm.DB) *PageWatermarkHandler {
	return &PageWatermarkHandler{svc: svc, db: db}
}

// registerBody 登记接口请求体。
type registerBody struct {
	Token   string `json:"token"   binding:"required"`
	GuestID string `json:"guest_id"`
	Page    string `json:"page"`
}

// Register godoc
// @Summary  前端全站盲水印 token 登记（登录/未登录均可）
// @Tags     watermark-page
// @Param    body body registerBody true "token + guest_id + page"
// @Success  200 {object} response.Body
// @Router   /api/v1/watermark/page/register [post]
func (h *PageWatermarkHandler) Register(c *gin.Context) {
	var body registerBody
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, "参数不完整："+err.Error())
		return
	}
	if !hexTokenRe.MatchString(body.Token) {
		response.BadRequest(c, "token 格式不合法（需 16~64 位十六进制）")
		return
	}

	ua := c.Request.UserAgent()
	if len(ua) > 512 {
		ua = ua[:512]
	}

	uid := middleware.CurrentUserID(c)
	_, err := h.svc.Register(service.PageWMRegisterInput{
		Token:     body.Token,
		GuestID:   body.GuestID,
		Page:      body.Page,
		UserID:    uid,
		Username:  middleware.CurrentUsername(c),
		IsGuest:   uid == 0,
		AccessIP:  c.ClientIP(),
		UserAgent: ua,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true, "token": body.Token})
}

// userSummary 关联用户的摘要信息。
type userSummary struct {
	ID       uint   `json:"id"`
	Username string `json:"username"`
	Nickname string `json:"nickname"`
	Email    string `json:"email"`
}

// Lookup godoc
// @Summary  后台按 token 反查访问者
// @Tags     watermark-page
// @Security BearerAuth
// @Param    token query string true "盲水印 token"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/watermark/page/lookup [get]
func (h *PageWatermarkHandler) Lookup(c *gin.Context) {
	token := c.Query("token")
	if token == "" {
		response.BadRequest(c, "缺少 token 参数")
		return
	}

	audit, found := h.svc.LookupByToken(token)
	if !found {
		response.OK(c, gin.H{"found": false, "audit": nil, "user": nil})
		return
	}

	// 联表查用户（仅登录用户才有 user_id > 0）
	var user *userSummary
	if audit.UserID > 0 {
		var u model.User
		if err := h.db.Select("id", "username", "nickname", "email").
			First(&u, audit.UserID).Error; err == nil {
			user = &userSummary{
				ID:       u.ID,
				Username: u.Username,
				Nickname: u.Nickname,
				Email:    u.Email,
			}
		}
	}

	response.OK(c, gin.H{
		"found": true,
		"audit": audit,
		"user":  user,
	})
}

// ListAudits godoc
// @Summary  后台分页查看全站盲水印审计列表
// @Tags     watermark-page
// @Security BearerAuth
// @Param    page  query int false "页码，默认 1"
// @Param    size  query int false "每页条数，默认 20"
// @Success  200 {object} response.Body
// @Router   /api/v1/admin/watermark/page/audits [get]
func (h *PageWatermarkHandler) ListAudits(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))

	result, err := h.svc.ListAudits(page, size)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, result)
}
