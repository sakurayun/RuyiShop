import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  CheckIcon,
  ChevronRightIcon,
  FolderIcon,
  FolderTreeIcon,
  ImageIcon,
  Loader2Icon,
  PaperclipIcon,
  PlusIcon,
  ReplyIcon,
  Trash2Icon,
  UploadCloudIcon,
  XIcon,
} from "lucide-react"

import { Badge } from "~/components/ui/badge"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import { Progress } from "~/components/ui/progress"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { useRightPanel } from "~/components/right-panel/right-panel-provider"
import { RightPanelFooter } from "~/components/right-panel/right-panel-footer"
import { ApiError } from "~/lib/api"
import { toast } from "sonner"
import { filesApi } from "~/lib/api/files"
import {
  contentApi,
  skuApi,
  qaApi,
  type ProductAttachment,
  type ProductAttribute,
  type ProductDeliveryStep,
  type ProductMedia,
  type SkuView,
} from "~/lib/api/mall"
import { cn } from "~/lib/utils"
import { queryKeys } from "~/lib/query-keys"
import { useConfirm } from "~/components/confirm-dialog"
import { FileUploaderUrl, resolveFileUrl } from "~/components/upload/file-uploader-url"
import { AuthImage } from "~/components/auth-image"
import { RichTextEditor, RichTextView } from "~/components/rich-text-editor"
import { useProductMerchantId } from "~/components/owner/product/product-merchant"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select"

// ============================ 媒体 ============================

export function MediaTab({ productID }: { productID: number }) {
  const qc = useQueryClient()
  const { open, close } = useRightPanel()
  const ask = useConfirm()
  const list = useQuery({
    queryKey: queryKeys.content.media(productID),
    queryFn: () => contentApi.listMedia(productID),
  })
  const del = useMutation({
    mutationFn: (id: number) => contentApi.deleteMedia(productID, id),
    onSuccess: () =>
      qc.invalidateQueries({ queryKey: queryKeys.content.media(productID) }),
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "删除失败"),
  })

  return (
    <Card className="p-6" data-anchor="gallery">
      <SectionHeader
        title="图片与视频"
        subtitle={`${list.data?.length ?? 0} 个 · 商品页轮播，按添加顺序展示`}
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              open({
                title: "新增媒体",
                content: <MediaForm productID={productID} onDone={close} />,
              })
            }
          >
            <PlusIcon /> 新增
          </Button>
        }
      />
      {!list.data?.length ? (
        <Empty>
          还没有轮播图或视频。封面在上方「封面图」里设置；这里添加商品页的轮播图和视频。
        </Empty>
      ) : (
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
          {list.data.map((m) => (
            <MediaCell
              key={m.id}
              media={m}
              onDelete={async () => {
                const ok = await ask({
                  title: "删除这个媒体？",
                  tone: "destructive",
                })
                if (ok) del.mutate(m.id)
              }}
            />
          ))}
        </div>
      )}
    </Card>
  )
}

function MediaCell({
  media,
  onDelete,
}: {
  media: ProductMedia
  onDelete: () => void
}) {
  const src = resolveFileUrl(media.url)
  return (
    <div className="group relative overflow-hidden rounded-xl border bg-muted">
      <div className="aspect-[4/3] w-full">
        {media.kind === "video" ? (
          <video
            src={src}
            className="size-full object-cover"
            muted
            playsInline
          />
        ) : (
          <AuthImage
            src={src}
            alt=""
            className="size-full object-cover outline outline-[1px] -outline-offset-1 outline-black/5"
            wrapperClassName="size-full"
          />
        )}
      </div>
      <div className="absolute top-2 left-2">
        <Badge variant="secondary" className="text-[10px]">
          {MEDIA_KIND_LABEL[media.kind] ?? media.kind}
        </Badge>
      </div>
      <button
        type="button"
        onClick={onDelete}
        aria-label="删除"
        className="absolute top-2 right-2 inline-flex size-8 items-center justify-center rounded-full bg-background/90 text-muted-foreground transition-opacity hover:text-destructive [@media(hover:hover)]:opacity-0 [@media(hover:hover)]:group-hover:opacity-100 [@media(hover:hover)]:focus-visible:opacity-100"
      >
        <Trash2Icon className="size-4" />
      </button>
    </div>
  )
}

const MEDIA_KIND_LABEL: Record<string, string> = { cover: "封面", gallery: "轮播", video: "视频" }

function MediaForm({
  productID,
  onDone,
}: {
  productID: number
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [kind, setKind] = React.useState<ProductMedia["kind"]>("gallery")
  const [url, setUrl] = React.useState("")
  const [error, setError] = React.useState<string | null>(null)
  const [submitting, setSubmitting] = React.useState(false)

  return (
    <form
      id="mall-media-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setError(null)
        setSubmitting(true)
        try {
          await contentApi.addMedia(productID, { kind, url })
          qc.invalidateQueries({
            queryKey: queryKeys.content.media(productID),
          })
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>类型</FieldLabel>
          <Select
            value={kind}
            onValueChange={(v) => setKind(v as ProductMedia["kind"])}
          >
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {/* 封面只认「基础信息」里的封面图，这里不再新增封面类媒体（旧数据照常显示） */}
              <SelectItem value="gallery">轮播图</SelectItem>
              <SelectItem value="video">视频</SelectItem>
            </SelectContent>
          </Select>
        </Field>
        <Field>
          <FieldLabel>{kind === "video" ? "视频" : "图片"}</FieldLabel>
          <FileUploaderUrl
            scene="mall"
            mode={kind === "video" ? "any" : "image"}
            ownerType="mall.product.media"
            value={url}
            onChange={setUrl}
          />
          <FieldDescription>支持本地上传，已上传文件保存为可访问 URL</FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">{error}</FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="mall-media-form" disabled={submitting}>
          {submitting ? "保存中..." : "添加"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

// ============================ 参数 ============================

export function AttributesTab({ productID }: { productID: number }) {
  const qc = useQueryClient()
  const { open, close } = useRightPanel()
  const ask = useConfirm()
  const list = useQuery({
    queryKey: queryKeys.content.attributes(productID),
    queryFn: () => contentApi.listAttributes(productID),
  })
  const del = useMutation({
    mutationFn: (id: number) => contentApi.deleteAttribute(productID, id),
    onSuccess: () =>
      qc.invalidateQueries({
        queryKey: queryKeys.content.attributes(productID),
      }),
  })

  return (
    <Card className="p-6">
      <SectionHeader
        title="参数"
        subtitle={`${list.data?.length ?? 0} 行`}
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              open({
                title: "新增参数",
                content: <AttributeForm productID={productID} onDone={close} />,
              })
            }
          >
            <PlusIcon /> 新增
          </Button>
        }
      />
      {!list.data?.length ? (
        <Empty>
          说明性参数（与规格无关）：交付格式、文件分辨率、版权说明…
        </Empty>
      ) : (
        <ul className="overflow-hidden rounded-lg border divide-y">
          {list.data.map((a) => (
            <AttrRow
              key={a.id}
              row={a}
              onDelete={async () => {
                const ok = await ask({
                  title: `删除参数 "${a.name}"？`,
                  tone: "destructive",
                })
                if (ok) del.mutate(a.id)
              }}
            />
          ))}
        </ul>
      )}
    </Card>
  )
}

function AttrRow({
  row,
  onDelete,
}: {
  row: ProductAttribute
  onDelete: () => void
}) {
  return (
    <li className="flex items-start justify-between gap-3 bg-card px-4 py-3 text-sm">
      <div className="flex-1">
        <div className="flex items-center gap-2">
          <span className="font-medium">{row.name}</span>
          {row.group && (
            <Badge variant="secondary" className="text-[10px]">
              {row.group}
            </Badge>
          )}
        </div>
        <div className="mt-0.5 text-muted-foreground text-pretty">
          {row.value}
        </div>
      </div>
      <Button size="icon-sm" variant="ghost" onClick={onDelete}>
        <Trash2Icon />
      </Button>
    </li>
  )
}

function AttributeForm({
  productID,
  onDone,
}: {
  productID: number
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [name, setName] = React.useState("")
  const [value, setValue] = React.useState("")
  const [group, setGroup] = React.useState("")
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  return (
    <form
      id="mall-attribute-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        try {
          await contentApi.addAttribute(productID, {
            name,
            value,
            group: group || undefined,
          })
          qc.invalidateQueries({
            queryKey: queryKeys.content.attributes(productID),
          })
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>参数名</FieldLabel>
          <Input
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="交付格式"
            required
          />
        </Field>
        <Field>
          <FieldLabel>参数值</FieldLabel>
          <Input
            value={value}
            onChange={(e) => setValue(e.target.value)}
            placeholder="PSD + PNG"
          />
        </Field>
        <Field>
          <FieldLabel>分组（可选）</FieldLabel>
          <Input
            value={group}
            onChange={(e) => setGroup(e.target.value)}
            placeholder="文件 / 时长 / 版权"
          />
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">{error}</FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="mall-attribute-form" disabled={submitting}>
          {submitting ? "保存中..." : "添加"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

// ============================ 交付流程 ============================

export function DeliveryTab({ productID }: { productID: number }) {
  const qc = useQueryClient()
  const { open, close } = useRightPanel()
  const ask = useConfirm()
  const list = useQuery({
    queryKey: queryKeys.content.steps(productID),
    queryFn: () => contentApi.listSteps(productID),
  })
  const del = useMutation({
    mutationFn: (id: number) => contentApi.deleteStep(productID, id),
    onSuccess: () =>
      qc.invalidateQueries({ queryKey: queryKeys.content.steps(productID) }),
  })

  const next = (list.data?.length ?? 0) + 1

  return (
    <Card className="p-6">
      <SectionHeader
        title="交付流程"
        subtitle={`${list.data?.length ?? 0} 步`}
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              open({
                title: "新增交付节点",
                content: (
                  <StepForm productID={productID} stepNo={next} onDone={close} />
                ),
              })
            }
          >
            <PlusIcon /> 新增节点
          </Button>
        }
      />
      {!list.data?.length ? (
        <Empty>
          仅说明性内容，不参与订单状态机；详情页用时间轴展示。
        </Empty>
      ) : (
        <ol className="relative pl-6">
          <span className="absolute top-2 bottom-2 left-2 w-px bg-border" />
          {list.data.map((s) => (
            <li key={s.id} className="relative pb-4">
              <span className="absolute -left-4 top-1.5 size-2.5 rounded-full bg-primary ring-4 ring-primary/15" />
              <div className="flex items-start justify-between gap-3">
                <div>
                  <div className="flex items-center gap-2">
                    <span className="font-medium">
                      <span className="tabular-nums text-muted-foreground">
                        #{s.step_no}
                      </span>{" "}
                      {s.title}
                    </span>
                    {s.owner_role && (
                      <Badge variant="outline" className="text-[10px]">
                        {s.owner_role}
                      </Badge>
                    )}
                    {s.expected_hours != null && (
                      <Badge variant="secondary" className="text-[10px]">
                        {s.expected_hours}h
                      </Badge>
                    )}
                  </div>
                  {s.description && (
                    <RichTextView
                      html={s.description}
                      className="mt-1 text-muted-foreground"
                    />
                  )}
                </div>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  onClick={async () => {
                    const ok = await ask({
                      title: `删除节点 "${s.title}"？`,
                      tone: "destructive",
                    })
                    if (ok) del.mutate(s.id)
                  }}
                >
                  <Trash2Icon />
                </Button>
              </div>
            </li>
          ))}
        </ol>
      )}
    </Card>
  )
}

function StepForm({
  productID,
  stepNo,
  onDone,
}: {
  productID: number
  stepNo: number
  onDone: () => void
}) {
  const qc = useQueryClient()
  const merchantID = useProductMerchantId(productID)
  const [no, setNo] = React.useState(stepNo)
  const [title, setTitle] = React.useState("")
  const [desc, setDesc] = React.useState("")
  const [hours, setHours] = React.useState<string>("")
  const [role, setRole] = React.useState("merchant")
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  return (
    <form
      id="mall-step-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        try {
          await contentApi.addStep(productID, {
            step_no: no,
            title,
            description: desc || undefined,
            expected_hours: hours === "" ? null : Number(hours),
            owner_role: role,
          })
          qc.invalidateQueries({
            queryKey: queryKeys.content.steps(productID),
          })
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>序号</FieldLabel>
          <Input
            type="number"
            value={no}
            onChange={(e) => setNo(Number(e.target.value))}
            min={1}
          />
        </Field>
        <Field>
          <FieldLabel>标题</FieldLabel>
          <Input
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            required
            placeholder="确认需求 / 出初稿 / 修改 …"
          />
        </Field>
        <Field>
          <FieldLabel>说明</FieldLabel>
          <RichTextEditor
            value={desc}
            onChange={setDesc}
            minRows={4}
            attachmentScene="mall-attachment"
            uploadMerchantId={merchantID}
          />
        </Field>
        <Field>
          <FieldLabel>预计小时</FieldLabel>
          <Input
            value={hours}
            onChange={(e) => setHours(e.target.value)}
            inputMode="numeric"
            placeholder="留空表示未估算"
          />
        </Field>
        <Field>
          <FieldLabel>负责角色</FieldLabel>
          <Select value={role} onValueChange={setRole}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="merchant">商家</SelectItem>
              <SelectItem value="anchor">主播</SelectItem>
              <SelectItem value="ops">运营</SelectItem>
            </SelectContent>
          </Select>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">{error}</FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="mall-step-form" disabled={submitting}>
          {submitting ? "保存中..." : "添加"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

// ============================ 附件 ============================

export function AttachmentsTab({ productID }: { productID: number }) {
  const qc = useQueryClient()
  const { open, close } = useRightPanel()
  const ask = useConfirm()
  const skus = useQuery({
    queryKey: queryKeys.skus.list(productID),
    queryFn: () => skuApi.list(productID),
  })
  const list = useQuery({
    queryKey: queryKeys.content.attachments(productID),
    queryFn: () => contentApi.listAttachments(productID),
  })
  const del = useMutation({
    mutationFn: (id: number) => contentApi.deleteAttachment(productID, id),
    onSuccess: () =>
      qc.invalidateQueries({
        queryKey: queryKeys.content.attachments(productID),
      }),
  })

  const groups = [
    ...(skus.data ?? []).map((sku) => ({
      id: sku.id as number | null,
      label: attachmentSkuLabel(sku),
    })),
    { id: null, label: "商品共享文件（所有 SKU）" },
    ...Array.from(
      new Set(
        (list.data ?? [])
          .filter(
            (a) =>
              a.sku_id != null &&
              !(skus.data ?? []).some((s) => s.id === a.sku_id)
          )
          .map((a) => a.sku_id!)
      )
    ).map((id) => ({ id: id as number | null, label: `已移除的 SKU #${id}` })),
  ]

  return (
    <Card className="p-6">
      <SectionHeader
        title="SKU 文件与附件"
        subtitle={`${list.data?.length ?? 0} 个`}
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              open({
                title: "新增附件",
                content: (
                  <AttachmentForm
                    productID={productID}
                    skuID={null}
                    skuLabel="商品共享文件（所有 SKU）"
                    onDone={close}
                  />
                ),
              })
            }
          >
            <PlusIcon /> 新增共享文件
          </Button>
        }
      />
      <p className="text-sm text-muted-foreground">
        按 SKU 上传独立的文件和配套附件。购买后仅交付对应规格及共享文件；已有共享文件可通过“调整归属”分配到指定
        SKU。
      </p>
      {(list.isPending || skus.isPending) && <Empty>正在加载文件与 SKU…</Empty>}
      {(list.error || skus.error || del.error) && (
        <p role="alert" className="text-sm text-destructive">
          {(list.error || skus.error || del.error)?.message}
        </p>
      )}
      {!skus.isPending &&
        !skus.error &&
        !list.isPending &&
        !list.error &&
        groups.map((group) => (
          <section
            key={group.id ?? "shared"}
            className="mt-4 rounded-lg border p-4"
          >
            <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
              <h3 className="min-w-0 font-medium break-words">{group.label}</h3>
              {(group.id === null ||
                skus.data?.some((s) => s.id === group.id)) && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    open({
                      title: `上传文件 · ${group.label}`,
                      content: (
                        <AttachmentForm
                          productID={productID}
                          skuID={group.id}
                          skuLabel={group.label}
                          onDone={close}
                        />
                      ),
                    })
                  }
                >
                  <PlusIcon /> 上传文件与附件
                </Button>
              )}
            </div>
            {!list.data?.some((a) => (a.sku_id ?? null) === group.id) && (
              <p className="text-sm text-muted-foreground">尚未上传文件</p>
            )}
            <ul className="flex flex-col gap-2">
              {list.data
                ?.filter((a) => (a.sku_id ?? null) === group.id)
                .map((a) => (
                  <AttachmentRow
                    key={a.id}
                    row={a}
                    onEdit={() =>
                      open({
                        title: "调整文件归属",
                        content: (
                          <AttachmentAssignmentForm
                            productID={productID}
                            row={a}
                            skus={skus.data ?? []}
                            onDone={close}
                          />
                        ),
                      })
                    }
                    onDelete={async () => {
                      const ok = await ask({
                        title: `删除附件 "${a.name}"？`,
                        tone: "destructive",
                      })
                      if (ok) del.mutate(a.id)
                    }}
                  />
                ))}
            </ul>
          </section>
        ))}
    </Card>
  )
}

function attachmentSkuLabel(sku: SkuView): string {
  return `${sku.code}${sku.memo ? ` · ${sku.memo}` : ""} · SKU #${sku.id}${sku.status === "hidden" ? "（已隐藏）" : sku.status === "sold_out" ? "（已售罄）" : ""}`
}

function AttachmentAssignmentForm({
  productID,
  row,
  skus,
  onDone,
}: {
  productID: number
  row: ProductAttachment
  skus: SkuView[]
  onDone: () => void
}) {
  const qc = useQueryClient()
  const [target, setTarget] = React.useState(
    row.sku_id == null ? "shared" : String(row.sku_id)
  )
  const save = useMutation({
    // 现有更新接口采用完整元数据，调整归属时保留文件类型、大小及目录。
    mutationFn: () =>
      contentApi.updateAttachment(productID, row.id, {
        ...row,
        sku_id: target === "shared" ? null : Number(target),
      }),
    onSuccess: async () => {
      await qc.invalidateQueries({
        queryKey: queryKeys.content.attachments(productID),
      })
      onDone()
    },
  })
  return (
    <form
      id="attachment-assignment-form"
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault()
        if (!save.isPending) save.mutate()
      }}
    >
      <p className="text-sm break-words">{row.name}</p>
      <Field>
        <FieldLabel>文件归属</FieldLabel>
        <Select
          value={target}
          onValueChange={(value) => {
            if (value) setTarget(value)
          }}
          disabled={save.isPending}
        >
          <SelectTrigger aria-label="文件归属 SKU">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="shared">商品共享文件（所有 SKU）</SelectItem>
            {skus.map((sku) => (
              <SelectItem key={sku.id} value={String(sku.id)}>
                {attachmentSkuLabel(sku)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <FieldDescription>
          修改后，已有订单也按新的文件归属提供下载。共享文件可供所有规格使用。
        </FieldDescription>
      </Field>
      {save.error && (
        <p role="alert" className="text-sm text-destructive">
          {save.error.message}
        </p>
      )}
      <RightPanelFooter>
        <Button
          type="button"
          variant="outline"
          onClick={onDone}
          disabled={save.isPending}
        >
          取消
        </Button>
        <Button
          type="submit"
          form="attachment-assignment-form"
          disabled={
            save.isPending ||
            (target !== "shared" &&
              !skus.some((sku) => String(sku.id) === target))
          }
        >
          {save.isPending ? "保存中…" : "保存归属"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

function AttachmentRow({
  row,
  onDelete,
  onEdit,
}: {
  row: ProductAttachment
  onDelete: () => void
  onEdit: () => void
}) {
  return (
    <li className="flex flex-wrap items-center gap-3 rounded-lg border bg-card p-3 text-sm">
      <div className="flex size-10 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
        <PaperclipIcon className="size-4" />
      </div>
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          <span className="truncate font-medium">{row.name}</span>
          {row.requires_purchase ? (
            <Badge variant="secondary" className="text-[10px]">
              购买可下载
            </Badge>
          ) : (
            <Badge variant="outline" className="text-[10px]">
              公开
            </Badge>
          )}
        </div>
        <div className="flex items-center gap-1.5 text-xs text-muted-foreground tabular-nums">
          {row.relative_path && (
            <span
              className="inline-flex max-w-[220px] items-center gap-1 truncate rounded bg-muted/60 px-1.5 py-0.5 text-[10px] text-foreground/70"
              title={row.relative_path + "/"}
            >
              <FolderIcon className="size-3 shrink-0" />
              <span className="truncate">{row.relative_path}/</span>
            </span>
          )}
          <span>{row.content_type ?? ""}</span>
          {row.size_bytes ? <span>· {formatBytes(row.size_bytes)}</span> : null}
          {row.sku_id ? <span>· sku #{row.sku_id}</span> : null}
        </div>
      </div>
      <Button size="sm" variant="outline" onClick={onEdit}>
        调整归属
      </Button>
      <Button
        size="icon-sm"
        variant="ghost"
        aria-label={`删除 ${row.name}`}
        onClick={onDelete}
      >
        <Trash2Icon />
      </Button>
    </li>
  )
}

function formatBytes(n: number): string {
  if (n < 1024) return `${n}B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)}KB`
  return `${(n / (1024 * 1024)).toFixed(2)}MB`
}

// ============================ 附件 · 批量上传表单 ============================

type AttachmentScope = "attachment" | "virtual_gift"

type BatchUploadStatus =
  | "pending"   // 已选中，等待上传
  | "uploading" // 正在调用 /files
  | "uploaded"  // 文件已上传到 storage，待落附件记录
  | "saving"    // 正在调用 /attachments
  | "saved"     // 已保存，列表里就是它
  | "error"     // 上传或保存失败，可重试或移除

type BatchRow = {
  /** 单调递增的本地 id，用作 React key 和 Map 键 */
  rid: number
  file: File
  /** 用户可编辑的展示名（默认 = 原始文件名） */
  name: string
  /** 来自文件夹拖拽的相对目录（不含文件名），形如 "pack/img"；扁平上传 = "" */
  relativePath: string
  status: BatchUploadStatus
  /** 上传完成后的 file_id，用于跨次重试时复用而不重传 */
  fileId?: number
  /** 上传完成后的对外引用地址（/api/v1/files/{token}），落附件记录用 */
  fileUrl?: string
  /** 已上传字节数 */
  uploaded: number
  errorMessage?: string
}

let batchRowSeq = 1

type PickedFile = { file: File; relativePath: string }

// readEntriesAll 循环调用 dirReader.readEntries 直到拿不到新条目。
// Chrome 一次最多返回 100 个，所以必须循环。
function readEntriesAll(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  return new Promise((resolve, reject) => {
    const acc: FileSystemEntry[] = []
    const pump = () => {
      reader.readEntries((batch) => {
        if (batch.length === 0) {
          resolve(acc)
          return
        }
        for (const e of batch) acc.push(e)
        pump()
      }, reject)
    }
    pump()
  })
}

async function walkEntry(
  entry: FileSystemEntry,
  prefix: string,
  out: PickedFile[],
): Promise<void> {
  if (entry.isFile) {
    const fileEntry = entry as FileSystemFileEntry
    const file = await new Promise<File>((res, rej) => fileEntry.file(res, rej))
    out.push({ file, relativePath: prefix })
    return
  }
  if (!entry.isDirectory) return
  const dir = entry as FileSystemDirectoryEntry
  const children = await readEntriesAll(dir.createReader())
  const childPrefix = prefix ? `${prefix}/${entry.name}` : entry.name
  await Promise.all(children.map((c) => walkEntry(c, childPrefix, out)))
}

/**
 * pickFromDataTransfer 把 drop 事件解析成 (file, relativePath) 列表。
 *   - 含 webkitGetAsEntry 的 items 走目录递归（保留路径）
 *   - 否则回退到 dataTransfer.files（扁平）
 *
 * 整个解析在浏览器内存里做，没有网络 I/O；大目录下也只是 entry 元数据列表。
 */
async function pickFromDataTransfer(dt: DataTransfer): Promise<PickedFile[]> {
  const items = dt.items
  if (items && items.length > 0 && typeof (items[0] as any).webkitGetAsEntry === "function") {
    const entries: FileSystemEntry[] = []
    for (let i = 0; i < items.length; i++) {
      const e = (items[i] as any).webkitGetAsEntry?.() as FileSystemEntry | null
      if (e) entries.push(e)
    }
    if (entries.length > 0) {
      const out: PickedFile[] = []
      await Promise.all(entries.map((e) => walkEntry(e, "", out)))
      // 单文件拖入也会走这条路径，relativePath 自然是空 = 根目录
      return out
    }
  }
  // 兜底：旧浏览器或剪贴板路径
  return Array.from(dt.files ?? []).map((file) => ({ file, relativePath: "" }))
}

/**
 * pickFromInput 从 <input type="file"> 取文件；
 * 若 input 标了 webkitdirectory，file.webkitRelativePath = "root/sub/foo.png"，
 * 这里剥掉文件名留 "root/sub" 当 relativePath。
 */
function pickFromInput(files: FileList): PickedFile[] {
  return Array.from(files).map((file) => {
    const wrp = (file as any).webkitRelativePath as string | undefined
    if (wrp && wrp.includes("/")) {
      const slash = wrp.lastIndexOf("/")
      return { file, relativePath: wrp.slice(0, slash) }
    }
    return { file, relativePath: "" }
  })
}

function AttachmentForm({
  productID,
  skuID,
  skuLabel,
  onDone,
}: {
  productID: number
  skuID: number | null
  skuLabel: string
  onDone: () => void
}) {
  const qc = useQueryClient()
  // 文件记到商品所在的店铺（不是后台当前选中的店铺）
  const merchantID = useProductMerchantId(productID)
  // scope=virtual_gift → mall-virtual-gift scene（任意格式 / 2GiB），下载走加密包链路
  // scope=attachment   → mall-attachment scene（白名单 / 50MB），下载走传统直链
  const [scope, setScope] = React.useState<AttachmentScope>("virtual_gift")
  const [requires, setRequires] = React.useState(true)
  const [rows, setRows] = React.useState<BatchRow[]>([])
  const [submitting, setSubmitting] = React.useState(false)
  const [globalError, setGlobalError] = React.useState<string | null>(null)
  const [dragOver, setDragOver] = React.useState(false)
  const [scanning, setScanning] = React.useState(false)
  const fileInputRef = React.useRef<HTMLInputElement>(null)
  const dirInputRef = React.useRef<HTMLInputElement>(null)

  // 用 callback ref 在挂载时强制 setAttribute("webkitdirectory")。
  // 直接在 JSX 上写 webkitdirectory 在部分 React/打包工具组合下会被当成
  // 未知 prop 静默丢掉，导致点击「选择文件夹」依然弹出普通文件选择器。
  const setDirInput = React.useCallback((el: HTMLInputElement | null) => {
    dirInputRef.current = el
    if (!el) return
    el.setAttribute("webkitdirectory", "")
    el.setAttribute("directory", "")
    el.setAttribute("mozdirectory", "")
  }, [])

  // 切换 scope 时已选文件未上传：清空，避免混用 scene 导致 file_id 不匹配；
  // 已上传/已保存的不要清，保留进度。
  React.useEffect(() => {
    setRows((prev) => prev.filter((r) => r.status === "saved"))
  }, [scope])

  const addPicked = (picked: PickedFile[]) => {
    if (picked.length === 0) return
    setRows((prev) => [
      ...prev,
      ...picked.map<BatchRow>(({ file, relativePath }) => ({
        rid: batchRowSeq++,
        file,
        name: file.name,
        relativePath,
        status: "pending",
        uploaded: 0,
      })),
    ])
  }

  const sceneCode =
    scope === "virtual_gift" ? "mall-virtual-gift" : "mall-attachment"

  const updateRow = (rid: number, patch: Partial<BatchRow>) => {
    setRows((prev) => prev.map((r) => (r.rid === rid ? { ...r, ...patch } : r)))
  }

  const removeRow = (rid: number) => {
    setRows((prev) => prev.filter((r) => r.rid !== rid))
  }

  /**
   * processRow 处理单行：
   *   1. 若还没拿到 fileId → 先调 filesApi.upload 上传到 storage
   *   2. 调 contentApi.addAttachment 落附件记录
   *
   * 返回 true 表示成功，false 表示失败（错误信息已写入 row.errorMessage）。
   */
  const processRow = async (row: BatchRow): Promise<boolean> => {
    let fileId = row.fileId
    let fileUrl = row.fileUrl
    if (fileId == null) {
      updateRow(row.rid, {
        status: "uploading",
        errorMessage: undefined,
        uploaded: 0,
      })
      try {
        const meta = await filesApi.uploadWithProgress(sceneCode, row.file, {
          ownerType: "mall.product.attachment",
          merchantId: merchantID,
          onProgress: (loaded) => {
            updateRow(row.rid, { uploaded: loaded })
          },
        })
        fileId = meta.id
        fileUrl = meta.url
        updateRow(row.rid, {
          status: "uploaded",
          fileId,
          fileUrl,
          uploaded: row.file.size,
        })
      } catch (err) {
        updateRow(row.rid, {
          status: "error",
          errorMessage: err instanceof ApiError ? err.message : "上传失败",
        })
        return false
      }
    }

    updateRow(row.rid, { status: "saving", errorMessage: undefined })
    try {
      await contentApi.addAttachment(productID, {
        sku_id: skuID,
        name: (row.name || row.file.name).trim() || row.file.name,
        url: fileUrl ?? "",
        size_bytes: row.file.size,
        content_type: row.file.type || undefined,
        requires_purchase: requires,
        scope,
        relative_path: row.relativePath || undefined,
      })
      updateRow(row.rid, { status: "saved" })
      return true
    } catch (err) {
      updateRow(row.rid, {
        status: "error",
        errorMessage: err instanceof ApiError ? err.message : "保存失败",
      })
      return false
    }
  }

  const pendingCount = rows.filter(
    (r) => r.status === "pending" || r.status === "uploaded" || r.status === "error",
  ).length
  const savedCount = rows.filter((r) => r.status === "saved").length

  const onSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (submitting) return
    if (pendingCount === 0) {
      setGlobalError("请先选择待上传的文件")
      return
    }
    setSubmitting(true)
    setGlobalError(null)
    let anyFailed = false
    // 串行处理，避免同时多个大文件 OOM 或挤满后端 worker；
    // 每行内部 upload + saveAttachment 仍是顺序两步。
    const targets = rows.filter(
      (r) =>
        r.status === "pending" ||
        r.status === "uploaded" ||
        r.status === "error",
    )
    for (const row of targets) {
      const ok = await processRow(row)
      if (!ok) anyFailed = true
    }
    qc.invalidateQueries({ queryKey: queryKeys.content.attachments(productID) })
    setSubmitting(false)
    if (!anyFailed) {
      onDone()
    } else {
      setGlobalError("部分文件未能保存，请检查列表中标红的项后重试")
    }
  }

  return (
    <form
      id="mall-attachment-form"
      className="flex flex-col gap-6"
      onSubmit={onSubmit}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>文件归属</FieldLabel>
          <p className="break-words text-sm">{skuLabel}</p>
          <FieldDescription>{skuID === null ? "本批文件由所有 SKU 共享。" : "本批所有文件均绑定此 SKU。"}</FieldDescription>
        </Field>
        <Field>
          <FieldLabel>类型</FieldLabel>
          <Select disabled={submitting} value={scope} onValueChange={(v) => setScope(v as AttachmentScope)}>
            <SelectTrigger>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="virtual_gift">
                虚拟礼物 · 任意格式 · 加密包下载（推荐）
              </SelectItem>
              <SelectItem value="attachment">
                普通附件 · 白名单格式 · 直链下载
              </SelectItem>
            </SelectContent>
          </Select>
          <FieldDescription>
            {scope === "virtual_gift"
              ? "支持任意文件格式（每个最大 2 GiB）；下载时自动嵌入溯源水印并打成 AES-256 加密 ZIP，密钥仅一次性发送。"
              : "仅支持 zip / pdf / 图片 / 设计源文件等白名单格式（每个最大 50 MB），用户直接下载原始文件。"}
          </FieldDescription>
        </Field>

        <Field>
          <FieldLabel>批量选择文件 / 文件夹</FieldLabel>
          <div
            onClick={() => {
              if (submitting || scanning) return
              fileInputRef.current?.click()
            }}
            onDragOver={(e) => {
              e.preventDefault()
              if (!submitting && !scanning) setDragOver(true)
            }}
            onDragLeave={() => setDragOver(false)}
            onDrop={async (e) => {
              e.preventDefault()
              setDragOver(false)
              if (submitting || scanning) return
              setScanning(true)
              try {
                const picked = await pickFromDataTransfer(e.dataTransfer)
                addPicked(picked)
              } catch (err) {
                setGlobalError(
                  err instanceof Error ? `读取目录失败：${err.message}` : "读取目录失败",
                )
              } finally {
                setScanning(false)
              }
            }}
            className={cn(
              "group relative flex cursor-pointer flex-col items-center justify-center gap-2 rounded-md border border-dashed bg-muted/30 px-4 py-8 text-sm",
              "transition-[transform,background-color,border-color,box-shadow] duration-200 ease-[cubic-bezier(.2,.8,.2,1)]",
              dragOver && "scale-[1.02] border-primary bg-primary/5 shadow-[0_0_0_4px_var(--color-primary)/8%]",
              (submitting || scanning) && "pointer-events-none opacity-60",
            )}
          >
            {scanning ? (
              <Loader2Icon className="size-6 animate-spin text-primary" />
            ) : dragOver ? (
              <FolderTreeIcon className="size-6 text-primary transition-transform duration-200" />
            ) : (
              <UploadCloudIcon className="size-6 text-muted-foreground" />
            )}
            <div className="text-center transition-colors duration-200">
              {scanning ? (
                <span className="font-medium text-primary">正在识别目录结构…</span>
              ) : dragOver ? (
                <span className="font-medium text-primary">
                  松开手即可保留目录结构
                </span>
              ) : (
                <>
                  <span className="font-medium">点击 / 拖拽 单文件、多文件、整个文件夹</span>
                  <div className="text-[11px] text-muted-foreground">
                    拖入文件夹时会保留完整子目录，下载时按原结构打包
                  </div>
                </>
              )}
            </div>
            <div className="mt-2 flex items-center gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={(e) => {
                  e.stopPropagation()
                  if (!submitting && !scanning) fileInputRef.current?.click()
                }}
                disabled={submitting || scanning}
              >
                <PaperclipIcon /> 选择文件
              </Button>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={(e) => {
                  e.stopPropagation()
                  if (!submitting && !scanning) dirInputRef.current?.click()
                }}
                disabled={submitting || scanning}
              >
                <FolderIcon /> 选择文件夹
              </Button>
            </div>
          </div>
          {/* hidden inputs 必须放在 dropzone div 之外：programmatic .click()
              触发的 click 事件会冒泡到 dropzone 上的 onClick，导致点「选择文件夹」
              先弹出文件选择器、关掉后才弹文件夹选择器。 */}
          <input
            ref={fileInputRef}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => {
              if (e.target.files?.length) addPicked(pickFromInput(e.target.files))
              e.target.value = ""
            }}
            disabled={submitting}
          />
          <input
            ref={setDirInput}
            type="file"
            multiple
            className="hidden"
            onChange={(e) => {
              if (e.target.files?.length) addPicked(pickFromInput(e.target.files))
              e.target.value = ""
            }}
            disabled={submitting}
          />
          {rows.length > 0 && (
            <FieldDescription>
              共 {rows.length} 项 · 待上传 {pendingCount} · 已保存 {savedCount}
              {(() => {
                const dirs = new Set(rows.map((r) => r.relativePath).filter(Boolean))
                return dirs.size > 0 ? ` · ${dirs.size} 个目录` : ""
              })()}
            </FieldDescription>
          )}
        </Field>

        {rows.length > 0 && (
          <Field>
            <BatchTreeView
              rows={rows}
              disabled={submitting}
              onRename={(rid, name) => updateRow(rid, { name })}
              onRemove={(rid) => removeRow(rid)}
            />
          </Field>
        )}

        <Field orientation="horizontal">
          <Checkbox
            id="att-requires"
            checked={requires}
            onCheckedChange={(v) => setRequires(v === true)}
            disabled={submitting}
          />
          <FieldLabel htmlFor="att-requires">需要购买后下载</FieldLabel>
        </Field>
      </FieldGroup>

      {globalError && (
        <FieldDescription className="text-destructive">{globalError}</FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone} disabled={submitting}>
          取消
        </Button>
        <Button
          type="submit"
          form="mall-attachment-form"
          disabled={submitting || pendingCount === 0}
        >
          {submitting
            ? `上传中… (${savedCount}/${rows.length})`
            : `添加 ${pendingCount} 项`}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

/**
 * BatchTreeView 把待上传行按 relativePath 折叠成树。
 *   - 同 relativePath 的行成一组（一组对应一个目录）
 *   - 空 relativePath 的行作为「未归类」组（拍平在最前面）
 *   - 用 <details> 实现折叠器；箭头通过 css transform 平滑旋转
 */
function BatchTreeView({
  rows,
  disabled,
  onRename,
  onRemove,
}: {
  rows: BatchRow[]
  disabled: boolean
  onRename: (rid: number, name: string) => void
  onRemove: (rid: number) => void
}) {
  // 保留行的原始顺序：以"首次出现"决定目录顺序
  const groups: { path: string; rows: BatchRow[] }[] = []
  const idx = new Map<string, number>()
  for (const r of rows) {
    const k = r.relativePath
    let i = idx.get(k)
    if (i == null) {
      i = groups.length
      idx.set(k, i)
      groups.push({ path: k, rows: [] })
    }
    groups[i].rows.push(r)
  }
  // 把根目录组排到最前
  groups.sort((a, b) => {
    if (a.path === "" && b.path !== "") return -1
    if (b.path === "" && a.path !== "") return 1
    return a.path.localeCompare(b.path)
  })

  return (
    <ul className="flex flex-col gap-2">
      {groups.map((g) => (
        <li key={g.path || "__root__"} className="rounded-lg border bg-card">
          <details
            open
            className="group/dir [&_summary::-webkit-details-marker]:hidden"
          >
            <summary className="flex cursor-pointer select-none items-center gap-2 rounded-t-lg px-3 py-2 text-xs font-medium text-muted-foreground hover:bg-muted/40">
              <ChevronRightIcon className="size-3.5 transition-transform duration-150 ease-out group-open/dir:rotate-90" />
              {g.path ? (
                <>
                  <FolderIcon className="size-3.5 text-foreground/70" />
                  <span className="truncate text-foreground/80" title={g.path}>
                    {g.path}/
                  </span>
                </>
              ) : (
                <>
                  <PaperclipIcon className="size-3.5 text-foreground/70" />
                  <span className="text-foreground/80">未归类</span>
                </>
              )}
              <span className="ml-auto tabular-nums">{g.rows.length} 个</span>
            </summary>
            <ul className="flex flex-col gap-1.5 px-2 pb-2 pt-1">
              {g.rows.map((r) => (
                <BatchRowItem
                  key={r.rid}
                  row={r}
                  disabled={disabled}
                  onRename={(name) => onRename(r.rid, name)}
                  onRemove={() => onRemove(r.rid)}
                />
              ))}
            </ul>
          </details>
        </li>
      ))}
    </ul>
  )
}

function BatchRowItem({
  row,
  disabled,
  onRename,
  onRemove,
}: {
  row: BatchRow
  disabled: boolean
  onRename: (name: string) => void
  onRemove: () => void
}) {
  const editable =
    row.status === "pending" ||
    row.status === "uploaded" ||
    row.status === "error"
  return (
    <li
      className={cn(
        "flex items-center gap-2 rounded-lg border bg-card p-2 text-sm",
        row.status === "error" && "border-destructive/50",
        row.status === "saved" && "opacity-70",
      )}
    >
      <div className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground">
        <PaperclipIcon className="size-4" />
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <Input
          value={row.name}
          onChange={(e) => onRename(e.target.value)}
          disabled={disabled || !editable}
          className="h-7 text-sm"
          placeholder={row.file.name}
        />
        <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground tabular-nums">
          {row.relativePath && (
            <span
              className="inline-flex max-w-[200px] items-center gap-1 truncate rounded bg-muted/60 px-1.5 py-0.5 text-foreground/70"
              title={`${row.relativePath}/`}
            >
              <FolderIcon className="size-3 shrink-0" />
              <span className="truncate">{row.relativePath}/</span>
            </span>
          )}
          <span>{formatBytes(row.file.size)}</span>
          {row.file.type && <span>· {row.file.type}</span>}
          <BatchStatusBadge row={row} />
          {row.status === "uploading" && row.file.size > 0 && (
            <span>· {Math.round((row.uploaded / row.file.size) * 100)}%</span>
          )}
        </div>
        {(row.status === "uploading" || row.status === "saving") && (
          <Progress
            className="h-1"
            value={
              row.status === "uploading" && row.file.size > 0
                ? (row.uploaded / row.file.size) * 100
                : 100
            }
            indeterminate={row.status === "saving"}
            aria-label={row.status === "saving" ? "落库中" : "上传进度"}
          />
        )}
      </div>
      {!disabled && row.status !== "saving" && row.status !== "uploading" && row.status !== "saved" && (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          onClick={onRemove}
          aria-label="移除"
        >
          <XIcon />
        </Button>
      )}
    </li>
  )
}

function BatchStatusBadge({ row }: { row: BatchRow }) {
  switch (row.status) {
    case "pending":
      return <Badge variant="outline" className="text-[10px]">待上传</Badge>
    case "uploading":
      return (
        <Badge variant="secondary" className="gap-1 text-[10px]">
          <Loader2Icon className="size-3 animate-spin" />
          上传中
        </Badge>
      )
    case "uploaded":
      return <Badge variant="secondary" className="text-[10px]">已上传</Badge>
    case "saving":
      return (
        <Badge variant="secondary" className="gap-1 text-[10px]">
          <Loader2Icon className="size-3 animate-spin" />
          落库中
        </Badge>
      )
    case "saved":
      return (
        <Badge variant="secondary" className="gap-1 text-[10px]">
          <CheckIcon className="size-3" />
          已保存
        </Badge>
      )
    case "error":
      return (
        <Badge variant="destructive" className="text-[10px]" title={row.errorMessage}>
          {row.errorMessage || "失败"}
        </Badge>
      )
  }
}

// ============================ FAQ ============================

export function QATab({
  productID,
  productCode,
}: {
  productID: number
  productCode: string
}) {
  const qc = useQueryClient()
  const ask = useConfirm()
  const list = useQuery({
    queryKey: queryKeys.qa.publicList(productCode),
    queryFn: () => qaApi.adminListFAQ(productID),
  })
  const del = useMutation({
    mutationFn: (id: number) => qaApi.adminDeleteQA(productID, id),
    onSuccess: () =>
      qc.invalidateQueries({ queryKey: queryKeys.qa.publicList(productCode) }),
  })
  const { open, close } = useRightPanel()

  const items = list.data ?? []

  return (
    <Card className="p-6">
      <SectionHeader
        title="FAQ"
        subtitle={`${items.length} 条`}
        action={
          <Button
            size="sm"
            variant="outline"
            onClick={() =>
              open({
                title: "新增 FAQ",
                content: (
                  <FAQForm
                    productID={productID}
                    productCode={productCode}
                    onDone={close}
                  />
                ),
              })
            }
          >
            <PlusIcon /> 新增 FAQ
          </Button>
        }
      />
      {items.length === 0 ? (
        <Empty>由你预设常见问题与解答；前台无 FAQ 时不会显示该入口。</Empty>
      ) : (
        <ul className="flex flex-col gap-3">
          {items.map((q) => (
            <li
              key={q.id}
              className="rounded-lg border bg-card p-4 text-sm"
            >
              <div className="flex items-start justify-between gap-3">
                <div className="flex-1">
                  <div className="flex items-center gap-2">
                    <p className="font-medium text-pretty">{q.question_text}</p>
                    {!q.is_public && (
                      <Badge variant="outline" className="text-[10px]">
                        未发布
                      </Badge>
                    )}
                  </div>
                  <div className="mt-2 rounded-md bg-muted/50 px-3 py-2">
                    <RichTextView html={q.answer_text ?? ""} />
                  </div>
                </div>
                <div className="flex items-center gap-1">
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() =>
                      open({
                        title: "编辑 FAQ",
                        content: (
                          <FAQForm
                            productID={productID}
                            productCode={productCode}
                            initial={q}
                            onDone={close}
                          />
                        ),
                      })
                    }
                  >
                    编辑
                  </Button>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    onClick={async () => {
                      const ok = await ask({
                        title: "删除这条 FAQ？",
                        tone: "destructive",
                      })
                      if (ok) del.mutate(q.id)
                    }}
                  >
                    <Trash2Icon />
                  </Button>
                </div>
              </div>
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

function FAQForm({
  productID,
  productCode,
  initial,
  onDone,
}: {
  productID: number
  productCode: string
  initial?: { id: number; question_text: string; answer_text?: string; is_public: boolean; sort_order: number }
  onDone: () => void
}) {
  const qc = useQueryClient()
  const merchantID = useProductMerchantId(productID)
  const [question, setQuestion] = React.useState(initial?.question_text ?? "")
  const [answer, setAnswer] = React.useState(initial?.answer_text ?? "")
  const [isPublic, setIsPublic] = React.useState(initial?.is_public ?? true)
  const [sortOrder, setSortOrder] = React.useState(initial?.sort_order ?? 0)
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  return (
    <form
      id="mall-faq-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        try {
          if (initial) {
            await qaApi.adminUpdateFAQ(productID, initial.id, {
              question_text: question,
              answer_text: answer,
              is_public: isPublic,
              sort_order: sortOrder,
            })
          } else {
            await qaApi.adminCreateFAQ(productID, {
              question_text: question,
              answer_text: answer,
              is_public: isPublic,
              sort_order: sortOrder,
            })
          }
          qc.invalidateQueries({
            queryKey: queryKeys.qa.publicList(productCode),
          })
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>问题</FieldLabel>
          <Input
            value={question}
            onChange={(e) => setQuestion(e.target.value)}
            required
            placeholder="例：是否包含源文件？"
          />
        </Field>
        <Field>
          <FieldLabel>解答</FieldLabel>
          <RichTextEditor
            value={answer}
            onChange={setAnswer}
            placeholder="详细说明，主播在前台可以直接看到。"
            minRows={5}
            attachmentScene="mall-attachment"
            uploadMerchantId={merchantID}
          />
        </Field>
        <Field>
          <FieldLabel>排序</FieldLabel>
          <Input
            type="number"
            value={sortOrder}
            onChange={(e) => setSortOrder(Number(e.target.value))}
          />
        </Field>
        <Field orientation="horizontal">
          <Checkbox
            id="faq-public"
            checked={isPublic}
            onCheckedChange={(v) => setIsPublic(v === true)}
          />
          <FieldLabel htmlFor="faq-public">前台展示</FieldLabel>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">{error}</FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="mall-faq-form" disabled={submitting}>
          {submitting ? "保存中..." : initial ? "保存" : "创建"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

// ============================ 评价 ============================

export function ReviewsTab({
  productID,
  productCode,
}: {
  productID: number
  productCode: string
}) {
  const qc = useQueryClient()
  const list = useQuery({
    queryKey: queryKeys.qa.publicReviews(productCode, {}),
    queryFn: () => qaApi.publicListReviews(productCode, { size: 100 }),
  })
  const { open, close } = useRightPanel()

  const items = list.data?.items ?? []
  return (
    <Card className="p-6">
      <SectionHeader
        title="评价"
        subtitle={`${items.length} 条`}
        action={null}
      />
      {items.length === 0 ? (
        <Empty>已完成订单的主播可以提交评价；商家可回复一次。</Empty>
      ) : (
        <ul className="flex flex-col gap-3">
          {items.map((r) => (
            <li key={r.id} className="rounded-lg border bg-card p-4 text-sm">
              <div className="flex items-center gap-2">
                <Stars rating={r.rating} />
                <span className="text-xs text-muted-foreground tabular-nums">
                  #{r.is_anonymous ? "匿名" : r.reviewer_user_id}
                  {r.created_at && ` · ${new Date(r.created_at).toLocaleString()}`}
                </span>
              </div>
              <RichTextView html={r.content} className="mt-2" />
              {r.reply_text ? (
                <div className="mt-3 rounded-md bg-muted/50 px-3 py-2">
                  <div className="text-xs text-muted-foreground">商家回复</div>
                  <RichTextView html={r.reply_text} className="mt-0.5" />
                </div>
              ) : (
                <Button
                  size="sm"
                  variant="outline"
                  className="mt-2"
                  onClick={() =>
                    open({
                      title: "回复评价",
                      content: (
                        <ReplyForm
                          productID={productID}
                          productCode={productCode}
                          reviewID={r.id}
                          onDone={close}
                        />
                      ),
                    })
                  }
                >
                  <ReplyIcon /> 回复
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  )
}

function ReplyForm({
  productID,
  productCode,
  reviewID,
  onDone,
}: {
  productID: number
  productCode: string
  reviewID: number
  onDone: () => void
}) {
  const qc = useQueryClient()
  const merchantID = useProductMerchantId(productID)
  const [text, setText] = React.useState("")
  const [submitting, setSubmitting] = React.useState(false)
  const [error, setError] = React.useState<string | null>(null)

  return (
    <form
      id="mall-reply-form"
      className="flex flex-col gap-6"
      onSubmit={async (e) => {
        e.preventDefault()
        setSubmitting(true)
        setError(null)
        try {
          await qaApi.adminReply(productID, reviewID, { reply_text: text })
          qc.invalidateQueries({
            queryKey: queryKeys.qa.publicReviews(productCode, {}),
          })
          onDone()
        } catch (err) {
          setError(err instanceof ApiError ? err.message : "保存失败")
        } finally {
          setSubmitting(false)
        }
      }}
    >
      <FieldGroup>
        <Field>
          <FieldLabel>回复</FieldLabel>
          <RichTextEditor
            value={text}
            onChange={setText}
            minRows={5}
            attachmentScene="mall-attachment"
            uploadMerchantId={merchantID}
          />
          <FieldDescription>仅可回复一次</FieldDescription>
        </Field>
      </FieldGroup>
      {error && (
        <FieldDescription className="text-destructive">{error}</FieldDescription>
      )}
      <RightPanelFooter>
        <Button type="button" variant="outline" onClick={onDone}>
          取消
        </Button>
        <Button type="submit" form="mall-reply-form" disabled={submitting}>
          {submitting ? "保存中..." : "发布"}
        </Button>
      </RightPanelFooter>
    </form>
  )
}

// ============================ 公共子组件 ============================

function SectionHeader({
  title,
  subtitle,
  action,
}: {
  title: string
  subtitle?: string
  action?: React.ReactNode
}) {
  return (
    <div className="mb-4 flex items-center justify-between">
      <div>
        <h2 className="text-lg font-semibold tracking-tight">{title}</h2>
        {subtitle && (
          <p className="text-sm text-muted-foreground tabular-nums">{subtitle}</p>
        )}
      </div>
      {action}
    </div>
  )
}

function Empty({ children }: { children: React.ReactNode }) {
  return (
    <div className="rounded-lg border-2 border-dashed bg-muted/20 px-4 py-8 text-center text-sm text-muted-foreground text-pretty">
      <ImageIcon className="mx-auto mb-2 size-5 opacity-50" />
      {children}
    </div>
  )
}

export function Stars({ rating }: { rating: number }) {
  return (
    <span className="inline-flex items-center gap-0.5 tabular-nums" aria-label={`${rating} 星`}>
      {[1, 2, 3, 4, 5].map((i) => (
        <span
          key={i}
          className={
            i <= rating
              ? "text-amber-500"
              : "text-muted-foreground/30"
          }
          aria-hidden
        >
          ★
        </span>
      ))}
    </span>
  )
}
