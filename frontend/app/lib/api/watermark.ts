import { API_BASE, ApiError, apiFetch, tokenStore } from "~/lib/api"

/** 明水印（可见水印）配置；后端 wmsvc.VisibleConfig 的 JSON 形式。 */
export type VisibleConfig = {
  enabled: boolean
  /** TTF/OTF 字体绝对/相对路径；空则用兜底候选（思源黑体/微软雅黑等）。 */
  font_path: string
  /** 像素字号，0 表示按图片短边自适应。 */
  font_size: number
  /** 0-100。 */
  opacity: number
  /** 倾斜角度（度）。默认 -30。 */
  angle: number
  /** 文本模板，支持占位符 {username} {uid} {time} {ip}。 */
  template: string
}

/** 固定文字水印投影子配置；后端 wmsvc.FixedShadowConfig。 */
export type FixedShadowConfig = {
  enabled: boolean
  dx: number
  dy: number
  /** 模糊半径 px，clamp [0,64]。 */
  blur: number
  /** #RRGGBB。 */
  color: string
  /** 0-100。 */
  opacity: number
}

/** 固定文字水印扭曲子配置；后端 wmsvc.FixedDistortConfig。 */
export type FixedDistortConfig = {
  enabled: boolean
  /** 位移幅度 px。 */
  amplitude: number
  /** 波长 px，需 > 0。 */
  wavelength: number
}

/**
 * 固定文字水印配置；后端 wmsvc.FixedConfig 的 JSON 形式。
 * 文字为字面量（不解析占位符）→ 产物与访问者无关 → 公开场景可被 CDN 缓存。
 */
export type FixedConfig = {
  enabled: boolean
  /** 固定文字字面量，多行用 \n。 */
  text: string
  /** embed:misans / embed:douyin / 磁盘路径；空则用兜底候选。 */
  font_path: string
  /** 像素字号，0 表示按图片短边自适应。 */
  font_size: number
  /** 文字颜色 #RRGGBB / #RRGGBBAA。 */
  color: string
  /** 0-100。 */
  opacity: number
  /** 倾斜角度（度）。 */
  angle: number
  /** tile 横向额外间隔 px；0 = 自适应。 */
  spacing_x: number
  /** tile 纵向额外间隔 px；0 = 自适应。 */
  spacing_y: number
  /** 描边宽度 px；0 = 不描边。 */
  stroke_width: number
  /** 描边颜色 #RRGGBB。 */
  stroke_color: string
  shadow: FixedShadowConfig
  distortion: FixedDistortConfig
}

export type WatermarkConfig = {
  enabled: boolean
  cache_enabled: boolean
  cache_ttl_seconds: number
  jpeg_quality: number
  /** 分块重复嵌入栅格："1x1"/"2x2"/"3x3"。改了不会回填老 key；下次轮换密钥才生效。 */
  tile_grid: string
  visible: VisibleConfig
  fixed: FixedConfig
}

export const DEFAULT_VISIBLE_CONFIG: VisibleConfig = {
  enabled: false,
  font_path: "",
  font_size: 0,
  opacity: 28,
  angle: -30,
  template: "{username} #{uid}\n{time}",
}

export const DEFAULT_FIXED_CONFIG: FixedConfig = {
  enabled: false,
  text: "© 示例水印",
  font_path: "embed:misans",
  font_size: 0,
  color: "#FFFFFF",
  opacity: 28,
  angle: -30,
  spacing_x: 0,
  spacing_y: 0,
  stroke_width: 1,
  stroke_color: "#000000",
  shadow: {
    enabled: false,
    dx: 2,
    dy: 2,
    blur: 4,
    color: "#000000",
    opacity: 50,
  },
  distortion: {
    enabled: false,
    amplitude: 4,
    wavelength: 40,
  },
}

export type WatermarkConfigResponse = {
  config: WatermarkConfig
  active_fingerprint: string
  active_provider: string
  available_providers: string[]
  has_active: boolean
  history_keys_count: number
  align_available: boolean
}

export type WatermarkKey = {
  id: number
  active: boolean
  fingerprint: string
  provider: string
  tile_n: number
  tile_m: number
  created_at: string
  created_by: number
  retired_at: string | null
}

export type WatermarkHit = {
  audit_id: string
  user_id: number
  username: string
  bili_uid: string
  file_id: number
  scene_code: string
  extra: Record<string, unknown> | null
  key_id: number
  provider: string
  access_ip: string
  user_agent: string
  at: string
}

export type WatermarkVerifyResponse = {
  hits: WatermarkHit[]
  matched: boolean
  warning?: string
}

export const watermarkApi = {
  getConfig: () =>
    apiFetch<WatermarkConfigResponse>("/api/v1/admin/system/settings/watermark"),

  putConfig: (cfg: WatermarkConfig) =>
    apiFetch<{ config: WatermarkConfig }>(
      "/api/v1/admin/system/settings/watermark",
      { method: "PUT", body: JSON.stringify(cfg) },
    ),

  listKeys: () =>
    apiFetch<{ items: WatermarkKey[]; total: number }>(
      "/api/v1/admin/watermark/keys",
    ),

  rotateKey: (password: string, provider?: string) =>
    apiFetch<WatermarkKey>("/api/v1/admin/watermark/keys/rotate", {
      method: "POST",
      body: JSON.stringify(provider ? { password, provider } : { password }),
    }),

  switchProvider: (password: string, provider: string) =>
    apiFetch<WatermarkKey>("/api/v1/admin/watermark/keys/switch-provider", {
      method: "POST",
      body: JSON.stringify({ password, provider }),
    }),

  verifyImage: (file: File) => {
    const fd = new FormData()
    fd.set("file", file)
    return apiFetch<WatermarkVerifyResponse>(
      "/api/v1/admin/watermark/verify",
      { method: "POST", body: fd },
    )
  },

  /**
   * 已知原图 file_id 的对齐校验：服务端 ORB+RANSAC+warpPerspective 把被盗图反向校正后再解。
   * 解决"截图/缩略图/缩放后水印无法解出"的几何鲁棒性问题。
   * 后端需以 -tags gocv 编译并在主机安装 OpenCV，否则会返回 400。
   */
  verifyAligned: (file: File, originalFileId: number) => {
    const fd = new FormData()
    fd.set("file", file)
    fd.set("original_file_id", String(originalFileId))
    return apiFetch<WatermarkVerifyResponse>(
      "/api/v1/admin/watermark/verify-aligned",
      { method: "POST", body: fd },
    )
  },

  audit: (id: number) =>
    apiFetch<WatermarkHit>(`/api/v1/admin/watermark/audits/${id}`),

  /**
   * 明水印效果预览：在合成的渐变图上即时叠加水印，返回 PNG Blob。
   * 不依赖任何真实文件、不写盘；调用方拿到 Blob 后用 URL.createObjectURL 展示即可。
   */
  visiblePreview: async (req: {
    config: VisibleConfig
    username?: string
    user_id?: number
    ip?: string
    width?: number
    height?: number
  }): Promise<Blob> => {
    return postForBlob("/api/v1/admin/watermark/visible/preview", req)
  },

  /**
   * 固定文字水印预览：在合成渐变图上即时叠加固定文字，返回 PNG Blob。
   * 与访问者无关，故无需 username/uid/ip。
   */
  fixedPreview: async (req: {
    config: FixedConfig
    width?: number
    height?: number
  }): Promise<Blob> => {
    return postForBlob("/api/v1/admin/watermark/fixed/preview", req)
  },
}

// postForBlob 复用「带鉴权 POST JSON → 取二进制 Blob，失败时尽力解析 JSON 错误」逻辑。
async function postForBlob(path: string, body: unknown): Promise<Blob> {
  const headers: Record<string, string> = { "Content-Type": "application/json" }
  const tk = tokenStore.getAccess()
  if (tk) headers.Authorization = `Bearer ${tk}`
  const res = await fetch(`${API_BASE}${path}`, {
    method: "POST",
    headers,
    body: JSON.stringify(body),
  })
  if (!res.ok) {
    let msg = res.statusText
    try {
      const j = await res.clone().json()
      msg = j?.message || j?.msg || msg
    } catch {
      /* binary response on success path; ignore json failure */
    }
    throw new ApiError(msg, res.status)
  }
  return await res.blob()
}
