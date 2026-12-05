package database

import (
	"errors"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// defaultFileScenes 开箱即用的场景。已存在则不覆盖（管理员可能改过）。
var defaultFileScenes = []model.FileScene{
	{
		Code:         "avatar",
		Name:         "用户头像",
		AllowedMimes: "image/png,image/jpeg,image/webp,image/gif",
		AllowedExts:  ".png,.jpg,.jpeg,.webp,.gif",
		MaxBytes:     2 * 1024 * 1024,
		Visibility:   model.SceneVisibilityPublic,
		Description:  "用户头像；公开可读，登录用户可上传。",
	},
	{
		Code:         "appearance",
		Name:         "外观背景图",
		AllowedMimes: "image/png,image/jpeg,image/webp",
		AllowedExts:  ".png,.jpg,.jpeg,.webp",
		MaxBytes:     5 * 1024 * 1024,
		Visibility:   model.SceneVisibilityPublic,
		UploadPerm:   "setting:write",
		Description:  "首页 Hero 背景图；公开可读（匿名访客也能看），需 setting:write 上传。",
	},
	{
		Code:         "image",
		Name:         "通用图片",
		AllowedMimes: "image/*",
		AllowedExts:  ".png,.jpg,.jpeg,.webp,.gif,.svg",
		MaxBytes:     5 * 1024 * 1024,
		Visibility:   model.SceneVisibilityAuthenticated,
		UploadPerm:   "file:upload",
		Description:  "通用图片；登录可读，需 file:upload 权限上传。",
	},
	{
		Code:         "attachment",
		Name:         "通用附件",
		AllowedMimes: "application/pdf,application/zip,application/msword,application/vnd.openxmlformats-officedocument.wordprocessingml.document,application/vnd.ms-excel,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet,text/plain",
		AllowedExts:  ".pdf,.zip,.doc,.docx,.xls,.xlsx,.txt",
		MaxBytes:     20 * 1024 * 1024,
		Visibility:   model.SceneVisibilityAuthenticated,
		UploadPerm:   "file:upload",
		Description:  "文档附件；登录可读，需 file:upload 权限上传。",
	},
	{
		Code:                    "mall",
		Name:                    "商城图片",
		AllowedMimes:            "image/png,image/jpeg,image/webp,image/gif,image/svg+xml",
		AllowedExts:             ".png,.jpg,.jpeg,.webp,.gif,.svg",
		MaxBytes:                8 * 1024 * 1024,
		Visibility:              model.SceneVisibilityAuthenticated,
		UploadPerm:              "mall:product:write",
		Description:             "商城商品 / 商家 logo / 媒体；登录可读，需 mall:product:write 上传。",
		WatermarkVisibleEnabled: true,
	},
	{
		Code:         "mall-attachment",
		Name:         "商城附件",
		AllowedMimes: "application/pdf,application/zip,application/x-zip-compressed,image/png,image/jpeg,application/octet-stream",
		AllowedExts:  ".pdf,.zip,.png,.jpg,.jpeg,.psd,.ai,.sketch,.fig",
		MaxBytes:     50 * 1024 * 1024,
		// 付费素材：买家走 /mall/orders 或 /mall/attachments/:id/download（内部 Open + 购买校验），
		// 绝不经 raw /files/:id 直链。故 raw 端点收紧为 role + mall:product:read（后台预览/owner）。
		Visibility:  model.SceneVisibilityRole,
		ReadPerm:    "mall:product:read",
		UploadPerm:  "mall:product:write",
		Description: "商品下载附件；后台/owner 可读，买家经 /mall/attachments/:id/download 购买校验下载，mall:product:write 上传。",
	},
	{
		Code:         "mall-deck-plugin",
		Name:         "Deck 插件包",
		AllowedMimes: "application/zip,application/x-zip-compressed,application/octet-stream",
		AllowedExts:  ".vtdplugin,.zip",
		MaxBytes:     20 * 1024 * 1024,
		// 付费插件包：买家只走 /mall/me/deck-plugins 与 /mall/orders/:code/deck-plugin，
		// 绝不经 raw /files/:id 或通用附件下载。
		Visibility:  model.SceneVisibilityRole,
		ReadPerm:    "mall:product:read",
		UploadPerm:  "mall:product:write",
		Description: "VtubeDeck 插件包；后台/owner 可读，买家经桌面客户端购买校验下载，mall:product:write 上传。",
	},
	{
		Code: "mall-application",
		Name: "应用程序安装包",
		AllowedMimes: "application/zip,application/x-zip-compressed,application/octet-stream," +
			"application/x-msdownload,application/vnd.microsoft.portable-executable," +
			"application/gzip,application/x-gzip,application/x-tar,application/x-7z-compressed," +
			"application/x-apple-diskimage,application/x-msdos-program,text/plain",
		AllowedExts: ".zip,.exe,.msi,.msix,.7z,.dmg,.gz,.tar.gz,.sig,.appimage",
		MaxBytes:    2 * 1024 * 1024 * 1024,
		// 付费安装包 / Tauri 更新包：买家走订单下载与签名制品 URL，绝不经 raw /files/:id。
		Visibility:  model.SceneVisibilityRole,
		ReadPerm:    "mall:product:read",
		UploadPerm:  "mall:product:write",
		Description: "应用程序安装包与 Tauri 更新制品；后台/owner 可读，买家经订单或签名更新 URL 下载，mall:product:write 上传。",
	},
	{
		// 虚拟礼物素材：不限格式 / 不限扩展名（空字符串即"白名单全开"）；
		// 上限 2 GiB，避免 OOM 与磁盘冲击。下载链路统一走异步打包 + 水印 + 一次性
		// 密钥加密 ZIP，原文件永不直链外发。
		Code:         "mall-virtual-gift",
		Name:         "虚拟礼物素材",
		AllowedMimes: "",
		AllowedExts:  "",
		MaxBytes:     2 * 1024 * 1024 * 1024,
		// 原文件永不直链外发：仅经 giftbox 加密通道（内部读 storage，不经 CheckRead）投递。
		// raw /files/:id 收紧为 role + mall:order:read（后台/owner），杜绝任意登录用户直链下载。
		Visibility:             model.SceneVisibilityRole,
		ReadPerm:               "mall:order:read",
		UploadPerm:             "mall:product:write",
		Description:            "虚拟礼物素材；任意格式，仅通过 /mall/orders/:code/gift 加密通道下载（raw 端点仅后台/owner 可读）。",
		WatermarkBlindEnabled:  true,
		WatermarkBinaryEnabled: true,
	},
	{
		// 问卷富文本内嵌图片：管理员编辑商品问卷（备注/说明/选项）时插入的图片。
		// 上传方为有 mall:product:write 的管理员；查看方为已登录买家（填写问卷）。
		// 水印四开关默认全关，可在「文件场景」后台对本场景独立开启（明/暗/固定/文件水印）。
		Code:         "questionnaire-image",
		Name:         "问卷富文本图片",
		AllowedMimes: "image/png,image/jpeg,image/webp,image/gif",
		AllowedExts:  ".png,.jpg,.jpeg,.webp,.gif",
		MaxBytes:     5 * 1024 * 1024,
		Visibility:   model.SceneVisibilityAuthenticated,
		UploadPerm:   "mall:product:write",
		Description:  "商品问卷富文本内嵌图片；登录可读，需 mall:product:write 上传。水印可在本场景独立开关。",
	},
	{
		// 问卷富文本附件：管理员在问卷备注/说明里插入的下载附件。
		// 「是否可下载」由每个附件在富文本编辑器内单独控制（前端 data-download），
		// 后端统一 authenticated 可读（买家可预览/下载）。
		Code:         "questionnaire-attachment",
		Name:         "问卷富文本附件",
		AllowedMimes: "application/pdf,application/zip,application/x-zip-compressed,application/msword,application/vnd.openxmlformats-officedocument.wordprocessingml.document,application/vnd.ms-excel,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet,text/plain,image/png,image/jpeg,image/webp,image/gif",
		AllowedExts:  ".pdf,.zip,.doc,.docx,.xls,.xlsx,.txt,.png,.jpg,.jpeg,.webp,.gif",
		MaxBytes:     20 * 1024 * 1024,
		Visibility:   model.SceneVisibilityAuthenticated,
		UploadPerm:   "mall:product:write",
		Description:  "商品问卷富文本附件；登录可读，需 mall:product:write 上传。是否可下载由每个附件在编辑器内单独控制。",
	},
}

// systemFileScenes 内部子系统的存储设置（sys-<子系统>）：不能删除、不能经通用上传接口写入，只能改名称、说明与存储设置。
// 存储设置默认全部继承「存储与 CDN」页的全局默认值。
var systemFileScenes = []model.FileScene{
	{Code: "sys-app-blob", Name: "应用补丁文件", Subsystem: "app-blob", Description: "应用的补丁更新文件（按 SHA-256 命名，最大 8 GiB）。"},
	{Code: "sys-app-manifest", Name: "应用补丁清单", Subsystem: "app-manifest", Description: "补丁更新的清单（gzip JSON）。"},
	{Code: "sys-gift-archive", Name: "虚拟礼物打包", Subsystem: "gift-archive", Description: "虚拟礼物下载时临时生成的加密压缩包（30 分钟后删除）。"},
	{Code: "sys-tmp", Name: "临时文件", Subsystem: "tmp", Description: "分片上传过程中的临时对象。"},
}

// removedFileSceneCodes 仅服务已拆除模块的文件场景（只删场景配置行，不动文件与对象）。
var removedFileSceneCodes = []string{"qabox", "qabox-question", "showcase", "fanwork",
	// Owl 客户端（已拆除）
	"mall-miniapp", "owl-camera-video",
	"sys-owl-asset", "sys-owl-snapshot", "sys-owl-image", "sys-owl-log"}

func upsertFileScenes(db *gorm.DB) error {
	for i := range defaultFileScenes {
		row := defaultFileScenes[i]
		var existing model.FileScene
		err := db.Where("code = ?", row.Code).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&row).Error; err != nil {
				return err
			}
		case err != nil:
			return err
		}
	}
	return nil
}

// upsertSystemFileScenes 补齐系统场景；已存在的只校正系统标记与子系统（名称、说明、存储设置保留管理员的修改）。
func upsertSystemFileScenes(db *gorm.DB) error {
	for i := range systemFileScenes {
		row := systemFileScenes[i]
		row.IsSystem = true
		row.MaxBytes = 8 << 30
		row.Visibility = model.SceneVisibilityRole
		var existing model.FileScene
		err := db.Where("code = ?", row.Code).First(&existing).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			if err := db.Create(&row).Error; err != nil {
				return err
			}
		case err != nil:
			return err
		case !existing.IsSystem || existing.Subsystem != row.Subsystem:
			if err := db.Model(&existing).Updates(map[string]any{"is_system": true, "subsystem": row.Subsystem}).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

func pruneRemovedFileScenes(db *gorm.DB) error {
	return db.Where("code IN ?", removedFileSceneCodes).Delete(&model.FileScene{}).Error
}

// ensureMallSceneAllowsPluginIcon 既有库的 mall 场景不含 svg；插件 icon 回填封面需要它。
func ensureMallSceneAllowsPluginIcon(db *gorm.DB) error {
	var row model.FileScene
	if err := db.Where("code = ?", "mall").First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	mimes := row.AllowedMimes
	exts := row.AllowedExts
	changed := false
	if !strings.Contains(strings.ToLower(mimes), "image/svg+xml") {
		if strings.TrimSpace(mimes) == "" {
			mimes = "image/svg+xml"
		} else {
			mimes += ",image/svg+xml"
		}
		changed = true
	}
	if !strings.Contains(strings.ToLower(exts), ".svg") {
		if strings.TrimSpace(exts) == "" {
			exts = ".svg"
		} else {
			exts += ",.svg"
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return db.Model(&row).Updates(map[string]any{
		"allowed_mimes": mimes,
		"allowed_exts":  exts,
	}).Error
}
