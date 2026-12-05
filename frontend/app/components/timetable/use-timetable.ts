import type { Dayjs } from "dayjs"
import { useContext } from "react"

import { TimetableContext, type TimetableContextValue } from "./context"

const getItemX =
  (ctx: TimetableContextValue) =>
  (date: Readonly<Dayjs>): number => {
    const { startAt, scale, interval } = ctx
    // 整体右移半格：让 startAt 时刻的标签（居中绘制）从 x=0 开始可见，
    // 而不是溢出到容器左侧之外被裁掉。
    return date.diff(startAt, "minute") * scale + (interval * scale) / 2
  }

const getItemY =
  (ctx: TimetableContextValue) =>
  (row: number): number => {
    return ctx.itemHeight * row
  }

const getWidth =
  (ctx: TimetableContextValue) =>
  (ms: number): number => {
    const MINUTE = 60
    const SECOND = 1000
    return (ms / SECOND / MINUTE) * ctx.scale
  }

export interface SetFocusedAtParam {
  readonly behavior?: ScrollBehavior
  readonly preventFocus?: boolean
}

const setFocusedAt =
  (ctx: TimetableContextValue) =>
  (date: Readonly<Dayjs>, params: SetFocusedAtParam = {}): void => {
    const { ref, setFocusedAtRaw } = ctx
    setFocusedAtRaw(date)

    if (ref.current == null) return
    // 复用 getItemX，与 Spell / MinuteHand 的坐标系保持一致
    const x = getItemX(ctx)(date)

    ref.current.scrollTo({
      top: 0,
      left: x - ref.current.clientWidth / 2,
      behavior: params.behavior ?? "smooth",
    })

    if (params.preventFocus) return

    const destination =
      date.minute() <= 30
        ? date.clone().minute(0).second(0).millisecond(0)
        : date.clone().minute(30).second(0).millisecond(0)

    const anchor = document.getElementById(destination.toISOString())
      ?.firstElementChild

    if (anchor instanceof HTMLAnchorElement) {
      anchor.focus({ preventScroll: true })
    }
  }

export interface UseTimetableResponse extends TimetableContextValue {
  readonly getItemX: (date: Readonly<Dayjs>) => number
  readonly getItemY: (row: number) => number
  readonly getWidth: (ms: number) => number
  readonly setFocusedAt: (
    date: Readonly<Dayjs>,
    params?: SetFocusedAtParam,
  ) => void
}

export const useTimetable = (): UseTimetableResponse => {
  const ctx = useContext(TimetableContext)
  return {
    ...ctx,
    getItemX: getItemX(ctx),
    getItemY: getItemY(ctx),
    getWidth: getWidth(ctx),
    setFocusedAt: setFocusedAt(ctx),
  }
}
