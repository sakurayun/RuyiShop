import {
  createContext,
  createRef,
  useEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react"

import dayjs, { type Dayjs } from "~/lib/dayjs"

export interface TimetableContextValue {
  readonly ref: RefObject<HTMLDivElement | null>
  readonly interval: number
  readonly scale: number
  readonly itemHeight: number
  /**
   * 日程块的"整块单位"（分钟）。
   * - 0：按真实时长比例渲染（日视图）
   * - >0：每条日程按该单位对齐并占满一格（周/月视图 = 1440 整天），同格内竖向堆叠
   */
  readonly blockUnit: number
  readonly focusedAt: Readonly<Dayjs>
  readonly endAt: Readonly<Dayjs>
  readonly startAt: Readonly<Dayjs>
  /** 实时 "now"（按 startAt.utcOffset 展示），每 30s 自动刷新 */
  readonly now: Readonly<Dayjs>
  readonly setFocusedAtRaw: (date: Readonly<Dayjs>) => void
}

const EIGHTY_PIXELS = 80
const THIRTY_MINUTES = 30

export const TimetableContext = createContext<TimetableContextValue>({
  ref: createRef<HTMLDivElement>(),
  interval: 30,
  scale: EIGHTY_PIXELS / THIRTY_MINUTES,
  itemHeight: 60,
  blockUnit: 0,
  startAt: dayjs(),
  endAt: dayjs(),
  focusedAt: dayjs(),
  now: dayjs(),
  setFocusedAtRaw() {
    return
  },
})

export interface TimetableProviderProps {
  readonly startAt: Readonly<Dayjs>
  readonly endAt: Readonly<Dayjs>
  readonly interval: number
  readonly scale: number
  readonly itemHeight: number
  readonly blockUnit?: number
  readonly children: ReactNode
  readonly initialFocus?: Readonly<Dayjs>
}

export const TimetableProvider = (props: TimetableProviderProps) => {
  const { children, initialFocus, blockUnit = 0, ...rest } = props
  // SSR/CSR 一致：默认 focusedAt 用 startAt（确定性 prop），
  // 客户端挂载后由 Timetable 的 effect 同步到 now。
  const [focusedAt, setFocusedAt] = useState<Readonly<Dayjs>>(
    () => initialFocus ?? rest.startAt,
  )
  // SSR/CSR 一致：now 默认也用 startAt，挂载后立即设为真实当前时间，并每 30s 刷新。
  const [now, setNow] = useState<Readonly<Dayjs>>(() => rest.startAt)
  const ref = useRef<HTMLDivElement>(null)

  const offset = rest.startAt.utcOffset()
  useEffect(() => {
    const tick = () => setNow(dayjs().utcOffset(offset))
    tick()
    const id = window.setInterval(tick, 30_000)
    return () => window.clearInterval(id)
  }, [offset])

  return (
    <TimetableContext.Provider
      value={{ ref, focusedAt, now, blockUnit, setFocusedAtRaw: setFocusedAt, ...rest }}
    >
      {children}
    </TimetableContext.Provider>
  )
}
