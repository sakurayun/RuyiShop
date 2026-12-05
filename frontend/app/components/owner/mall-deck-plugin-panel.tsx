import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ImageIcon, Loader2Icon, Trash2Icon, UploadCloudIcon } from "lucide-react"
import { toast } from "sonner"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { ApiError } from "~/lib/api"
import { deckPluginApi, type DeckPluginRelease } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { useConfirm } from "~/components/confirm-dialog"

export function MallDeckPluginPanel({ productID }: { productID: number }) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const fileInputRef = React.useRef<HTMLInputElement>(null)
  const [busy, setBusy] = React.useState(false)

  const query = useQuery({
    queryKey: queryKeys.content.deckPlugin(productID),
    queryFn: async () => {
      try {
        return await deckPluginApi.list(productID)
      } catch (e) {
        if (e instanceof ApiError && e.status === 404) {
          return { plugin_id: "", items: [] as DeckPluginRelease[] }
        }
        throw e
      }
    },
  })

  const invalidate = () => {
    qc.invalidateQueries({ queryKey: queryKeys.content.deckPlugin(productID) })
    qc.invalidateQueries({ queryKey: queryKeys.products.detail(productID) })
    qc.invalidateQueries({ queryKey: queryKeys.products.all })
    qc.invalidateQueries({ queryKey: queryKeys.content.media(productID) })
  }

  const syncCover = useMutation({
    mutationFn: () => deckPluginApi.syncCover(productID),
    onSuccess: async () => {
      toast.success("已从插件同步封面与简介")
      await invalidate()
    },
    onError: (e) =>
      toast.error(e instanceof ApiError ? e.message : "同步封面失败"),
  })

  const remove = useMutation({
    mutationFn: (version: string) => deckPluginApi.remove(productID, version),
    onSuccess: () => {
      toast.success("已删除该版本")
      invalidate()
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const items = query.data?.items ?? []
  const pluginId = query.data?.plugin_id || items[0]?.plugin_id || ""

  const upload = async (file: File) => {
    setBusy(true)
    try {
      await deckPluginApi.upload(productID, file)
      toast.success("已签发并保存插件版本")
      await invalidate()
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : "上传失败")
    } finally {
      setBusy(false)
      if (fileInputRef.current) fileInputRef.current.value = ""
    }
  }

  const confirmDelete = async (row: DeckPluginRelease) => {
    const ok = await ask({
      title: `删除版本 ${row.version}？`,
      description: row.is_latest
        ? "这是当前最新版。删除后会把上一版标为最新。"
        : "仅删除这一条发行记录，不影响其它版本。",
      tone: "destructive",
      confirmText: "删除",
    })
    if (ok) remove.mutate(row.version)
  }

  return (
    <Card className="p-6">
      <div className="mb-4 flex items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold tracking-tight">Deck 插件包</h2>
          <p className="text-muted-foreground mt-1 text-sm">
            上传 <code>.vtdplugin</code>
            ，服务端解析 plugin.json 与 readme.md、计算 MD5 并 HMAC 签发。包内必须包含
            非空 <code>readme.md</code> 与 <code>plugin.json</code> 声明的 icon。商品封面为空时会读取该
            icon 补全；每次上传或点「同步封面」会用 readme 里版本号之前的功能介绍刷新列表摘要和详情（空 HTML 也会被覆盖）。买家只能在 VtubeDeck 客户端校验与安装。
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
        <Button
          type="button"
          variant="outline"
          disabled={busy || syncCover.isPending || items.length === 0}
          onClick={() => syncCover.mutate()}
        >
          {syncCover.isPending ? (
            <Loader2Icon className="size-4 animate-spin" />
          ) : (
            <ImageIcon className="size-4" />
          )}
          同步封面与简介
        </Button>
        <Button
          type="button"
          disabled={busy}
          onClick={() => fileInputRef.current?.click()}
        >
          {busy ? (
            <Loader2Icon className="size-4 animate-spin" />
          ) : (
            <UploadCloudIcon className="size-4" />
          )}
          上传版本
        </Button>
        </div>
        <input
          ref={fileInputRef}
          type="file"
          accept=".vtdplugin,application/zip"
          className="hidden"
          onChange={(event) => {
            const file = event.target.files?.[0]
            if (file) void upload(file)
          }}
        />
      </div>

      {pluginId ? (
        <p className="text-muted-foreground mb-3 text-xs">
          包名 <code>{pluginId}</code>
        </p>
      ) : null}

      {query.isPending ? (
        <p className="text-muted-foreground text-sm">加载中…</p>
      ) : null}

      {query.isError ? (
        <p className="text-destructive text-sm">
          {query.error instanceof ApiError ? query.error.message : "加载失败"}
        </p>
      ) : null}

      {!query.isPending && items.length === 0 ? (
        <p className="text-muted-foreground text-sm">
          尚未上传插件包。上架前至少需要一个版本。
        </p>
      ) : null}

      <ul className="flex flex-col gap-2">
        {items.map((row) => (
          <li
            key={row.id}
            className="flex items-start justify-between gap-3 rounded-lg border px-3 py-2"
          >
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium tabular-nums">{row.version}</span>
                {row.is_latest ? <Badge>最新</Badge> : null}
                {row.uploaded_at ? (
                  <span className="text-muted-foreground text-xs tabular-nums">
                    {new Date(row.uploaded_at).toLocaleString("zh-CN")}
                  </span>
                ) : null}
              </div>
              {row.readme_md ? (
                <p className="text-muted-foreground mt-1 line-clamp-3 whitespace-pre-wrap text-xs leading-relaxed">
                  {row.readme_md}
                </p>
              ) : null}
              <div className="text-muted-foreground mt-1 break-all font-mono text-[11px]">
                MD5 {row.file_md5}
              </div>
              <div className="text-muted-foreground break-all font-mono text-[11px]">
                SIG {row.signature}
              </div>
            </div>
            <Button
              type="button"
              variant="ghost"
              size="icon"
              disabled={remove.isPending}
              onClick={() => void confirmDelete(row)}
            >
              <Trash2Icon className="size-4" />
            </Button>
          </li>
        ))}
      </ul>
    </Card>
  )
}
