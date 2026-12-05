package handler

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// LegalHandler 《用户协议》（terms）/《隐私政策》（privacy）：公开读取 + 后台编辑（保存即生效）。
type LegalHandler struct {
	svc *service.LegalService
}

func NewLegal(svc *service.LegalService) *LegalHandler { return &LegalHandler{svc: svc} }

func writeLegalErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrLegalUnknown):
		response.NotFound(c, err.Error())
	case errors.Is(err, service.ErrLegalEmpty), errors.Is(err, service.ErrLegalTooLong):
		response.BadRequest(c, err.Error())
	default:
		response.ServerError(c, err.Error())
	}
}

// Get 公开：网站 /legal/* 与桌面应用的协议窗口共用。返回 {key, title, version, updated_at, markdown, html}。
// 不让浏览器 / 代理缓存：后台改完立即能看到新正文。
func (h *LegalHandler) Get(c *gin.Context) {
	v, err := h.svc.Get(c.Request.Context(), c.Param("doc"))
	if err != nil {
		writeLegalErr(c, err)
		return
	}
	c.Header("Cache-Control", "no-cache")
	response.OK(c, v)
}

// AdminGet 后台编辑页：当前正文 + 默认正文。
func (h *LegalHandler) AdminGet(c *gin.Context) {
	v, err := h.svc.AdminGet(c.Request.Context(), c.Param("doc"))
	if err != nil {
		writeLegalErr(c, err)
		return
	}
	response.OK(c, v)
}

// AdminPut 后台保存，立即生效。
func (h *LegalHandler) AdminPut(c *gin.Context) {
	var in service.LegalUpdateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	v, err := h.svc.Update(c.Request.Context(), c.Param("doc"), in, middleware.CurrentUserID(c))
	if err != nil {
		writeLegalErr(c, err)
		return
	}
	response.OK(c, v)
}

type legalPreviewReq struct {
	Markdown string `json:"markdown"`
}

// Preview 后台编辑时的实时预览：Markdown → HTML（与正式页面同一个渲染）。
func (h *LegalHandler) Preview(c *gin.Context) {
	var in legalPreviewReq
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	html, err := h.svc.Preview(in.Markdown)
	if err != nil {
		writeLegalErr(c, err)
		return
	}
	response.OK(c, gin.H{"html": html})
}
