import type { Config } from "@react-router/dev/config"

export default {
  // 纯 SPA：构建产物输出到 build/client/，由 Go 后端 embed.FS 直接 serve。
  // 所有路由都通过 useQuery 走客户端取数，关闭 SSR 零成本。
  ssr: false,
} satisfies Config
