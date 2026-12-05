package handler

import (
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type BiliWorkshopHandler struct{ svc *service.BiliWorkshopService }

func NewBiliWorkshop(svc *service.BiliWorkshopService) *BiliWorkshopHandler {
	return &BiliWorkshopHandler{svc: svc}
}
func (h *BiliWorkshopHandler) owner(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("merchantID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效店铺")
		return 0, false
	}
	if err := h.svc.RequireOwner(middleware.CurrentUserID(c), uint(id)); err != nil {
		response.Forbidden(c, err.Error())
		return 0, false
	}
	return uint(id), true
}
func (h *BiliWorkshopHandler) Account(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	a, err := h.svc.Account(id)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"connected": a.ShopID != "" && a.Cookie != "", "bili_uid": a.BiliUID, "shop_id": a.ShopID, "shop_name": a.ShopName})
}
func (h *BiliWorkshopHandler) CreateQR(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	v, err := h.svc.CreateQR(c.Request.Context(), middleware.CurrentUserID(c), id)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}
func (h *BiliWorkshopHandler) PollQR(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	v, err := h.svc.PollQR(c.Request.Context(), middleware.CurrentUserID(c), id, in.Key)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}
func (h *BiliWorkshopHandler) SelectShop(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	var in struct {
		Key    string `json:"key"`
		ShopID string `json:"shop_id"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	if err := h.svc.SelectShop(c.Request.Context(), middleware.CurrentUserID(c), id, in.Key, in.ShopID); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// InspectCookie 只读体检粘贴进来的 Cookie，不落库。
func (h *BiliWorkshopHandler) InspectCookie(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	var in struct {
		Cookie string `json:"cookie"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	v, err := h.svc.InspectCookie(c.Request.Context(), id, in.Cookie)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// SaveCookie 用粘贴的 Cookie 完成登录，替代扫码。
func (h *BiliWorkshopHandler) SaveCookie(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	var in struct {
		Cookie string `json:"cookie"`
		ShopID string `json:"shop_id"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	if err := h.svc.SaveCookie(c.Request.Context(), id, in.Cookie, in.ShopID); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

func (h *BiliWorkshopHandler) Disconnect(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	if err := h.svc.Disconnect(c.Request.Context(), id); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
func (h *BiliWorkshopHandler) Probe(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	if err := h.svc.Probe(c.Request.Context(), id); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}
func (h *BiliWorkshopHandler) Sample(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	var in struct {
		OrderID string `json:"order_id"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	rows, err := h.svc.Sample(c.Request.Context(), id, in.OrderID)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// Sources 两套后台（工坊 / 小店）的能力清单，前端据此决定展示商品选择器还是手动填写。
func (h *BiliWorkshopHandler) Sources(c *gin.Context) {
	if _, ok := h.owner(c); !ok {
		return
	}
	response.OK(c, service.WorkshopSources())
}

// Items 列出已绑定B站店铺的商品，供店主挑选而不必手抄 itemsId。
func (h *BiliWorkshopHandler) Items(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	atoi := func(key, fallback string) int {
		n, _ := strconv.Atoi(c.DefaultQuery(key, fallback))
		return n
	}
	v, err := h.svc.Items(c.Request.Context(), id, service.WorkshopAccountItemQuery{
		Source: c.Query("source"), Tab: atoi("tab", "1"), SubTab: atoi("sub_tab", "1"), Status: atoi("status", "1"),
		Name: strings.TrimSpace(c.Query("q")), Page: atoi("page", "1"), Size: atoi("size", "20"),
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// ItemDetail 读取单个工坊商品的全部规格，绑定页据此列出可绑定的SKU。
func (h *BiliWorkshopHandler) ItemDetail(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	v, err := h.svc.ItemDetail(c.Request.Context(), id, c.Query("source"), c.Param("itemID"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// ImportPreview 导入前预览：B站详情 + 编码冲突与已占用规格提示。
func (h *BiliWorkshopHandler) ImportPreview(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	v, err := h.svc.ImportPreview(c.Request.Context(), id, c.Query("source"), c.Param("itemID"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// Import 由工坊商品一次性创建草稿商品（规格/SKU/挂价/库存/图片/可选绑定）。
func (h *BiliWorkshopHandler) Import(c *gin.Context) {
	id, ok := h.owner(c)
	if !ok {
		return
	}
	var in service.WorkshopImportInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	// 商品编码由后端生成（bw-<B站商品ID>，占用时随机），不收用户填的。
	in.Code = ""
	v, err := h.svc.Import(c.Request.Context(), middleware.CurrentUserID(c), id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}
func (h *BiliWorkshopHandler) Availability(c *gin.Context) {
	v, err := h.svc.Availability(c.Param("code"))
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}
func (h *BiliWorkshopHandler) Redeem(c *gin.Context) {
	var in service.WorkshopRedeemInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	order, err := h.svc.RedeemGuarded(c.Request.Context(), middleware.CurrentUserID(c), c.Param("code"), in, redeemMeta(c))
	if err != nil {
		redeemError(c, err)
		return
	}
	// 订单字段原样平铺（客户端读 code / status）；后台字段不给买家。
	buyerOrder(order)
	response.OK(c, order)
}

// MyRedemptions 当前用户自己的工坊兑换记录。
func (h *BiliWorkshopHandler) MyRedemptions(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	if uid == 0 {
		response.Unauthorized(c, "login required")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.svc.Redemptions(service.WorkshopRedemptionFilter{BuyerUserID: uid, Keyword: c.Query("keyword"), Page: page, Size: size})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// MerchantRedemptions 店铺全部兑换记录；店铺成员（读权限）与超管可查，配置类接口仍仅限 owner。
func (h *BiliWorkshopHandler) MerchantRedemptions(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("merchantID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效店铺")
		return
	}
	ok, err := h.svc.CanReadMerchant(middleware.CurrentUserID(c), uint(id))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	if !ok {
		response.Forbidden(c, "无权查看该店铺兑换记录")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "20"))
	rows, total, err := h.svc.Redemptions(service.WorkshopRedemptionFilter{MerchantID: uint(id), Keyword: c.Query("keyword"), Page: page, Size: size})
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total, "page": page, "size": size})
}

// ===== 超管专属：跨商家账号池与绑定 =====
// 这些路由挂在 RequireSuperAdmin 下，商家无法调用。

func (h *BiliWorkshopHandler) AdminAccounts(c *gin.Context) {
	rows, err := h.svc.AdminAccounts()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

func (h *BiliWorkshopHandler) AdminUpdateAccount(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("accountID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效账号")
		return
	}
	var in struct {
		Label     *string `json:"label"`
		IsEnabled *bool   `json:"is_enabled"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	if err := h.svc.AdminUpdateAccount(c.Request.Context(), uint(id), in.Label, in.IsEnabled); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

func (h *BiliWorkshopHandler) AdminDeleteAccount(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("accountID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效账号")
		return
	}
	if err := h.svc.AdminDeleteAccount(c.Request.Context(), uint(id)); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AdminProductBindings 某商品在所有店铺上的绑定。
func (h *BiliWorkshopHandler) AdminProductBindings(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("productID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效商品")
		return
	}
	rows, err := h.svc.AdminProductBindings(uint(id))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// AdminBind 超管为商品挂一个跨商家的店铺绑定。
func (h *BiliWorkshopHandler) AdminBind(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("productID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效商品")
		return
	}
	var in service.WorkshopBindingInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	if in.AccountID == 0 {
		response.BadRequest(c, "请选择供货的B站店铺")
		return
	}
	if err := h.svc.Bind(c.Request.Context(), uint(id), in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AdminUnbind 按绑定主键解除。
func (h *BiliWorkshopHandler) AdminUnbind(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("bindingID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效绑定")
		return
	}
	if err := h.svc.AdminUnbind(c.Request.Context(), uint(id)); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// AdminRefundSweep 立即跑一轮B站订单退款巡检（平时由后台每小时自动跑）。
func (h *BiliWorkshopHandler) AdminRefundSweep(c *gin.Context) {
	v, err := h.svc.SweepRefunds(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}

func accountParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("accountID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效账号")
		return 0, false
	}
	return uint(id), true
}

// AdminAccountItems 按店铺账号浏览B站商品，跨店绑定时精确到某一家店。
func (h *BiliWorkshopHandler) AdminAccountItems(c *gin.Context) {
	id, ok := accountParam(c)
	if !ok {
		return
	}
	atoi := func(key, fallback string) int {
		n, _ := strconv.Atoi(c.DefaultQuery(key, fallback))
		return n
	}
	v, err := h.svc.AccountItems(c.Request.Context(), id, service.WorkshopAccountItemQuery{
		Source: c.Query("source"), Tab: atoi("tab", "1"), SubTab: atoi("sub_tab", "1"), Status: atoi("status", "1"),
		Name: strings.TrimSpace(c.Query("q")), Page: atoi("page", "1"), Size: atoi("size", "20"),
	})
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// AdminAccountItemDetail 某店铺某商品的全部规格。
func (h *BiliWorkshopHandler) AdminAccountItemDetail(c *gin.Context) {
	id, ok := accountParam(c)
	if !ok {
		return
	}
	hints := []string{}
	for _, part := range strings.Split(c.Query("sku_ids"), ",") {
		if part = strings.TrimSpace(part); part != "" {
			hints = append(hints, part)
		}
	}
	v, err := h.svc.AccountItemDetail(c.Request.Context(), id, c.Query("source"), c.Param("itemID"), hints)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// AdminCheckAccount 体检店铺账号：工坊、小店两套后台的接口是否可用。
func (h *BiliWorkshopHandler) AdminCheckAccount(c *gin.Context) {
	id, ok := accountParam(c)
	if !ok {
		return
	}
	v, err := h.svc.CheckAccount(c.Request.Context(), id)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// AdminAccountOrderLines 用订单号反查商品与规格ID（小店独有商品靠它定位）。
func (h *BiliWorkshopHandler) AdminAccountOrderLines(c *gin.Context) {
	id, ok := accountParam(c)
	if !ok {
		return
	}
	var in struct {
		OrderID string `json:"order_id"`
	}
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	v, err := h.svc.AccountOrderLines(c.Request.Context(), id, in.OrderID)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// AdminMallSkus 商品的SKU及其规格文案，绑定下拉框用。
func (h *BiliWorkshopHandler) AdminMallSkus(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("productID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效商品")
		return
	}
	v, err := h.svc.MallSkuOptions(uint(id))
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}

// AdminBindItem 一次保存一个B站商品全部规格与商城SKU的对照。
func (h *BiliWorkshopHandler) AdminBindItem(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("productID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效商品")
		return
	}
	var in service.WorkshopItemBindInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	v, err := h.svc.BindItem(c.Request.Context(), uint(id), in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// ===== 商家自助绑定：本店B站店铺 → 本店商品（店主 / 管理员；员工只读） =====
// 权限与「只能用本店账号」的校验都在 service 里（MerchantBind*），这里只做参数解析与错误码。

func bindError(c *gin.Context, err error) {
	if service.IsWorkshopBindDenied(err) {
		response.Forbidden(c, err.Error())
		return
	}
	response.BadRequest(c, err.Error())
}

func productParam(c *gin.Context) (uint, bool) {
	id, err := strconv.ParseUint(c.Param("productID"), 10, 64)
	if err != nil || id == 0 {
		response.BadRequest(c, "无效商品")
		return 0, false
	}
	return uint(id), true
}

// merchantBindAccount 解析 productID + accountID 并校验账号属于商品所在的商家、当前用户可写。
func (h *BiliWorkshopHandler) merchantBindAccount(c *gin.Context) (uint, bool) {
	productID, ok := productParam(c)
	if !ok {
		return 0, false
	}
	accountID, ok := accountParam(c)
	if !ok {
		return 0, false
	}
	if _, err := h.svc.MerchantBindAccount(middleware.CurrentUserID(c), productID, accountID); err != nil {
		bindError(c, err)
		return 0, false
	}
	return accountID, true
}

// MerchantBindContext 本店登记的B站店铺账号与当前用户能否修改绑定。
func (h *BiliWorkshopHandler) MerchantBindContext(c *gin.Context) {
	id, ok := productParam(c)
	if !ok {
		return
	}
	v, err := h.svc.MerchantBindContext(middleware.CurrentUserID(c), id)
	if err != nil {
		bindError(c, err)
		return
	}
	response.OK(c, v)
}

// MerchantProductBindings 商品的全部绑定，editable 标出本店能改的。
func (h *BiliWorkshopHandler) MerchantProductBindings(c *gin.Context) {
	id, ok := productParam(c)
	if !ok {
		return
	}
	rows, err := h.svc.MerchantProductBindings(middleware.CurrentUserID(c), id)
	if err != nil {
		bindError(c, err)
		return
	}
	response.OK(c, rows)
}

func (h *BiliWorkshopHandler) MerchantMallSkus(c *gin.Context) {
	id, ok := productParam(c)
	if !ok {
		return
	}
	v, err := h.svc.MerchantMallSkus(middleware.CurrentUserID(c), id)
	if err != nil {
		bindError(c, err)
		return
	}
	response.OK(c, v)
}

func (h *BiliWorkshopHandler) MerchantBindItem(c *gin.Context) {
	id, ok := productParam(c)
	if !ok {
		return
	}
	var in service.WorkshopItemBindInput
	if c.ShouldBindJSON(&in) != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	v, err := h.svc.MerchantBindItem(c.Request.Context(), middleware.CurrentUserID(c), id, in)
	if err != nil {
		bindError(c, err)
		return
	}
	response.OK(c, v)
}

func (h *BiliWorkshopHandler) MerchantUnbind(c *gin.Context) {
	id, ok := productParam(c)
	if !ok {
		return
	}
	bindingID, err := strconv.ParseUint(c.Param("bindingID"), 10, 64)
	if err != nil || bindingID == 0 {
		response.BadRequest(c, "无效绑定")
		return
	}
	if err := h.svc.MerchantUnbind(c.Request.Context(), middleware.CurrentUserID(c), id, uint(bindingID)); err != nil {
		bindError(c, err)
		return
	}
	response.OK(c, gin.H{"ok": true})
}

// 以下三个先校验账号归属，再复用超管的同名实现（按账号浏览商品、看规格、订单反查）。

func (h *BiliWorkshopHandler) MerchantAccountItems(c *gin.Context) {
	if _, ok := h.merchantBindAccount(c); ok {
		h.AdminAccountItems(c)
	}
}

func (h *BiliWorkshopHandler) MerchantAccountItemDetail(c *gin.Context) {
	if _, ok := h.merchantBindAccount(c); ok {
		h.AdminAccountItemDetail(c)
	}
}

func (h *BiliWorkshopHandler) MerchantAccountOrderLines(c *gin.Context) {
	if _, ok := h.merchantBindAccount(c); ok {
		h.AdminAccountOrderLines(c)
	}
}

// MerchantCheckAccount 体检本店的B站店铺账号（工坊、小店两套后台是否可用）。
func (h *BiliWorkshopHandler) MerchantCheckAccount(c *gin.Context) {
	if _, ok := h.merchantBindAccount(c); ok {
		h.AdminCheckAccount(c)
	}
}
