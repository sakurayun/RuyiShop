# 上架规则

商品要上架（商家：提交审核；超管：直接上架），必须满足「上架清单」里的全部 blocker。用 `listing_check` 查看，每一项都带：

- `level`：blocker（必须补全）/ warning（建议补充）/ ok（已完成）
- `title` / `detail`：缺什么、为什么
- `tools`：能修好这一项的工具
- `forcible`：超管能否「仍然上架」跳过这一项

## 必须满足（blocker）
| key | 含义 | 怎么修 |
|---|---|---|
| skus | 至少 1 个可以购买的 SKU（在售 + 有启用的价格 + 有库存 + 规格完整） | 没有 SKU：`sku_generate`（没规格时建默认 SKU）；有 SKU 但买不了：`sku_update_batch` 补价格 / 库存 / 改为 active |
| cover | 有封面 | `product_media_set` 设 cover_url，或 `product_update` |
| delivery_app | 应用程序：已发布带安装包的版本 | 只能在网页后台「交付」里发布版本 |
| delivery_deck | Deck 插件：已上传插件版本 | 网页后台上传 |

交付物（delivery_*）任何人都不能跳过；skus / cover 只有超管可以 `listing_submit` 带 `force: true` 跳过（会记录在审核记录里），除非用户明确要求，不要用 force。

## 建议（warning）
- detail：没有商品介绍 / 详情图文 → `product_update` 写 detail_html
- category：没选分类 → `category_list` 选一个，再 `product_update`
- skus_partial：有在售但买不了的 SKU（买家能看到，下单会失败）→ 补全或改为 hidden
- skus_no_axes：没有规格却有多个 SKU（买家只能看到第一个）→ 加规格或删多余的 SKU

## 审核
- 商家提交后状态是 pending_review，审核期间可以 `listing_withdraw` 撤回；被驳回时 `product_get` 的 listing_review.review_note 是驳回原因，按原因修改后重新提交。
- 已在售的商品改价、改库存、改介绍不需要重新审核。
