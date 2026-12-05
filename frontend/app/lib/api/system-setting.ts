import { apiFetch } from "~/lib/api"

// 第三方接口凭据（app_code / app_key / app_secret）：后端读回时打码成 "****" + 后 4 位；
// 保存时留空或原样回传打码值 = 保留已保存的值，传 "__clear__" 才清空。
export type LogisticsConfig = {
  endpoint: string
  app_code: string
  app_key: string
  app_secret: string
  timeout_ms: number
  cache_ttl_minutes: number
  user_refresh_cooldown_seconds: number
  batch_refresh_size: number
  daily_quota: number
}

// 阿里云市场「地址智能识别」接入参数；凭据语义同 LogisticsConfig。
export type AddressParserConfig = {
  endpoint: string
  app_code: string
  app_key: string
  app_secret: string
  timeout_ms: number
}

export type AppearanceHero = {
  mode: "gradient" | "image"
  gradient_from: string
  gradient_via: string
  gradient_to: string
  // 历史字段：始终等于 image_urls[0]，新前端按数组消费即可。
  image_url: string
  // 全局背景图集（首页 + 商城外壳）。顺序即轮播顺序。
  image_urls: string[]
  // 轮播：相邻两张之间停留毫秒数 / 交叉淡入淡出毫秒数。
  carousel_interval_ms: number
  carousel_transition_ms: number
  blob_a: string
  blob_b: string
}

export type AppearanceGlass = {
  enabled: boolean
  blur: number      // px, 0..40
  opacity: number   // 0.30..1.00（玻璃面底色不透明度）
  saturate: number  // 100..200（百分比）
}

// 主播 / 站长身份信息（前台介绍页等位置消费）。
export type AppearanceProfile = {
  bili_uid: string
  room_id: string
  fans_group_url: string
  anchor_name: string
}

// ===== 遥测（OpenTelemetry → SigNoz）=====

// 后端 GET 回显时把已设置的 token 替换为该占位符（未设置则空串）。
// 前端据此判断「已设置但被打码」，见 system-telemetry.tsx 的打码 UX。
// 集中定义一处，公共 token 与三个 per-signal target.token 复用同一常量。
export const TELEMETRY_TOKEN_MASK = "__TELEMETRY_TOKEN_SET__"

// 单信号覆盖：override=true 时该信号独立走自己的 endpoint/protocol/insecure/token，
// 否则回落到公共采集端点。
export type SignalTarget = {
  override: boolean
  endpoint: string
  protocol: "grpc" | "http"
  insecure: boolean
  token: string
}

export type TelemetryConfig = {
  enabled: boolean
  service_name: string
  endpoint: string // host:port，无 scheme，如 "otlp.example.com:443"
  protocol: "grpc" | "http"
  insecure: boolean
  token: string // 见 TELEMETRY_TOKEN_MASK 的打码语义
  sample_ratio: number // 0..1
  traces: boolean
  metrics: boolean
  logs: boolean
  capture_bodies: boolean
  capture_max_bytes: number
  browser_collector_http: string // 完整 URL，如 "https://rum.example.com"
  traces_target: SignalTarget
  metrics_target: SignalTarget
  logs_target: SignalTarget
}

// 单个信号当前生效的端点（来自后端状态，只读）。
export type SignalEndpoint = {
  signal: string
  endpoint: string
  protocol: string
}

// 遥测运行时状态（只读）。
export type TelemetryStatus = {
  enabled: boolean
  service_name: string
  effective: SignalEndpoint[]
  last_error?: string
}

// 测试连接：每个信号一条结果。
export type SignalResult = {
  signal: string
  ok: boolean
  error?: string
  latency_ms: number
}

export type TelemetryGetResponse = {
  config: TelemetryConfig
  status: TelemetryStatus
}

export type TelemetryPutResponse = {
  config: TelemetryConfig
  status: TelemetryStatus
  // 已保存但热重载失败时返回；前端据此 toast.warning。
  apply_error?: string
}

export type TelemetryTestResponse = {
  results: SignalResult[]
}

// 商城商品陈列方式：by-category=按分类分段（默认） / waterfall=全部打通的瀑布流
export type AppearanceMallLayout = "by-category" | "waterfall"

export type AppearanceMall = {
  layout: AppearanceMallLayout
}

export type AppearanceSettings = {
  primary: string
  primary_hover: string
  hero: AppearanceHero
  glass: AppearanceGlass
  profile: AppearanceProfile
  mall: AppearanceMall
}

/** 手机号登录与短信（后台视图）。Secret 只回「是否已填写」，永不回显。 */
export type SmsAuthSettings = {
  phone_login_enabled: boolean
  phone_register_enabled: boolean
  access_key_id: string
  access_key_secret_set: boolean
  sign_name: string
  region: string
  templates: Record<string, string>
  default_templates: Record<string, string>
  daily_limit: number
  credential_source: "settings" | "config" | "none"
  sms_ready: boolean
  problem?: string
  captcha: {
    enabled: boolean
    region: "cn" | "sgp"
    prefix: string
    scene_id: string
    access_key_id: string
    access_key_secret_set: boolean
    ready: boolean
    problem?: string
  }
}

/** 保存体：Secret 留空 = 不修改；clear_access_key = 清空后台填写的 AccessKey。 */
export type SmsAuthSettingsInput = {
  phone_login_enabled: boolean
  phone_register_enabled: boolean
  access_key_id: string
  access_key_secret: string
  clear_access_key: boolean
  sign_name: string
  region: string
  templates: Record<string, string>
  captcha: {
    enabled: boolean
    region: "cn" | "sgp"
    prefix: string
    scene_id: string
    access_key_id: string
    access_key_secret: string
    clear_access_key: boolean
  }
}

export const systemSettingApi = {
  getSmsAuth: () =>
    apiFetch<SmsAuthSettings>("/api/v1/admin/system/settings/sms-auth"),
  putSmsAuth: (body: SmsAuthSettingsInput) =>
    apiFetch<SmsAuthSettings>("/api/v1/admin/system/settings/sms-auth", {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  getLogistics: () =>
    apiFetch<LogisticsConfig>("/api/v1/admin/system/settings/logistics"),
  putLogistics: (cfg: LogisticsConfig) =>
    apiFetch<LogisticsConfig>("/api/v1/admin/system/settings/logistics", {
      method: "PUT",
      body: JSON.stringify(cfg),
    }),
  getAddressParser: () =>
    apiFetch<AddressParserConfig>("/api/v1/admin/system/settings/address-parser"),
  putAddressParser: (cfg: AddressParserConfig) =>
    apiFetch<AddressParserConfig>("/api/v1/admin/system/settings/address-parser", {
      method: "PUT",
      body: JSON.stringify(cfg),
    }),
  getAppearance: () =>
    apiFetch<AppearanceSettings>("/api/v1/admin/system/settings/appearance"),
  putAppearance: (cfg: AppearanceSettings) =>
    apiFetch<AppearanceSettings>("/api/v1/admin/system/settings/appearance", {
      method: "PUT",
      body: JSON.stringify(cfg),
    }),
  getTelemetry: () =>
    apiFetch<TelemetryGetResponse>(
      "/api/v1/admin/system/settings/telemetry",
    ),
  putTelemetry: (cfg: TelemetryConfig) =>
    apiFetch<TelemetryPutResponse>(
      "/api/v1/admin/system/settings/telemetry",
      { method: "PUT", body: JSON.stringify(cfg) },
    ),
  testTelemetry: (cfg: TelemetryConfig) =>
    apiFetch<TelemetryTestResponse>(
      "/api/v1/admin/system/settings/telemetry/test",
      { method: "POST", body: JSON.stringify(cfg) },
    ),
  getPublicAppearance: () =>
    apiFetch<AppearanceSettings>("/api/v1/public/appearance"),
}

export const APPEARANCE_DEFAULT: AppearanceSettings = {
  primary: "#e10e14",
  primary_hover: "#c50a10",
  hero: {
    mode: "gradient",
    gradient_from: "#fff5f5",
    gradient_via: "#ffece8",
    gradient_to: "#ffe2dc",
    image_url: "",
    image_urls: [],
    carousel_interval_ms: 6000,
    carousel_transition_ms: 1200,
    blob_a: "#e10e14",
    blob_b: "#ff6b3d",
  },
  glass: {
    enabled: false,
    blur: 12,
    opacity: 0.65,
    saturate: 140,
  },
  profile: {
    bili_uid: "",
    room_id: "",
    fans_group_url: "",
    anchor_name: "",
  },
  mall: {
    layout: "by-category",
  },
}
