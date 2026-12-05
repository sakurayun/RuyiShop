import { reactRouter } from "@react-router/dev/vite"
import tailwindcss from "@tailwindcss/vite"
import { defineConfig } from "vite"
import path from "node:path"
import { fileURLToPath } from "node:url"

const __dirname = path.dirname(fileURLToPath(import.meta.url))

// dev server 默认转发后端 API；可用 PROXY_TARGET 环境变量覆盖（默认 :8080，与 backend
// config.dev.yaml 的 app.http_addr 对应）。
const PROXY_TARGET = process.env.PROXY_TARGET || "http://localhost:8080"

// Chrome DevTools 会自动探测 /.well-known/appspecific/com.chrome.devtools.json，
// react-router 没匹配会抛 "No route matches"。dev 期间用一个 vite 中间件直接 204 掉，
// 既不让请求进 react-router、也不污染日志。
function chromeDevtoolsWellKnownPlugin() {
  return {
    name: "pointshop-chrome-devtools-well-known",
    configureServer(server: any) {
      server.middlewares.use((req: any, res: any, next: any) => {
        if (
          req.url &&
          req.url.startsWith("/.well-known/appspecific/com.chrome.devtools.")
        ) {
          res.statusCode = 204
          res.end()
          return
        }
        next()
      })
    },
  }
}

export default defineConfig({
  plugins: [
    chromeDevtoolsWellKnownPlugin(),
    // 全站毛玻璃依赖标准 `backdrop-filter`。@tailwindcss/vite 的 build optimize
    // 会在当前版本中把它折成 webkit-only，导致 Chromium 生产环境 computed 为 none；
    // 关闭该预优化后仍由 Vite 负责最终 CSS 压缩。
    tailwindcss({ optimize: false }),
    reactRouter(),
  ],
  resolve: {
    // 与 tsconfig.json 中的 paths 保持一致："~/*" → "./app/*"
    // 注意：不要把 react/react-dom alias 到 node_modules 下的 CJS 文件
    // （jsx-runtime.js 里有 module.exports），浏览器会直接报 module is not defined。
    alias: {
      "~": path.resolve(__dirname, "app"),
    },
    // 强制全站共用同一份 React，避免嵌套依赖拆出两份实例
    dedupe: ["react", "react-dom"],
    // `resolve.tsconfigPaths` is provided by Bun's bundled vite+ runtime; the
    // upstream `vite` types don't declare it yet, hence the cast.
    tsconfigPaths: true,
  } as any,
  ssr: {
    // react-resizable-panels ships dual cjs/esm but Vite's SSR module runner
    // resolves it as CJS, which then can't satisfy named imports
    // (PanelResizeHandle, etc). Bundling it through Vite picks the ESM build.
    noExternal: ["react-resizable-panels"],
  },
  // 预构建那些"只在懒加载路由里出现"的依赖：Vite 启动只从入口扫描，发现不了
  // 仅被 code-split 路由 import 的库（如 dayjs、gsap 子路径插件、recharts 等），
  // 于是首次访问对应路由（如 /mall/leaderboard）才临时优化它们，导致正在请求中的
  // 旧依赖块返回 504 "Outdated Optimize Dep" → 整页 reload。把它们显式列入 include，
  // 启动时一次性预构建，之后路由跳转不再触发中途再优化。
  optimizeDeps: {
    // 不要扫整个 app/**：animate-ui 等死代码/自引用会拖垮扫描，并留下半截 chunk。
    // 以真实入口为准；懒路由依赖靠下面 include 兜底。
    entries: ["app/entry.client.tsx", "app/root.tsx", "app/routes.ts"],
    // 进入 /owner/menus 会拉 lytenyte；若运行中才预构建，容易打乱 react 的 CJS
    // interop 导出（require_react is not a function）。启动时一并 include。
    include: [
      "react",
      "react/jsx-runtime",
      "react/jsx-dev-runtime",
      "react-dom",
      "react-dom/client",
      "scheduler",
      "@1771technologies/lytenyte-core",
      "dayjs",
      "dayjs/plugin/utc",
      "gsap/Flip",
      "gsap/ScrollTrigger",
      "recharts",
      "xlsx",
      "vaul",
      "react-parallax-tilt",
      "@tanstack/react-table",
      "@tanstack/react-query",
      "@dnd-kit/core",
      "@dnd-kit/sortable",
      "@dnd-kit/modifiers",
      "@dnd-kit/utilities",
      "lucide-react",
      "sonner",
      "radix-ui",
    ],
  },
  // dev: 让前端代码用相对路径 `/api/...`，由 vite 转发到后端，避免硬编码 localhost:8080
  // 与浏览器跨域。生产构建（bun run build）不影响：API_BASE 默认 ""，运行时同源。
  server: {
    proxy: {
      "/api": { target: PROXY_TARGET, changeOrigin: true, secure: false },
      "/healthz": { target: PROXY_TARGET, changeOrigin: true, secure: false },
      "/swagger": { target: PROXY_TARGET, changeOrigin: true, secure: false },
      // 桌面应用内嵌的人机验证页由后端直接输出（不是 SPA 路由）。
      "/app/captcha": { target: PROXY_TARGET, changeOrigin: true, secure: false },
      "/ws": {
        target: PROXY_TARGET,
        changeOrigin: true,
        secure: false,
        ws: true,
      },
    },
  },
})
