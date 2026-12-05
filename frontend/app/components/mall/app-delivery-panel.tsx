import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import {
  CheckIcon,
  ChevronDownIcon,
  CopyIcon,
  DownloadIcon,
  KeyRoundIcon,
  Loader2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { ApiError } from "~/lib/api"
import {
  appReleaseApi,
  type BuyerAppAsset,
  type BuyerAppLicense,
  type EntitledAppBundle,
} from "~/lib/api/mall"
import { useAuth } from "~/lib/auth"
import {
  appPlatformKey,
  appPlatformLabel,
  appVariantLabel,
  parseAppPlatformKey,
  pickDefaultAppPlatform,
} from "~/lib/app-platforms"
import { formatBytes } from "~/lib/format"
import { queryKeys } from "~/lib/query-keys"
import { cn } from "~/lib/utils"

export function AppDeliveryPanel({
  orderCode,
  enabled = true,
}: {
  orderCode: string
  enabled?: boolean
}) {
  const query = useQuery({
    queryKey: queryKeys.orders.apps(orderCode),
    queryFn: () => appReleaseApi.buyerBundle(orderCode),
    retry: false,
    enabled,
  })
  const getLink = React.useCallback(
    (assetId: number) => appReleaseApi.buyerDownloadLink(orderCode, assetId),
    [orderCode]
  )

  if (!enabled) return null
  if (query.isPending) {
    return (
      <Card className="p-4">
        <p className="text-sm text-muted-foreground">加载应用程序交付…</p>
      </Card>
    )
  }
  if (query.isError || !query.data) return null
  const licenses = query.data.licenses
  const rows = query.data.assets
  if (licenses.length === 0 && rows.length === 0) return null

  return (
    <>
      <Card className="flex flex-col gap-4 p-4 md:p-5">
        <div>
          <h2 className="text-base font-semibold tracking-tight text-balance">
            应用程序
          </h2>
          <p className="mt-1 text-sm text-pretty text-muted-foreground">
            用许可证在桌面端检查更新；网页只提供安装包下载，不走加密礼包。
          </p>
        </div>

        {licenses.map((lic) => (
          <LicenseCard key={`${lic.product_id}-${lic.token}`} license={lic} />
        ))}

        <AppInstallerPicker assets={rows} getLink={getLink} />
      </Card>
    </>
  )
}

/**
 * 当前用户对这个应用的授权与可下载的安装包（未登录不查）。
 * 商品页据此决定是否显示「下载安装包」标签，和下载面板共用同一份缓存。
 */
export function useEntitledApps(productCode: string) {
  const { user } = useAuth()
  return useQuery({
    queryKey: queryKeys.orders.entitledApps(productCode),
    queryFn: () => appReleaseApi.entitledInstallers(productCode),
    enabled: !!user && !!productCode,
    retry: false,
    staleTime: 60_000,
  })
}

/**
 * EntitledAppDownloads 商品页「下载安装包」：当前用户对这个应用有有效授权就显示
 * （订单购买、默认发放、后台手动发放都算），不要求订单。未登录或没有授权时不渲染。
 * bare：放进商品页标签时用，不带卡片和标题（标签名就是标题）。
 */
export function EntitledAppDownloads({
  productCode,
  className,
  bare = false,
}: {
  productCode: string
  className?: string
  bare?: boolean
}) {
  const { user } = useAuth()
  const query = useEntitledApps(productCode)
  const getLink = React.useCallback(
    (assetId: number) => appReleaseApi.entitledInstallerLink(productCode, assetId),
    [productCode]
  )
  const data: EntitledAppBundle | undefined = query.data
  if (!user || !data?.entitled) return null

  const intro = (
    <p className="text-sm text-pretty text-muted-foreground">
      {entitledTermLabel(data)}
      安装后用本账号登录即可使用，之后的版本会在软件里自动更新。
    </p>
  )
  if (bare) {
    return (
      <div className={cn("flex max-w-2xl flex-col gap-4", className)}>
        <div className="flex flex-col items-start gap-2">
          {data.license?.permanent ? (
            <Badge variant="secondary">永久授权</Badge>
          ) : null}
          {intro}
        </div>
        <AppInstallerPicker assets={data.assets} getLink={getLink} />
      </div>
    )
  }
  return (
    <Card className={cn("flex flex-col gap-4 p-4 md:p-5", className)}>
      <div className="flex flex-col gap-1">
        <h2 className="flex items-center gap-2 text-base font-semibold tracking-tight text-balance">
          下载安装包
          {data.license?.permanent ? (
            <Badge variant="secondary">永久授权</Badge>
          ) : null}
        </h2>
        {intro}
      </div>
      <AppInstallerPicker assets={data.assets} getLink={getLink} />
    </Card>
  )
}

function entitledTermLabel(data: EntitledAppBundle) {
  const lic = data.license
  if (!lic) return "你已获得这个应用的授权。"
  if (lic.permanent) return "你已获得这个应用的永久授权。"
  if (lic.expires_at) {
    return `你的授权有效期至 ${new Date(lic.expires_at).toLocaleString("zh-CN")}。`
  }
  return "你已获得这个应用的授权。"
}

/** AppInstallerPicker 选择平台 → 版本 → 下载。getLink 为某个安装包换一条短期直链。 */
function AppInstallerPicker({
  assets,
  getLink,
}: {
  assets: BuyerAppAsset[]
  getLink: (assetId: number) => Promise<{ url: string }>
}) {
  const [platform, setPlatform] = React.useState<string | null>(null)
  // 平台顺序沿用后端给的顺序（商品 → 平台 → 版本倒序 → 变体），不在前端再排一次。
  const platforms = React.useMemo(() => {
    const seen: string[] = []
    for (const a of assets) {
      const key = appPlatformKey(a.target, a.arch)
      if (!seen.includes(key)) seen.push(key)
    }
    return seen
  }, [assets])
  const active = platform ?? pickDefaultAppPlatform(platforms)
  // 同一单可能买了多个应用，版本号会撞车，行上要标出属于哪个商品。
  const multiProduct = new Set(assets.map((a) => a.product_code)).size > 1

  if (assets.length === 0) {
    return <p className="text-sm text-muted-foreground">暂无可下载的安装包。</p>
  }
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-col gap-1.5">
        <p className="text-xs font-medium text-muted-foreground">
          1. 选择系统平台
        </p>
        <div className="flex flex-wrap gap-1.5">
          {platforms.map((key) => {
            const { target, arch } = parseAppPlatformKey(key)
            return (
              <FilterChip
                key={key}
                active={key === active}
                onClick={() => setPlatform(key)}
                label={appPlatformLabel(target, arch)}
              />
            )
          })}
        </div>
      </div>
      {active ? (
        <PlatformVersions
          getLink={getLink}
          platform={active}
          assets={assets.filter(
            (a) => appPlatformKey(a.target, a.arch) === active
          )}
          multiProduct={multiProduct}
        />
      ) : null}
    </div>
  )
}

/** PlatformVersions 某个平台下的版本列表；最新版默认展开，历史版本折叠。 */
function PlatformVersions({
  getLink,
  platform,
  assets,
  multiProduct,
}: {
  getLink: (assetId: number) => Promise<{ url: string }>
  platform: string
  assets: BuyerAppAsset[]
  multiProduct: boolean
}) {
  // Map 保留插入顺序 = 后端给的版本倒序，前端不需要自己实现 semver 比较。
  const versions = React.useMemo(() => {
    const m = new Map<string, BuyerAppAsset[]>()
    for (const a of assets) {
      const list = m.get(a.version)
      if (list) list.push(a)
      else m.set(a.version, [a])
    }
    return Array.from(m.entries())
  }, [assets])

  const [open, setOpen] = React.useState<string | null>(null)
  // 切平台时重置展开状态，否则会停在上一个平台没有的版本号上。
  React.useEffect(() => setOpen(null), [platform])
  const current = open ?? versions[0]?.[0] ?? null

  if (versions.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        该平台暂无可下载的安装包。
      </p>
    )
  }
  return (
    <div className="flex flex-col gap-1.5">
      <p className="text-xs font-medium text-muted-foreground">
        2. 选择版本（共 {versions.length} 个）
      </p>
      {versions.map(([version, list]) => {
        const expanded = version === current
        return (
          <div
            key={version}
            className="overflow-hidden rounded-xl ring-1 ring-foreground/6"
          >
            <button
              type="button"
              aria-expanded={expanded}
              onClick={() => setOpen(expanded ? "" : version)}
              className="flex min-h-11 w-full items-center gap-2 bg-muted/40 px-3 py-2 text-left active:scale-[0.99]"
            >
              <span className="text-sm font-medium tabular-nums">
                {version}
              </span>
              {list.some((a) => a.is_latest) ? (
                <Badge variant="secondary">最新</Badge>
              ) : null}
              <span className="ml-auto text-[11px] text-muted-foreground tabular-nums">
                {list.length} 个安装包
              </span>
              <ChevronDownIcon
                className={cn(
                  "size-4 shrink-0 text-muted-foreground transition-transform",
                  expanded && "rotate-180"
                )}
              />
            </button>
            {expanded ? (
              <ul className="flex flex-col gap-2 p-2">
                {list.map((asset) => (
                  <InstallerRow
                    key={asset.id}
                    getLink={getLink}
                    asset={asset}
                    showProduct={multiProduct}
                  />
                ))}
              </ul>
            ) : null}
          </div>
        )
      })}
    </div>
  )
}

function LicenseCard({ license }: { license: BuyerAppLicense }) {
  const [copied, setCopied] = React.useState(false)
  const onCopy = async () => {
    try {
      await navigator.clipboard.writeText(license.token)
      setCopied(true)
      toast.success("已复制许可证")
      window.setTimeout(() => setCopied(false), 1400)
    } catch {
      toast.error("复制失败")
    }
  }
  return (
    <div className="rounded-xl bg-muted/50 p-3 ring-1 ring-foreground/6">
      <div className="flex items-start justify-between gap-2">
        <div className="min-w-0">
          <p className="flex items-center gap-1.5 text-sm font-medium">
            <KeyRoundIcon className="size-3.5 text-muted-foreground" />
            {license.product_name || license.product_code}
            {license.status === "revoked" ? (
              <Badge variant="outline">已撤销</Badge>
            ) : license.status === "expired" ? (
              <Badge variant="outline">已过期</Badge>
            ) : license.permanent ? (
              <Badge variant="secondary">永久</Badge>
            ) : null}
          </p>
          <code className="mt-1 block text-xs break-all text-muted-foreground tabular-nums">
            {license.token}
          </code>
          <p className="mt-1.5 text-xs text-muted-foreground">
            {licenseTermLabel(license)}
          </p>
          {license.endpoint ? (
            <p className="mt-1 text-[11px] break-all text-muted-foreground">
              {license.endpoint}
            </p>
          ) : null}
        </div>
        <button
          type="button"
          onClick={() => void onCopy()}
          aria-label="复制许可证"
          className="inline-flex size-10 shrink-0 items-center justify-center rounded-xl hover:bg-muted active:scale-[0.96]"
        >
          <span className="t-icon-swap" data-state={copied ? "b" : "a"}>
            <CopyIcon className="t-icon size-4" data-icon="a" />
            <CheckIcon
              className="t-icon size-4 text-emerald-600"
              data-icon="b"
            />
          </span>
        </button>
      </div>
    </div>
  )
}

function FilterChip({
  active,
  label,
  onClick,
}: {
  active: boolean
  label: string
  onClick: () => void
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "min-h-10 rounded-full px-3 text-xs font-medium active:scale-[0.96]",
        active
          ? "bg-primary text-primary-foreground"
          : "bg-muted text-muted-foreground"
      )}
    >
      {label}
    </button>
  )
}

function InstallerRow({
  getLink,
  asset,
  showProduct,
}: {
  getLink: (assetId: number) => Promise<{ url: string }>
  asset: BuyerAppAsset
  showProduct: boolean
}) {
  const [state, setState] = React.useState<"idle" | "fetching" | "done">("idle")
  // 安装包有 1GB 以上，以前是 fetch 成 blob 再点一下 <a>：整包压在内存里，
  // 按钮只能一直转圈、大文件还会直接把标签页拖垮。改成先要一条短期签名直链，
  // 再把浏览器带过去——进度、剩余时间、保存位置都交给浏览器自己的下载器。
  const onDownload = async () => {
    if (state === "fetching") return
    setState("fetching")
    try {
      const { url } = await getLink(asset.id)
      // 直链带 Content-Disposition: attachment，不会把当前页面顶掉
      window.location.href = url
      setState("done")
      window.setTimeout(() => setState("idle"), 2000)
    } catch (err) {
      setState("idle")
      toast.error(
        err instanceof ApiError ? err.message : "下载失败，请稍后重试"
      )
    }
  }
  return (
    <li className="flex items-center gap-3 rounded-xl bg-muted/40 px-3 py-2.5">
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium" title={asset.variant}>
          {appVariantLabel(asset.variant)}
        </p>
        <p className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground tabular-nums">
          {showProduct ? (
            <>
              <span>{asset.product_code}</span>
              <span>·</span>
            </>
          ) : null}
          <span>{formatBytes(asset.size)}</span>
        </p>
        <p
          className="mt-0.5 truncate text-[11px] text-muted-foreground"
          title={asset.original_filename}
        >
          {asset.original_filename}
        </p>
      </div>
      <Button
        type="button"
        size="sm"
        variant={state === "done" ? "secondary" : "outline"}
        className="min-h-10 active:scale-[0.96]"
        disabled={state === "fetching"}
        onClick={() => void onDownload()}
      >
        {state === "fetching" ? (
          <Loader2Icon className="animate-spin" />
        ) : (
          <DownloadIcon />
        )}
        {state === "done" ? "已交给浏览器" : "下载"}
      </Button>
    </li>
  )
}

function licenseTermLabel(license: BuyerAppLicense) {
  if (license.status === "revoked") return "这笔订单的授权已被商家撤销，如有疑问请联系客服"
  if (license.permanent) return "授权期限：永久有效"
  if (license.expires_at) {
    const when = new Date(license.expires_at).toLocaleString("zh-CN")
    if (license.status === "expired" || license.active === false) {
      return `授权已于 ${when} 到期`
    }
    return `授权有效期至 ${when}`
  }
  return "授权期限：以购买规格为准"
}
