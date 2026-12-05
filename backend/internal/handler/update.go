package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// UpdateHandler 暴露自更新相关 endpoint。
//
// 路由前缀：/api/v1/admin/system/update
//
// 权限：read 接口走 setting:read；write/apply 走 setting:write。
type UpdateHandler struct {
	svc *service.UpdateService
}

func NewUpdate(svc *service.UpdateService) *UpdateHandler {
	return &UpdateHandler{svc: svc}
}

// AttachRestart 把 main 提供的"优雅重启"钩子转交给 service，
// 让 daemon 自动应用路径与手动 apply 走同一个出口。
func (h *UpdateHandler) AttachRestart(fn func()) {
	h.svc.SetRestartHook(fn)
}

// Status 返回当前/最新版本 + 设置 + 上次检查时间。
func (h *UpdateHandler) Status(c *gin.Context) {
	st, err := h.svc.Status(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, st)
}

// Check 强制刷新 GitHub 最新版本缓存（绕过 5min TTL），随后等同 Status。
func (h *UpdateHandler) Check(c *gin.Context) {
	if _, err := h.svc.CheckLatest(c.Request.Context(), true); err != nil {
		// 错误也要把当前 Status 返回，让前端展示「检查失败」徽标
		st, _ := h.svc.Status(c.Request.Context())
		response.OK(c, gin.H{"status": st, "check_error": err.Error()})
		return
	}
	st, err := h.svc.Status(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, gin.H{"status": st})
}

// Apply 触发下载-替换-重启流水线；返回 task_id 让前端订阅 SSE。
func (h *UpdateHandler) Apply(c *gin.Context) {
	uid := middleware.CurrentUserID(c)
	taskID, err := h.svc.Apply(c.Request.Context(), uid)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, gin.H{"task_id": taskID})
}

// GetSettings 返回当前更新策略（auto-check 开关、间隔、是否允许 pre-release）。
func (h *UpdateHandler) GetSettings(c *gin.Context) {
	us, err := h.svc.LoadSettings(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	// GitHub token 永不回显：前端输入框留空 = 保留旧值（见 UpdateService.SaveSettings）。
	us.GithubToken = ""
	response.OK(c, us)
}

// PutSettings 保存更新策略。
func (h *UpdateHandler) PutSettings(c *gin.Context) {
	var in service.UpdateSettings
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	saved, err := h.svc.SaveSettings(c.Request.Context(), in, uid)
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, saved)
}

// TestMirror 对前端选定的「国内下载加速」镜像源做一次连通性 / 延迟探测。
// 失败也返回 200（仿 Check 的 check_error 风格），把错误塞进 body，
// 让前端把单个镜像标成「不可用」而不是整页报错。
func (h *UpdateHandler) TestMirror(c *gin.Context) {
	var in struct {
		Mirror string `json:"mirror"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	ms, url, err := h.svc.TestMirror(c.Request.Context(), in.Mirror)
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	response.OK(c, gin.H{
		"ok":         err == nil,
		"latency_ms": ms,
		"url":        url,
		"error":      errMsg,
	})
}
