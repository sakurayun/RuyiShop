package redis

import (
	"context"
	"fmt"
	"time"

	"github.com/pointshop/backend/internal/config"
	"github.com/pointshop/backend/internal/logger"
	"github.com/pointshop/backend/internal/pkg/jwt"
	"github.com/redis/go-redis/v9"
)

var Client *redis.Client

// Init 连接 Redis 并 ping 一次
func Init(cfg config.Redis) (*redis.Client, error) {
	c := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("redis ping: %w", err)
	}
	Client = c
	logger.L.Info("redis connected", "addr", cfg.Addr, "db", cfg.DB)
	return c, nil
}

// 黑名单 key 前缀
const blacklistPrefix = "pointshop:jwt:blacklist:"

// Blacklist 把网页 JWT 加入黑名单（剩余 TTL）。按 jwt.RevocationKey 记录（带 jti 的按 jti，
// 旧令牌按规范化签名的哈希），换一种字符串写法的同一个令牌同样算已吊销。
func Blacklist(ctx context.Context, token string, ttl time.Duration) error {
	if Client == nil {
		return nil
	}
	if ttl <= 0 {
		return nil
	}
	key := jwt.RevocationKey(token)
	if key == "" {
		return nil
	}
	return Client.Set(ctx, blacklistPrefix+key, "1", ttl).Err()
}

// IsBlacklisted 查询网页 JWT 是否被拉黑。不带 jti 的旧令牌另查原始字符串：升级前的黑名单按它记录，
// 而 jwt.Manager.Parse 只接受规范写法，原始字符串就是那一种写法。
func IsBlacklisted(ctx context.Context, token string) bool {
	if Client == nil {
		return false
	}
	key := jwt.RevocationKey(token)
	if key == "" {
		return false
	}
	keys := []string{blacklistPrefix + key}
	if jwt.IsLegacyRevocationKey(key) {
		keys = append(keys, blacklistPrefix+token)
	}
	n, err := Client.Exists(ctx, keys...).Result()
	return err == nil && n > 0
}

// RateAllow 固定窗口限流：在 window 内对 key 计数，超过 limit 返回 false。
// 计数走 WindowIncr（INCR 与设置窗口在同一脚本内完成，丢了 TTL 的旧计数会被补上）；
// Redis 未初始化或调用出错时退回进程内计数（只部署一个实例，进程内计数同样有效），不再直接放行。
func RateAllow(ctx context.Context, key string, limit int, window time.Duration) bool {
	return WindowIncr(ctx, "pointshop:rl:"+key, window) <= int64(limit)
}

// PutEphemeral 写入一个带 TTL 的临时键（如 OAuth 授权码）。Redis 不可用时返回错误。
func PutEphemeral(ctx context.Context, key, val string, ttl time.Duration) error {
	if Client == nil {
		return fmt.Errorf("redis unavailable")
	}
	return Client.Set(ctx, key, val, ttl).Err()
}

// TakeEphemeral 读取并立即删除一个键（GETDEL 语义），保证授权码等只能被消费一次。
func TakeEphemeral(ctx context.Context, key string) (string, bool) {
	if Client == nil {
		return "", false
	}
	v, err := Client.GetDel(ctx, key).Result()
	if err != nil {
		return "", false
	}
	return v, true
}

// 失败次数计数（验证码校验、密码登录）。ok=false 表示 Redis 不可用，调用方自行兜底。
const attemptPrefix = "pointshop:attempt:"

// attemptReadScript 读取失败次数与剩余窗口；计数存在却没有 TTL（早年 INCR 与 PEXPIRE 分两步时可能丢）
// 时补上窗口，而不是把它当作「没有失败」——否则这个账号的密码锁定会一直失效。
var attemptReadScript = redis.NewScript(`
local n = tonumber(redis.call('GET', KEYS[1]) or '0')
if n <= 0 then return {0, 0} end
local ttl = redis.call('PTTL', KEYS[1])
if ttl < 0 then
  redis.call('PEXPIRE', KEYS[1], ARGV[1])
  ttl = tonumber(ARGV[1])
end
return {n, ttl}
`)

// attemptRepairWindow 修复没有 TTL 的失败计数时补的窗口（与密码 / 验证码失败窗口同量级）。
const attemptRepairWindow = 15 * time.Minute

// AttemptFailures 读取 key 的失败次数与窗口剩余时间。
func AttemptFailures(ctx context.Context, key string) (int, time.Duration, bool) {
	if Client == nil {
		return 0, 0, false
	}
	res, err := attemptReadScript.Run(ctx, Client, []string{attemptPrefix + key}, attemptRepairWindow.Milliseconds()).Int64Slice()
	if err != nil || len(res) != 2 {
		return 0, 0, false
	}
	n, left := int(res[0]), time.Duration(res[1])*time.Millisecond
	if n <= 0 || left <= 0 {
		return 0, 0, true
	}
	return n, left, true
}

// AttemptFail 记一次失败；窗口从第一次失败起算（INCR 与设置窗口在同一脚本内，见 WindowIncr）。
func AttemptFail(ctx context.Context, key string, window time.Duration) (int, bool) {
	if Client == nil {
		return 0, false
	}
	n, err := windowIncrRedis(ctx, attemptPrefix+key, window)
	if err != nil {
		return 0, false
	}
	return int(n), true
}

// AttemptClear 清零。
func AttemptClear(ctx context.Context, key string) {
	if Client == nil {
		return
	}
	_ = Client.Del(ctx, attemptPrefix+key).Err()
}

// SMS 按手机号限额：冷却键控制两次发送的最小间隔，计数键在首次发送起的窗口内计次。
const (
	smsCooldownPrefix = "pointshop:sms:cd:"
	smsCountPrefix    = "pointshop:sms:cnt:"
)

// 返回 {状态, 需等待毫秒}：0 = 已占用名额；1 = 冷却中；2 = 窗口内次数已满。
// 检查与占用在同一脚本内完成，并发请求不会越过限额。
var smsQuotaScript = redis.NewScript(`
local cd = redis.call('PTTL', KEYS[1])
if cd > 0 then return {1, cd} end
local n = tonumber(redis.call('GET', KEYS[2]) or '0')
if n >= tonumber(ARGV[1]) then
  local ttl = redis.call('PTTL', KEYS[2])
  if ttl < 0 then
    redis.call('PEXPIRE', KEYS[2], ARGV[2])
    ttl = tonumber(ARGV[2])
  end
  return {2, ttl}
end
if redis.call('INCR', KEYS[2]) == 1 then redis.call('PEXPIRE', KEYS[2], ARGV[2]) end
redis.call('SET', KEYS[1], '1', 'PX', ARGV[3])
return {0, 0}
`)

// SMSQuota 结果状态。
const (
	SMSQuotaOK = iota
	SMSQuotaCooldown
	SMSQuotaExhausted
)

// SMSQuotaTake 为 phone 占用一次发送名额：interval 内只能发一次，window 内最多 limit 次。
// Redis 不可用时放行（与 RateAllow 一致的 fail-open）。
func SMSQuotaTake(ctx context.Context, phone string, limit int, window, interval time.Duration) (int, time.Duration) {
	if Client == nil {
		return SMSQuotaOK, 0
	}
	res, err := smsQuotaScript.Run(ctx, Client,
		[]string{smsCooldownPrefix + phone, smsCountPrefix + phone},
		limit, window.Milliseconds(), interval.Milliseconds()).Int64Slice()
	if err != nil || len(res) != 2 {
		return SMSQuotaOK, 0
	}
	return int(res[0]), time.Duration(res[1]) * time.Millisecond
}

// SMSQuotaRelease 归还一次名额（短信实际未发出时调用），冷却一并解除。
func SMSQuotaRelease(ctx context.Context, phone string) {
	if Client == nil {
		return
	}
	pipe := Client.TxPipeline()
	pipe.Del(ctx, smsCooldownPrefix+phone)
	pipe.Eval(ctx, `local n = tonumber(redis.call('GET', KEYS[1]) or '0') if n > 0 then redis.call('DECR', KEYS[1]) end return 0`, []string{smsCountPrefix + phone})
	_, _ = pipe.Exec(ctx)
}

// SMSQuotaReset 清空 phone 的发送计数与冷却（登录成功后调用）。
func SMSQuotaReset(ctx context.Context, phone string) {
	if Client == nil || phone == "" {
		return
	}
	_ = Client.Del(ctx, smsCooldownPrefix+phone, smsCountPrefix+phone).Err()
}
