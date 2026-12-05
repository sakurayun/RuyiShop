package router

import (
	"time"

	"github.com/pointshop/backend/internal/middleware"
)

// 资源类接口的限流 / 并发默认值（G 组安全修复）。改这里即可调整。
const (
	// 水印解析（/admin/virtual-gift/decode）：每用户每分钟次数。
	watermarkDecodePerMinute = 30
	// 水印解析 / 校验（decode、/admin/watermark/verify*）同时最多几个在跑（全站）、每人几个，
	// 全站名额满时最多排队多久。单次请求要把整张图解码、再生成多份翻转 / 旋转副本，很吃内存。
	watermarkDecodeConcurrency = 2
	watermarkDecodePerUser     = 1
	watermarkDecodeWait        = 30 * time.Second

	// 商城附件下载：每用户每分钟次数（虚拟礼物附件每次都由服务端现场嵌水印）。
	attachmentDownloadPerMinute = 120

	// 前端全站盲水印登记（匿名可调）：每 IP 每分钟次数、请求体上限。
	pageWatermarkRegisterPerMinute = 30
	pageWatermarkRegisterMaxBody   = 4 << 10

	// 刷新令牌（匿名可调）：请求体上限。令牌本身不超过 jwt.MaxTokenLen（8 KiB），留出 JSON 外壳的余量。
	authRefreshMaxBody = 16 << 10
)

func newWatermarkDecodeGate() *middleware.ConcurrencyGate {
	return middleware.NewConcurrencyGate(watermarkDecodeConcurrency, watermarkDecodePerUser, watermarkDecodeWait)
}
