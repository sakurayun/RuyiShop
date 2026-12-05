import * as React from "react"
import { useQuery } from "@tanstack/react-query"
import { DownloadIcon, FileTextIcon, SparklesIcon } from "lucide-react"

import { Card } from "~/components/ui/card"
import { Badge } from "~/components/ui/badge"
import { Skeleton } from "~/components/ui/skeleton"
import {
  formSchemaApi,
  isDisplayOnly,
  type FormFieldType,
  type FormSchemaView,
} from "~/lib/api/form-schema"
import { queryKeys } from "~/lib/query-keys"
import { resolveFileUrl } from "~/components/upload/file-uploader-url"
import { RichTextView } from "~/components/rich-text-editor"
import { fieldTypeMeta } from "./questionnaire-builder"

type Props = {
  productCode: string
  skuCode?: string
  addonOptionCodes: string[]
  shopCode?: string
  className?: string
}

export function FormPreview({
  productCode,
  skuCode,
  addonOptionCodes,
  shopCode,
  className,
}: Props) {
  const codes = addonOptionCodes.slice().sort()
  const query = useQuery({
    queryKey: queryKeys.forms.preview(productCode, skuCode ?? "", codes, shopCode),
    queryFn: () => formSchemaApi.preview(productCode, skuCode, codes, shopCode),
    enabled: !!productCode,
  })

  if (query.isPending) {
    return (
      <div className={className}>
        <Skeleton className="h-32 w-full rounded-xl" />
      </div>
    )
  }
  if (query.isError) {
    return (
      <Card className="p-6 text-sm text-destructive">
        加载表单预览失败
      </Card>
    )
  }
  const items = query.data ?? []
  if (items.length === 0) {
    return (
      <Card className={`flex items-center gap-3 p-4 ${className ?? ""}`}>
        <SparklesIcon className="size-4 text-emerald-600" />
        <span className="text-sm text-muted-foreground">
          当前所选规格 / 增项无需额外填写表单
        </span>
      </Card>
    )
  }
  return (
    <div className={`flex flex-col gap-3 ${className ?? ""}`}>
      <div className="text-sm text-muted-foreground">
        下单后您需要填写以下 {items.length} 份表单：
      </div>
      {items.map((s) => (
        <PreviewCard key={s.id} schema={s} />
      ))}
    </div>
  )
}

function PreviewCard({ schema }: { schema: FormSchemaView }) {
  return (
    <Card className="flex flex-col gap-3 p-4">
      <div className="flex items-center gap-2">
        <FileTextIcon className="size-4 text-muted-foreground" />
        <span className="font-medium tracking-tight">{schema.title}</span>
        <Badge
          variant={schema.subject_type === "sku" ? "default" : "secondary"}
          className="text-[10px]"
        >
          {schema.subject_type === "sku" ? "SKU" : "增项"}
        </Badge>
        {schema.is_required ? (
          <Badge className="bg-rose-600 text-[10px] text-white hover:bg-rose-600/90">
            必填
          </Badge>
        ) : (
          <Badge variant="outline" className="text-[10px]">
            可选
          </Badge>
        )}
      </div>
      {schema.description_rich ? (
        <RichTextView
          html={schema.description_rich}
          className="text-sm text-muted-foreground"
        />
      ) : schema.description ? (
        <p className="text-sm text-muted-foreground text-pretty">
          {schema.description}
        </p>
      ) : null}
      <ul className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
        {(schema.fields ?? [])
          .filter((f) => !isDisplayOnly(f.type as FormFieldType))
          .map((f) => {
            const meta = fieldTypeMeta(f.type as FormFieldType)
            const Icon = meta.icon
            return (
              <li
                key={f.id}
                className="flex items-center gap-2 rounded-md bg-muted/40 px-3 py-1.5"
              >
                <Icon className="size-3.5 shrink-0 text-muted-foreground" />
                <span className="flex-1 truncate text-sm">{f.label}</span>
                <Badge variant="outline" className="text-[10px]">
                  {meta.label}
                </Badge>
                {f.is_required && (
                  <span className="text-rose-600" aria-label="必填">
                    *
                  </span>
                )}
              </li>
            )
          })}
      </ul>
      {(schema.attachments ?? []).length > 0 && (
        <div className="flex flex-wrap gap-2 border-t pt-3">
          {schema.attachments.map((a) => (
            <a
              key={a.id}
              href={resolveFileUrl(a.url) ?? a.url}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1.5 rounded-md border bg-background px-2.5 py-1 text-xs hover:bg-muted"
            >
              <DownloadIcon className="size-3" />
              {a.name}
            </a>
          ))}
        </div>
      )}
    </Card>
  )
}
