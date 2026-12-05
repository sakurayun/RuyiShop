package handler

import (
	"errors"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

// 存储迁移与对账（超管，/admin/storage/migration*、/admin/storage/orphans）。

func (h *StorageAdminHandler) migrationErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrMigrationBusy), errors.Is(err, service.ErrMigrationState):
		response.Fail(c, 409, 409, err.Error())
	case errors.Is(err, service.ErrMigrationNoS3):
		response.BadRequest(c, err.Error())
	case errors.Is(err, gorm.ErrRecordNotFound):
		response.NotFound(c, "任务不存在")
	default:
		response.ServerError(c, err.Error())
	}
}

// MigrationOverview GET /admin/storage/migration：当前任务、最近的任务。
func (h *StorageAdminHandler) MigrationOverview(c *gin.Context) {
	v, err := h.migration.Overview(c.Request.Context())
	if err != nil {
		h.migrationErr(c, err)
		return
	}
	response.OK(c, v)
}

// MigrationEstimate GET /admin/storage/migration/estimate：还有多少要迁（会逐个列出本地文件）。
func (h *StorageAdminHandler) MigrationEstimate(c *gin.Context) {
	v, err := h.migration.Estimate(c.Request.Context())
	if err != nil {
		h.migrationErr(c, err)
		return
	}
	response.OK(c, v)
}

// StartMigration POST /admin/storage/migration {kind, options}
func (h *StorageAdminHandler) StartMigration(c *gin.Context) {
	var in struct {
		Kind    string                   `json:"kind"`
		Options service.MigrationOptions `json:"options"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	job, err := h.migration.Start(c.Request.Context(), in.Kind, in.Options, middleware.CurrentUserID(c))
	if err != nil {
		h.migrationErr(c, err)
		return
	}
	response.OK(c, job)
}

// MigrationAction POST /admin/storage/migration/:id/{pause,resume,cancel,retry}
func (h *StorageAdminHandler) MigrationAction(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "任务编号无效")
		return
	}
	ctx, uid := c.Request.Context(), middleware.CurrentUserID(c)
	switch c.Param("action") {
	case "pause":
		err = h.migration.Pause(ctx, uint(id), uid)
	case "resume":
		err = h.migration.Resume(ctx, uint(id), uid)
	case "cancel":
		err = h.migration.Cancel(ctx, uint(id), uid)
	case "retry":
		err = h.migration.RetryFailures(ctx, uint(id), uid)
	default:
		response.NotFound(c, "未知操作")
		return
	}
	if err != nil {
		h.migrationErr(c, err)
		return
	}
	v, err := h.migration.Overview(ctx)
	if err != nil {
		h.migrationErr(c, err)
		return
	}
	response.OK(c, v)
}

// MigrationFailures GET /admin/storage/migration/:id/failures?page=&size=
func (h *StorageAdminHandler) MigrationFailures(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		response.BadRequest(c, "任务编号无效")
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("size", "50"))
	rows, total, err := h.migration.Failures(c.Request.Context(), uint(id), page, size)
	if err != nil {
		h.migrationErr(c, err)
		return
	}
	response.OK(c, gin.H{"items": rows, "total": total})
}

// Orphans GET /admin/storage/orphans：没有引用、等待清理的对象（只统计；每天自动清理一次）。
func (h *StorageAdminHandler) Orphans(c *gin.Context) {
	res, err := h.migration.ReconcileOrphans(c.Request.Context(), 7*24*time.Hour, true)
	if err != nil {
		h.migrationErr(c, err)
		return
	}
	response.OK(c, gin.H{"items": res, "grace_days": 7})
}
