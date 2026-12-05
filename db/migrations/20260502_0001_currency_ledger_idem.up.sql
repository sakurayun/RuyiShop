-- PR-0：余额流水幂等唯一索引
--
-- (ref_type, ref_id, kind) 三元组唯一，保证 service.CurrencyService.Apply()
-- 在重复请求 / 重放消息时只产生一条流水。
--
-- 注意：AutoMigrate 已在启动时尝试 CREATE UNIQUE INDEX IF NOT EXISTS 同名索引；
-- 这份 SQL 是给独立迁移工具（如 goose / sqlc）用的等价物，便于审计与跨环境复现。

CREATE UNIQUE INDEX IF NOT EXISTS idx_ledger_idempotent
  ON currency_ledgers (ref_type, ref_id, kind);

-- 与设计 §13.1 一致：currencies.code 已在模型层标注 uniqueIndex；
-- 这里再 belt-and-suspenders 一次，给从外部脚本灌种子的兜底。
CREATE UNIQUE INDEX IF NOT EXISTS idx_currencies_code
  ON currencies (code);
