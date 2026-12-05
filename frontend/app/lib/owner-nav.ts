/**
 * Owner 管理后台导航信息架构。
 * - 与后端 `defaultMenus` seed 保持一致（code / path / 层级 / nav_kind）
 * - 作为 myMenus API 失败时的静态降级树
 */

export type OwnerNavKind = "label" | "folder" | ""

export type OwnerNavItem = {
  /** 与后端 Menu.code 对齐；静态树用于 key */
  code: string
  title: string
  /** 空 path 表示分组 / 文件夹，不作为路由入口 */
  path?: string
  icon?: string
  /** 精确匹配（用于 /owner 概览，避免前缀高亮） */
  end?: boolean
  /**
   * 侧栏顶层分区标签。空 / 未设 = 默认业务区（不显示分区标题）。
   * 例：「管理」—— 系统设置等归入此区。
   */
  section?: string
  /**
   * 渲染形态：
   * - label  — 纯文本分组注释（不可折叠）
   * - folder — 可折叠文件夹
   * - 空     — 自动（有 path → 链接；无 path 有子 → folder）
   */
  navKind?: OwnerNavKind
  /** 静态降级树用：API 失败时仅超管展示 */
  onlySuper?: boolean
  children?: OwnerNavItem[]
}

/** 是否为「纯文本分组注释」（不可折叠）。 */
export function isNavLabel(item: OwnerNavItem): boolean {
  return item.navKind === "label"
}

/** 静态降级树去掉 onlySuper 项；API 菜单本身已按角色过滤。 */
export function pruneOnlySuperNav(
  items: OwnerNavItem[],
  isSuperAdmin: boolean
): OwnerNavItem[] {
  if (isSuperAdmin) return items
  return items
    .filter((item) => !item.onlySuper)
    .map((item) => ({
      ...item,
      children: item.children
        ? pruneOnlySuperNav(item.children, false)
        : undefined,
    }))
}

/** 侧栏分区定义：顺序即展示顺序；未列出的 section 名按首次出现排在其后。 */
export const OWNER_NAV_SECTION_ORDER = ["", "站点运营", "管理"] as const

export type OwnerNavSection = {
  /** 空串表示默认业务区（不渲染分区标题） */
  key: string
  label?: string
  items: OwnerNavItem[]
}

/** 按 section 归并顶层菜单，保持组内原有顺序。 */
export function groupOwnerNavBySection(
  items: OwnerNavItem[]
): OwnerNavSection[] {
  const buckets = new Map<string, OwnerNavItem[]>()
  for (const item of items) {
    const key = (item.section ?? "").trim()
    const list = buckets.get(key)
    if (list) list.push(item)
    else buckets.set(key, [item])
  }

  const sections: OwnerNavSection[] = []
  const seen = new Set<string>()

  for (const key of OWNER_NAV_SECTION_ORDER) {
    const list = buckets.get(key)
    if (!list?.length) continue
    seen.add(key)
    sections.push({
      key,
      label: key || undefined,
      items: list,
    })
  }

  for (const [key, list] of buckets) {
    if (seen.has(key) || !list.length) continue
    sections.push({ key, label: key || undefined, items: list })
  }

  return sections
}

/** 导航里的全部页面（地址 + 标题），按侧栏从上到下的顺序。 */
export function ownerNavPages(items: OwnerNavItem[]): { path: string; title: string }[] {
  const out: { path: string; title: string }[] = []
  const walk = (list: OwnerNavItem[]) => {
    for (const item of list) {
      if (item.path) out.push({ path: item.path.split(/[?#]/)[0], title: item.title })
      if (item.children) walk(item.children)
    }
  }
  walk(groupOwnerNavBySection(items).flatMap((s) => s.items))
  return out
}

/**
 * 分组地址（没有自己页面的上级，如面包屑里「商城」的 /owner/mall、「系统」的 /owner/system）下，
 * 侧栏里排在最前面的页面；不是任何页面的上级时返回 null。
 */
export function firstOwnerPageUnder(items: OwnerNavItem[], prefix: string): string | null {
  const base = prefix.replace(/\/+$/, "")
  return ownerNavPages(items).find((p) => p.path.startsWith(base + "/"))?.path ?? null
}

export const FALLBACK_OWNER_NAV: OwnerNavItem[] = [
  {
    code: "dashboard",
    title: "概览",
    path: "/owner",
    icon: "Gauge",
    end: true,
  },
  {
    code: "nav-org",
    title: "组织与权限",
    icon: "Users",
    section: "管理",
    navKind: "folder",
    children: [
      { code: "users", title: "用户", path: "/owner/users", icon: "Users" },
      { code: "roles", title: "角色", path: "/owner/roles", icon: "KeyRound" },
      {
        code: "permissions",
        title: "权限",
        path: "/owner/permissions",
        icon: "Layers",
      },
      {
        code: "groups",
        title: "用户组",
        path: "/owner/groups",
        icon: "Users2",
      },
    ],
  },
  {
    code: "nav-mall",
    title: "商城运营",
    icon: "Store",
    navKind: "label",
    children: [
      {
        code: "mall-catalog",
        title: "商品与店铺",
        icon: "Package",
        navKind: "folder",
        children: [
          {
            code: "mall-shops",
            title: "店铺管理",
            path: "/owner/mall/shops",
            icon: "Building2",
            onlySuper: true,
          },
          {
            code: "mall-shop",
            title: "店铺设置",
            path: "/owner/mall/shop",
            icon: "Store",
          },
          {
            code: "mall-products",
            title: "商品",
            path: "/owner/mall/products",
            icon: "Package",
          },
          {
            code: "mall-listing-review",
            title: "上架审核",
            path: "/owner/mall/listing-review",
            icon: "ClipboardCheck",
            onlySuper: true,
          },
          {
            code: "mall-categories",
            title: "商品分类",
            path: "/owner/mall/categories",
            icon: "Tag",
          },
        ],
      },
      {
        code: "mall-fulfillment",
        title: "订单履约",
        icon: "ScrollText",
        navKind: "folder",
        children: [
          {
            code: "mall-orders",
            title: "订单",
            path: "/owner/mall/orders",
            icon: "ScrollText",
          },
          {
            code: "admin-carts",
            title: "购物车",
            path: "/owner/carts",
            icon: "ShoppingCart",
          },
          {
            code: "mall-logistics",
            title: "物流管理",
            path: "/owner/mall/logistics",
            icon: "Truck",
          },
          {
            code: "mall-gift-batches",
            title: "礼物派单",
            path: "/owner/mall/gift-batches",
            icon: "Send",
          },
        ],
      },
      {
        code: "mall-tools",
        title: "运营工具",
        icon: "ClipboardList",
        navKind: "folder",
        children: [
          {
            code: "currencies",
            title: "币种字典",
            path: "/owner/mall/currencies",
            icon: "Coins",
          },
          {
            code: "questionnaire-templates",
            title: "问卷模板",
            path: "/owner/questionnaire-templates",
            icon: "ClipboardList",
          },
          {
            code: "mall-virtual-gift-decode",
            title: "水印解析",
            path: "/owner/mall/virtual-gift-decode",
            icon: "FileSearch2",
          },
          {
            code: "mall-mcp",
            title: "AI 助手（MCP）",
            path: "/owner/mall/mcp",
            icon: "Bot",
          },
        ],
      },
    ],
  },
  {
    code: "nav-announce",
    title: "公告与通知",
    icon: "Megaphone",
    section: "站点运营",
    navKind: "folder",
    children: [
      {
        code: "announcements",
        title: "公告",
        path: "/owner/announcements",
        icon: "Megaphone",
      },
      {
        code: "notifications",
        title: "发送通知",
        path: "/owner/notifications",
        icon: "Bell",
      },
      {
        code: "notification-templates",
        title: "通知模板",
        path: "/owner/notification-templates",
        icon: "FileText",
      },
    ],
  },
  {
    code: "nav-files",
    title: "文件资源",
    icon: "File",
    section: "管理",
    navKind: "folder",
    children: [
      { code: "files", title: "文件", path: "/owner/files", icon: "File" },
      {
        code: "file-scenes",
        title: "文件场景",
        path: "/owner/file-scenes",
        icon: "FileCog",
      },
    ],
  },
  {
    code: "nav-oauth",
    title: "开放平台",
    icon: "KeyRound",
    section: "管理",
    navKind: "folder",
    children: [
      {
        code: "oauth-clients",
        title: "OAuth 应用",
        path: "/owner/oauth/clients",
        icon: "KeyRound",
      },
      {
        code: "oauth-grants",
        title: "授权记录",
        path: "/owner/oauth/grants",
        icon: "ShieldCheck",
      },
      {
        code: "oauth-data-preview",
        title: "数据预览",
        path: "/owner/oauth/data-preview",
        icon: "ScanEye",
      },
    ],
  },
  {
    code: "nav-system",
    title: "系统设置",
    icon: "Settings2",
    section: "管理",
    navKind: "folder",
    children: [
      {
        code: "menus",
        title: "菜单管理",
        path: "/owner/menus",
        icon: "ListTree",
      },
      {
        code: "system-workshop-shops",
        title: "B站店铺与跨店绑定",
        path: "/owner/system/workshop-shops",
        icon: "Store",
        onlySuper: true,
      },
      {
        code: "system-workshop-redeem",
        title: "兑换统计",
        path: "/owner/system/workshop-redeem",
        icon: "ShieldAlert",
        onlySuper: true,
      },
      {
        code: "system-workshop-redemptions",
        title: "订单兑换管理",
        path: "/owner/system/workshop-redemptions",
        icon: "Ticket",
        onlySuper: true,
      },
      {
        code: "system-sms-auth",
        title: "手机号登录与短信",
        path: "/owner/system/sms-auth",
        icon: "Smartphone",
        onlySuper: true,
      },
      {
        code: "system-email-auth",
        title: "邮箱注册与邮件",
        path: "/owner/system/email-auth",
        icon: "Mail",
        onlySuper: true,
      },
      {
        code: "system-logistics",
        title: "物流配置",
        path: "/owner/system/logistics",
        icon: "Truck",
      },
      {
        code: "system-watermark",
        title: "频域水印",
        path: "/owner/system/watermark",
        icon: "ShieldCheck",
      },
      {
        code: "system-page-watermark",
        title: "页面盲水印溯源",
        path: "/owner/system/page-watermark",
        icon: "ScanSearch",
      },
      {
        code: "system-appearance",
        title: "外观设置",
        path: "/owner/system/appearance",
        icon: "Palette",
      },
      {
        code: "system-update",
        title: "系统更新",
        path: "/owner/system/update",
        icon: "DownloadCloud",
      },
      {
        code: "system-storage",
        title: "存储与 CDN",
        path: "/owner/system/storage",
        icon: "DownloadCloud",
        onlySuper: true,
      },
      {
        code: "system-telemetry",
        title: "遥测设置",
        path: "/owner/system/telemetry",
        icon: "RadioTower",
        onlySuper: true,
      },
    ],
  },
]
