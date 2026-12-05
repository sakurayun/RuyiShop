-- PointBatch / PointBatchConsumption: 积分按批次滚动过期。
-- AutoMigrate 会建表与单列普通索引；本文件仅补合复合索引（GORM tag 不易表达）。

-- 近过期消费扫描：积分 spend 时按用户+币种+active+expires_at ASC 行锁
CREATE INDEX IF NOT EXISTS idx_point_batch_consume
    ON point_batches (user_id, currency_id, status, expires_at ASC NULLS LAST, id ASC);

-- sweep：每日扫 active 中已过期
CREATE INDEX IF NOT EXISTS idx_point_batch_expire_sweep
    ON point_batches (status, expires_at) WHERE status = 'active';

-- 退款反查：按 (ref_type, ref_id) 找出某订单命中过哪些 batch
CREATE INDEX IF NOT EXISTS idx_point_consumption_ref
    ON point_batch_consumptions (ref_type, ref_id);

-- Currency.default_validity_days 由 AutoMigrate 加列；此处幂等保险一次
ALTER TABLE currencies ADD COLUMN IF NOT EXISTS default_validity_days int;
