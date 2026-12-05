import { memo } from "react"

import { cn } from "~/lib/utils"
import type { Schedule } from "./types"
import { useInView } from "./use-in-view"
import { useTimetable } from "./use-timetable"

export interface TableDataProps {
  readonly schedule: Schedule
}

/**
 * 这是唯一知道每条 schedule 精确尺寸的层；children 用 width:100% / height:100% 填充。
 */
const TableDataPure = (props: TableDataProps) => {
  const { schedule } = props
  const { getWidth, itemHeight, blockUnit, scale, ref: timetable } = useTimetable()

  const { ref, inView } = useInView<HTMLDivElement>({
    root: timetable.current,
    rootMargin: "200px",
    initialInView: false,
  })

  // blockUnit>0：整块占满一个单位（周/月 = 整天）；否则按真实时长比例。
  const width =
    blockUnit > 0
      ? blockUnit * scale
      : getWidth(schedule.endAt.diff(schedule.startAt, "millisecond"))

  return (
    <div
      ref={ref}
      className={cn(
        "transition-opacity duration-500",
        inView ? "opacity-100" : "opacity-0",
      )}
      style={{ width, height: itemHeight }}
    >
      {schedule.node}
    </div>
  )
}

export const TableData = memo(TableDataPure)
