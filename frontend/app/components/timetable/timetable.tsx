import { useEffect, useRef, useState } from "react"

import type { Dayjs } from "~/lib/dayjs"
import { cn } from "~/lib/utils"
import { Empty } from "./empty"
import { Loading } from "./loading"
import { MinuteHand } from "./minute-hand"
import { ScheduleList } from "./schedule-list"
import type { Schedule } from "./types"
import { useSwapWheel } from "./use-swap-wheel"
import { useTimetable } from "./use-timetable"

export interface TimetableProps {
  readonly schedules: Schedule[]
  readonly swapDelta?: boolean
  readonly loading?: boolean
  /** 非 null 时，覆盖默认的 "自动跟随 now" 行为，滚到指定时间并停留 */
  readonly focusAt?: Dayjs | null
}

export const Timetable = (props: TimetableProps) => {
  const { schedules, swapDelta, loading, focusAt } = props
  const { ref, scale, interval, startAt, now, setFocusedAt, setFocusedAtRaw } =
    useTimetable()
  const [fromLeft, setFromLeft] = useState(0)
  const [mounted, setMounted] = useState(false)

  useSwapWheel(swapDelta ? ref : undefined)

  // 监听容器横向滚动
  useEffect(() => {
    const node = ref.current
    if (node == null) return
    const handle = (): void => setFromLeft(node.scrollLeft)
    node.addEventListener("scroll", handle, { passive: true })
    return () => node.removeEventListener("scroll", handle)
  }, [ref])

  // 自动滚动：
  // - focusAt 非空时滚到该时间并停留（供搜索定位用）
  // - focusAt 为空时跟随 "now" 居中（每 30s now 变化触发漂移）
  // - startAt 变化（切粒度 / 翻页）：startChanged=true，瞬移避免长距离 smooth 拖几秒
  // - 其它情况（now 推进 / focusAt 切换）：smooth 漂移
  const target = focusAt ?? now
  const targetMs = target.valueOf()
  const startMs = startAt.valueOf()
  const prevStartMs = useRef(startMs)
  useEffect(() => {
    if (loading === true) return
    const startChanged = prevStartMs.current !== startMs
    prevStartMs.current = startMs
    setFocusedAt(target, {
      behavior: mounted && !startChanged ? "smooth" : "auto",
      preventFocus: true,
    })
    if (!mounted) setMounted(true)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading, targetMs, startMs])

  // 滚动同步 focusedAt（保留：供未来读"视图中心时间"时用）。
  // 注意：getItemX 加了半格偏移，反算时间也要扣除同样的偏移。
  useEffect(() => {
    if (ref.current == null) return
    const halfTimetableWidth = ref.current.clientWidth / 2
    const logicalScroll = fromLeft + halfTimetableWidth
    const offsetPx = (interval * scale) / 2
    const newValue = startAt
      .clone()
      .add((logicalScroll - offsetPx) / scale, "minute")
    setFocusedAtRaw(newValue)
  }, [fromLeft, startAt, scale, interval, ref, setFocusedAtRaw])

  return (
    <div className={cn("relative h-full w-full")}>
      {/*
        Safari 上 sticky+relative 套娃失效，所以这里再开一层 absolute 包裹
      */}
      <div
        ref={ref}
        role="group"
        aria-label="时间轴"
        aria-live="polite"
        aria-busy={loading != null && loading}
        className={cn(
          "absolute left-0 top-0 h-full w-full select-none overflow-scroll",
        )}
        style={{
          WebkitOverflowScrolling: "touch",
          WebkitTransform: "translateZ(0px)",
        }}
      >
        {loading ? (
          <Loading />
        ) : schedules.length === 0 ? (
          <Empty />
        ) : (
          <>
            <ScheduleList schedules={schedules} />
            <MinuteHand />
          </>
        )}
      </div>
    </div>
  )
}
