import type { Dayjs } from "dayjs"
import { Fragment, memo, useMemo } from "react"

import { cn } from "~/lib/utils"
import { Spell } from "./spell"
import { TableData } from "./table-data"
import type { OrderedSchedule, Schedule, Segment } from "./types"
import { inRange, isOverlapping } from "./utils"
import { useTimetable } from "./use-timetable"

export interface ScheduleListProps {
  readonly schedules: Schedule[]
}

// 贪心分行：把彼此不重叠的 schedule 收成一行，剩下递归到下一行。复杂度 O(n^2)。
const orderSchedule = (
  schedules: readonly Schedule[],
  ordered: readonly OrderedSchedule[] = [],
  row = 0,
): OrderedSchedule[] => {
  if (schedules.length === 0) return ordered.concat()

  const uniques = schedules.reduce<readonly OrderedSchedule[]>((xs, a) => {
    const overlapped = xs.some((b) =>
      isOverlapping(
        [a.startAt, a.endAt],
        [b.schedule.startAt, b.schedule.endAt],
      ),
    )
    if (overlapped) return xs
    return xs.concat({ schedule: a, row })
  }, [])

  const dupes = schedules.filter(
    (v) => !uniques.map((o) => o.schedule).includes(v),
  )

  return orderSchedule(dupes, ordered.concat(uniques), row + 1)
}

const createDateSequence = (
  startAt: Readonly<Dayjs>,
  endAt: Readonly<Dayjs>,
  interval: number,
): readonly Readonly<Dayjs>[] => {
  const length = endAt.diff(startAt, "minute") / interval + 1
  return Array.from({ length }, (_, i) => startAt.clone().add(i * interval, "minute"))
}

const chunkByInterval = (
  schedules: OrderedSchedule[],
  interval: number,
  rangeStart: Readonly<Dayjs>,
  rangeEnd: Readonly<Dayjs>,
): Segment[] => {
  const dates = createDateSequence(rangeStart, rangeEnd, interval)

  return dates.flatMap((date) => ({
    date,
    schedules: schedules.filter((s) =>
      inRange(date, date.clone().add(interval, "minute"), s.schedule.startAt),
    ),
  })) as Segment[]
}

interface TableDataListProps {
  readonly segment: readonly OrderedSchedule[]
}

// 细粒度（日视图）：逐条按真实时间排布 + 全局分行。
const TableDataList = ({ segment }: TableDataListProps) => {
  const beginning = segment[0]?.schedule.startAt
  const { getWidth, getItemX, getItemY } = useTimetable()

  if (beginning == null) return null

  return (
    <ul
      className={cn("absolute left-0 top-0 z-50 mt-14")}
      style={{ transform: `translateX(${getItemX(beginning)}px)` }}
    >
      {segment.map(({ schedule, row }, i) => (
        <li
          key={`item-${i}-${row}`}
          data-row={row}
          className="absolute left-0 top-0"
          style={{
            transform: `translate(${getWidth(
              schedule.startAt.diff(beginning, "millisecond"),
            )}px, ${getItemY(row)}px)`,
          }}
        >
          <TableData schedule={schedule} />
        </li>
      ))}
    </ul>
  )
}

interface SlotColumnProps {
  readonly date: Readonly<Dayjs>
  readonly items: readonly Schedule[]
}

// 粗粒度（周/月视图）：一个"整天"桶——每条日程占满一天、对齐到该天、同桶内竖向堆叠。
const SlotColumn = ({ date, items }: SlotColumnProps) => {
  const { getItemX, itemHeight } = useTimetable()

  return (
    <ul
      className={cn("absolute left-0 top-0 z-50 mt-14")}
      style={{ transform: `translateX(${getItemX(date)}px)` }}
    >
      {items.map((schedule, i) => (
        <li
          key={`slot-item-${i}`}
          className="absolute left-0 top-0"
          style={{ transform: `translate(0px, ${itemHeight * i}px)` }}
        >
          <TableData schedule={schedule} />
        </li>
      ))}
    </ul>
  )
}

const ScheduleListPure = ({ schedules }: ScheduleListProps) => {
  const { interval, startAt, endAt, blockUnit } = useTimetable()

  // 刻度（Spell）始终按 interval 生成（天=30 分、周=半天、月=一天）。
  const tickDates = useMemo(
    () => createDateSequence(startAt, endAt, interval),
    [startAt, endAt, interval],
  )

  // 粗粒度：按 blockUnit（整天）分桶，桶内按开始时间排序竖向堆叠。
  const unitBuckets = useMemo(() => {
    if (blockUnit <= 0) return null
    return createDateSequence(startAt, endAt, blockUnit).map((date) => ({
      date,
      items: schedules
        .filter((s) =>
          inRange(date, date.clone().add(blockUnit, "minute"), s.startAt),
        )
        .sort((a, b) => a.startAt.diff(b.startAt, "millisecond")),
    }))
  }, [blockUnit, schedules, startAt, endAt])

  // 细粒度：原有的按时间分行 + 按 interval 分段。
  const fineSegments = useMemo(() => {
    if (blockUnit > 0) return null
    const ordered = orderSchedule(
      [...schedules].sort(
        (a, b) => a.startAt.diff(a.endAt) - b.startAt.diff(b.endAt),
      ),
    ).sort((a, b) =>
      a.schedule.startAt.diff(b.schedule.startAt, "millisecond"),
    )
    return chunkByInterval(ordered, interval, startAt, endAt)
  }, [blockUnit, schedules, interval, startAt, endAt])

  // 竖向堆叠高度：粗粒度取单日最多条数；细粒度取全局最大行号。
  const stackSize = useMemo(() => {
    if (unitBuckets) {
      return Math.max(1, ...unitBuckets.map((b) => b.items.length))
    }
    if (fineSegments) {
      return (
        fineSegments
          .flatMap((s) => s.schedules)
          .reduce((last, s) => Math.max(s.row, last), 0) + 1
      )
    }
    return 1
  }, [unitBuckets, fineSegments])

  return (
    <>
      {tickDates.map((date) => (
        <Spell key={date.toISOString()} date={date} size={stackSize} />
      ))}

      {unitBuckets
        ? unitBuckets.map((bucket, i) =>
            bucket.items.length > 0 ? (
              <SlotColumn key={`slot-${i}`} date={bucket.date} items={bucket.items} />
            ) : null,
          )
        : fineSegments!.map((segment, i) =>
            segment.schedules.length > 0 ? (
              <Fragment key={`segment-${i}`}>
                <TableDataList segment={segment.schedules} />
              </Fragment>
            ) : null,
          )}
    </>
  )
}

export const ScheduleList = memo(ScheduleListPure)
