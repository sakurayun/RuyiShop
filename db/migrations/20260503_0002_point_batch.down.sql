DROP INDEX IF EXISTS idx_point_batch_consume;
DROP INDEX IF EXISTS idx_point_batch_expire_sweep;
DROP INDEX IF EXISTS idx_point_consumption_ref;
DROP TABLE IF EXISTS point_batch_consumptions;
DROP TABLE IF EXISTS point_batches;
ALTER TABLE currencies DROP COLUMN IF EXISTS default_validity_days;
