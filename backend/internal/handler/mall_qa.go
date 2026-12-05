package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type MallQAHandler struct {
	svc      *service.QAService
	products *service.ProductService
}

func NewMallQA(svc *service.QAService, products *service.ProductService) *MallQAHandler {
	return &MallQAHandler{svc: svc, products: products}
}

// resolveProductID 共享：按 code 查 product → 返回 id
func (h *MallQAHandler) resolveProductID(c *gin.Context) (uint, error) {
	shop, code := publicShopAndProduct(c)
	p, err := h.products.ResolvePublic(shop, code)
	if err != nil {
		return 0, err
	}
	return p.ID, nil
}

// === Q&A ===

// PublicListByCode 公共：按 product code 列出 is_public=true 的 QA
func (h *MallQAHandler) PublicListByCode(c *gin.Context) {
	pid, err := h.resolveProductID(c)
	if writePublicProductErr(c, err) {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.svc.List(service.QAListInput{
		ProductID: pid, OnlyPublic: true, Page: page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

func (h *MallQAHandler) Ask(c *gin.Context) {
	response.Forbidden(c, "asking questions is disabled; FAQ is curated by the shop admins")
}

// AdminListFAQ 管理：列出所有 FAQ（含未发布）
func (h *MallQAHandler) AdminListFAQ(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rows, _, err := h.svc.List(service.QAListInput{
		ProductID: pid, OnlyPublic: false, Page: 1, Size: 200,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// CreateFAQ 管理员预设 FAQ
func (h *MallQAHandler) CreateFAQ(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	var in service.FAQInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.CreateFAQ(pid, uid, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// UpdateFAQ 修改 FAQ
func (h *MallQAHandler) UpdateFAQ(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	qid, ok := parseSubID(c, "qaId")
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	var in service.FAQInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateFAQ(pid, qid, uid, in)
	if err != nil {
		if errors.Is(err, service.ErrQANotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// Admin: 兼容旧路由名（已废弃，调用 UpdateFAQ）
func (h *MallQAHandler) Answer(c *gin.Context) {
	h.UpdateFAQ(c)
}

func (h *MallQAHandler) DeleteQA(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	qid, ok := parseSubID(c, "qaId")
	if !ok {
		return
	}
	if err := h.svc.DeleteQA(pid, qid); err != nil {
		if errors.Is(err, service.ErrQANotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 评价 ===

// PublicListReviewsByCode 公共：按 product code 列出已发布评价；过滤可选
func (h *MallQAHandler) PublicListReviewsByCode(c *gin.Context) {
	pid, err := h.resolveProductID(c)
	if writePublicProductErr(c, err) {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	in := service.ReviewListInput{
		ProductID: pid, Page: page, Size: size,
		Status: "published",
	}
	if v := c.Query("rating"); v != "" {
		if r, err := strconv.Atoi(v); err == nil {
			in.Rating = &r
		}
	}
	if v := c.Query("sku_id"); v != "" {
		if id, err := strconv.ParseUint(v, 10, 64); err == nil {
			u := uint(id)
			in.SkuID = &u
		}
	}
	rows, total, err := h.svc.ListReviews(in)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	// 公开列表走专门的视图：不带订单 ID、回复的店员 ID；匿名评价不带评价人 ID。
	items := make([]service.PublicReviewView, 0, len(rows))
	for _, r := range rows {
		items = append(items, service.PublicReview(r))
	}
	response.OK(c, gin.H{"items": items, "total": total, "page": page, "size": size})
}

func (h *MallQAHandler) Submit(c *gin.Context) {
	pid, err := h.resolveProductID(c)
	if writePublicProductErr(c, err) {
		return
	}
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	var in service.ReviewSubmitInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Submit(pid, uid, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// Reply 商家成员对评价回复
func (h *MallQAHandler) Reply(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	rid, ok := parseSubID(c, "reviewId")
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	var in service.ReviewReplyInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Reply(pid, rid, uid, in)
	if err != nil {
		if errors.Is(err, service.ErrReviewNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrReplyExists) {
			response.Fail(c, 409, 409, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	// 店铺成员看到的评价与公开列表一致：匿名评价不带评价人 / 订单。
	response.OK(c, service.PublicReview(*row))
}

// SetStatus 管理员审核：published / pending / hidden
func (h *MallQAHandler) SetStatus(c *gin.Context) {
	rid, ok := parseSubID(c, "reviewId")
	if !ok {
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetStatus(rid, body.Status); err != nil {
		if errors.Is(err, service.ErrReviewNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// DeleteAsAuthor 评价作者自删（软删）
func (h *MallQAHandler) DeleteAsAuthor(c *gin.Context) {
	h.deleteImpl(c, false)
}

// DeleteAsModerator 管理员审核员删除（软删）
func (h *MallQAHandler) DeleteAsModerator(c *gin.Context) {
	h.deleteImpl(c, true)
}

func (h *MallQAHandler) deleteImpl(c *gin.Context, isModerator bool) {
	rid, ok := parseSubID(c, "reviewId")
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.svc.SoftDelete(rid, uid, isModerator); err != nil {
		if errors.Is(err, service.ErrReviewNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.Forbidden(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
