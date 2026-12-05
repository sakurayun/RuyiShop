package handler

import (
	"errors"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// DashboardHandler 后台概览（见 service/dashboard.go）。
type DashboardHandler struct{ svc *service.DashboardService }

func NewDashboard(s *service.DashboardService) *DashboardHandler { return &DashboardHandler{s} }

// Get GET /admin/dashboard?scope=global|merchant&days=7|30|90|0
// scope=merchant 时店铺取 merchant_id 参数或 X-Merchant-Id（前端每个请求都带这个头，所以全局视图必须显式 scope=global）。
func (h *DashboardHandler) Get(c *gin.Context) {
	var merchantID uint
	if c.Query("scope") == "merchant" {
		raw := c.Query("merchant_id")
		if raw == "" {
			raw = c.GetHeader("X-Merchant-Id")
		}
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 {
			response.BadRequest(c, "请先选择店铺")
			return
		}
		merchantID = uint(id)
	}
	days, err := strconv.Atoi(c.DefaultQuery("days", "30"))
	if err != nil {
		days = 30
	}
	v, err := h.svc.Dashboard(middleware.CurrentUserID(c), merchantID, days)
	if errors.Is(err, service.ErrDashboardForbidden) {
		response.Forbidden(c, err.Error())
		return
	}
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}
