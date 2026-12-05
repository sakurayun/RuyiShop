import * as React from "react"
import { Link } from "react-router"
import { useQuery } from "@tanstack/react-query"
import { useInView, useReducedMotion } from "motion/react"
import { gsap } from "gsap"
import {
  ArrowRightIcon,
  ChevronRightIcon,
  GiftIcon,
  ScrollTextIcon,
  ShoppingBagIcon,
  SparklesIcon,
  StoreIcon,
  WalletIcon,
} from "lucide-react"

import { Skeleton } from "~/components/ui/skeleton"
import { useAuth } from "~/lib/auth"
import { cn } from "~/lib/utils"
import { productApi } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { productPath } from "~/lib/shop-paths"
import { systemSettingApi } from "~/lib/api/system-setting"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import ShutterText from "~/components/ui/shutter-text"
import { formatAmount, currencyLabel } from "~/lib/currency"
import { ShopIdentity } from "~/components/mall/shop-identity"

// SSR 安全：服务端无 DOM，layout 阶段的隐藏 / 时间线只能在客户端跑，
// 否则首屏 HTML 会带着初始隐藏态输出（不利于无 JS / SEO）。
const useIsomorphicLayoutEffect =
  typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect

// ===== 共享数据 hook：同 queryKey → 跨组件去重，统计带不产生额外网络请求 =====
function useFeaturedProductsQuery() {
  return useQuery({
    queryKey: queryKeys.products.publicList({ page: 1, size: 8, _home: 1 }),
    queryFn: () => productApi.publicList({ page: 1, size: 8 }),
  })
}
export default function Home() {
  const { user } = useAuth()
  const appearanceQuery = useQuery({
    queryKey: queryKeys.settings.publicAppearance(),
    queryFn: () => systemSettingApi.getPublicAppearance(),
    staleTime: 60_000,
  })
  const shopName =
    appearanceQuery.data?.profile?.anchor_name?.trim() || "PointShop"
  return (
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-10 px-4 py-8 md:gap-14 md:px-8 md:py-12">
      <PageStyles />
      <Hero shopName={shopName} userName={user?.nickname || user?.username || null} />
      <QuickActions loggedIn={!!user} />
      <StatStrip />
      <FeaturedProducts />
      <FooterAbout shopName={shopName} />
    </div>
  )
}

function PageStyles() {
  return (
    <style>{`
      /* =========================================================================
         /home 视觉系统 —— 双轨配色 ·「光韵色块 Aurora Colorblock」
         · 品牌轨（铁律）：--brand-primary / --brand-primary-hover 由后端注入，
           仅用于 CTA / 价格 / 直播徽标 / 品牌词。绝不硬编码红色。
         · 装饰轨：一套【有意的、固定的】六族多色系统（金/蓝/紫/薄荷/珊瑚/青），
           逐区稳定分配、冷暖成节奏，明暗双版，全部收口为 CSS 变量，组件只引用变量
           → 可 grep 审计、零散落 hex。
         注意：/home 渲染在 mall 壳的白色面板 (bg-background) 内，而非叠在 Hero 大图上，
         故一律不用 .glass-soft（开启毛玻璃时 app.css 的
         [data-glass=on] .glass-soft * { color:var(--foreground) } 会覆盖手写多彩文字色）。
         改用实色 bg-canvas / bg-surface + 装饰浅底，零兼容风险。
         入场动效：分区用 IntersectionObserver（motion/react useInView）触发 CSS 错落，
         Hero 用 gsap.context 挂载即播时间线 —— 均规避页面在 main.overflow-y-auto 嵌套
         滚动容器内、ScrollTrigger 绑 window 失效的坑。
         ========================================================================= */
      :root {
        --deco-gold-a: #fff7e6;  --deco-gold-b: #ffe7b8;  --deco-gold-text: #a0660a;  --deco-gold-accent: #e0a338;
        --deco-azure-a: #eef6ff; --deco-azure-b: #d4e8ff; --deco-azure-text: #1d4fa3; --deco-azure-accent: #3b82f6;
        --deco-iris-a: #f0f1ff;  --deco-iris-b: #dadcff;  --deco-iris-text: #4a4ed1;  --deco-iris-accent: #7c7cff;
        --deco-mint-a: #f0fdf4;  --deco-mint-b: #dcfce7;  --deco-mint-text: #15803d;  --deco-mint-accent: #34c08a;
        /* 珊瑚 coral —— Products 新品徽标（暖、偏橙，绝不撞品牌红） */
        --deco-coral-a: #fff1ee; --deco-coral-b: #ffd9cf; --deco-coral-text: #b5451f; --deco-coral-accent: #f4794e;
        /* 青 teal —— GuardGifts 往期回顾（冷静收藏感） */
        --deco-teal-a: #ecfdfa;  --deco-teal-b: #cbf3ea;  --deco-teal-text: #0f766e;  --deco-teal-accent: #16b8a6;
      }
      .dark {
        --deco-gold-a: #241a06;  --deco-gold-b: #1a1304;  --deco-gold-text: #f3c463;  --deco-gold-accent: #d49b3a;
        --deco-azure-a: #0a1626; --deco-azure-b: #06101c; --deco-azure-text: #7fb1ff; --deco-azure-accent: #4f93e6;
        --deco-iris-a: #0e0f24;  --deco-iris-b: #08091a;  --deco-iris-text: #9c9fff;  --deco-iris-accent: #7d80f0;
        --deco-mint-a: #051f0f;  --deco-mint-b: #031a0a;  --deco-mint-text: #86efac;  --deco-mint-accent: #2fae7d;
        --deco-coral-a: #2a1108; --deco-coral-b: #1d0b04; --deco-coral-text: #ffae8c; --deco-coral-accent: #e0703f;
        --deco-teal-a: #04201d;  --deco-teal-b: #031815;  --deco-teal-text: #6ee7d6;  --deco-teal-accent: #15a594;
      }

      @keyframes home-pulse-dot {
        0%, 100% { opacity: 1; transform: scale(1); }
        50%      { opacity: 0.55; transform: scale(0.85); }
      }
      .home-live-dot { animation: home-pulse-dot 1.4s ease-in-out infinite; }

      /* Hero 区只用渐变（背景图改为铺在外层 PublicShell 上），避免双层背景图叠加。 */
      .home-hero {
        background-image:
          linear-gradient(135deg,
            var(--hero-grad-from),
            var(--hero-grad-via),
            var(--hero-grad-to));
        background-size: cover;
        background-position: center;
        transition:
          background-color 280ms cubic-bezier(0.22,1,0.36,1),
          background-image 280ms cubic-bezier(0.22,1,0.36,1);
      }
      .dark .home-hero {
        background-image:
          linear-gradient(135deg,
            color-mix(in oklab, var(--brand-primary) 16%, #0c0708),
            color-mix(in oklab, var(--brand-primary) 8%, #08060a),
            color-mix(in oklab, var(--brand-primary) 4%, #050405));
      }
      /* 角落柔光：两枚品牌色光晕（沿用后端 --hero-blob-a/b）+ 两枚装饰色光晕（紫/金），
         共同织出"多彩但不喧闹"的氛围。由 Hero 挂载时间线编排入场（data-hero=orb），不常驻脉冲。 */
      .home-hero-blob-a {
        background-color: color-mix(in oklab, var(--hero-blob-a) 15%, transparent);
        transition: background-color 280ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-hero-blob-b {
        background-color: color-mix(in oklab, var(--hero-blob-b) 12%, transparent);
        transition: background-color 280ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-hero-orb-iris {
        background-color: color-mix(in oklab, var(--deco-iris-accent) 16%, transparent);
        transition: background-color 280ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-hero-orb-gold {
        background-color: color-mix(in oklab, var(--deco-gold-accent) 14%, transparent);
        transition: background-color 280ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-brand { color: var(--brand-primary); transition: color 240ms cubic-bezier(0.22,1,0.36,1); }
      .home-cta {
        background-color: var(--brand-primary);
        box-shadow: 0 8px 20px -8px color-mix(in oklab, var(--brand-primary) 55%, transparent);
        transition:
          background-color 200ms cubic-bezier(0.22,1,0.36,1),
          box-shadow 200ms cubic-bezier(0.22,1,0.36,1),
          transform 150ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-cta:hover {
        background-color: var(--brand-primary-hover);
        box-shadow: 0 10px 24px -8px color-mix(in oklab, var(--brand-primary) 70%, transparent);
      }
      .home-cta:active { transform: scale(0.97); }

      /* 商城首砖：品牌色入口（沿用现有品牌色 tile 语言），accent = 品牌色 */
      .home-quick-shop {
        --deco-accent: var(--brand-primary);
        background-image: linear-gradient(135deg,
          color-mix(in oklab, var(--brand-primary) 8%, white),
          color-mix(in oklab, var(--brand-primary) 18%, white));
        color: var(--brand-primary-hover);
        transition: background-image 280ms cubic-bezier(0.22,1,0.36,1), color 240ms cubic-bezier(0.22,1,0.36,1);
      }
      .dark .home-quick-shop {
        background-image: linear-gradient(135deg,
          color-mix(in oklab, var(--brand-primary) 14%, #0c0708),
          color-mix(in oklab, var(--brand-primary) 6%, #0a0506));
        color: color-mix(in oklab, var(--brand-primary) 70%, white);
      }

      /* 装饰多色 tile：金/蓝/紫/珊瑚/青。每类暴露局部 --deco-accent 供内部色点 / chevron / 高光使用。 */
      .deco-gold, .deco-azure, .deco-iris, .deco-coral, .deco-teal {
        transition: background-image 280ms cubic-bezier(0.22,1,0.36,1), color 240ms cubic-bezier(0.22,1,0.36,1);
      }
      .deco-gold  { --deco-accent: var(--deco-gold-accent);  background-image: linear-gradient(135deg, var(--deco-gold-a),  var(--deco-gold-b));  color: var(--deco-gold-text); }
      .deco-azure { --deco-accent: var(--deco-azure-accent); background-image: linear-gradient(135deg, var(--deco-azure-a), var(--deco-azure-b)); color: var(--deco-azure-text); }
      .deco-iris  { --deco-accent: var(--deco-iris-accent);  background-image: linear-gradient(135deg, var(--deco-iris-a),  var(--deco-iris-b));  color: var(--deco-iris-text); }
      .deco-coral { --deco-accent: var(--deco-coral-accent); background-image: linear-gradient(135deg, var(--deco-coral-a), var(--deco-coral-b)); color: var(--deco-coral-text); }
      .deco-teal  { --deco-accent: var(--deco-teal-accent);  background-image: linear-gradient(135deg, var(--deco-teal-a),  var(--deco-teal-b));  color: var(--deco-teal-text); }

      /* 快捷砖图标盒：同色相内描边，让每砖图标染上自己的色相。 */
      .home-quick-icon {
        box-shadow: inset 0 0 0 1px color-mix(in oklab, var(--deco-accent) 28%, transparent);
      }
      /* 快捷砖指针高光：跟随 --mx/--my（由 pointer 事件直写 DOM，不经 React state）。 */
      .home-quick-spotlight {
        opacity: 0;
        background: radial-gradient(16rem 16rem at var(--mx, 50%) var(--my, 50%),
          color-mix(in oklab, var(--deco-accent) 26%, transparent), transparent 60%);
        mix-blend-mode: soft-light;
        transition: opacity 240ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-quick-tile:hover .home-quick-spotlight { opacity: 1; }

      /* GuardGifts 往期回顾：整区青 teal 浅底（仅背景，不强制文字色，文字仍走各自语义色）。 */
      .home-guard-band {
        background-image: linear-gradient(120deg,
          var(--deco-teal-a),
          color-mix(in oklab, var(--deco-teal-b) 60%, var(--deco-teal-a)));
        transition: background-image 280ms cubic-bezier(0.22,1,0.36,1);
      }

      /* 底部"关于"模组：薄荷装饰浅底 + 一枚右上薄荷光晕，与 Hero 暖色开场形成冷收尾闭环。 */
      .home-footer {
        position: relative;
        overflow: hidden;
        background-image: linear-gradient(120deg, var(--deco-mint-a), color-mix(in oklab, var(--deco-mint-b) 60%, var(--deco-mint-a)));
        transition: background-image 280ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-footer::before {
        content: "";
        position: absolute;
        inset: 0;
        z-index: 0;
        pointer-events: none;
        background: radial-gradient(22rem 18rem at 100% 0%,
          color-mix(in oklab, var(--deco-mint-accent) 14%, transparent), transparent 70%);
      }

      .home-live-badge {
        background-color: color-mix(in oklab, var(--brand-primary) 10%, transparent);
        color: var(--brand-primary);
        transition: background-color 240ms cubic-bezier(0.22,1,0.36,1), color 240ms cubic-bezier(0.22,1,0.36,1);
      }
      .home-live-badge .home-live-dot { fill: var(--brand-primary); color: var(--brand-primary); }

      /* 统一卡片材质：悬停轻抬升 + 柔和三层阴影（避免硬边，不用 shadow-lg），按下回弹。
         单一来源，避免与 Tailwind transform 工具类相互覆盖。 */
      .home-card {
        transition:
          transform 200ms cubic-bezier(0.22,1,0.36,1),
          box-shadow 200ms cubic-bezier(0.22,1,0.36,1);
        will-change: transform;
      }
      .home-card:hover {
        transform: translateY(-2px);
        box-shadow:
          0 1px 0 rgba(0,0,0,0.04),
          0 10px 24px -12px rgba(0,0,0,0.18),
          0 4px 10px -6px rgba(0,0,0,0.10);
      }
      .home-card:active { transform: translateY(-1px) scale(0.985); }
      .dark .home-card:hover {
        box-shadow:
          0 1px 0 rgba(0,0,0,0.40),
          0 12px 28px -12px rgba(0,0,0,0.55),
          0 4px 10px -6px rgba(0,0,0,0.40);
      }

      /* 封面缩放：hover 放大，reduced-motion 下整体关闭（见底部媒体查询）。 */
      .home-cover-zoom {
        transition: transform 300ms cubic-bezier(0.22,1,0.36,1);
        will-change: transform;
      }

      /* 分区入场：IntersectionObserver（useInView）给容器加 .is-in，子项 [data-reveal] 按
         --ri 错落浮入。.is-armed 仅在客户端挂载后加上 → SSR / 无 JS 时内容始终可见（不回归）。 */
      .home-reveal.is-armed [data-reveal] {
        opacity: 0;
        transform: translateY(16px);
        transition:
          opacity 520ms cubic-bezier(0.22,1,0.36,1),
          transform 520ms cubic-bezier(0.22,1,0.36,1);
        transition-delay: calc(var(--ri, 0) * 65ms);
        will-change: opacity, transform;
      }
      .home-reveal.is-armed.is-in [data-reveal] {
        opacity: 1;
        transform: none;
      }

      @media (prefers-reduced-motion: reduce) {
        .home-live-dot { animation: none !important; }
        .home-hero, .home-hero-blob-a, .home-hero-blob-b,
        .home-hero-orb-iris, .home-hero-orb-gold,
        .home-brand, .home-cta, .home-quick-shop,
        .deco-gold, .deco-azure, .deco-iris, .deco-coral, .deco-teal,
        .home-guard-band, .home-quick-icon, .home-footer,
        .home-live-badge, .home-card {
          transition: none !important;
        }
        .home-card:hover, .home-card:active { transform: none !important; }
        .home-quick-spotlight { display: none !important; }
        .home-cover-zoom { transition: none !important; }
        .group:hover .home-cover-zoom { transform: none !important; }
        .home-reveal.is-armed [data-reveal] {
          opacity: 1 !important;
          transform: none !important;
          transition: none !important;
        }
      }
    `}</style>
  )
}

// ===== 分区入场容器：单 IntersectionObserver 触发 CSS 错落（对嵌套滚动透明、SSR 安全） =====
function RevealGroup({
  children,
  className,
  as = "section",
  amount = 0.18,
  ...rest
}: {
  children: React.ReactNode
  className?: string
  as?: "section" | "div"
  amount?: number
} & React.HTMLAttributes<HTMLElement>) {
  const ref = React.useRef<HTMLElement>(null)
  const inView = useInView(ref, { once: true, amount })
  const [armed, setArmed] = React.useState(false)
  // 挂载后（仅客户端、paint 前）才"武装"隐藏态：SSR / 无 JS 时内容保持可见。
  useIsomorphicLayoutEffect(() => setArmed(true), [])
  return React.createElement(
    as,
    {
      ref,
      className: cn("home-reveal", armed && "is-armed", inView && "is-in", className),
      ...rest,
    },
    children,
  )
}

const revealVar = (i: number) => ({ ["--ri"]: i }) as React.CSSProperties

// 指针高光：纯 DOM 写 CSS 变量，不触发 React 渲染（性能 + 不持有连续值 state）。
function onSpotlightMove(e: React.PointerEvent<HTMLElement>) {
  const el = e.currentTarget
  const r = el.getBoundingClientRect()
  el.style.setProperty("--mx", `${((e.clientX - r.left) / r.width) * 100}%`)
  el.style.setProperty("--my", `${((e.clientY - r.top) / r.height) * 100}%`)
}
function onSpotlightLeave(e: React.PointerEvent<HTMLElement>) {
  e.currentTarget.style.removeProperty("--mx")
  e.currentTarget.style.removeProperty("--my")
}

// Hero 挂载即播时间线（非滚动驱动 → 无 scroller 之忧；reduced-motion 留空分支保持静态可见）。
function useHeroIntro(scopeRef: React.RefObject<HTMLElement | null>) {
  useIsomorphicLayoutEffect(() => {
    const scope = scopeRef.current
    if (!scope) return
    const ctx = gsap.context(() => {
      const mm = gsap.matchMedia()
      mm.add("(prefers-reduced-motion: no-preference)", () => {
        const q = gsap.utils.selector(scope)
        const tl = gsap.timeline({ defaults: { ease: "power3.out" } })
        tl.from(q('[data-hero="orb"]'), { autoAlpha: 0, scale: 0.8, duration: 0.9, stagger: 0.12 }, 0)
          .from(q('[data-hero="badge"]'), { y: 12, autoAlpha: 0, duration: 0.5 }, "-=0.5")
          .from(q('[data-hero="title"]'), { y: 22, autoAlpha: 0, duration: 0.6, ease: "back.out(1.4)" }, "-=0.3")
          .from(q('[data-hero="sub"]'), { y: 14, autoAlpha: 0, duration: 0.5 }, "-=0.35")
          .from(q('[data-hero="cta"]'), { y: 14, autoAlpha: 0, duration: 0.5, stagger: 0.08 }, "-=0.3")
      })
    }, scope)
    return () => ctx.revert()
  }, [])
}

function Hero({ shopName, userName }: { shopName: string; userName: string | null }) {
  const ref = React.useRef<HTMLElement>(null)
  useHeroIntro(ref)
  return (
    <section
      ref={ref}
      className="home-hero relative overflow-hidden rounded-3xl px-6 py-10 md:px-12 md:py-14"
      aria-labelledby="home-hero-title"
    >
      {/* 角落柔光：品牌色 + 装饰色（紫/金）四枚光晕，铺出多彩氛围；由时间线编排入场一次。 */}
      <div aria-hidden data-hero="orb" className="home-hero-blob-a pointer-events-none absolute -right-20 -top-20 size-72 rounded-full blur-3xl" />
      <div aria-hidden data-hero="orb" className="home-hero-blob-b pointer-events-none absolute -bottom-24 -left-16 size-72 rounded-full blur-3xl" />
      <div aria-hidden data-hero="orb" className="home-hero-orb-iris pointer-events-none absolute -top-10 left-1/3 size-56 rounded-full blur-3xl" />
      <div aria-hidden data-hero="orb" className="home-hero-orb-gold pointer-events-none absolute -bottom-16 right-1/4 size-48 rounded-full blur-3xl" />
      <div className="relative flex flex-col gap-6">
        <div data-hero="badge" className="home-brand inline-flex w-fit items-center gap-2 rounded-full bg-background/70 px-3 py-1 text-xs font-medium backdrop-blur-sm">
          <SparklesIcon className="size-3.5" aria-hidden />
          积分商城
        </div>
        <h1
          id="home-hero-title"
          data-hero="title"
          className="max-w-2xl text-balance text-3xl font-semibold tracking-tight text-foreground md:text-5xl"
        >
          {userName ? (
            <>
              欢迎回来，<span className="home-brand">{userName}</span>
            </>
          ) : (
            <>
              你好，欢迎来到 <span className="home-brand">{shopName}</span>
            </>
          )}
        </h1>
        <p data-hero="sub" className="max-w-xl text-pretty text-sm leading-relaxed text-muted-foreground md:text-base">
          用积分换好物。浏览商品、管理钱包与订单，从这里进入商城。
        </p>
        <div className="flex flex-wrap items-center gap-3 pt-2">
          <Link
            to="/"
            data-hero="cta"
            className="home-cta group inline-flex h-11 items-center gap-2 rounded-full px-5 text-sm font-medium text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/60 focus-visible:ring-offset-2 focus-visible:ring-offset-background"
          >
            <StoreIcon className="size-4" aria-hidden />
            进入商城
            <ArrowRightIcon className="size-4 transition-transform duration-200 group-hover:translate-x-0.5" aria-hidden />
          </Link>
          {!userName && (
            <Link
              to="/login"
              data-hero="cta"
              className="group inline-flex h-11 items-center px-3 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
            >
              登录领取积分
              <ChevronRightIcon className="size-4 transition-transform duration-200 group-hover:translate-x-0.5" aria-hidden />
            </Link>
          )}
        </div>
      </div>
    </section>
  )
}

type QuickAction = {
  to: string
  label: string
  desc: string
  icon: React.ReactElement<{ className?: string }>
  tone: string // 装饰色 class：home-quick-shop / deco-gold / deco-azure / deco-iris
  wide?: boolean // md+ 占两列，构成不对称 Bento
}

function QuickActions({ loggedIn }: { loggedIn: boolean }) {
  const items: QuickAction[] = [
    {
      to: "/",
      label: "逛商城",
      desc: "全部商品 · 分类浏览",
      icon: <ShoppingBagIcon className="size-5" aria-hidden />,
      tone: "home-quick-shop",
      wide: true,
    },
    {
      to: loggedIn ? "/wallet" : "/login",
      label: "我的钱包",
      desc: "积分余额 · 流水",
      icon: <WalletIcon className="size-5" aria-hidden />,
      tone: "deco-gold",
    },
    {
      to: loggedIn ? "/orders" : "/login",
      label: "我的订单",
      desc: "订单 · 物流追踪",
      icon: <ScrollTextIcon className="size-5" aria-hidden />,
      tone: "deco-azure",
    },
  ]
  return (
    <RevealGroup className="flex flex-col gap-4" aria-labelledby="home-quick-title">
      <div data-reveal style={revealVar(0)}>
        <SectionHeader id="home-quick-title" title="快捷入口" subtitle="一键直达常用功能" />
      </div>
      {/* 不对称 Bento：移动端 2×2；md+ 三列两行，首砖(商城)与末砖(直播)各占两列，
          形成 [宽-窄] / [窄-宽] 的风车式节奏，无空格。 */}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 md:gap-4">
        {items.map((it, i) => (
          <Link
            key={it.to + it.label}
            to={it.to}
            aria-label={`${it.label} - ${it.desc}`}
            data-reveal
            style={revealVar(i + 1)}
            onPointerMove={onSpotlightMove}
            onPointerLeave={onSpotlightLeave}
            className={cn(
              "home-card home-quick-tile group relative flex min-h-[9rem] flex-col justify-between gap-3 overflow-hidden rounded-2xl p-4 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background md:min-h-[10rem] md:p-5",
              it.tone,
              it.wide && "md:col-span-2",
            )}
          >
            {/* 指针高光（底层） */}
            <span aria-hidden className="home-quick-spotlight pointer-events-none absolute inset-0 z-0" />
            {/* 巨型半透明水印图标（底层，复用本砖图标，零新图标族） */}
            <span aria-hidden className="pointer-events-none absolute -bottom-5 -right-4 z-0" style={{ color: "var(--deco-accent)", opacity: 0.08 }}>
              {React.cloneElement(it.icon, { className: "size-24" })}
            </span>
            {/* 内容（上层 z-10） */}
            <span className="home-quick-icon relative z-10 flex size-11 items-center justify-center rounded-2xl bg-background/70 text-[var(--deco-accent)]">
              {it.icon}
            </span>
            <span className="relative z-10 flex flex-col gap-0.5">
              <span className="text-base font-semibold tracking-tight">{it.label}</span>
              <span className="text-xs opacity-80">{it.desc}</span>
            </span>
            <ChevronRightIcon
              className="absolute right-3 top-3 z-10 size-4 opacity-50 transition-transform duration-200 group-hover:translate-x-0.5 group-hover:opacity-90"
              aria-hidden
            />
          </Link>
        ))}
      </div>
    </RevealGroup>
  )
}

// 真实数据计数带：商品总数 / 近 7 天直播场次 / 往期礼物期数。全部来自共享 query（去重，零额外请求）。
function StatStrip() {
  const productsQuery = useFeaturedProductsQuery()

  const ref = React.useRef<HTMLDivElement>(null)
  const inView = useInView(ref, { once: true, amount: 0.4 })
  const reduce = useReducedMotion()
  const [armed, setArmed] = React.useState(false)
  useIsomorphicLayoutEffect(() => setArmed(true), [])

  const pending = productsQuery.isPending

  if (pending) {
    return (
      <div className="grid grid-cols-3 gap-3 md:gap-4">
        {Array.from({ length: 3 }).map((_, i) => (
          <Skeleton key={i} className="h-24 w-full rounded-2xl md:h-28" />
        ))}
      </div>
    )
  }

  const productCount = productsQuery.data?.total ?? null

  type Stat = {
    key: string
    value: number
    label: string
    unit: string
    tone: string
    icon: React.ReactNode
  }
  const stats: Stat[] = [
    { key: "products", value: productCount ?? 0, label: "在售好物", unit: "件", tone: "deco-azure", icon: <ShoppingBagIcon className="size-4" aria-hidden /> },
  ].filter((s) => s.value > 0)

  // 全为 0 / 缺失（如全新店铺）则不渲染整带，避免出现一排冷清的 0。
  if (stats.length === 0) return null

  return (
    <div
      ref={ref}
      className={cn(
        "home-reveal grid gap-3 md:gap-4",
        armed && "is-armed",
        inView && "is-in",
        stats.length === 2 ? "grid-cols-2" : "grid-cols-3",
      )}
      aria-label="商城概览"
    >
      {stats.map((s, i) => (
        <StatCell
          key={s.key}
          index={i}
          tone={s.tone}
          value={s.value}
          label={s.label}
          unit={s.unit}
          icon={s.icon}
          active={inView || !!reduce}
          reduce={!!reduce}
        />
      ))}
    </div>
  )
}

// rAF 计数：从 0 缓动到目标（easeOutCubic）。reduced-motion / 非正值 → 直接显终值。
function useCountUp(target: number, active: boolean, reduce: boolean) {
  const [n, setN] = React.useState(0)
  React.useEffect(() => {
    if (!active) return
    if (reduce || !Number.isFinite(target) || target <= 0) {
      setN(target > 0 ? Math.round(target) : 0)
      return
    }
    let raf = 0
    const start = performance.now()
    const dur = Math.min(1100, 450 + target * 16)
    const ease = (t: number) => 1 - Math.pow(1 - t, 3)
    const tick = (now: number) => {
      const t = Math.min(1, (now - start) / dur)
      setN(Math.round(ease(t) * target))
      if (t < 1) raf = requestAnimationFrame(tick)
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [target, active, reduce])
  return n
}

function StatCell({
  index,
  tone,
  value,
  label,
  unit,
  icon,
  active,
  reduce,
}: {
  index: number
  tone: string
  value: number
  label: string
  unit: string
  icon: React.ReactNode
  active: boolean
  reduce: boolean
}) {
  const n = useCountUp(value, active, reduce)
  return (
    <div
      data-reveal
      style={revealVar(index)}
      className={cn("flex flex-col gap-2 rounded-2xl p-4 md:p-5", tone)}
    >
      <div className="flex items-center gap-2">
        <span className="home-quick-icon grid size-8 shrink-0 place-items-center rounded-xl bg-background/70 text-[var(--deco-accent)]">
          {icon}
        </span>
        <span className="truncate text-xs font-medium opacity-80">{label}</span>
      </div>
      <div className="flex items-baseline gap-1">
        <span className="text-3xl font-bold leading-none tabular-nums md:text-4xl">{n}</span>
        <span className="text-sm font-medium opacity-70">{unit}</span>
      </div>
    </div>
  )
}

function FeaturedProducts() {
  const productsQuery = useFeaturedProductsQuery()
  const items = productsQuery.data?.items ?? []

  const isNew = (createdAt?: string) =>
    !!createdAt && Date.now() - new Date(createdAt).getTime() < 30 * 86400000

  return (
    <RevealGroup className="flex flex-col gap-4" aria-labelledby="home-products-title">
      <div data-reveal style={revealVar(0)}>
        <SectionHeader
          id="home-products-title"
          title="热门商品"
          subtitle="精选好物，用积分带回家"
          actionTo="/"
          actionLabel="进入商城"
        />
      </div>
      {productsQuery.isPending ? (
        <div className="grid grid-cols-2 gap-3 md:grid-cols-3 lg:grid-cols-4">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-56 w-full rounded-2xl" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <EmptyTile
          icon={<GiftIcon className="size-6 text-muted-foreground" aria-hidden />}
          title="暂无在售商品"
          desc="新品正在路上，敬请期待"
          to="/"
          cta="去商城逛逛"
        />
      ) : (
        <div className="grid grid-cols-2 gap-3 md:grid-cols-3 lg:grid-cols-4">
          {items.slice(0, 8).map((p, i) => {
            const cover = resolveFileUrl(p.cover_url)
            const fresh = isNew(p.created_at)
            const lowStock =
              typeof p.available_stock === "number" &&
              p.available_stock > 0 &&
              p.available_stock <= 5
            return (
              <Link
                key={p.id}
                to={productPath(p.code, p.merchant_code)}
                aria-label={`${p.name}${p.subtitle ? ` · ${p.subtitle}` : ""}`}
                data-reveal
                style={revealVar(i + 1)}
                className="home-card group flex flex-col gap-2 overflow-hidden rounded-2xl bg-canvas p-2.5 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
              >
                <div className="relative aspect-video w-full overflow-hidden rounded-xl bg-muted">
                  {fresh && (
                    <span className="deco-coral absolute left-2 top-2 z-10 inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-semibold shadow-sm">
                      <SparklesIcon className="size-3" aria-hidden />
                      新品
                    </span>
                  )}
                  {cover ? (
                    <AuthImage
                      src={cover}
                      alt={p.name}
                      loading="lazy"
                      decoding="async"
                      className="home-cover-zoom size-full object-cover outline outline-1 -outline-offset-1 outline-black/10 group-hover:scale-[1.03] dark:outline-white/10"
                      wrapperClassName="size-full"
                    />
                  ) : (
                    <div
                      aria-hidden
                      className="flex size-full items-center justify-center"
                    >
                      <ShutterText
                        text="NO COVER"
                        trigger="scroll"
                        className="text-2xl tracking-widest"
                      />
                    </div>
                  )}
                </div>
                <div className="flex min-w-0 flex-col gap-0.5 px-1 pb-0.5">
                  <h3 className="truncate text-sm font-medium tracking-tight">
                    {p.name}
                  </h3>
                  {p.subtitle ? (
                    <p className="truncate text-[11px] text-muted-foreground">
                      {p.subtitle}
                    </p>
                  ) : (
                    <span className="text-[11px] text-muted-foreground/0">·</span>
                  )}
                  {p.merchant_name ? (
                    <ShopIdentity
                      surface="mall"
                      code={p.merchant_code}
                      name={p.merchant_name}
                      logoUrl={p.merchant_logo_url}
                      size="sm"
                      embedded
                    />
                  ) : null}
                  {p.min_price && (
                    <div className="mt-0.5 flex items-baseline gap-1 tabular-nums">
                      <span className="text-sm font-semibold text-[var(--brand-primary)]">
                        {formatAmount(p.min_price)}
                      </span>
                      <span className="text-sm font-semibold text-[var(--brand-primary)]">
                        {currencyLabel(p.min_price_currency)}
                      </span>
                      <span className="text-[10px] text-muted-foreground">起</span>
                      {lowStock && (
                        <span className="deco-gold ml-auto inline-flex shrink-0 items-center rounded-full px-1.5 py-0.5 text-[10px] font-medium">
                          仅剩 {p.available_stock}
                        </span>
                      )}
                    </div>
                  )}
                </div>
              </Link>
            )
          })}
        </div>
      )}
    </RevealGroup>
  )
}

function SectionHeader({
  id,
  title,
  subtitle,
  actionTo,
  actionLabel,
}: {
  id: string
  title: string
  subtitle?: string
  actionTo?: string
  actionLabel?: string
}) {
  return (
    <header className="flex items-end justify-between gap-3">
      <div className="flex flex-col gap-1">
        <h2 id={id} className="text-balance text-xl font-semibold tracking-tight md:text-2xl">
          {title}
        </h2>
        {subtitle && (
          <p className="text-pretty text-xs text-muted-foreground md:text-sm">{subtitle}</p>
        )}
      </div>
      {actionTo && actionLabel && (
        <Link
          to={actionTo}
          className="group inline-flex shrink-0 items-center gap-1 rounded-full px-3 py-1.5 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background md:text-sm"
        >
          {actionLabel}
          <ChevronRightIcon className="size-4 transition-transform duration-200 group-hover:translate-x-0.5" aria-hidden />
        </Link>
      )}
    </header>
  )
}

function EmptyTile({
  icon,
  title,
  desc,
  to,
  cta,
}: {
  icon: React.ReactNode
  title: string
  desc: string
  to: string
  cta: string
}) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 rounded-2xl bg-muted/30 px-6 py-12 text-center">
      <div className="flex size-12 items-center justify-center rounded-2xl bg-background shadow-sm">
        {icon}
      </div>
      <div className="flex flex-col gap-1">
        <span className="text-sm font-medium text-foreground">{title}</span>
        <span className="text-pretty text-xs text-muted-foreground">{desc}</span>
      </div>
      <Link
        to={to}
        className="group mt-1 inline-flex h-9 items-center gap-1.5 rounded-full bg-foreground px-4 text-xs font-medium text-background transition-[background-color,scale] duration-150 hover:bg-foreground/90 active:scale-[0.97] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
      >
        {cta}
        <ArrowRightIcon className="size-3.5 transition-transform duration-200 group-hover:translate-x-0.5" aria-hidden />
      </Link>
    </div>
  )
}

function FooterAbout({ shopName }: { shopName: string }) {
  return (
    <RevealGroup
      className="home-footer flex flex-col items-start gap-3 rounded-3xl px-6 py-8 md:flex-row md:items-center md:justify-between md:px-10"
      aria-labelledby="home-about-title"
    >
      <div className="relative z-[1] flex flex-col gap-1.5" data-reveal style={revealVar(0)}>
        <h2 id="home-about-title" className="text-balance text-lg font-semibold tracking-tight">
          关于 {shopName}
        </h2>
        <p className="max-w-xl text-pretty text-sm text-muted-foreground">
          一个用积分兑换好物的小型商城。浏览商品、填写收货地址，在账户里查看钱包与订单。
        </p>
      </div>
      <Link
        to="/"
        data-reveal
        style={revealVar(1)}
        className="group relative z-[1] inline-flex h-10 shrink-0 items-center gap-2 rounded-full bg-background px-4 text-sm font-medium text-foreground transition-[background-color,scale] duration-150 hover:bg-muted active:scale-[0.97] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background"
      >
        <StoreIcon className="size-4" aria-hidden />
        立即开始
        <ArrowRightIcon className="size-4 transition-transform duration-200 group-hover:translate-x-0.5" aria-hidden />
      </Link>
    </RevealGroup>
  )
}
