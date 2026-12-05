DROP INDEX IF EXISTS idx_products_search_trgm;
DROP INDEX IF EXISTS idx_products_search_tsv;
DROP INDEX IF EXISTS idx_step_product_no;
DROP INDEX IF EXISTS idx_review_order_sku;
DROP INDEX IF EXISTS idx_qa_product_time;
ALTER TABLE products DROP COLUMN IF EXISTS search_text;
-- pg_trgm 扩展通常其他业务也会用，down 脚本不主动 DROP EXTENSION。
