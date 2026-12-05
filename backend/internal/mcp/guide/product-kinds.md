# 商品种类

种类由分类决定（`category_list` 里每个分类的 kind），决定交付方式：

| kind | 是什么 | 买家付款后 | 上架前必须 |
|---|---|---|---|
| application | 应用程序 | 下载安装包、获得授权 | 网页后台发布带安装包的版本 |
| deck_plugin | Deck 插件 | 获得插件 | 网页后台上传插件 |
| virtual | 其他虚拟商品（product_type=virtual） | 付款即交付；可在网页后台加附件 / 交付步骤 | 无额外要求 |
| physical | 实体商品（product_type=physical） | 店铺在订单里发货（`order_dispatch`） | 无额外要求 |

- application / deck_plugin 一律是虚拟商品（product_type=virtual）。
- 带锁（super_only）的分类只有平台超管能选；普通成员选会被拒绝。
