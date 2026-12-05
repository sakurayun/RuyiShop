package handler

import (
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
)

type FileSceneHandler struct{ svc *service.FileSceneService }

func NewFileScene(svc *service.FileSceneService) *FileSceneHandler {
	return &FileSceneHandler{svc: svc}
}

// List godoc
// @Summary  文件场景列表
// @Tags     file-scene
// @Security BearerAuth
// @Success  200 {object} response.Body
// @Router   /api/v1/file-scenes [get]
func (h *FileSceneHandler) List(c *gin.Context) {
	rows, err := h.svc.List()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, rows)
}

// Get godoc
// @Summary  文件场景详情
// @Tags     file-scene
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/file-scenes/{id} [get]
func (h *FileSceneHandler) Get(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	row, err := h.svc.Get(id)
	if err != nil {
		if errors.Is(err, service.ErrSceneNotFound) {
			response.NotFound(c, err.Error())
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, row)
}

// Create godoc
// @Summary  创建文件场景
// @Tags     file-scene
// @Security BearerAuth
// @Param    body body service.FileSceneInput true "scene"
// @Success  200 {object} response.Body
// @Router   /api/v1/file-scenes [post]
func (h *FileSceneHandler) Create(c *gin.Context) {
	var in service.FileSceneInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Create(in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// Update godoc
// @Summary  更新文件场景
// @Tags     file-scene
// @Security BearerAuth
// @Param    id path int true "id"
// @Param    body body service.FileSceneInput true "scene"
// @Success  200 {object} response.Body
// @Router   /api/v1/file-scenes/{id} [put]
func (h *FileSceneHandler) Update(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	var in service.FileSceneInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	row, err := h.svc.Update(id, in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, row)
}

// Delete godoc
// @Summary  删除文件场景
// @Tags     file-scene
// @Security BearerAuth
// @Param    id path int true "id"
// @Success  200 {object} response.Body
// @Router   /api/v1/file-scenes/{id} [delete]
func (h *FileSceneHandler) Delete(c *gin.Context) {
	id, ok := parseID(c)
	if !ok {
		return
	}
	if err := h.svc.Delete(id); err != nil {
		switch {
		case errors.Is(err, service.ErrSystemScene):
			response.BadRequest(c, err.Error())
		case errors.Is(err, service.ErrSceneNotFound):
			response.NotFound(c, err.Error())
		default:
			response.ServerError(c, err.Error())
		}
		return
	}
	response.OK(c, gin.H{"ok": true})
}
