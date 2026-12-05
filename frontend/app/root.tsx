import {
  Links,
  Meta,
  Outlet,
  Scripts,
  ScrollRestoration,
  isRouteErrorResponse,
} from "react-router"
import * as React from "react"

import type { Route } from "./+types/root"
import "./app.css"
import { AuthProvider } from "~/lib/auth"
import { ShopProvider } from "~/lib/shop-context"
import { TooltipProvider } from "~/components/ui/tooltip"
import { ProfileSetupGate } from "~/components/profile-setup-gate"
import { RightPanelProvider } from "~/components/right-panel/right-panel-provider"
import { RightPanelHost } from "~/components/right-panel/right-panel-host"
import { CartProvider } from "~/components/cart-context"
import { QueryProvider } from "~/lib/query-client"
import { Toaster } from "~/components/ui/sonner"
import { ConfirmProvider } from "~/components/confirm-dialog"
import { RealtimeProvider } from "~/lib/realtime"
import { AnnouncementPopupHost } from "~/components/announcement-popup-host"
import { AppearanceLoader } from "~/components/appearance-loader"
import { SiteIdentity } from "~/components/site-identity"
import { BackgroundCarouselProvider } from "~/components/global-background"
import { PageWatermark } from "~/components/page-watermark"
import { NavigationFeedback } from "~/components/navigation-feedback"
import { PublicSiteFooter } from "~/components/site-footer"

export function Layout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="zh-CN" suppressHydrationWarning>
      <head>
        <meta charSet="utf-8" />
        <meta name="viewport" content="width=device-width, initial-scale=1" />
        <meta name="referrer" content="no-referrer" />
        <link rel="icon" type="image/png" href="/logo-rounded.png" />
        <link rel="apple-touch-icon" href="/logo-rounded.png" />
        <Meta />
        <Links />
        {/* 在 hydration 之前同步应用主题，避免刷新后浅色闪现 */}
        <script
          dangerouslySetInnerHTML={{
            __html: `(function(){try{var t=localStorage.getItem("theme");if(t!=="light"&&t!=="dark"){t=window.matchMedia("(prefers-color-scheme: dark)").matches?"dark":"light";}if(t==="dark")document.documentElement.classList.add("dark");}catch(e){}})();`,
          }}
        />
      </head>
      <body className="antialiased">
        {children}
        <Toaster />
        <ScrollRestoration />
        <Scripts />
      </body>
    </html>
  )
}

export default function App() {
  return (
    <QueryProvider>
      {/* 跳转进度条 + 目标页代码预加载：点击后不再「卡住等加载」 */}
      <NavigationFeedback />
      <AppearanceLoader />
      <SiteIdentity />
      <BackgroundCarouselProvider>
        <AuthProvider>
          {/* 资料未完善时顶回引导页；挂在路由之上，省得每个页面各写一遍守卫 */}
          <ProfileSetupGate />
          <ShopProvider>
            {/* 全站盲水印：防截图溯源，挂在 AuthProvider 内可读取登录态 */}
            <PageWatermark />
            <RealtimeProvider>
              <TooltipProvider>
                <ConfirmProvider>
                  <CartProvider>
                    <RightPanelProvider>
                      <div
                        className="flex min-h-svh w-full"
                        style={
                          {
                            "--header-height": "calc(var(--spacing) * 12)",
                          } as React.CSSProperties
                        }
                      >
                        <div className="flex min-w-0 flex-1 flex-col">
                          <Outlet />
                          <PublicSiteFooter />
                        </div>
                        <RightPanelHost />
                      </div>
                      <AnnouncementPopupHost />
                    </RightPanelProvider>
                  </CartProvider>
                </ConfirmProvider>
              </TooltipProvider>
            </RealtimeProvider>
          </ShopProvider>
        </AuthProvider>
      </BackgroundCarouselProvider>
    </QueryProvider>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  let message = "出错了"
  let details = "发生了意外错误。"
  let stack: string | undefined

  if (isRouteErrorResponse(error)) {
    message = error.status === 404 ? "404" : "错误"
    details =
      error.status === 404 ? "请求的页面不存在。" : error.statusText || details
  } else if (import.meta.env.DEV && error && error instanceof Error) {
    details = error.message
    stack = error.stack
  }

  return (
    <main className="container mx-auto p-4 pt-16">
      <h1>{message}</h1>
      <p>{details}</p>
      {stack && (
        <pre className="w-full overflow-x-auto p-4">
          <code>{stack}</code>
        </pre>
      )}
    </main>
  )
}
