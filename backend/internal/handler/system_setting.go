package handler

import (
	"encoding/json"
	"errors"

	"github.com/gin-gonic/gin"
	"github.com/pointshop/backend/internal/middleware"
	"github.com/pointshop/backend/internal/model"
	"github.com/pointshop/backend/internal/pkg/response"
	"github.com/pointshop/backend/internal/service"
	"github.com/pointshop/backend/internal/telemetry"
)

type SystemSettingHandler struct {
	settings *service.SettingService
	tel      *telemetry.Manager // 可选：保存遥测配置后热重载
}

func NewSystemSetting(settings *service.SettingService) *SystemSettingHandler {
	return &SystemSettingHandler{settings: settings}
}

func (h *SystemSettingHandler) AttachTelemetry(m *telemetry.Manager) {
	h.tel = m
}

// GetTelemetry 读取遥测配置（token 打码回显）+ 运行时状态。
func (h *SystemSettingHandler) GetTelemetry(c *gin.Context) {
	cfg, err := h.settings.GetTelemetryConfig(c.Request.Context())
	if errors.Is(err, service.ErrSettingNotFound) {
		d := telemetry.Defaults()
		cfg = &d
	} else if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	out := gin.H{"config": telemetry.MaskTokens(*cfg)}
	if h.tel != nil {
		out["status"] = h.tel.Status()
	}
	response.OK(c, out)
}

// PutTelemetry 保存并热重载。token 字段为打码占位符时保留库里原值。
func (h *SystemSettingHandler) PutTelemetry(c *gin.Context) {
	var in telemetry.Config
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	in.ApplyDefaults()
	if stored, err := h.settings.GetTelemetryConfig(c.Request.Context()); err == nil && stored != nil {
		telemetry.MergeTokens(&in, stored)
	}
	uid := middleware.CurrentUserID(c)
	if err := h.settings.SetTelemetryConfig(c.Request.Context(), &in, uid); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	out := gin.H{"config": telemetry.MaskTokens(in)}
	if h.tel != nil {
		if err := h.tel.Reload(c.Request.Context(), in); err != nil {
			// 已落库但热重载失败：回 200 带 apply_error，前端提示
			out["apply_error"] = err.Error()
		}
		out["status"] = h.tel.Status()
	}
	response.OK(c, out)
}

// TestTelemetry 用提交的配置对各已开启信号做一次导出探测（不落库）。
func (h *SystemSettingHandler) TestTelemetry(c *gin.Context) {
	var in telemetry.Config
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	in.ApplyDefaults()
	if stored, err := h.settings.GetTelemetryConfig(c.Request.Context()); err == nil && stored != nil {
		telemetry.MergeTokens(&in, stored)
	}
	if h.tel == nil {
		response.ServerError(c, "telemetry manager 未就绪")
		return
	}
	response.OK(c, gin.H{"results": h.tel.Test(c.Request.Context(), in)})
}

// genericSettingKeys 通用 GET/PUT /admin/system/settings/:key 只放行这里列出的普通设置：不含任何凭据，
// 且专用接口同样只要 setting:read / setting:write。其余键一律 404，只能走各自的专用接口（那里有超管校验、
// 打码与格式校验）——包括 telemetry.config（token 打码）、
// auth.sms、storage.config、logistics.showapi / address.parser（凭据打码）、update.policy（GitHub token）、
// 各 HMAC 密钥与迁移标记（已移除模块的历史键如 owl.share / owl.codes / qqbot.config 同样不开放，库里可能还留着凭据）。
// 新增设置默认不开放；确认不含凭据、也没有更高权限的专用接口后再加进来。
var genericSettingKeys = map[string]bool{
	model.SettingKeyAppearance: true, // 专用：/admin/system/settings/appearance
	model.SettingKeyWatermark:  true, // 专用：/admin/system/settings/watermark（只有开关与参数，密钥另存）
}

func isGenericSettingKey(key string) bool { return genericSettingKeys[key] }

// Get 取整行（仅白名单里的普通设置；setting:read 拥有者可见）。
func (h *SystemSettingHandler) Get(c *gin.Context) {
	key := c.Param("key")
	if !isGenericSettingKey(key) {
		response.NotFound(c, "not found")
		return
	}
	row, err := h.settings.Get(c.Request.Context(), key)
	if err != nil {
		if errors.Is(err, service.ErrSettingNotFound) {
			response.NotFound(c, "not found")
			return
		}
		response.ServerError(c, err.Error())
		return
	}
	// 反序列化 value 给前端使用
	var raw any
	_ = json.Unmarshal([]byte(row.Value), &raw)
	response.OK(c, gin.H{
		"key":         row.Key,
		"value":       raw,
		"description": row.Description,
		"updated_by":  row.UpdatedBy,
		"updated_at":  row.UpdatedAt,
	})
}

// Put 写入。Body: {"value": <any json>, "description": "..."}
type setValueInput struct {
	Value       any    `json:"value"`
	Description string `json:"description"`
}

func (h *SystemSettingHandler) Put(c *gin.Context) {
	key := c.Param("key")
	if !isGenericSettingKey(key) {
		response.NotFound(c, "not found")
		return
	}
	var in setValueInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	uid := middleware.CurrentUserID(c)
	if err := h.settings.Set(c.Request.Context(), key, in.Value, uid, in.Description); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	row, _ := h.settings.Get(c.Request.Context(), key)
	var raw any
	if row != nil {
		_ = json.Unmarshal([]byte(row.Value), &raw)
	}
	response.OK(c, gin.H{"key": key, "value": raw})
}

// GetLogistics 强类型读取 logistics.showapi（已 ApplyDefaults；AppCode / AppKey / AppSecret 打码）。
func (h *SystemSettingHandler) GetLogistics(c *gin.Context) {
	cfg, err := h.settings.GetLogisticsConfig(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, cfg.Masked())
}

// GetAddressParser 强类型读取 address.parser（凭据打码）。
func (h *SystemSettingHandler) GetAddressParser(c *gin.Context) {
	cfg, err := h.settings.GetAddressParserConfig(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, cfg.Masked())
}

// credentialSaveError 第三方凭据类设置保存失败：改了接口地址却没重填 AppCode 是参数问题（400），其余按服务端错误。
func credentialSaveError(c *gin.Context, err error) {
	if errors.Is(err, service.ErrCredentialReentryRequired) {
		response.BadRequest(c, err.Error())
		return
	}
	response.ServerError(c, err.Error())
}

// PutAddressParser 强类型写入 address.parser。凭据留空或原样回传打码值 = 保留已保存的值；"__clear__" 清空。
// 改接口地址时 AppCode 必须重填。
func (h *SystemSettingHandler) PutAddressParser(c *gin.Context) {
	var in service.AddressParserConfig
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	saved, err := h.settings.SaveAddressParserConfig(c.Request.Context(), in, middleware.CurrentUserID(c))
	if err != nil {
		credentialSaveError(c, err)
		return
	}
	response.OK(c, saved.Masked())
}

// GetAppearance 强类型读取 appearance.theme。
func (h *SystemSettingHandler) GetAppearance(c *gin.Context) {
	cfg, err := h.settings.GetAppearance(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, cfg)
}

// PutAppearance 强类型写入 appearance.theme。
func (h *SystemSettingHandler) PutAppearance(c *gin.Context) {
	var in model.AppearanceSettings
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	in.ApplyDefaults()
	uid := middleware.CurrentUserID(c)
	if err := h.settings.Set(c.Request.Context(), model.SettingKeyAppearance, in, uid,
		"首页主题配色 + Hero 背景"); err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, in)
}

// GetPublicAppearance 公开端点，前台首页加载主题用。
func (h *SystemSettingHandler) GetPublicAppearance(c *gin.Context) {
	cfg, err := h.settings.GetAppearance(c.Request.Context())
	if err != nil {
		response.ServerError(c, err.Error())
		return
	}
	response.OK(c, cfg)
}

// PutLogistics 强类型写入 logistics.showapi。凭据留空或原样回传打码值 = 保留已保存的值；"__clear__" 清空。
// 改接口地址时 AppCode 必须重填。
func (h *SystemSettingHandler) PutLogistics(c *gin.Context) {
	var in service.LogisticsConfig
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	saved, err := h.settings.SaveLogisticsConfig(c.Request.Context(), in, middleware.CurrentUserID(c))
	if err != nil {
		credentialSaveError(c, err)
		return
	}
	response.OK(c, saved.Masked())
}
