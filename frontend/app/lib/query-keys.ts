// Centralized React Query keys. Treat these as the single source of truth
// so a mutation in any module can invalidate the right slice without
// duplicating string literals.

export const queryKeys = {
  users: {
    all: ["users"] as const,
    list: (q: { page?: number; size?: number; q?: string; status?: number }) =>
      ["users", "list", q] as const,
    detail: (id: number) => ["users", "detail", id] as const,
  },
  roles: {
    all: ["roles"] as const,
    list: () => ["roles", "list"] as const,
    detail: (id: number) => ["roles", "detail", id] as const,
  },
  permissions: {
    all: ["permissions"] as const,
    list: () => ["permissions", "list"] as const,
  },
  groups: {
    all: ["groups"] as const,
    list: () => ["groups", "list"] as const,
    detail: (id: number) => ["groups", "detail", id] as const,
  },
  menus: {
    all: ["menus"] as const,
    list: () => ["menus", "list"] as const,
    detail: (id: number) => ["menus", "detail", id] as const,
    mine: () => ["menus", "mine"] as const,
  },
  files: {
    all: ["files"] as const,
    list: (q: { page?: number; size?: number; scene?: string }) =>
      ["files", "list", q] as const,
    meta: (id: number) => ["files", "meta", id] as const,
  },
  fileScenes: {
    all: ["file-scenes"] as const,
    list: () => ["file-scenes", "list"] as const,
    detail: (id: number) => ["file-scenes", "detail", id] as const,
  },
  // ===== Mall =====
  currencies: {
    all: ["currencies"] as const,
    listEnabled: () => ["currencies", "enabled"] as const,
    adminList: () => ["currencies", "admin"] as const,
  },
  balances: {
    all: ["balances"] as const,
    me: () => ["balances", "me"] as const,
    myLedger: (q: Record<string, unknown>) => ["balances", "me-ledger", q] as const,
    myBatches: (q: Record<string, unknown>) =>
      ["balances", "me-batches", q] as const,
    myExpiring: (q: Record<string, unknown>) =>
      ["balances", "me-expiring", q] as const,
  },
  userWallet: {
    all: ["user-wallet"] as const,
    summary: (id: number) => ["user-wallet", "summary", id] as const,
    ledger: (id: number, q: Record<string, unknown>) =>
      ["user-wallet", "ledger", id, q] as const,
    batches: (id: number, q: Record<string, unknown>) =>
      ["user-wallet", "batches", id, q] as const,
  },
  merchants: {
    all: ["merchants"] as const,
    publicList: (q: { sort_seed?: string } = {}) => ["merchants", "public", q] as const,
    publicByIds: (ids: number[]) => ["merchants", "public-ids", ids] as const,
    publicDetail: (code: string) => ["merchants", "public-detail", code] as const,
    adminList: (q: { page?: number; size?: number; q?: string }) =>
      ["merchants", "admin", q] as const,
    detail: (id: number) => ["merchants", "detail", id] as const,
    members: (id: number) => ["merchants", "members", id] as const,
    offlinePhrases: (id: number) =>
      ["merchants", "offline-phrases", id] as const,
  },
  categories: {
    all: ["categories"] as const,
    publicList: (q: Record<string, unknown> = {}) =>
      ["categories", "public", q] as const,
    adminList: () => ["categories", "admin"] as const,
  },
  products: {
    all: ["products"] as const,
    publicList: (q: Record<string, unknown>) =>
      ["products", "public", q] as const,
    publicDetail: (code: string, shopCode?: string) =>
      ["products", "public-detail", code, shopCode ?? ""] as const,
    adminList: (q: Record<string, unknown>) =>
      ["products", "admin", q] as const,
    detail: (id: number) => ["products", "detail", id] as const,
    readiness: (id: number) => ["products", "readiness", id] as const,
  },
  specs: {
    axes: (productID: number) => ["specs", "axes", productID] as const,
    options: (productID: number, axisID: number) =>
      ["specs", "options", productID, axisID] as const,
  },
  skus: {
    list: (productID: number) => ["skus", "list", productID] as const,
  },
  addons: {
    publicList: (code: string, shopCode?: string) =>
      ["addons", "public", code, shopCode ?? ""] as const,
    adminList: (productID: number) => ["addons", "admin", productID] as const,
    options: (productID: number, addonID: number) =>
      ["addons", "options", productID, addonID] as const,
  },
  content: {
    media: (productID: number) => ["content", "media", productID] as const,
    attributes: (productID: number) =>
      ["content", "attributes", productID] as const,
    steps: (productID: number) => ["content", "steps", productID] as const,
    attachments: (productID: number) =>
      ["content", "attachments", productID] as const,
    deckPlugin: (productID: number) =>
      ["content", "deck-plugin", productID] as const,
    appEntitlements: (productID: number, q: Record<string, unknown> = {}) =>
      ["content", "app-entitlements", productID, q] as const,
    appEntitlementsAll: (productID: number) =>
      ["content", "app-entitlements", productID] as const,
    appGrants: (productID: number, userID: number) =>
      ["content", "app-grants", productID, userID] as const,
    appGrantUsers: (productID: number, q: string) =>
      ["content", "app-grant-users", productID, q] as const,
    application: (productID: number) =>
      ["content", "application", productID] as const,
  },
  qa: {
    publicList: (code: string, shopCode?: string) =>
      ["qa", "public", code, shopCode ?? ""] as const,
    publicReviews: (code: string, q: Record<string, unknown>, shopCode?: string) =>
      ["qa", "reviews", code, q, shopCode ?? ""] as const,
  },
  announcements: {
    all: ["announcements"] as const,
    adminList: (q: Record<string, unknown>) =>
      ["announcements", "admin", q] as const,
    detail: (id: number) => ["announcements", "detail", id] as const,
    mine: (q: Record<string, unknown>) => ["announcements", "mine", q] as const,
    popups: () => ["announcements", "popups"] as const,
    unread: () => ["announcements", "unread"] as const,
  },
  notifications: {
    all: ["notifications"] as const,
    mine: (q: Record<string, unknown>) =>
      ["notifications", "mine", q] as const,
    unread: () => ["notifications", "unread"] as const,
    templates: () => ["notifications", "templates"] as const,
  },
  orders: {
    all: ["orders"] as const,
    me: (q: Record<string, unknown>) => ["orders", "me", q] as const,
    admin: (q: Record<string, unknown>) => ["orders", "admin", q] as const,
    detail: (code: string) => ["orders", "detail", code] as const,
    apps: (code: string) => ["orders", "apps", code] as const,
    /** 商品页按授权下载安装包（与订单无关，按商品编码）。 */
    entitledApps: (productCode: string) =>
      ["orders", "entitled-apps", productCode] as const,
  },
  shipments: {
    all: ["shipments"] as const,
    byOrder: (code: string) => ["shipments", "by-order", code] as const,
  },
  giftBatches: {
    all: ["gift-batches"] as const,
    list: (q: Record<string, unknown>) => ["gift-batches", "list", q] as const,
    detail: (id: number) => ["gift-batches", "detail", id] as const,
  },
  assets: {
    all: ["assets"] as const,
    byOrder: (code: string) => ["assets", "by-order", code] as const,
  },
  forms: {
    all: ["forms"] as const,
    sku: (productID: number, skuID: number) =>
      ["forms", "sku", productID, skuID] as const,
    addon: (productID: number, addonID: number, optionID: number) =>
      ["forms", "addon", productID, addonID, optionID] as const,
    preview: (code: string, sku: string, addons: string[], shopCode?: string) =>
      ["forms", "preview", code, sku, addons.slice().sort().join(","), shopCode ?? ""] as const,
    orderEntries: (orderCode: string) =>
      ["forms", "order", orderCode] as const,
    orderSummary: (orderCode: string) =>
      ["forms", "order-summary", orderCode] as const,
  },
  settings: {
    all: ["settings"] as const,
    logistics: () => ["settings", "logistics"] as const,
    addressParser: () => ["settings", "address-parser"] as const,
    appearance: () => ["settings", "appearance"] as const,
    telemetry: () => ["settings", "telemetry"] as const,
    publicAppearance: () => ["settings", "public-appearance"] as const,
  },
  addresses: {
    all: ["addresses"] as const,
    me: () => ["addresses", "me"] as const,
    labels: () => ["addresses", "labels"] as const,
  },
  addressChanges: {
    all: ["address-changes"] as const,
    byOrder: (code: string) => ["address-changes", "by-order", code] as const,
    adminByOrder: (code: string) =>
      ["address-changes", "admin", "by-order", code] as const,
  },
  oauth: {
    all: ["oauth"] as const,
    scopes: () => ["oauth", "scopes"] as const,
    clients: () => ["oauth", "clients"] as const,
    client: (id: number) => ["oauth", "client", id] as const,
    clientGrants: (id: number) => ["oauth", "client-grants", id] as const,
    grants: (q: Record<string, unknown>) => ["oauth", "grants", q] as const,
    myGrants: () => ["oauth", "my-grants"] as const,
    grantTokens: (id: number) => ["oauth", "grant-tokens", id] as const,
    grantSessions: (id: number, history = false) =>
      ["oauth", "grant-sessions", id, history] as const,
    grantPreview: (id: number) => ["oauth", "grant-preview", id] as const,
    product: (id: number) => ["oauth", "product", id] as const,
  },
} as const
