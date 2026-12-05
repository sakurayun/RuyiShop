-- PR-3：增项组 / 增项选项 / 订单 索引
--
-- AutoMigrate 已经会处理基础唯一索引；这里给独立迁移工具做兜底。

CREATE UNIQUE INDEX IF NOT EXISTS idx_addon_product_code
  ON product_addons (product_id, code);

CREATE UNIQUE INDEX IF NOT EXISTS idx_addonopt_addon_code
  ON product_addon_options (addon_id, code);

CREATE UNIQUE INDEX IF NOT EXISTS idx_orders_code
  ON orders (code);

-- 常用查询索引
CREATE INDEX IF NOT EXISTS idx_orders_buyer_status
  ON orders (buyer_user_id, status);
CREATE INDEX IF NOT EXISTS idx_orders_merchant_status
  ON orders (merchant_id, status);
CREATE INDEX IF NOT EXISTS idx_order_items_order
  ON order_items (order_id);
CREATE INDEX IF NOT EXISTS idx_order_item_addons_item
  ON order_item_addons (order_item_id);
