import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "react-router"
import {
  ArrowUpRightIcon,
  BookOpenIcon,
  CheckIcon,
  CopyIcon,
  KeyRoundIcon,
  ShieldCheckIcon,
  TriangleAlertIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table"
import { CopyButton } from "~/components/copy-button"
import { cn } from "~/lib/utils"
import { appReleaseApi } from "~/lib/api/mall"
import { APP_ARCH_EXTRA, APP_PLATFORM_CELLS } from "~/lib/app-platforms"
import { queryKeys } from "~/lib/query-keys"
import {
  buildApplicationDocsMarkdown,
  capabilitiesSnippet,
  checkJsSnippet,
  checkRustSnippet,
  licenseFetchSnippet,
  oauthAuthorizeSnippetText,
  oauthLicenseFetchSnippet,
  oauthLicenseJSONExample,
  oauthTokenSnippetText,
  tauriConfSnippet,
} from "./mall-application-docs-markdown"

type Props = {
  productID: number
  productCode: string
  productName: string
}

const TOC = [
  { id: "overview", label: "原理" },
  { id: "endpoint", label: "更新端点" },
  { id: "tauri-config", label: "tauri.conf.json" },
  { id: "check", label: "检查更新" },
  { id: "license", label: "许可证" },
  { id: "oauth-term", label: "OAuth 授权期限" },
  { id: "protocol", label: "协议与状态码" },
  { id: "platforms", label: "平台对照" },
  { id: "signing", label: "签名 .sig" },
  { id: "faq", label: "常见问题" },
] as const

export function MallApplicationDocs({
  productID,
  productCode,
  productName,
}: Props) {
  const query = useQuery({
    queryKey: queryKeys.content.application(productID),
    queryFn: () => appReleaseApi.list(productID),
  })
  const origin =
    typeof window !== "undefined" ? window.location.origin.replace(/\/$/, "") : ""
  const code = productCode.trim() || "YOUR_PRODUCT_CODE"
  const fallbackEndpoint = `${origin}/api/v1/mall/apps/${code}/updates/{{target}}/{{arch}}/{{current_version}}`
  const endpoint = query.data?.endpoint || fallbackEndpoint
  const localHost =
    typeof window !== "undefined" &&
    /^(localhost|127\.0\.0\.1)(:|$)/i.test(window.location.hostname)
  const confJson = tauriConfSnippet(endpoint)
  const jsSnippet = checkJsSnippet()
  const rustSnippet = checkRustSnippet()
  const licenseSnippet = licenseFetchSnippet()
  const licenseApiPath = `/api/v1/oauth/apps/${code}/license`
  const licenseApiURL = `${origin}${licenseApiPath}`
  const authorizeURL = `${origin}/oauth/authorize`
  const tokenURL = `${origin}/api/v1/oauth/token`
  const oauthLicenseSnippet = oauthLicenseFetchSnippet(licenseApiURL)
  const oauthAuthorizeSnippet = oauthAuthorizeSnippetText(origin)
  const oauthTokenSnippet = oauthTokenSnippetText(tokenURL)
  const oauthLicenseJSON = oauthLicenseJSONExample(code)
  const markdown = buildApplicationDocsMarkdown({
    productName,
    productCode: code,
    origin,
    endpoint,
    localHost,
  })

  return (
    <div className="grid gap-6 lg:grid-cols-[200px_minmax(0,1fr)]">
      <nav
        aria-label="接入文档目录"
        className="lg:sticky lg:top-4 lg:self-start"
      >
        <p className="mb-2 flex items-center gap-1.5 text-xs font-medium text-muted-foreground">
          <BookOpenIcon className="size-3.5" />
          目录
        </p>
        <CopyMarkdownButton markdown={markdown} className="mb-2 hidden w-full lg:inline-flex" />
        <ul className="flex gap-1 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible lg:pb-0">
          {TOC.map((item) => (
            <li key={item.id} className="shrink-0">
              <a
                href={`#${item.id}`}
                className="block min-h-10 rounded-xl px-3 py-2 text-sm text-muted-foreground hover:bg-muted hover:text-foreground"
              >
                {item.label}
              </a>
            </li>
          ))}
        </ul>
      </nav>

      <div className="flex min-w-0 flex-col gap-4">
        <Card className="p-6">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 className="text-lg font-semibold tracking-tight text-balance">
                把 {productName || "应用"} 接到本店更新服务
              </h2>
              <p className="text-muted-foreground mt-1 text-sm text-pretty">
                这是商城内的 Tauri 2 动态更新，不是独立 UpdateServer。买家下单后拿到
                许可证，桌面端在 <code>check()</code> 里带{" "}
                <code>Authorization: Bearer</code>。用本店 OAuth 登录时，还能查询这一款商品的购买授权期限。匿名
                <code>latest.json</code> 不提供。
              </p>
              <p className="text-muted-foreground mt-2 text-xs text-pretty">
                「复制 Markdown」会复制整篇接入说明，可直接贴给 Agent 当提示词。
              </p>
            </div>
            <div className="flex shrink-0 flex-col items-end gap-2">
              <div className="flex flex-wrap justify-end gap-1.5">
                <Badge variant="secondary">Tauri 2</Badge>
                <Badge variant="outline">OAuth2</Badge>
              </div>
              <CopyMarkdownButton markdown={markdown} />
            </div>
          </div>
        </Card>

        {localHost ? (
          <div className="flex gap-2 rounded-2xl bg-muted/60 px-4 py-3 text-sm ring-1 ring-foreground/8">
            <TriangleAlertIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
            <p className="text-pretty text-muted-foreground">
              当前后台开在本机。发给用户的端点请改成他们能访问的公网域名，不要用
              localhost。
            </p>
          </div>
        ) : null}

        <Section id="overview" title="1. 原理">
          <ol className="list-decimal space-y-2 pl-5 text-sm text-pretty">
            <li>商品挂在「应用程序」分类，附件页发布 semver 版本，上传各平台更新包和 .sig。</li>
            <li>上架后，买家购买并支付，订单页出现 <code>psapp_</code> 许可证。</li>
            <li>
              桌面端把许可证存起来，每次检查更新带到 Header。无更新返回 204；有更新返回
              200，JSON 里的 <code>url</code> 是 1 小时 HMAC 签名链接，Tauri
              会自己下载，不必再带 Header。
            </li>
            <li>
              接入本店登录时，用 OAuth2 申请 <code>mall:app-license</code>，即可查询本商品的购买授权期限。
            </li>
          </ol>
        </Section>

        <Section id="endpoint" title="2. 更新端点">
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            直接贴进 <code>plugins.updater.endpoints</code>。Tauri 会替换{" "}
            <code>{"{{target}}"}</code>、<code>{"{{arch}}"}</code>、
            <code>{"{{current_version}}"}</code>。
          </p>
          <Snippet value={endpoint} />
        </Section>

        <Section id="tauri-config" title="3. tauri.conf.json">
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            <code>pubkey</code> 填 <code>tauri signer generate</code>{" "}
            得到的公钥（和你上传 .sig 时用的私钥配对）。依赖{" "}
            <code>tauri-plugin-updater</code> 与{" "}
            <code>@tauri-apps/plugin-updater</code>。
          </p>
          <Snippet value={confJson} />
          <p className="mt-3 mb-2 text-sm font-medium">capabilities（示例）</p>
          <Snippet value={capabilitiesSnippet} />
        </Section>

        <Section id="check" title="4. 检查更新">
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            必须在 <code>check()</code> / <code>updater_builder()</code>{" "}
            上传入许可证。不要把 token 拼进 URL。
          </p>
          <p className="mb-2 text-sm font-medium">JavaScript / TypeScript</p>
          <Snippet value={jsSnippet} />
          <p className="mt-3 mb-2 text-sm font-medium">Rust</p>
          <Snippet value={rustSnippet} />
        </Section>

        <Section id="license" title="5. 许可证从哪里来">
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            明文 token 只出现在买家订单接口。桌面端可以让用户从订单页复制，或你自己做一次登录后拉取并本地保存。
          </p>
          <p className="mb-2 flex items-center gap-1.5 text-sm font-medium">
            <KeyRoundIcon className="size-3.5 text-muted-foreground" />
            GET /api/v1/mall/orders/:code/apps
          </p>
          <Snippet value={licenseSnippet} />
          <p className="mt-3 text-sm text-muted-foreground text-pretty">
            网页会话 JWT 也能检查更新（同一用户已购），但桌面端请用 <code>psapp_</code>{" "}
            许可证或带 <code>mall:app-license</code> 的 OAuth access token，避免把用户 JWT
            写进客户端。
          </p>
        </Section>

        <Section id="oauth-term" title="6. 用 OAuth2 读取授权期限">
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            接入本店登录的应用，用用户授权给你的 access token 查询<strong>这一款商品</strong>
            的购买许可还剩多久。这是订单里 SKU「有效期」规格的快照，不是 OAuth
            令牌自己的 <code>expires_in</code>，也不是授权记录的截止时间。
          </p>

          <div className="mb-4 flex flex-col gap-2 rounded-xl bg-muted/50 p-3 ring-1 ring-foreground/8">
            <FactRow label="本商品 code" value={code} />
            <FactRow label="授权期限接口" value={licenseApiURL || licenseApiPath} />
            <FactRow label="授权页" value={authorizeURL} />
            <FactRow label="换 token" value={tokenURL} />
            <FactRow label="必需 scope" value="mall:app-license" />
          </div>

          <h4 className="mb-2 text-sm font-medium">店主先做</h4>
          <ol className="mb-4 list-decimal space-y-2 pl-5 text-sm text-pretty">
            <li>
              打开本商品「附件」里的「登录与授权」，创建客户端（默认勾选{" "}
              <code>profile</code> 与 <code>mall:app-license</code>
              ）。不要在{" "}
              <Button variant="link" className="h-auto p-0 text-sm" asChild>
                <Link to="/owner/oauth/clients">
                  OAuth 应用
                  <ArrowUpRightIcon className="size-3.5" />
                </Link>
              </Button>
              页空白新建。桌面端是<strong>公共客户端 + PKCE</strong>
              ，不要把密钥写进安装包。
            </li>
            <li>
              回调填 loopback，例如 <code>http://127.0.0.1:17890/callback</code>
              。本店允许改端口，path 必须和登记的一致。
            </li>
            <li>
              按需设置每用户设备上限（默认 2；填 0 不限制）以及「默认发放给所有已注册用户」。
            </li>
            <li>
              若许可要有限期：到本页「规格 / SKU」加一条「许可证有效期」轴。不设轴则按永久有效。改规格后需重新生成
              SKU。已下过的订单仍用下单时的快照，不会被后来改规格影响。
            </li>
            <li>用户若以前授过权，需要再授权一次才会带上新的 scope。</li>
          </ol>

          <h4 className="mb-2 text-sm font-medium">1) 打开授权页</h4>
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            在系统浏览器打开商店授权页（不是 API）。
            <code>scope</code> 至少包含 <code>profile mall:app-license</code>
            。公共客户端必须带 PKCE（S256）。
          </p>
          <Snippet value={oauthAuthorizeSnippet} />

          <h4 className="mt-4 mb-2 text-sm font-medium">2) 用授权码换 token</h4>
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            回调拿到 <code>code</code> 后，POST 到令牌端点。返回里的{" "}
            <code>expires_in</code> 只表示这枚 access token 多久作废，与商品授权期限无关。
          </p>
          <Snippet value={oauthTokenSnippet} />

          <h4 className="mt-4 mb-2 text-sm font-medium">3) 查询本商品授权期限</h4>
          <p className="mb-2 flex items-center gap-1.5 text-sm font-medium">
            <KeyRoundIcon className="size-3.5 text-muted-foreground" />
            GET {licenseApiPath}
          </p>
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            Bearer 必须是上一步的 <code>pso_at_</code> access token，且已授予{" "}
            <code>mall:app-license</code>。只返回当前授权用户自己的记录，不含{" "}
            <code>psapp_</code> 明文。同一枚 token 也可作为检查更新的 Bearer。
          </p>
          <Snippet value={oauthLicenseSnippet} />

          <p className="mt-4 mb-2 text-sm font-medium">成功响应示例</p>
          <Snippet value={oauthLicenseJSON} />

          <div className="mt-4 overflow-hidden rounded-xl ring-1 ring-foreground/8">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-40">字段</TableHead>
                  <TableHead>含义</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow>
                  <TableCell className="tabular-nums">purchased</TableCell>
                  <TableCell>
                    是否已购（含默认发放许可证；未关闭的已付订单）
                  </TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">active</TableCell>
                  <TableCell>现在是否仍有效</TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">permanent</TableCell>
                  <TableCell>是否永久有效</TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">status</TableCell>
                  <TableCell>
                    <code>none</code> 未购 / <code>active</code> 有效 /{" "}
                    <code>expired</code> 已过期
                  </TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">starts_at</TableCell>
                  <TableCell>起算时刻，优先付款时间</TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">expires_at</TableCell>
                  <TableCell>到期时刻；永久则省略</TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">order_code</TableCell>
                  <TableCell>采用的那笔订单</TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">update_endpoint</TableCell>
                  <TableCell>可直接贴进 Tauri 更新检查的端点模板</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
        </Section>

        <Section id="protocol" title="7. 协议与状态码">
          <div className="overflow-hidden rounded-xl ring-1 ring-foreground/8">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-28">状态</TableHead>
                  <TableHead>含义</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                <TableRow>
                  <TableCell className="tabular-nums">200</TableCell>
                  <TableCell>
                    有更高 published 版本。响应是裸 JSON，不要包{" "}
                    <code>{"{ code, data }"}</code>：
                    <code className="ml-1">version / notes / pub_date / url / signature</code>
                  </TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">204</TableCell>
                  <TableCell>已是最新，或该 target/arch 没有 published 更新包。</TableCell>
                </TableRow>
                <TableRow>
                  <TableCell className="tabular-nums">401 / 403</TableCell>
                  <TableCell>缺许可证、许可证吊销、未购买、授权已过期、商品未上架。</TableCell>
                </TableRow>
              </TableBody>
            </Table>
          </div>
          <p className="mt-3 flex items-start gap-1.5 text-sm text-muted-foreground text-pretty">
            <ShieldCheckIcon className="mt-0.5 size-3.5 shrink-0" />
            安装包请走订单页下载，不要用制品 HMAC 链接（只签 updater）。
          </p>
        </Section>

        <Section id="platforms" title="8. 平台对照">
          <p className="mb-3 text-sm text-muted-foreground text-pretty">
            路径里的 target / arch 必须与附件矩阵一致，大小写敏感。
          </p>
          <div className="overflow-hidden rounded-xl ring-1 ring-foreground/8">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>系统</TableHead>
                  <TableHead>target</TableHead>
                  <TableHead>arch</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {[...APP_PLATFORM_CELLS, ...APP_ARCH_EXTRA].map((row) => (
                  <TableRow key={`${row.target}-${row.arch}`}>
                    <TableCell>
                      {row.os} {row.archLabel}
                    </TableCell>
                    <TableCell className="tabular-nums">{row.target}</TableCell>
                    <TableCell className="tabular-nums">{row.arch}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </Section>

        <Section id="signing" title="9. 签名 .sig">
          <ol className="list-decimal space-y-2 pl-5 text-sm text-pretty">
            <li>
              生成密钥：<code>npm run tauri signer generate -w ~/.tauri/myapp.key</code>
            </li>
            <li>构建更新包（如 NSIS zip、macOS tar.gz、AppImage tar.gz）。</li>
            <li>
              签名后得到 <code>.sig</code> 文件。在附件页该平台的「更新包」槽上传制品，并把
              .sig <strong>全文</strong>贴进去（或选 .sig 文件）。
            </li>
            <li>
              公钥写进 <code>tauri.conf.json</code> 的 <code>plugins.updater.pubkey</code>。
            </li>
          </ol>
        </Section>

        <Section id="faq" title="10. 常见问题">
          <dl className="flex flex-col gap-3 text-sm">
            <QA
              q="为什么一定要登录购买？"
              a="检查更新按已购校验。没有有效许可证时检查接口返回 401/403，不会下发更新包地址。OAuth 登录本身不要求已购。"
            />
            <QA
              q="用户没买也能授权登录吗？"
              a={`可以。授权页不拦截未购。桌面端请用 GET /api/v1/oauth/apps/${code}/license，若 data.purchased 为 false，在应用内提示去商城购买。`}
            />
            <QA
              q="同时登录设备数有上限吗？"
              a="由本商品「登录与授权」的设备上限决定，默认 2；填 0 不限制。用户在授权页勾选并吊销其他设备后才能继续授权。刷新令牌不占新名额。"
            />
            <QA
              q="怎么知道用户买了多久？"
              a={`用 OAuth access token 调 GET /api/v1/oauth/apps/${code}/license。看 data.permanent / data.expires_at / data.status。不要用 token 接口返回的 expires_in，那只是这枚 access token 多久作废。`}
            />
            <QA
              q="草稿版本会推给用户吗？"
              a="不会。只有 published，且版本号高于当前，该平台有 updater 时才返回 200。"
            />
            <QA
              q="同一平台能传多个安装包吗？"
              a="可以，例如 .exe 和 .zip。更新包每个平台只能一份，因为 Tauri 只要一个 url。"
            />
            <QA
              q="关掉订单后还能更新吗？"
              a="不能。关闭视为作废，许可证会吊销。"
            />
          </dl>
        </Section>
      </div>
    </div>
  )
}

function CopyMarkdownButton({
  markdown,
  className,
}: {
  markdown: string
  className?: string
}) {
  const [done, setDone] = React.useState(false)
  const timerRef = React.useRef<number | null>(null)
  React.useEffect(() => {
    return () => {
      if (timerRef.current) window.clearTimeout(timerRef.current)
    }
  }, [])
  const onCopy = async () => {
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(markdown)
      } else {
        const ta = document.createElement("textarea")
        ta.value = markdown
        ta.style.position = "fixed"
        ta.style.opacity = "0"
        document.body.appendChild(ta)
        ta.select()
        document.execCommand("copy")
        document.body.removeChild(ta)
      }
      setDone(true)
      toast.success("已复制整篇 Markdown，可直接发给 Agent")
      if (timerRef.current) window.clearTimeout(timerRef.current)
      timerRef.current = window.setTimeout(() => setDone(false), 1600)
    } catch {
      toast.error("复制失败")
    }
  }
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className={cn("min-h-10 gap-1.5", className)}
      aria-label={done ? "已复制整篇 Markdown" : "复制整篇 Markdown，可作为 Agent 提示词"}
      onClick={() => void onCopy()}
    >
      {done ? <CheckIcon /> : <CopyIcon />}
      {done ? "已复制" : "复制 Markdown"}
    </Button>
  )
}

function Section({
  id,
  title,
  children,
}: {
  id: string
  title: string
  children: React.ReactNode
}) {
  return (
    <Card id={id} className="scroll-mt-4 p-6">
      <h3 className="mb-3 text-base font-semibold tracking-tight text-balance">
        {title}
      </h3>
      {children}
    </Card>
  )
}

function Snippet({ value }: { value: string }) {
  return (
    <div className="relative rounded-xl bg-muted/50 ring-1 ring-foreground/8">
      <CopyButton
        value={value}
        iconOnly={false}
        successMessage="已复制"
        className="absolute top-2 right-2 z-10 min-h-10 min-w-10 rounded-xl bg-background/80 px-2"
      />
      <pre className="overflow-x-auto px-3 py-3 pr-24 text-xs leading-relaxed whitespace-pre text-foreground/90">
        {value}
      </pre>
    </div>
  )
}

function QA({ q, a }: { q: string; a: string }) {
  return (
    <div className="rounded-xl bg-muted/40 px-3 py-2.5">
      <dt className="font-medium">{q}</dt>
      <dd className="mt-1 text-muted-foreground text-pretty">{a}</dd>
    </div>
  )
}

function FactRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex min-w-0 items-center gap-2">
      <span className="w-24 shrink-0 text-xs text-muted-foreground">{label}</span>
      <code className="min-w-0 flex-1 truncate text-xs tabular-nums">{value}</code>
      <CopyButton
        value={value}
        iconOnly
        successMessage="已复制"
        className="size-8 shrink-0"
      />
    </div>
  )
}

