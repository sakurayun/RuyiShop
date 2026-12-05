import { Link } from "react-router"
import { PackageOpenIcon } from "lucide-react"

type Props = {
  /** 当前所在 Tab，决定空态文案 */
  tab?: string
}

const COPY: Record<string, { title: string; sub: string }> = {
  all: { title: "还没有订单", sub: "去逛逛，挑些喜欢的东西" },
  pending_pay: { title: "没有待支付的订单", sub: "已支付的订单可在其他 Tab 中查看" },
  pending_form: { title: "没有待填表的订单", sub: "" },
  in_progress: { title: "暂无履约中的订单", sub: "" },
  pending_accept: { title: "没有待验收的订单", sub: "" },
  completed: { title: "暂无已完成订单", sub: "" },
  closed: { title: "暂无已关闭订单", sub: "" },
}

/** 列表空态：图标 + 文案 + CTA */
export function MOrderEmpty({ tab = "all" }: Props) {
  const c = COPY[tab] ?? COPY.all
  return (
    <div className="mt-16 flex flex-col items-center gap-3 px-8 text-center">
      <div className="grid size-16 place-items-center rounded-full bg-foreground/[0.04]">
        <PackageOpenIcon className="size-8 text-foreground/40" strokeWidth={1.5} />
      </div>
      <div className="text-[15px] font-semibold tracking-tight text-foreground">
        {c.title}
      </div>
      {c.sub && (
        <p className="text-[13px] text-muted-foreground">{c.sub}</p>
      )}
      <Link
        to="/"
        className="mt-2 grid h-10 place-items-center rounded-full bg-foreground px-6 text-[13px] font-medium text-white transition active:scale-[0.97]"
      >
        去逛逛
      </Link>
    </div>
  )
}
