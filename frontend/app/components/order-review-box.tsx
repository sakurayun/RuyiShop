import * as React from "react"
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { CheckCircle2Icon, StarIcon } from "lucide-react"

import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { Checkbox } from "~/components/animate-ui/components/base/checkbox"
import { ApiError } from "~/lib/api"
import { productApi, qaApi } from "~/lib/api/mall"
import { cn } from "~/lib/utils"
import { RichTextEditor } from "~/components/rich-text-editor"

// 订单评价表单。订单详情页在评价开放时再启用；当前由调用方 false && 隐藏。
export function OrderReviewBox({
  orderID,
  productID,
  firstSkuID,
}: {
  orderID: number
  productID: number
  firstSkuID: number | undefined
}) {
  const qc = useQueryClient()
  const productQuery = useQuery({
    queryKey: ["product", "by-id", productID],
    queryFn: () => productApi.publicGetByID(productID),
  })

  const [rating, setRating] = React.useState(5)
  const [content, setContent] = React.useState("")
  const [anonymous, setAnonymous] = React.useState(false)
  const [done, setDone] = React.useState(false)

  const code = productQuery.data?.code

  const submitMut = useMutation({
    mutationFn: () => {
      if (!code) throw new ApiError("商品信息加载中", 0)
      return qaApi.submitReview(code, {
        sku_id: firstSkuID,
        order_id: orderID,
        rating,
        content,
        is_anonymous: anonymous,
      })
    },
    onSuccess: () => {
      setDone(true)
      if (code) qc.invalidateQueries({ queryKey: ["qa", "reviews", code] })
    },
  })

  if (done) {
    return (
      <Card className="p-5">
        <div className="flex items-center gap-2 text-sm text-emerald-700 dark:text-emerald-400">
          <CheckCircle2Icon className="size-4" />
          评价已提交，感谢反馈！
        </div>
      </Card>
    )
  }

  return (
    <Card className="p-5">
      <h2 className="mb-3 text-sm font-medium tracking-tight">评价订单</h2>
      <form
        onSubmit={(e) => {
          e.preventDefault()
          submitMut.mutate()
        }}
        className="flex flex-col gap-4"
      >
        <FieldGroup>
          <Field>
            <FieldLabel>评分</FieldLabel>
            <StarPicker value={rating} onChange={setRating} />
          </Field>
          <Field>
            <FieldLabel>评价内容</FieldLabel>
            <RichTextEditor
              value={content}
              onChange={setContent}
              placeholder="说说体验如何（至少 5 字）"
              minRows={4}
            />
            <FieldDescription>
              提交后商家可回复一次；30 天内可补充
            </FieldDescription>
          </Field>
          <Field orientation="horizontal">
            <Checkbox
              id="anon"
              checked={anonymous}
              onCheckedChange={(v) => setAnonymous(v === true)}
            />
            <FieldLabel htmlFor="anon">匿名评价</FieldLabel>
          </Field>
        </FieldGroup>
        {submitMut.isError && (
          <FieldDescription className="text-destructive">
            {submitMut.error instanceof ApiError
              ? submitMut.error.message
              : "提交失败"}
          </FieldDescription>
        )}
        <div className="flex justify-end">
          <Button
            type="submit"
            disabled={submitMut.isPending || !code}
            className="h-10"
          >
            {submitMut.isPending ? "提交中..." : "提交评价"}
          </Button>
        </div>
      </form>
    </Card>
  )
}

function StarPicker({
  value,
  onChange,
}: {
  value: number
  onChange: (n: number) => void
}) {
  const [hover, setHover] = React.useState(0)
  const display = hover || value
  return (
    <div
      role="radiogroup"
      aria-label="评分"
      className="inline-flex items-center gap-1"
      onMouseLeave={() => setHover(0)}
    >
      {[1, 2, 3, 4, 5].map((i) => {
        const active = i <= display
        return (
          <button
            key={i}
            type="button"
            role="radio"
            aria-checked={i === value}
            aria-label={`${i} 星`}
            onClick={() => onChange(i)}
            onMouseEnter={() => setHover(i)}
            className={cn(
              "inline-flex size-11 items-center justify-center rounded-md transition-[color,transform] duration-150 active:scale-[0.92]",
              active
                ? "text-amber-500"
                : "text-muted-foreground/40 hover:text-amber-400/70",
            )}
          >
            <StarIcon
              className="size-6"
              fill={active ? "currentColor" : "none"}
              strokeWidth={1.5}
            />
          </button>
        )
      })}
      <span className="ml-2 text-xs tabular-nums text-muted-foreground">
        {display}/5
      </span>
    </div>
  )
}
