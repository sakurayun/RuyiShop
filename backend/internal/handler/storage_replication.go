package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type StorageReplicationHandler struct {
	svc *service.StorageReplicationService
}

func NewStorageReplication(s *service.StorageReplicationService) *StorageReplicationHandler {
	return &StorageReplicationHandler{svc: s}
}
func (h *StorageReplicationHandler) Get(c *gin.Context) {
	cfg, e := h.svc.View(c.Request.Context())
	if e != nil {
		response.ServerError(c, "无法读取 COS 配置")
		return
	}
	status, e := h.svc.Status(c.Request.Context())
	if e != nil {
		response.ServerError(c, "无法读取复制进度")
		return
	}
	response.OK(c, gin.H{"settings": cfg, "status": status})
}
func (h *StorageReplicationHandler) Save(c *gin.Context) {
	var cfg service.COSReplicationSettings
	if c.ShouldBindJSON(&cfg) != nil {
		response.BadRequest(c, "配置格式不正确")
		return
	}
	out, e := h.svc.Save(c.Request.Context(), cfg, middleware.CurrentUserID(c))
	if e != nil {
		response.BadRequest(c, e.Error())
		return
	}
	response.OK(c, out)
}
func (h *StorageReplicationHandler) Retry(c *gin.Context) {
	if e := h.svc.Retry(c.Request.Context()); e != nil {
		response.ServerError(c, "无法重试复制任务")
		return
	}
	response.OK(c, gin.H{"ok": true})
}
