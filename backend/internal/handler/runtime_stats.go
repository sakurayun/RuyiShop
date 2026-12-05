package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/memstat"
	"github.com/pointshop/backend/internal/pkg/response"
)

// RuntimeStats GET /api/v1/admin/system/runtime（超管）：进程内存诊断（Go 堆 + 容器的进程内存 / 文件缓存）。
// ?free=1 先做一次 GC 并把空闲内存还给系统，用来区分「真的占着」和「还没还回去」。
func RuntimeStats(c *gin.Context) {
	if c.Query("free") == "1" {
		response.OK(c, memstat.FreeOSMemory())
		return
	}
	response.OK(c, memstat.Take())
}
