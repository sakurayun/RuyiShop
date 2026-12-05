import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  Trash2Icon,
  ExternalLinkIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Input } from "~/components/ui/input"
import { OwnerDataGrid } from "~/components/owner/owner-data-grid"
import { ApiError } from "~/lib/api"
import { filesApi, type FileMeta, type FileScene } from "~/lib/api/files"
import { watermarkApi } from "~/lib/api/watermark"
import { queryKeys } from "~/lib/query-keys"
import { useConfirm } from "~/components/confirm-dialog"
import { toast } from "sonner"

const PAGE_SIZE = 20

function humanSize(bytes: number) {
  const u = ["B", "KB", "MB", "GB"]
  let i = 0
  let n = bytes
  while (n >= 1024 && i < u.length - 1) {
    n /= 1024
    i++
  }
  return `${n.toFixed(n >= 10 || i === 0 ? 0 : 1)} ${u[i]}`
}

export default function FilesPage() {
  const [page, setPage] = React.useState(1)
  const [scene, setScene] = React.useState("")
  const qc = useQueryClient()
  const ask = useConfirm()
  const [headerSlot, setHeaderSlot] = React.useState<HTMLDivElement | null>(null)

  const listQuery = useQuery({
    queryKey: queryKeys.files.list({ page, size: PAGE_SIZE, scene: scene || undefined }),
    queryFn: () =>
      filesApi.list({ page, size: PAGE_SIZE, scene: scene || undefined }),
    placeholderData: (prev) => prev,
  })

  // 用于在每行展示水印开启状态：需要同时知道全局水印总开关、当前活跃库、以及该文件 scene 是否启用水印。
  const wmCfgQuery = useQuery({
    queryKey: ["system", "settings", "watermark"] as const,
    queryFn: () => watermarkApi.getConfig(),
    staleTime: 60_000,
  })
  const scenesQuery = useQuery({
    queryKey: queryKeys.fileScenes.list(),
    queryFn: () => filesApi.listScenes(),
    staleTime: 60_000,
  })
  const sceneByCode = React.useMemo(() => {
    const m = new Map<string, FileScene>()
    for (const s of scenesQuery.data ?? []) m.set(s.code, s)
    return m
  }, [scenesQuery.data])
  const wmGlobalEnabled = wmCfgQuery.data?.config?.enabled ?? false
  const wmActiveProvider = wmCfgQuery.data?.active_provider ?? ""

  const deleteMutation = useMutation({
    mutationFn: (publicId: string) => filesApi.remove(publicId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: queryKeys.files.all })
      toast.success("文件已删除")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  const total = listQuery.data?.total ?? 0
  const items = listQuery.data?.items
  const totalPages = Math.max(1, Math.ceil(total / PAGE_SIZE))

  const handleDelete = async (f: FileMeta) => {
    const ok = await ask({
      title: `删除文件 "${f.filename}"？`,
      tone: "destructive",
    })
    if (ok) deleteMutation.mutate(f.public_id)
  }

  const sceneCodes = React.useMemo(() => {
    const set = new Set<string>()
    for (const f of items ?? []) set.add(f.scene_code)
    return Array.from(set).sort()
  }, [items])

  return (
    <div className="flex flex-col gap-6 p-6">
      <header className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="text-2xl font-semibold">文件</h1>
          <p className="text-sm text-muted-foreground">
            所有上传到系统的文件。
            {listQuery.isPending ? " 加载中..." : ` 共 ${total} 个`}
          </p>
        </div>
        <div ref={setHeaderSlot} />
      </header>
      <OwnerDataGrid<FileMeta>
        headerSlot={headerSlot}
        data={items}
        loading={listQuery.isPending}
        errorText={
          listQuery.isError
            ? listQuery.error instanceof ApiError
              ? listQuery.error.message
              : "加载失败"
            : null
        }
        rowId={(f) => f.id}
        emptyText="没有文件。"
        tabs={[
          { value: "all", label: "全部" },
          ...sceneCodes.map((c) => ({
            value: c,
            label: c,
            filter: (f: FileMeta) => f.scene_code === c,
          })),
        ]}
        toolbar={
          <Input
            placeholder="按场景过滤（如 avatar）"
            value={scene}
            onChange={(e) => {
              setPage(1)
              setScene(e.target.value)
            }}
            className="max-w-xs"
          />
        }
        columns={[
          {
            id: "filename",
            header: "文件名",
            field: "filename",
            cell: (f) => <span className="font-medium">{f.filename}</span>,
          },
          {
            id: "scene_code",
            header: "场景",
            cell: (f) => <Badge variant="secondary">{f.scene_code}</Badge>,
          },
          {
            id: "mime",
            header: "类型",
            field: "mime",
            cell: (f) => <span className="text-muted-foreground">{f.mime}</span>,
          },
          {
            id: "size",
            header: "大小",
            field: "size",
            cell: (f) => (
              <span className="text-muted-foreground">{humanSize(f.size)}</span>
            ),
          },
          {
            id: "owner_id",
            header: "上传者",
            field: "owner_id",
            cell: (f) => (
              <span className="text-muted-foreground">
                {f.owner_id || "—"}
              </span>
            ),
          },
          {
            id: "watermark",
            header: "盲水印",
            cell: (f) => {
              const sc = sceneByCode.get(f.scene_code)
              const sceneEnabled = !!sc?.watermark_blind_enabled
              const isImage =
                f.mime === "image/png" ||
                f.mime === "image/jpeg" ||
                f.mime === "image/jpg"

              if (!sceneEnabled) {
                return (
                  <Badge variant="outline" className="text-muted-foreground">
                    未启用
                  </Badge>
                )
              }
              if (!isImage) {
                return (
                  <Badge
                    variant="outline"
                    className="text-muted-foreground"
                    title="该场景启用了水印，但水印仅对 image/png 与 image/jpeg 生效"
                  >
                    非图片
                  </Badge>
                )
              }
              if (!wmGlobalEnabled) {
                return (
                  <Badge
                    variant="outline"
                    className="border-amber-400/40 bg-amber-50 text-amber-700 dark:bg-amber-950/30 dark:text-amber-300"
                    title="该场景已勾选启用，但全局水印总开关处于关闭状态，实际不会嵌入"
                  >
                    场景已开 · 全局未开
                  </Badge>
                )
              }
              return (
                <div className="flex items-center gap-1.5">
                  <Badge className="bg-emerald-600 text-white">已启用</Badge>
                  {wmActiveProvider && (
                    <Badge variant="outline" className="font-mono text-[11px]">
                      {wmActiveProvider}
                    </Badge>
                  )}
                </div>
              )
            },
          },
          {
            id: "actions",
            header: "",
            width: 90,
            pin: "end",
            cell: (f) => (
              <div className="flex items-center gap-1">
                <Button asChild variant="ghost" size="icon-sm" aria-label="查看">
                  <a
                    href={filesApi.resolveUrl(f.url)}
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    <ExternalLinkIcon />
                  </a>
                </Button>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  onClick={() => handleDelete(f)}
                  aria-label="删除"
                >
                  <Trash2Icon />
                </Button>
              </div>
            ),
          },
        ]}
        footer={
          totalPages > 1 ? (
            <>
              <span className="text-muted-foreground">
                第 {page} / {totalPages} 页
              </span>
              <div className="flex items-center gap-2">
                <Button
                  variant="outline"
                  size="icon-sm"
                  disabled={page <= 1}
                  onClick={() => setPage((p) => p - 1)}
                >
                  <ChevronLeftIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon-sm"
                  disabled={page >= totalPages}
                  onClick={() => setPage((p) => p + 1)}
                >
                  <ChevronRightIcon />
                </Button>
              </div>
            </>
          ) : null
        }
      />
    </div>
  )
}
