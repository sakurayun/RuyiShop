import {
  type RouteConfig,
  index,
  layout,
  route,
} from "@react-router/dev/routes"

export default [
  // 买家前台：只有一套地址，页面按屏幕宽度渲染桌面版（三段式商城壳）或手机版（独立移动端外观）。
  // 访客可免登录浏览，加购 / 下单需登录。
  layout("routes/store/_layout.tsx", [
    index("routes/store/hall.tsx"),
    route("p/:code", "routes/store/product.tsx"),
    route("cart", "routes/store/cart.tsx"),
    route("wallet", "routes/store/wallet.tsx"),
    route("account", "routes/store/account.tsx"),
    route("orders", "routes/store/orders.tsx"),
    route("orders/:code", "routes/store/order-detail.tsx"),
    route("payments/:code", "routes/store/payment.tsx"),
    route("workshop-redemptions", "routes/store/workshop-redemptions.tsx"),
    route("authorized-apps", "routes/store/authorized-apps.tsx"),
    // 只有手机版的页面：宽屏下也整页显示（不套商城壳）
    route("account/password", "routes/shop/account-password.tsx"),
    route("address", "routes/shop/address.tsx"),
    route("address/labels", "routes/shop/address-labels.tsx"),
    route("address/new", "routes/shop/address-edit.tsx", {
      id: "store-address-new",
    }),
    route("address/:id", "routes/shop/address-edit.tsx", {
      id: "store-address-edit",
    }),
    // 店铺：/:shopCode 与 /:shopCode/p/:code。静态路径优先匹配，所以店铺 code 不能用系统路径名
    // （lib/shop-paths RESERVED_TOP_LEVEL，后端建店时校验）。
    route(":shopCode", "routes/store/hall.tsx", { id: "store-storefront" }),
    route(":shopCode/p/:code", "routes/store/product.tsx", {
      id: "store-storefront-product",
    }),
  ]),
  // 旧地址 /mall/… 与 /shop/…（已发出的通知、收藏）→ 新地址。旧的商品地址 /mall/p/:code
  // 要单独列出：否则会被 /:shopCode/p/:code（店铺 code = mall）抢先匹配。
  route("mall/p/:code", "routes/store/legacy-redirect.tsx", { id: "legacy-mall-product" }),
  route("shop/p/:code", "routes/store/legacy-redirect.tsx", { id: "legacy-shop-product" }),
  route("mall/*", "routes/store/legacy-redirect.tsx", { id: "legacy-mall" }),
  route("shop/*", "routes/store/legacy-redirect.tsx", { id: "legacy-shop" }),
  // 原首页迁移至 `/home`，仍嵌入到商城的三段式壳中
  layout("routes/mall/_layout.tsx", { id: "home-shell" }, [
    route("home", "routes/home.tsx"),
  ]),
  route("login", "routes/login.tsx"),
  // 手机号登录后的第二步：补齐用户名/昵称/密码，完成前进不了商城
  route("setup-profile", "routes/setup-profile.tsx"),
  route("signup", "routes/signup.tsx"),
  // OAuth2 授权同意页（无壳，需登录）
  route("oauth/authorize", "routes/oauth/authorize.tsx"),
  route("forgot-password", "routes/forgot-password.tsx"),
  // 《用户协议》《隐私政策》（注册 / 登录页与桌面端登录页链接到这里）
  route("legal/terms", "routes/legal/terms.tsx"),
  route("legal/privacy", "routes/legal/privacy.tsx"),
  route("owner", "routes/owner/_layout.tsx", [
    index("routes/owner/overview.tsx"),
    route("users", "routes/owner/users.tsx"),
    route("users/:id/wallet", "routes/owner/user-wallet.tsx"),
    route("roles", "routes/owner/roles.tsx"),
    route("permissions", "routes/owner/permissions.tsx"),
    route("groups", "routes/owner/groups.tsx"),
    route("menus", "routes/owner/menus.tsx"),
    route("files", "routes/owner/files.tsx"),
    route("file-scenes", "routes/owner/file-scenes.tsx"),
    route("announcements", "routes/owner/announcements.tsx"),
    route("notifications", "routes/owner/notifications.tsx"),
    route("notification-templates", "routes/owner/notification-templates.tsx"),
    route(
      "questionnaire-templates",
      "routes/owner/questionnaire-templates.tsx"
    ),
    route("mall/shops", "routes/owner/mall-shops.tsx"),
    route("mall/shops/new", "routes/owner/mall-shop-create.tsx"),
    route("mall/shop", "routes/owner/mall-shop.tsx"),
    route("mall/payment-gateways", "routes/owner/payment-gateways.tsx"),
    route("mall/products", "routes/owner/mall-products.tsx"),
    // 新建商品向导（第一步建草稿后转到 :id/setup 接着做）；静态段 new 优先于 :id
    route("mall/products/new", "routes/owner/mall-product-setup.tsx", { id: "mall-product-new" }),
    route("mall/products/:id/setup", "routes/owner/mall-product-setup.tsx", { id: "mall-product-setup" }),
    route("mall/products/:id", "routes/owner/mall-product-detail.tsx"),
    // 上架审核（超管）
    route("mall/listing-review", "routes/owner/mall-listing-review.tsx"),
    // 旧的上架申请通知链接到 /owner/system/listing-review（页面从来不在那里），跳到正确地址
    route(
      "system/listing-review",
      "routes/owner/system/listing-review-redirect.tsx"
    ),
    route("mall/categories", "routes/owner/mall-categories.tsx"),
    // AI 助手（MCP）：个人访问令牌 + 客户端配置
    route("mall/mcp", "routes/owner/mall-mcp.tsx"),
    route("mall/currencies", "routes/owner/mall-currencies.tsx"),
    route("mall/orders", "routes/owner/mall-orders.tsx"),
    route("mall/orders/:code", "routes/owner/mall-order-detail.tsx"),
    route("mall/gift-batches", "routes/owner/mall-gift-batches.tsx"),
    route("mall/gift-batches/:id", "routes/owner/mall-gift-batch-detail.tsx"),
    route("mall/logistics", "routes/owner/mall-logistics.tsx"),
    route("mall/virtual-gift-decode", "routes/owner/virtual-gift-decode.tsx"),
    route("carts", "routes/owner/carts.tsx"),
    route("system/logistics", "routes/owner/system-logistics.tsx"),
    route("system/sms-auth", "routes/owner/system-sms-auth.tsx"),
    route("system/email-auth", "routes/owner/system-email-auth.tsx"),
    route("system/legal", "routes/owner/system-legal.tsx"),
    route("system/watermark", "routes/owner/system-watermark.tsx"),
    route("system/page-watermark", "routes/owner/system-page-watermark.tsx"),
    route("system/appearance", "routes/owner/system-appearance.tsx"),
    route("system/update", "routes/owner/system-update.tsx"),
    route("system/telemetry", "routes/owner/system-telemetry.tsx"),
    route("system/storage", "routes/owner/system-storage.tsx"),
    // B站店铺与跨店绑定：仅超管
    route("system/workshop-shops", "routes/owner/system/workshop-shops.tsx"),
    route("system/workshop-redeem", "routes/owner/system/workshop-redeem.tsx"),
    route(
      "system/workshop-redemptions",
      "routes/owner/system/workshop-redemptions.tsx"
    ),
    route("oauth/clients", "routes/owner/oauth-clients.tsx"),
    route("oauth/grants", "routes/owner/oauth-grants.tsx"),
    route(
      "oauth/data-preview/:grantId?",
      "routes/owner/oauth-data-preview.tsx"
    ),
    // 兜底：分组地址（面包屑里的「商城」/owner/mall 等）跳到组内第一个页面，其它显示后台内的「页面不存在」
    route("*", "routes/owner/section.tsx", { id: "owner-section" }),
  ]),
] satisfies RouteConfig
// 注：浏览器扩展对 /.well-known/* 的探测请求由 Go 后端 webfs.MountSPA 直接返回 204，
// 不需要前端路由参与（SPA 模式下也无法在路由层拦截直发到后端的请求）。
