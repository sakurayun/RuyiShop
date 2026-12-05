import * as React from "react"
import { useNavigate } from "react-router"
import { useMutation, useQueryClient } from "@tanstack/react-query"
import { gsap } from "gsap"
import { useGSAP } from "@gsap/react"
import { ArrowLeftIcon, ChevronRightIcon } from "lucide-react"
import { toast } from "sonner"

import { SuperAdminGate } from "~/components/owner/super-admin-gate"
import {
  UserMultiSelect,
  type UserMultiSelectValue,
} from "~/components/owner/user-multi-select"
import { Button } from "~/components/ui/button"
import { Card } from "~/components/ui/card"
import { Input } from "~/components/ui/input"
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field"
import { FileUploaderUrl } from "~/components/upload/file-uploader-url"
import { useConfirm } from "~/components/confirm-dialog"
import { AnimatedText } from "~/components/animated-text"
import { ApiError } from "~/lib/api"
import { merchantApi } from "~/lib/api/mall"
import { queryKeys } from "~/lib/query-keys"
import { useShop } from "~/lib/shop-context"
import { RESERVED_TOP_LEVEL } from "~/lib/shop-paths"
import { cn } from "~/lib/utils"

gsap.registerPlugin(useGSAP)

export default function MallShopCreatePage() {
  return (
    <SuperAdminGate>
      <MallShopCreateBody />
    </SuperAdminGate>
  )
}

function MallShopCreateBody() {
  const qc = useQueryClient()
  const ask = useConfirm()
  const navigate = useNavigate()
  const { setCurrentMerchantId } = useShop()
  const rootRef = React.useRef<HTMLDivElement>(null)

  const [step, setStep] = React.useState<1 | 2>(1)
  const [code, setCode] = React.useState("")
  const [name, setName] = React.useState("")
  const [logoURL, setLogoURL] = React.useState("")
  const [owners, setOwners] = React.useState<UserMultiSelectValue[]>([])

  const dirty =
    code.trim() !== "" ||
    name.trim() !== "" ||
    logoURL !== "" ||
    owners.length > 0

  useGSAP(
    () => {
      const mm = gsap.matchMedia()
      mm.add("(prefers-reduced-motion: no-preference)", () => {
        gsap.from("[data-enter]", {
          opacity: 0,
          y: 10,
          duration: 0.32,
          stagger: 0.08,
          ease: "power2.out",
        })
      })
    },
    { scope: rootRef }
  )

  const createMut = useMutation({
    mutationFn: () =>
      merchantApi.adminCreate({
        code: code.trim(),
        name: name.trim(),
        logo_url: logoURL || undefined,
        owner_user_id: owners[0]!.id,
      }),
    onSuccess: (row) => {
      qc.invalidateQueries({ queryKey: queryKeys.merchants.all })
      setCurrentMerchantId(row.id)
      toast.success("店铺已创建")
      navigate("/owner/mall/shops")
    },
    onError: (e) => toast.error(e instanceof ApiError ? e.message : "创建失败"),
  })

  // 店铺 code 就是前台地址 /<code>：格式与系统保留路径和后端 ValidateShopCode 一致
  const codeError = shopCodeError(code.trim())
  const identityReady = code.trim().length > 0 && !codeError && name.trim().length > 0
  const ownerReady = owners.length === 1

  const leaveToList = async () => {
    if (!dirty) {
      navigate("/owner/mall/shops")
      return
    }
    const ok = await ask({
      title: "放弃创建？",
      description: "已填写的内容不会保存。",
      confirmText: "放弃",
      tone: "destructive",
    })
    if (ok) navigate("/owner/mall/shops")
  }

  return (
    <div ref={rootRef} className="flex flex-col gap-6 p-6">
      <header
        data-enter
        className="flex flex-wrap items-start justify-between gap-3"
      >
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-balance">
            创建店铺
          </h1>
          <p className="text-sm text-pretty text-muted-foreground">
            先确认店铺身份，再指定唯一店主。创建后可在店铺设置里补全简介与团队。
          </p>
        </div>
        <Button
          variant="ghost"
          type="button"
          onClick={() => void leaveToList()}
          className="active:scale-[0.96]"
        >
          <ArrowLeftIcon data-icon="inline-start" />
          返回列表
        </Button>
      </header>

      <div data-enter className="flex items-center gap-2 text-sm">
        <StepChip
          n={1}
          label="店铺身份"
          active={step === 1}
          done={step === 2}
        />
        <ChevronRightIcon className="size-4 text-muted-foreground" />
        <StepChip n={2} label="指定店主" active={step === 2} done={false} />
      </div>

      <Card
        data-enter
        className="overflow-hidden p-6 shadow-[0_1px_2px_rgba(0,0,0,0.04),0_8px_24px_rgba(0,0,0,0.04)]"
      >
        <div
          className="t-page-slide min-h-[28rem] overflow-hidden"
          data-page={String(step)}
        >
          <section className="t-page" data-page-id="1" aria-hidden={step !== 1}>
            <FieldGroup className="max-w-xl gap-5">
              <Field>
                <FieldLabel htmlFor="shop-code">店铺 code</FieldLabel>
                <Input
                  id="shop-code"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                  placeholder="shop-a"
                  autoComplete="off"
                  spellCheck={false}
                  aria-invalid={!!codeError}
                />
                <FieldDescription className={cn(codeError && "text-destructive")}>
                  {codeError ??
                    (code.trim()
                      ? `店铺地址：${typeof window === "undefined" ? "" : window.location.origin}/${code.trim()}（创建后不可更改）`
                      : "店铺的前台地址就是「域名/code」，建议小写字母、数字和短横线。创建后不可更改。")}
                </FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor="shop-name">店铺名</FieldLabel>
                <Input
                  id="shop-name"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder="店名"
                />
              </Field>
              <Field>
                <FieldLabel>Logo（可选）</FieldLabel>
                <FileUploaderUrl
                  scene="mall"
                  mode="image"
                  ownerType="mall.shop.logo"
                  value={logoURL}
                  onChange={setLogoURL}
                />
              </Field>
            </FieldGroup>
          </section>
          <section className="t-page" data-page-id="2" aria-hidden={step !== 2}>
            <div className="max-w-xl">
              <FieldLabel className="mb-2">店主</FieldLabel>
              <UserMultiSelect
                value={owners}
                onChange={setOwners}
                maxSelected={1}
                emptyLabel="尚未指定店主"
                placeholder="搜索用户名 / 昵称 / B 站 UID"
                visibleRows={6}
              />
              <FieldDescription className="mt-2">
                创建后该用户成为唯一 owner。转让店主需走成员管理之外的系统流程。
              </FieldDescription>
            </div>
          </section>
        </div>

        <div className="mt-6 flex items-center justify-between gap-3 border-t pt-4">
          {step === 1 ? (
            <>
              <Button
                type="button"
                variant="ghost"
                onClick={() => void leaveToList()}
                className="active:scale-[0.96]"
              >
                取消
              </Button>
              <Button
                type="button"
                disabled={!identityReady}
                onClick={() => setStep(2)}
                className="active:scale-[0.96]"
              >
                下一步
                <ChevronRightIcon data-icon="inline-end" />
              </Button>
            </>
          ) : (
            <>
              <Button
                type="button"
                variant="ghost"
                onClick={() => setStep(1)}
                className="active:scale-[0.96]"
              >
                上一步
              </Button>
              <Button
                type="button"
                disabled={!ownerReady || createMut.isPending}
                onClick={() => createMut.mutate()}
                className="active:scale-[0.96]"
              >
                <AnimatedText
                  value={createMut.isPending ? "创建中..." : "创建店铺"}
                />
              </Button>
            </>
          )}
        </div>
      </Card>
    </div>
  )
}

function StepChip({
  n,
  label,
  active,
  done,
}: {
  n: number
  label: string
  active: boolean
  done: boolean
}) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 rounded-full px-2.5 py-1 text-xs font-medium tabular-nums transition-colors duration-200",
        active
          ? "bg-foreground text-background"
          : done
            ? "bg-muted text-foreground"
            : "bg-muted/60 text-muted-foreground"
      )}
    >
      <span>{n}</span>
      {label}
    </span>
  )
}

/** 店铺 code 的问题（空串不提示）：只能用字母、数字、- 和 _，不能是系统页面的地址。 */
function shopCodeError(code: string): string | null {
  if (!code) return null
  if (!/^[A-Za-z0-9][A-Za-z0-9_-]{0,59}$/.test(code))
    return "只能用字母、数字、- 和 _，以字母或数字开头，最长 60 个字符"
  if (RESERVED_TOP_LEVEL.has(code.toLowerCase()))
    return `「${code}」是系统页面的地址，不能用作店铺 code`
  return null
}
