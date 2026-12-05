-- PR-2：内容区索引 + 全文检索（替代 §3.1 的 trigger 方案，对齐 §11.5）
--
-- 启动期 AutoMigrate 已经会幂等执行同语义；这份文件给独立迁移工具用，便于审计。

-- pg_trgm contrib（绝大多数托管 PG 自带）
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- products.search_text 是生成列，省 trigger
ALTER TABLE products ADD COLUMN IF NOT EXISTS search_text text
  GENERATED ALWAYS AS (
    coalesce(name,'') || ' ' || coalesce(subtitle,'') || ' ' || coalesce(brief,'')
  ) STORED;

-- 双 GIN 索引：trgm 抓短查询/中文，tsvector 兜英文/数字
CREATE INDEX IF NOT EXISTS idx_products_search_trgm
  ON products USING gin (search_text gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_products_search_tsv
  ON products USING gin (to_tsvector('simple', search_text));

-- 内容区复合唯一索引
CREATE UNIQUE INDEX IF NOT EXISTS idx_step_product_no
  ON product_delivery_steps (product_id, step_no);

-- 评价"一单一评（同 SKU）"软唯一：仅在 order_id/sku_id 都非空时生效
CREATE UNIQUE INDEX IF NOT EXISTS idx_review_order_sku
  ON product_reviews (order_id, sku_id)
  WHERE order_id IS NOT NULL AND sku_id IS NOT NULL AND deleted_at IS NULL;

-- QA 列表常用排序（answer_at desc nulls last, question_at desc）
CREATE INDEX IF NOT EXISTS idx_qa_product_time
  ON product_qas (product_id, answer_at DESC NULLS LAST, question_at DESC);
