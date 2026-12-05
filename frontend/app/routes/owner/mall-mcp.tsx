import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  BotIcon,
  KeyRoundIcon,
  Loader2Icon,
  MessageSquareQuoteIcon,
  PlusIcon,
  ShieldAlertIcon,
  Trash2Icon,
  WrenchIcon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import { Skeleton } from "~/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog"
import { CopyButton } from "~/components/copy-button"
import { useConfirm } from "~/components/confirm-dialog"
import { ApiError } from "~/lib/api"
import {
  apiTokenApi,
  type ApiToken,
  type ApiTokenScopeOption,
} from "~/lib/api/api-tokens"
import { cn } from "~/lib/utils"

export function meta() {
  return [{ title: "AI 助手（MCP）" }]
}

/**
 * 商城 MCP：生成个人访问令牌，把商城接到 Claude Code / Cursor / Codex 等 AI 助手上，
 * 让它代你新建商品、补全上架信息、改价改库存、查订单发货。服务端见 backend/internal/mcp。
 */

const TOKEN_KEY = ["me", "api-tokens"] as const
const CATALOG_KEY = ["me", "mcp-catalog"] as const

/** 允许不可撤销的操作：删除、整表覆盖、提交上架、改订单状态、发货。预设都不带，需要另外勾选。 */
const DESTRUCTIVE_SCOPE = "mcp:destructive"

/** 权限预设：大多数人选「商品管理」就够了。 */
const PRESETS: Array<{ key: string; label: string; desc: string; scopes: string[] }> = [
  {
    key: "products",
    label: "商品管理（推荐）",
    desc: "新建商品、补规格和图片、查看上架清单；查看店铺。改价改库存、覆盖图片 / 参数、提交上架、删除需另外勾选下方「允许不可撤销的操作」",
    scopes: ["mall:enter", "mall:merchant:read", "mall:product:read", "mall:product:write"],
  },
  {
    key: "products-orders",
    label: "商品 + 订单",
    desc: "在「商品管理」基础上，还能查看订单；发货、改订单状态需另外勾选「允许不可撤销的操作」",
    scopes: ["mall:enter", "mall:merchant:read", "mall:product:read", "mall:product:write", "mall:order:read", "mall:order:write"],
  },
  {
    key: "read",
    label: "只读",
    desc: "只能查看商品、订单和店铺，不能修改任何东西",
    scopes: ["mall:enter", "mall:merchant:read", "mall:product:read", "mall:order:read"],
  },
  { key: "custom", label: "自定义", desc: "自己勾选每一项权限", scopes: [] },
]

const STATUS_LABEL: Record<ApiToken["status"], string> = {
  active: "有效",
  expired: "已过期",
  revoked: "已吊销",
  stale: "已失效（改过密码）",
}

const EXAMPLES = [
  "帮我上架一个 9.9 元的虚拟商品，名字叫「春日樱花」壁纸包，封面用我上传的图片",
  "新建一款 T 恤：S / M / L 三个尺码，79 元，每个尺码库存 50，图片用这个链接 https://…",
  "看看哪些商品还不能上架，按清单帮我补全",
  "把所有 L 码的库存加 30，改之前先列给我看",
  "列出待发货的订单，我把物流单号发给你，你帮我逐个发货",
]

function fmtTime(t?: string | null) {
  if (!t) return "—"
  const d = new Date(t)
  return Number.isNaN(d.getTime()) ? "—" : d.toLocaleString("zh-CN", { hour12: false })
}

export default function MallMcpPage() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const tokens = useQuery({ queryKey: TOKEN_KEY, queryFn: () => apiTokenApi.list() })
  const catalog = useQuery({ queryKey: CATALOG_KEY, queryFn: () => apiTokenApi.catalog(), staleTime: 300_000 })
  const [creating, setCreating] = React.useState(false)
  const [fresh, setFresh] = React.useState<{ token: ApiToken; plain: string } | null>(null)
  const endpoint = typeof window === "undefined" ? "/api/v1/mcp" : `${window.location.origin}/api/v1/mcp`
  const tokenText = fresh?.plain ?? "psk_你的令牌"

  const revoke = useMutation({
    mutationFn: (id: number) => apiTokenApi.revoke(id),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: TOKEN_KEY })
      toast.success("已吊销，用这个令牌的 AI 助手立刻失去访问权限")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "吊销失败"),
  })

  const active = (tokens.data?.items ?? []).filter((t) => t.status === "active")
  return (
    <div className="mx-auto flex w-full max-w-5xl flex-col gap-5 p-4 sm:p-6">
      <header className="flex flex-wrap items-start gap-3">
        <span className="flex size-10 items-center justify-center rounded-xl bg-primary/10 text-primary">
          <BotIcon className="size-5" />
        </span>
        <div className="min-w-0 flex-1">
          <h1 className="text-2xl font-semibold tracking-tight">AI 助手（MCP）</h1>
          <p className="text-sm text-pretty text-muted-foreground">
            把商城接到 Claude Code、Cursor、Codex 等 AI 助手：用一句话让它新建商品、补全上架信息、批量改价改库存、处理订单。
            AI 会以你的身份操作，权限不会超过你自己和令牌勾选的范围。
          </p>
        </div>
      </header>

      {/* ① 令牌 */}
      <Card className="gap-4 p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="flex items-center gap-2 font-semibold">
              <KeyRoundIcon className="size-4 text-primary" /> 第一步：生成令牌
            </h2>
            <p className="text-sm text-muted-foreground">
              令牌相当于你账号的一把钥匙（限于勾选的权限）。只在生成时显示一次，请直接粘贴到 AI 助手的配置里。
            </p>
          </div>
          <Button onClick={() => setCreating(true)} disabled={tokens.isPending}>
            <PlusIcon /> 新建令牌
          </Button>
        </div>
        {fresh ? (
          <div className="flex flex-col gap-2 rounded-xl border border-emerald-500/40 bg-emerald-500/5 p-4">
            <p className="text-sm font-medium text-emerald-800 dark:text-emerald-300">
              「{fresh.token.name}」已生成。现在就复制保存：关掉页面后无法再查看完整令牌。
            </p>
            <div className="flex items-center gap-2 rounded-lg border bg-background px-3 py-2 font-mono text-xs break-all">
              <span className="min-w-0 flex-1 select-all">{fresh.plain}</span>
              <CopyButton value={fresh.plain} successMessage="已复制令牌" />
            </div>
            <p className="text-xs text-muted-foreground">下面的配置已经填好了这个令牌，直接复制即可。</p>
          </div>
        ) : null}
        {tokens.isPending ? (
          <Skeleton className="h-24 w-full" />
        ) : tokens.error ? (
          <p className="text-sm text-destructive">{tokens.error instanceof ApiError ? tokens.error.message : "加载失败"}</p>
        ) : tokens.data!.items.length === 0 ? (
          <p className="rounded-lg border border-dashed px-4 py-6 text-center text-sm text-muted-foreground">
            还没有令牌。点「新建令牌」开始。
          </p>
        ) : (
          <TokenList
            items={tokens.data!.items}
            scopes={tokens.data!.scopes}
            onRevoke={async (t) => {
              const ok = await ask({
                title: `吊销「${t.name}」？`,
                description: "用这个令牌的 AI 助手会立刻无法访问商城，不能恢复。",
                confirmText: "吊销",
                tone: "destructive",
              })
              if (ok) revoke.mutate(t.id)
            }}
          />
        )}
        <p className="flex items-start gap-1.5 text-xs text-muted-foreground">
          <ShieldAlertIcon className="mt-0.5 size-3.5 shrink-0" />
          不要把令牌发给别人或提交到代码仓库；怀疑泄露就立刻吊销。改密码后你的全部令牌自动失效。每人最多 {tokens.data?.max ?? 20} 个有效令牌
          （现有 {active.length} 个）。
        </p>
      </Card>

      {/* ② 连接 */}
      <Card className="gap-4 p-5">
        <div>
          <h2 className="font-semibold">第二步：连接到你的 AI 助手</h2>
          <p className="text-sm text-muted-foreground">
            服务地址 <code className="rounded bg-muted px-1.5 py-0.5 text-xs">{endpoint}</code>
            <CopyButton value={endpoint} successMessage="已复制服务地址" className="ml-1 align-middle" />
            （Streamable HTTP，令牌放在 Authorization 头里）。
          </p>
        </div>
        <ClientSnippets endpoint={endpoint} token={tokenText} />
        <p className="text-xs text-muted-foreground">
          Claude 网页版（claude.ai）的「连接器」需要浏览器授权登录，目前还不支持；请用上面能自定义请求头的客户端。
        </p>
      </Card>

      {/* ③ 怎么用 */}
      <Card className="gap-4 p-5">
        <h2 className="flex items-center gap-2 font-semibold">
          <MessageSquareQuoteIcon className="size-4 text-primary" /> 第三步：直接对 AI 说
        </h2>
        <ul className="grid gap-2 sm:grid-cols-2">
          {EXAMPLES.map((e) => (
            <li key={e} className="flex items-start gap-2 rounded-lg bg-muted/50 px-3 py-2 text-sm">
              <span className="min-w-0 flex-1">「{e}」</span>
              <CopyButton value={e} />
            </li>
          ))}
        </ul>
        <p className="text-xs text-muted-foreground">
          AI 会先看上架清单、按步骤补全；删除、下架、发货、改订单状态这类操作会先征求你的同意。
          支持 MCP prompts 的客户端还可以直接选用内置流程：
          {(catalog.data?.prompts ?? []).map((p) => (
            <Badge key={p.name} variant="outline" className="mx-0.5" title={p.description}>
              {p.title}
            </Badge>
          ))}
        </p>
      </Card>

      {/* 工具目录 */}
      <Card className="gap-3 p-5">
        <h2 className="flex items-center gap-2 font-semibold">
          <WrenchIcon className="size-4 text-primary" /> AI 能用的工具
          {catalog.data ? <span className="text-sm font-normal text-muted-foreground">{catalog.data.tools.length} 个</span> : null}
        </h2>
        {catalog.isPending ? (
          <Skeleton className="h-40 w-full" />
        ) : (
          <ul className="grid gap-x-6 gap-y-2 sm:grid-cols-2">
            {(catalog.data?.tools ?? []).map((t) => (
              <li key={t.name} className="flex flex-col border-b border-border/60 pb-2 text-sm last:border-b-0">
                <span className="flex flex-wrap items-center gap-1.5">
                  <span className="font-medium">{t.title}</span>
                  <code className="text-[11px] text-muted-foreground">{t.name}</code>
                  {t.read_only ? <Badge variant="secondary" className="h-4 px-1.5 text-[10px]">只读</Badge> : null}
                  {t.destructive ? (
                    <Badge variant="outline" className="h-4 border-amber-500/50 px-1.5 text-[10px] text-amber-700 dark:text-amber-400">
                      需确认
                    </Badge>
                  ) : null}
                  {t.super_only ? <Badge variant="outline" className="h-4 px-1.5 text-[10px]">超管</Badge> : null}
                </span>
                <span className="text-xs text-pretty text-muted-foreground">{t.summary}</span>
              </li>
            ))}
          </ul>
        )}
      </Card>

      <CreateTokenDialog
        open={creating}
        onOpenChange={setCreating}
        scopes={tokens.data?.scopes ?? []}
        expiryDays={tokens.data?.expiry_days ?? [30, 90, 180, 365, 0]}
        onCreated={(r) => {
          setFresh(r)
          qc.invalidateQueries({ queryKey: TOKEN_KEY })
        }}
      />
    </div>
  )
}

function TokenList({
  items,
  scopes,
  onRevoke,
}: {
  items: ApiToken[]
  scopes: ApiTokenScopeOption[]
  onRevoke: (t: ApiToken) => void
}) {
  const nameOf = (code: string) => scopes.find((s) => s.code === code)?.name ?? code
  return (
    <ul className="divide-y rounded-xl border">
      {items.map((t) => (
        <li key={t.id} className={cn("flex flex-wrap items-start gap-3 px-4 py-3", t.status !== "active" && "opacity-60")}>
          <div className="min-w-0 flex-1">
            <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
              {t.name}
              <code className="text-xs font-normal text-muted-foreground">psk_••••{t.hint}</code>
              <Badge variant={t.status === "active" ? "secondary" : "outline"} className="h-5 text-[11px]">
                {STATUS_LABEL[t.status]}
              </Badge>
            </p>
            <p className="mt-1 flex flex-wrap gap-1">
              {t.scopes.map((s) => (
                <Badge key={s} variant="outline" className="h-5 text-[11px] font-normal">
                  {nameOf(s)}
                </Badge>
              ))}
            </p>
            <p className="mt-1 text-xs text-muted-foreground tabular-nums">
              创建 {fmtTime(t.created_at)} · 最后使用 {fmtTime(t.last_used_at)}
              {t.last_used_ip ? `（${t.last_used_ip}）` : ""} · {t.expires_at ? `到期 ${fmtTime(t.expires_at)}` : "长期有效"}
            </p>
          </div>
          {t.status === "active" ? (
            <Button variant="ghost" size="sm" className="text-destructive hover:text-destructive" onClick={() => onRevoke(t)}>
              <Trash2Icon /> 吊销
            </Button>
          ) : null}
        </li>
      ))}
    </ul>
  )
}

function CreateTokenDialog({
  open,
  onOpenChange,
  scopes,
  expiryDays,
  onCreated,
}: {
  open: boolean
  onOpenChange: (o: boolean) => void
  scopes: ApiTokenScopeOption[]
  expiryDays: number[]
  onCreated: (r: { token: ApiToken; plain: string }) => void
}) {
  const [name, setName] = React.useState("")
  const [preset, setPreset] = React.useState("products")
  const [custom, setCustom] = React.useState<Set<string>>(new Set())
  const [destructive, setDestructive] = React.useState(false)
  const [days, setDays] = React.useState(90)
  React.useEffect(() => {
    if (open) {
      setName("")
      setPreset("products")
      setCustom(new Set())
      setDestructive(false)
      setDays(90)
    }
  }, [open])
  const available = new Set(scopes.filter((s) => s.available).map((s) => s.code))
  const presetScopes = (PRESETS.find((p) => p.key === preset)?.scopes ?? []).filter((s) => available.has(s))
  const chosen =
    preset === "custom"
      ? [...custom]
      : destructive && available.has(DESTRUCTIVE_SCOPE) && presetScopes.length > 0
        ? [...presetScopes, DESTRUCTIVE_SCOPE]
        : presetScopes
  const create = useMutation({
    mutationFn: () => apiTokenApi.create({ name: name.trim(), scopes: chosen, expires_in_days: days }),
    onSuccess: (r) => {
      onCreated(r)
      onOpenChange(false)
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "生成失败"),
  })
  const groups = [...new Set(scopes.map((s) => s.group))]
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[calc(100dvh-2rem)] overflow-y-auto sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>新建令牌</DialogTitle>
          <DialogDescription>给它起个能认出来的名字，比如「我电脑上的 Claude Code」。</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <label className="flex flex-col gap-1.5 text-sm">
            <span className="font-medium">名称</span>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={60} placeholder="我电脑上的 Claude Code" autoFocus />
          </label>
          <div className="flex flex-col gap-1.5 text-sm">
            <span className="font-medium">权限</span>
            <div role="radiogroup" className="grid gap-2">
              {PRESETS.map((p) => (
                <button
                  key={p.key}
                  type="button"
                  role="radio"
                  aria-checked={preset === p.key}
                  onClick={() => setPreset(p.key)}
                  className={cn(
                    "flex flex-col items-start rounded-lg border px-3 py-2 text-left transition-colors",
                    preset === p.key ? "border-primary bg-primary/5" : "hover:bg-muted/40"
                  )}
                >
                  <span className="font-medium">{p.label}</span>
                  <span className="text-xs text-muted-foreground">{p.desc}</span>
                </button>
              ))}
            </div>
            {preset === "custom" ? (
              <div className="mt-1 flex flex-col gap-2 rounded-lg border p-3">
                {groups.map((g) => (
                  <div key={g} className="flex flex-col gap-1">
                    <span className="text-xs text-muted-foreground">{g}</span>
                    {scopes
                      .filter((s) => s.group === g)
                      .map((s) => (
                        <label key={s.code} className={cn("flex items-start gap-2", !s.available && "opacity-50")}>
                          <input
                            type="checkbox"
                            className="mt-0.5 size-4 accent-primary"
                            disabled={!s.available}
                            checked={custom.has(s.code)}
                            onChange={(e) =>
                              setCustom((prev) => {
                                const next = new Set(prev)
                                if (e.target.checked) next.add(s.code)
                                else next.delete(s.code)
                                return next
                              })
                            }
                          />
                          <span>
                            <span className="text-sm">{s.name}</span>
                            <span className="block text-xs text-muted-foreground">
                              {s.desc}
                              {!s.available ? "（你没有这个权限）" : ""}
                            </span>
                          </span>
                        </label>
                      ))}
                  </div>
                ))}
              </div>
            ) : chosen.length === 0 ? (
              <p className="text-xs text-destructive">你的账号没有这个预设里的任何权限，请选「自定义」。</p>
            ) : available.has(DESTRUCTIVE_SCOPE) ? (
              <label className="mt-1 flex items-start gap-2 rounded-lg border p-3">
                <input
                  type="checkbox"
                  className="mt-0.5 size-4 accent-primary"
                  checked={destructive}
                  onChange={(e) => setDestructive(e.target.checked)}
                />
                <span>
                  <span className="text-sm">允许不可撤销的操作</span>
                  <span className="block text-xs text-muted-foreground">
                    删除、整表覆盖价格库存 / 图片 / 参数、提交上架、改订单状态、发货。不勾时 AI
                    看不到这些工具；勾了也会在每次执行前要求你确认。
                  </span>
                </span>
              </label>
            ) : null}
          </div>
          <label className="flex flex-col gap-1.5 text-sm">
            <span className="font-medium">有效期</span>
            <select
              value={days}
              onChange={(e) => setDays(Number(e.target.value))}
              className="h-9 rounded-md border bg-background px-3 text-sm"
            >
              {expiryDays.map((d) => (
                <option key={d} value={d}>
                  {d === 0 ? "长期有效" : `${d} 天`}
                </option>
              ))}
            </select>
          </label>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button onClick={() => create.mutate()} disabled={create.isPending || !name.trim() || chosen.length === 0}>
            {create.isPending ? <Loader2Icon className="animate-spin" /> : null}
            生成
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function ClientSnippets({ endpoint, token }: { endpoint: string; token: string }) {
  const snippets: Array<{ key: string; label: string; where: string; code: string }> = [
    {
      key: "claude-code",
      label: "Claude Code",
      where: "在终端运行：",
      code: `claude mcp add --transport http vup-shop ${endpoint} --header "Authorization: Bearer ${token}"`,
    },
    {
      key: "cursor",
      label: "Cursor",
      where: "写进 ~/.cursor/mcp.json（或项目里的 .cursor/mcp.json）：",
      code: JSON.stringify(
        { mcpServers: { "vup-shop": { url: endpoint, headers: { Authorization: `Bearer ${token}` } } } },
        null,
        2
      ),
    },
    {
      key: "claude-desktop",
      label: "Claude Desktop",
      where: "写进 claude_desktop_config.json（通过 mcp-remote 桥接，需要 Node.js）：",
      code: JSON.stringify(
        {
          mcpServers: {
            "vup-shop": {
              command: "npx",
              args: ["-y", "mcp-remote", endpoint, "--header", `Authorization: Bearer ${token}`],
            },
          },
        },
        null,
        2
      ),
    },
    {
      key: "codex",
      label: "Codex",
      where: "写进 ~/.codex/config.toml（通过 mcp-remote 桥接，需要 Node.js）：",
      code: `[mcp_servers.vup-shop]\ncommand = "npx"\nargs = ["-y", "mcp-remote", "${endpoint}", "--header", "Authorization: Bearer ${token}"]`,
    },
    {
      key: "other",
      label: "其他客户端",
      where: "支持 Streamable HTTP 的 MCP 客户端：",
      code: `URL:     ${endpoint}\nHeader:  Authorization: Bearer ${token}`,
    },
  ]
  return (
    <Tabs defaultValue="claude-code">
      <div className="-mx-1 overflow-x-auto px-1 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden">
        <TabsList className="inline-flex w-max">
          {snippets.map((s) => (
            <TabsTrigger key={s.key} value={s.key}>
              {s.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </div>
      {snippets.map((s) => (
        <TabsContent key={s.key} value={s.key} className="mt-3 flex flex-col gap-2">
          <p className="text-sm text-muted-foreground">{s.where}</p>
          <div className="relative rounded-lg border bg-muted/40">
            <pre className="overflow-x-auto p-3 pr-10 font-mono text-xs leading-relaxed whitespace-pre">{s.code}</pre>
            <CopyButton value={s.code} successMessage="已复制" className="absolute top-2 right-2" />
          </div>
        </TabsContent>
      ))}
    </Tabs>
  )
}
