import * as React from "react"
import { useQuery } from "@tanstack/react-query"

import {
  systemSettingApi,
  type AppearanceSettings,
} from "~/lib/api/system-setting"
import { queryKeys } from "~/lib/query-keys"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"

// 把外观配置应用到 <html> 上的 CSS 变量。
// 这里采用"独立 --brand-* 变量"策略：不覆盖 shadcn 的 oklch 主题体系，
// 仅由 home.tsx 等明确消费这些变量的位置使用，零回归风险。
function applyToRoot(cfg: AppearanceSettings) {
  if (typeof document === "undefined") return
  const root = document.documentElement
  root.style.setProperty("--brand-primary", cfg.primary)
  root.style.setProperty("--brand-primary-hover", cfg.primary_hover)
  root.style.setProperty("--hero-grad-from", cfg.hero.gradient_from)
  root.style.setProperty("--hero-grad-via", cfg.hero.gradient_via)
  root.style.setProperty("--hero-grad-to", cfg.hero.gradient_to)
  root.style.setProperty("--hero-blob-a", cfg.hero.blob_a)
  root.style.setProperty("--hero-blob-b", cfg.hero.blob_b)
  // 取第一张作为 SSR / 无 JS 的 fallback；多图轮播由 <GlobalBackground /> 接管。
  const firstImage = cfg.hero.image_urls?.[0] || cfg.hero.image_url || ""
  const url =
    cfg.hero.mode === "image" && firstImage
      ? resolveFileUrl(firstImage)
      : ""
  root.style.setProperty(
    "--hero-bg-image",
    url ? `url("${url}")` : "none",
  )
  root.dataset.heroMode = cfg.hero.mode
  // 全站毛玻璃：开关 + 模糊半径 + 表面不透明度 + 饱和度。
  // 关闭态由 .glass 的 [data-glass="off"] 选择器退化到实色，CSS 变量保留供组件读取。
  const g = cfg.glass
  root.dataset.glass = g?.enabled ? "on" : "off"
  root.style.setProperty("--glass-blur", `${Math.max(0, Math.min(40, g?.blur ?? 0))}px`)
  root.style.setProperty(
    "--glass-opacity",
    String(Math.max(0.3, Math.min(1, g?.opacity ?? 1))),
  )
  root.style.setProperty(
    "--glass-saturate",
    `${Math.max(100, Math.min(200, g?.saturate ?? 100))}%`,
  )
}

// AppearanceLoader 在 root 顶层挂载，加载公开外观配置并注入 <html> 的 CSS 变量。
// 严禁在等待 API 返回前注入任何默认主题色：未加载完成时所有依赖 --brand-* 的元素
// 必须保持中性（无颜色）状态，避免出现写死的红色品牌色闪烁。
export function AppearanceLoader() {
  const { data } = useQuery({
    queryKey: queryKeys.settings.publicAppearance(),
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 60_000,
  })

  React.useEffect(() => {
    if (data) applyToRoot(data)
  }, [data])

  return null
}
