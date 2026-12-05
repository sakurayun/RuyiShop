package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// QuestionnaireTemplateHandler 问卷模板库后台管理。
type QuestionnaireTemplateHandler struct {
	svc *service.QuestionnaireTemplateService
}

func NewQuestionnaireTemplate(svc *service.QuestionnaireTemplateService) *QuestionnaireTemplateHandler {
	return &QuestionnaireTemplateHandler{svc: svc}
}

// List godoc
// @Summary  问卷模板列表
// @Tags     questionnaire-template
// @Security BearerAuth
// @Param    q        query string false "关键字"
// @Param    category query string false "分类"
// @Param    page     query int    false "页码"
// @Param    size     query int    false "每页数量"
// @Router   /api/v1/mall/questionnaire-templates [get]
func (h *QuestionnaireTemplateHandler) List(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	items, total, err := h.svc.List(c.Request.Context(), c.Query("q"), c.Query("category"), page, size)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items, "total": total, "page": page, "size": size})
}

// Get godoc
// @Summary  问卷模板详情（含题目）
// @Tags     questionnaire-template
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/mall/questionnaire-templates/{id} [get]
func (h *QuestionnaireTemplateHandler) Get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	view, err := h.svc.Get(c.Request.Context(), id)
	if err != nil {
		if errors.Is(err, service.ErrQTemplateNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, view)
}

// Create godoc
// @Summary  创建问卷模板
// @Tags     questionnaire-template
// @Security BearerAuth
// @Param    body body service.QTemplateInput true "template"
// @Router   /api/v1/mall/questionnaire-templates [post]
func (h *QuestionnaireTemplateHandler) Create(c *gin.Context) {
	var in service.QTemplateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.svc.Create(c.Request.Context(), in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, view)
}

// Update godoc
// @Summary  更新问卷模板
// @Tags     questionnaire-template
// @Security BearerAuth
// @Param    id   path int                    true "id"
// @Param    body body service.QTemplateInput true "template"
// @Router   /api/v1/mall/questionnaire-templates/{id} [put]
func (h *QuestionnaireTemplateHandler) Update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.QTemplateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	view, err := h.svc.Update(c.Request.Context(), id, in)
	if err != nil {
		if errors.Is(err, service.ErrQTemplateNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, view)
}

// Delete godoc
// @Summary  删除问卷模板
// @Tags     questionnaire-template
// @Security BearerAuth
// @Param    id path int true "id"
// @Router   /api/v1/mall/questionnaire-templates/{id} [delete]
func (h *QuestionnaireTemplateHandler) Delete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(c.Request.Context(), id); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
