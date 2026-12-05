package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/pkg/storage"
	"github.com/pointshop/backend/internal/service"
)

// 存储与 CDN（超管）：设置、测试连接、AWS 配置模板、各场景生效策略。迁移与对账见 storage_migration.go。

type StorageAdminHandler struct {
	settings  *service.StorageSettingsService
	policy    *service.StoragePolicyService
	scenes    *service.FileSceneService
	migration *service.StorageMigrationService
}

func NewStorageAdmin(settings *service.StorageSettingsService, policy *service.StoragePolicyService,
	scenes *service.FileSceneService, migration *service.StorageMigrationService) *StorageAdminHandler {
	return &StorageAdminHandler{settings: settings, policy: policy, scenes: scenes, migration: migration}
}

// GetSettings GET /admin/storage/settings
func (h *StorageAdminHandler) GetSettings(c *gin.Context) {
	v, err := h.settings.View(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, v)
}

// SaveSettings PUT /admin/storage/settings（密钥回传掩码 = 不改；__clear__ = 清空）
func (h *StorageAdminHandler) SaveSettings(c *gin.Context) {
	var in service.StorageSettings
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	uid := middleware.CurrentUserID(c)
	v, err := h.settings.Save(c.Request.Context(), in, uid)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	response.OK(c, v)
}

// TestSettings POST /admin/storage/settings/test：用页面上的设置（未保存也行）跑一遍真实读写。
func (h *StorageAdminHandler) TestSettings(c *gin.Context) {
	var in service.StorageSettings
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "请求格式错误")
		return
	}
	cand, err := h.settings.Candidate(c.Request.Context(), in)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	results := h.settings.TestStorage(c.Request.Context(), cand, uid)
	// checksum_trust：测试后当前生效的 S3 设置的校验信任状态（测的是没保存的设置时，保存之后才对得上）。
	response.OK(c, gin.H{"results": results, "checksum_trust": h.settings.ChecksumTrust(c.Request.Context())})
}

// Templates GET /admin/storage/settings/templates
func (h *StorageAdminHandler) Templates(c *gin.Context) {
	response.OK(c, gin.H{"templates": service.StorageTemplates(h.settings.Current())})
}

// Policies GET /admin/storage/policies：所有场景（含系统场景）的生效策略。
func (h *StorageAdminHandler) Policies(c *gin.Context) {
	rows, err := h.scenes.List()
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	out := make([]service.StoragePolicy, 0, len(rows))
	for _, sc := range rows {
		scope := storage.Scope{Subsystem: storage.SubsystemFiles, Scene: sc.Code}
		if sc.IsSystem {
			scope = storage.Scope{Subsystem: sc.Subsystem}
		}
		out = append(out, h.policy.Effective(c.Request.Context(), scope))
	}
	response.OK(c, gin.H{"policies": out})
}
