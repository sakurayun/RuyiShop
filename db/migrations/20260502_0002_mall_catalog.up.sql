-- PR-1：商城目录表的复合唯一索引（AutoMigrate 复合唯一索引依赖 GORM tag，
-- 这里用显式 SQL 兜底，方便外部迁移工具复现。）

-- skus (product_id, combo_hash) 唯一：同商品禁止重复规格组合
CREATE UNIQUE INDEX IF NOT EXISTS idx_sku_product_combo
  ON skus (product_id, combo_hash);

-- sku_prices (sku_id, currency_id) 唯一：同 SKU 同币种只一条价
CREATE UNIQUE INDEX IF NOT EXISTS idx_skuprice_sku_currency
  ON sku_prices (sku_id, currency_id);

-- spec_axes (product_id, code) 唯一
CREATE UNIQUE INDEX IF NOT EXISTS idx_specaxis_product_code
  ON spec_axes (product_id, code);

-- spec_options (axis_id, code) 唯一
CREATE UNIQUE INDEX IF NOT EXISTS idx_specopt_axis_code
  ON spec_options (axis_id, code);

-- merchant_members (merchant_id, user_id) 唯一
CREATE UNIQUE INDEX IF NOT EXISTS idx_member_merchant_user
  ON merchant_members (merchant_id, user_id);

-- sku_options (sku_id, axis_id) 唯一
CREATE UNIQUE INDEX IF NOT EXISTS idx_skuopt_sku_axis
  ON sku_options (sku_id, axis_id);
