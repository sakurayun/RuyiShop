package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"gorm.io/gorm"
)

type MallProductHandler struct{ svc *service.ProductService }

func NewMallProduct(svc *service.ProductService) *MallProductHandler {
	return &MallProductHandler{svc: svc}
}

// === 公共：商城浏览 ===

func (h *MallProductHandler) PublicList(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	merchantID, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)
	rows, total, err := h.svc.ListPublicWithMinPrice(service.ProductListInput{
		SortSeed:             c.Query("sort_seed"),
		MerchantID:           uint(merchantID),
		MerchantCode:         c.Query("merchant_code"),
		OnlyEnabledMerchants: true,
		CategoryID:           parseCategoryID(c),
		CategoryCode:         c.Query("category_code"),
		Status:               "listed",
		BrowsableOnly:        true,
		Keyword:              c.Query("q"),
		Page:                 page,
		Size:                 size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	// with=specs：卡片附加信息（规格与价格）。
	with := map[string]bool{}
	for _, w := range strings.Split(c.Query("with"), ",") {
		with[strings.TrimSpace(w)] = true
	}
	if err := h.svc.FillCardExtras(rows, with["specs"]); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// PublicGetByID 公共：按 id 取已上架商品的最小信息（订单详情页跳"去评价"用）。
func (h *MallProductHandler) PublicGetByID(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	row, err := h.svc.Get(id)
	if err != nil {
		if errors.Is(err, service.ErrProductNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	// 已上架且店铺在营业才对外可见（停用的店铺按不存在处理）。
	if ok, err := h.svc.PublicProductVisible(row); err != nil {
		response.ServerError(c, err.Error())
		return
	} else if !ok {
		response.NotFound(c, "product not listed")
		return
	}
	response.OK(c, row)
}

// PublicFull 公共聚合详情：product + axes + options + skus + currencies。
func (h *MallProductHandler) PublicFull(c *gin.Context) {
	shop, code := publicShopAndProduct(c)
	full, err := h.svc.GetFull(shop, code)
	if writePublicProductErr(c, err) {
		return
	}
	response.OK(c, full)
}

// PublicBiliQR GET /mall/products/:code/bili-qr?item=：绑定了B站商品的商品的B站购买二维码（PNG，B站 App 扫码）。
func (h *MallProductHandler) PublicBiliQR(c *gin.Context) {
	shop, code := publicShopAndProduct(c)
	png, err := h.svc.BiliBuyQR(shop, code, c.Query("item"))
	if writePublicProductErr(c, err) {
		return
	}
	c.Header("Cache-Control", "public, max-age=600")
	c.Data(http.StatusOK, "image/png", png)
}

// MyPurchase GET /mall/products/:code/my-purchase：当前用户与这件商品——每人限购、已买件数、已有的规格。
func (h *MallProductHandler) MyPurchase(c *gin.Context) {
	shop, code := publicShopAndProduct(c)
	st, err := h.svc.MyPurchase(middleware.CurrentUserID(c), shop, code)
	if writePublicProductErr(c, err) {
		return
	}
	response.OK(c, st)
}

func (h *MallProductHandler) PublicGet(c *gin.Context) {
	shop, code := publicShopAndProduct(c)
	row, err := h.svc.ResolvePublic(shop, code)
	if writePublicProductErr(c, err) {
		return
	}
	if row.Status != "listed" {
		response.NotFound(c, "product not listed")
		return
	}
	response.OK(c, row)
}

// === 管理：商品 CRUD ===

func (h *MallProductHandler) AdminList(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	merchantID, _ := strconv.ParseUint(c.Query("merchant_id"), 10, 64)
	rows, total, err := h.svc.ListScoped(middleware.CurrentUserID(c), service.ProductListInput{
		MerchantID: uint(merchantID),
		CategoryID: parseCategoryID(c),
		Status:     c.Query("status"),
		Keyword:    c.Query("q"),
		Page:       page,
		Size:       size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	items, err := h.withListingReviews(rows)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	if err := h.withReadiness(items); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": items, "total": total, "page": page, "size": size})
}

// adminProductRow 后台商品 + 最近一次上架申请（审核中 / 驳回原因的徽标）。
type adminProductRow struct {
	model.Product
	ListingReview *model.ProductListingReview `json:"listing_review,omitempty"`
	// Readiness 还没上架的商品离上架还差几项（列表上的「还差 N 项」）；在售的商品不算。
	Readiness *service.ReadinessSummary `json:"readiness,omitempty"`
}

// withReadiness 给未上架的行附上上架清单摘要（整页批量计算）。
func (h *MallProductHandler) withReadiness(rows []adminProductRow) error {
	prods := make([]model.Product, 0, len(rows))
	for _, r := range rows {
		if r.Status != model.ProductStatusListed {
			prods = append(prods, r.Product)
		}
	}
	if len(prods) == 0 {
		return nil
	}
	res, err := h.svc.ReadinessFor(prods)
	if err != nil {
		return err
	}
	for i := range rows {
		if r := res[rows[i].ID]; r != nil {
			sum := r.Summary()
			rows[i].Readiness = &sum
		}
	}
	return nil
}

// AdminReadiness GET /admin/mall/products/:id/readiness：上架清单（还差什么、每个 SKU 能不能卖）。
func (h *MallProductHandler) AdminReadiness(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	r, err := h.svc.Readiness(id)
	if err != nil {
		if errors.Is(err, service.ErrProductNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, r)
}

// writeListingErr 上架检查没通过 → 422 + 完整清单；其余按原样处理。返回 true 表示已写响应。
func writeListingErr(c *gin.Context, err error) bool {
	if r, ok := service.IsListingBlocked(err); ok {
		response.FailData(c, http.StatusUnprocessableEntity, response.CodeListingBlocked, err.Error(), r)
		return true
	}
	return false
}

func (h *MallProductHandler) withListingReviews(rows []model.Product) ([]adminProductRow, error) {
	ids := make([]uint, 0, len(rows))
	for _, p := range rows {
		ids = append(ids, p.ID)
	}
	reviews, err := h.svc.LatestListingReviews(ids)
	if err != nil {
		return nil, err
	}
	out := make([]adminProductRow, 0, len(rows))
	for _, p := range rows {
		out = append(out, adminProductRow{Product: p, ListingReview: reviews[p.ID]})
	}
	return out, nil
}

func (h *MallProductHandler) AdminGet(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	row, err := h.svc.Get(id)
	if err != nil {
		if errors.Is(err, service.ErrProductNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	items, err := h.withListingReviews([]model.Product{*row})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, items[0])
}

func (h *MallProductHandler) AdminCreate(c *gin.Context) {
	var in service.ProductInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// 编码一律由后端生成（auto_code.go），不收用户填的。
	in.Code = ""
	row, err := h.svc.CreateScoped(c.Request.Context(), in, middleware.CurrentUserID(c))
	if err != nil {
		if errors.Is(err, service.ErrOrderForbidden) || errors.Is(err, service.ErrCategorySuperOnly) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductHandler) AdminUpdate(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.ProductInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.CanAccessProduct(middleware.CurrentUserID(c), id, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateScoped(c.Request.Context(), middleware.CurrentUserID(c), id, in)
	if err != nil {
		if errors.Is(err, service.ErrProductNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if errors.Is(err, service.ErrCategorySuperOnly) || errors.Is(err, service.ErrOAuthFirstPartySuperOnly) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// AdminSetHidden 切换「上架但不展示」：商品仍可下单、可走专用渠道兑换，只是不出现在浏览里。
func (h *MallProductHandler) AdminSetHidden(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body struct {
		IsHidden bool `json:"is_hidden"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.CanAccessProduct(middleware.CurrentUserID(c), id, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetHidden(id, body.IsHidden); err != nil {
		if errors.Is(err, service.ErrProductNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true, "is_hidden": body.IsHidden})
}

func (h *MallProductHandler) AdminSetStatus(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var body struct {
		Status string `json:"status"`
		// Note 商家「提交上架审核」时给审核人的说明（可选）。
		Note string `json:"note"`
		// Force 超管「仍然上架」：跳过可跳过的上架检查（可售 SKU、封面）。商家传了也不生效。
		Force bool `json:"force"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.svc.CanAccessProduct(uid, id, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	// 超管直接生效；商家「上架」= 提交上架审核（返回 status=pending_review 与申请）。
	res, err := h.svc.SetStatusAsForce(c.Request.Context(), uid, id, body.Status, body.Note, body.Force)
	if err != nil {
		if errors.Is(err, service.ErrProductNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		if writeListingErr(c, err) {
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true, "status": res.Status, "review": res.Review})
}

// AdminListingReview GET /admin/mall/products/:id/listing-review：最近一次上架申请（没有时 data 为 null）。
func (h *MallProductHandler) AdminListingReview(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rv, err := h.svc.LatestListingReview(id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rv)
}

// AdminWithdrawListing POST /admin/mall/products/:id/listing-review/withdraw：撤回待审核的上架申请。
func (h *MallProductHandler) AdminWithdrawListing(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.svc.CanAccessProduct(uid, id, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	rv, err := h.svc.WithdrawListing(uid, id)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, rv)
}

// === 上架审核（超管） ===

// ListListingReviews GET /admin/mall/listing-reviews?status=&q=&page=&size=：全部店铺的上架申请。
func (h *MallProductHandler) ListListingReviews(c *gin.Context) {
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.svc.ListListingReviews(service.ListingReviewQuery{
		Status: c.Query("status"), Keyword: c.Query("q"), Page: page, Size: size,
	})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// GetListingReview GET /admin/mall/listing-reviews/:id。
func (h *MallProductHandler) GetListingReview(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	row, err := h.svc.GetListingReview(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		response.NotFound(c, "上架申请不存在")
		return
	}
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, row)
}

// DecideListingReview POST /admin/mall/listing-reviews/:id/approve|reject {note}：通过 / 驳回（驳回必须写原因）。
func (h *MallProductHandler) DecideListingReview(approve bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := parseID(c)
		if !ok {
			return
		}
		var body struct {
			Note string `json:"note"`
			// Force 「仍然通过」：跳过可跳过的上架检查（可售 SKU、封面），交付物检查照旧。
			Force bool `json:"force"`
		}
		if err := c.ShouldBindJSON(&body); err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		uid := middleware.CurrentUserID(c)
		var rv *model.ProductListingReview
		var err error
		switch {
		case approve && body.Force:
			rv, err = h.svc.ApproveListingForce(uid, id, body.Note)
		case approve:
			rv, err = h.svc.ApproveListing(uid, id, body.Note)
		default:
			rv, err = h.svc.RejectListing(uid, id, body.Note)
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			response.NotFound(c, "上架申请不存在")
			return
		}
		if err != nil {
			if writeListingErr(c, err) {
				return
			}
			response.BadRequest(c, err.Error())
			return
		}
		response.OK(c, rv)
	}
}

func (h *MallProductHandler) AdminDelete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.CanAccessProduct(middleware.CurrentUserID(c), id, service.MerchantActionWrite); err != nil {
		if errors.Is(err, service.ErrOrderForbidden) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.DeleteScoped(c.Request.Context(), middleware.CurrentUserID(c), id); err != nil {
		if errors.Is(err, service.ErrOAuthFirstPartySuperOnly) {
			response.Forbidden(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 规格轴 ===

func (h *MallProductHandler) ListAxes(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListAxes(id)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallProductHandler) AddAxis(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.SpecAxisInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// 编码一律由后端生成（auto_code.go），不收用户填的。
	in.Code = ""
	row, err := h.svc.AddAxis(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductHandler) UpdateAxis(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	axisID, ok := parseAxisID(c)
	if !ok {
		return
	}
	var in service.SpecAxisInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateAxis(pid, axisID, in)
	if err != nil {
		if errors.Is(err, service.ErrSpecAxisNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductHandler) SetAxisEnabled(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	axisID, ok := parseAxisID(c)
	if !ok {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetAxisEnabled(pid, axisID, body.Enabled); err != nil {
		if errors.Is(err, service.ErrSpecAxisNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

func (h *MallProductHandler) DeleteAxis(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	axisID, ok := parseAxisID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteAxis(pid, axisID); err != nil {
		if errors.Is(err, service.ErrSpecAxisInUse) {
			response.Fail(c, 409, 409, err.Error())
			return
		}
		if errors.Is(err, service.ErrSpecAxisNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// === 规格选项 ===

func (h *MallProductHandler) ListOptions(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	axisID, ok := parseAxisID(c)
	if !ok {
		return
	}
	rows, err := h.svc.ListOptions(pid, axisID)
	if err != nil {
		if errors.Is(err, service.ErrSpecAxisNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *MallProductHandler) AddOption(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	axisID, ok := parseAxisID(c)
	if !ok {
		return
	}
	var in service.SpecOptionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	// 编码一律由后端生成（auto_code.go），不收用户填的。
	in.Code = ""
	row, err := h.svc.AddOption(pid, axisID, in)
	if err != nil {
		if errors.Is(err, service.ErrSpecAxisNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductHandler) UpdateOption(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	optID, ok := parseOptionID(c)
	if !ok {
		return
	}
	var in service.SpecOptionInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.UpdateOption(pid, optID, in)
	if err != nil {
		if errors.Is(err, service.ErrSpecOptionNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

func (h *MallProductHandler) SetOptionEnabled(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	optID, ok := parseOptionID(c)
	if !ok {
		return
	}
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	if err := h.svc.SetOptionEnabled(pid, optID, body.Enabled); err != nil {
		if errors.Is(err, service.ErrSpecOptionNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

func (h *MallProductHandler) DeleteOption(c *gin.Context) {
	pid, ok := parseID(c)
	if !ok {
		return
	}
	optID, ok := parseOptionID(c)
	if !ok {
		return
	}
	if err := h.svc.DeleteOption(pid, optID); err != nil {
		if errors.Is(err, service.ErrSpecOptionInUse) {
			response.Fail(c, 409, 409, err.Error())
			return
		}
		if errors.Is(err, service.ErrSpecOptionNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// parseCategoryID 读取 ?category_id=xxx；非正整数返回 nil（表示不过滤）。
func parseCategoryID(c *gin.Context) *uint {
	v := c.Query("category_id")
	if v == "" {
		return nil
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil || n == 0 {
		return nil
	}
	id := uint(n)
	return &id
}

func parseAxisID(c *gin.Context) (uint, bool) {
	id64, err := strconv.ParseUint(c.Param("axisId"), 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid axis id")
		return 0, false
	}
	return uint(id64), true
}

func parseOptionID(c *gin.Context) (uint, bool) {
	id64, err := strconv.ParseUint(c.Param("optionId"), 10, 64)
	if err != nil || id64 == 0 {
		response.BadRequest(c, "invalid option id")
		return 0, false
	}
	return uint(id64), true
}

func publicShopAndProduct(c *gin.Context) (shopCode, productCode string) {
	productCode = c.Param("code")
	shopCode = c.Param("shopCode")
	if shopCode == "" {
		shopCode = c.Query("merchant_code")
	}
	return shopCode, productCode
}

func writePublicProductErr(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, service.ErrProductNotFound) {
		response.NotFound(c, err.Error())
		return true
	}
	if errors.Is(err, service.ErrProductCodeAmbiguous) {
		response.Fail(c, 409, 409, err.Error())
		return true
	}
	response.ServerError(c, err.Error())
	return true
}
