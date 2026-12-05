# 订单

## 查询
- `order_list`：按状态 / 商品类型 / 物流状态 / 来源 / 领取情况筛选，`q` 可搜订单号、买家用户名或昵称、商品名。返回里有各状态数量（status_counts）和运营概况（ops_summary）。
- `order_get`：订单详情（商品、金额、买家、收货信息、物流、B站兑换记录）。手机号已打码。

## 订单状态
pending_ops 待运营处理 → quoted 已报价 → pending_pay 待付款 → pending_form 待填表 → in_progress 处理中 → pending_accept 待确认收货 → completed 已完成；closed 已关闭。

- `order_set_status` 会直接改状态：关闭未付款订单会释放库存，关闭会吊销应用授权；**没有退款**（退款请让用户在网页后台处理）。必须先征得用户同意并带 confirm。

## 发货（实体商品）
- `order_dispatch`：填物流单号（和快递公司），订单需处于 in_progress 或 pending_accept、需要填写的表单已填完、没有待处理的改地址申请。发货后会立即查询物流并通知买家，必须带 confirm。
- 不知道快递公司代码时可以只填 carrier_name，carrier_code 留空会自动识别。

## 批量发货的建议做法
1. `order_list` with product_type=physical、shipment_status=none、status=in_progress 拿到待发货订单；
2. 把订单号、收件人（打码）、商品列给用户，让用户提供每个订单的物流单号；
3. 用户确认后逐个 `order_dispatch`。
