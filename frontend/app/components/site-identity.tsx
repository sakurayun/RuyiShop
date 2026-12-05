import * as React from "react"
import { useLocation } from "react-router"
import { useQuery } from "@tanstack/react-query"

import { systemSettingApi } from "~/lib/api/system-setting"
import { queryKeys } from "~/lib/query-keys"
import { isProductPath, storefrontCodeOf } from "~/lib/shop-paths"

// 路径 → 页面名称。按"最长前缀优先"匹配，未命中返回空（仅显示站点名）。
// 动态段（如 :id / :code）用 startsWith 兜底；exact 项放最长匹配位即可。
const PAGE_TITLE_RULES: Array<{ test: (p: string) => boolean; name: string }> = [
  // 鉴权
  { test: (p) => p === "/login", name: "登录" },
  { test: (p) => p === "/signup", name: "注册" },
  { test: (p) => p === "/forgot-password", name: "找回密码" },
  // 买家前台（/、/:shopCode、/p/:code、/:shopCode/p/:code、/cart …）
  { test: (p) => p === "/home", name: "首页" },
  { test: (p) => p === "/", name: "商城" },
  { test: (p) => isProductPath(p), name: "商品详情" },
  { test: (p) => p === "/cart", name: "购物车" },
  { test: (p) => p === "/wallet", name: "我的钱包" },
  { test: (p) => p === "/account", name: "账号信息" },
  { test: (p) => p === "/orders", name: "我的订单" },
  { test: (p) => p === "/workshop-redemptions", name: "订单兑换" },
  { test: (p) => p.startsWith("/orders/"), name: "订单详情" },
  { test: (p) => p === "/authorized-apps", name: "我授权的应用" },
  { test: (p) => p.startsWith("/address"), name: "收货地址" },
  // 后台
  { test: (p) => p === "/owner", name: "管理后台 · 概览" },
  { test: (p) => p === "/owner/users", name: "管理后台 · 用户" },
  { test: (p) => p.startsWith("/owner/users/"), name: "管理后台 · 用户钱包" },
  { test: (p) => p === "/owner/roles", name: "管理后台 · 角色" },
  { test: (p) => p === "/owner/permissions", name: "管理后台 · 权限" },
  { test: (p) => p === "/owner/groups", name: "管理后台 · 用户组" },
  { test: (p) => p === "/owner/menus", name: "管理后台 · 菜单" },
  { test: (p) => p === "/owner/files", name: "管理后台 · 文件" },
  { test: (p) => p === "/owner/file-scenes", name: "管理后台 · 文件场景" },
  { test: (p) => p === "/owner/announcements", name: "管理后台 · 公告" },
  { test: (p) => p === "/owner/notifications", name: "管理后台 · 通知" },
  { test: (p) => p === "/owner/notification-templates", name: "管理后台 · 通知模板" },
  { test: (p) => p === "/owner/mall/shop", name: "管理后台 · 店铺" },
  { test: (p) => p === "/owner/mall/products", name: "管理后台 · 商品" },
  { test: (p) => p.startsWith("/owner/mall/products/"), name: "管理后台 · 商品详情" },
  { test: (p) => p === "/owner/mall/categories", name: "管理后台 · 分类" },
  { test: (p) => p === "/owner/mall/currencies", name: "管理后台 · 货币" },
  { test: (p) => p === "/owner/mall/orders", name: "管理后台 · 订单" },
  { test: (p) => p.startsWith("/owner/mall/orders/"), name: "管理后台 · 订单详情" },
  { test: (p) => p === "/owner/mall/logistics", name: "管理后台 · 物流" },
  { test: (p) => p === "/owner/mall/virtual-gift-decode", name: "管理后台 · 虚拟礼物解码" },
  { test: (p) => p === "/owner/carts", name: "管理后台 · 购物车" },
  { test: (p) => p === "/owner/system/logistics", name: "管理后台 · 物流配置" },
  { test: (p) => p === "/owner/system/watermark", name: "管理后台 · 水印配置" },
  { test: (p) => p === "/owner/system/appearance", name: "管理后台 · 外观" },
  { test: (p) => p === "/owner/system/update", name: "管理后台 · 系统更新" },
  // 兜底：任何 /owner 下未命中的子页都显示通用"管理后台"
  { test: (p) => p.startsWith("/owner"), name: "管理后台" },
  // 店铺 /:shopCode（单段且不是系统路径；放最后）
  { test: (p) => storefrontCodeOf(p) != null, name: "店铺" },
]

function resolvePageName(pathname: string): string {
  for (const rule of PAGE_TITLE_RULES) {
    if (rule.test(pathname)) return rule.name
  }
  return ""
}

// 站点身份：把「主播 / 站长名称」写入 <title>。品牌取自外观设置，不再绑默认店铺。
export function SiteIdentity() {
  const appearanceQuery = useQuery({
    queryKey: queryKeys.settings.publicAppearance(),
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 60_000,
  })

  const { pathname } = useLocation()
  const siteName =
    appearanceQuery.data?.profile?.anchor_name?.trim() || "PointShop"
  const pageName = resolvePageName(pathname)
  const title = pageName ? `${siteName} | ${pageName}` : siteName

  React.useEffect(() => {
    if (typeof document === "undefined") return
    // /app/* 是嵌在桌面端里的页面，标题是它和宿主之间的通信通道（人机验证页 /app/captcha 由后端直接输出，见 backend/internal/handler/app_captcha.go），不能覆盖。
    if (pathname.startsWith("/app/")) return
    document.title = title
  }, [title, pathname])

  return null
}
