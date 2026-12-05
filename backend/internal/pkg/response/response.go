package response

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type Body struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data,omitempty"`
}

func OK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, Body{Code: 0, Msg: "ok", Data: data})
}

func Fail(c *gin.Context, status, code int, msg string) {
	c.AbortWithStatusJSON(status, Body{Code: code, Msg: UserSafeMessage(c, status, msg)})
}

// CodeShipmentPhoneRequired 业务码：物流查询需要收件人手机号后四位。
// HTTP 仍是 400，但前端凭这个 code 弹窗让用户补填手机尾号，而非当成普通错误。
const CodeShipmentPhoneRequired = 4101

func BadRequest(c *gin.Context, msg string)   { Fail(c, http.StatusBadRequest, 400, msg) }
func Unauthorized(c *gin.Context, msg string) { Fail(c, http.StatusUnauthorized, 401, msg) }
func Forbidden(c *gin.Context, msg string)    { Fail(c, http.StatusForbidden, 403, msg) }
func NotFound(c *gin.Context, msg string)     { Fail(c, http.StatusNotFound, 404, msg) }
func ServerError(c *gin.Context, msg string)  { Fail(c, http.StatusInternalServerError, 500, msg) }
func TooManyRequests(c *gin.Context, msg string) {
	Fail(c, http.StatusTooManyRequests, 429, msg)
}

// CodeProfileSetupRequired 业务码：账号资料未完善，必须先走完善资料引导。
// HTTP 是 403，前端凭这个 code 跳引导页，而不是当成普通的权限不足。
const CodeProfileSetupRequired = 4102

// ProfileSetupRequired 资料未完善时拒绝访问。
func ProfileSetupRequired(c *gin.Context, msg string) {
	Fail(c, http.StatusForbidden, CodeProfileSetupRequired, msg)
}

// 账号相关业务码（客户端据 code 分支，msg 可直接展示）。
const (
	// CodePasswordAlreadySet 400：已有密码的账号不能借「完善资料」改密。
	CodePasswordAlreadySet = 40011
	// CodeLoginInvalid 401：账号或密码错误（含账号不存在，不区分）。
	CodeLoginInvalid = 40111
	// CodeLoginTicketInvalid 401：应用内登录的续登凭据无效或已过期，需重新登录。
	CodeLoginTicketInvalid = 40112
	// CodeNativeLoginDisabled 403：该应用不支持应用内登录（只能走浏览器授权）。
	CodeNativeLoginDisabled = 40301
	// CodeReauthRequired 403：敏感操作要求刚登录不久（如应用首次设置密码）。
	CodeReauthRequired = 40311
	// CodeDeviceLimit 409：应用登录设备数已满，data 里带可下线的设备列表。
	CodeDeviceLimit = 40901
	// CodeLoginLocked 429：密码错误次数过多被暂时锁定，data.retry_after 为秒数。
	CodeLoginLocked = 42901
)

// CodeListingBlocked 422：商品还没满足上架条件，data 是完整的上架清单（service.ProductReadiness），
// 前端 / MCP 据此逐项引导补全。
const CodeListingBlocked = 42201

// FailData 带数据的失败响应（如 retry_after、设备列表）。
func FailData(c *gin.Context, status, code int, msg string, data any) {
	c.AbortWithStatusJSON(status, Body{Code: code, Msg: UserSafeMessage(c, status, msg), Data: data})
}

// ShipmentPhoneRequired 物流查询缺少收件人手机尾号时返回。
func ShipmentPhoneRequired(c *gin.Context, msg string) {
	Fail(c, http.StatusBadRequest, CodeShipmentPhoneRequired, msg)
}
