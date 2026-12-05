import type { Dayjs } from "dayjs"

type DayjsPair = readonly [Readonly<Dayjs>, Readonly<Dayjs>]

export const inRange = (
  since: Readonly<Dayjs>,
  until: Readonly<Dayjs>,
  x: Readonly<Dayjs>,
): boolean => (x.isAfter(since) || x.isSame(since)) && x.isBefore(until)

export const isOverlapping = (
  [xStartAt, xEndAt]: DayjsPair,
  [yStartAt, yEndAt]: DayjsPair,
): boolean => {
  if (
    (xStartAt.isBefore(yStartAt) || xStartAt.isSame(yStartAt)) &&
    (xEndAt.isBefore(yEndAt) || xEndAt.isSame(yEndAt)) &&
    xEndAt.isAfter(yStartAt)
  ) {
    return true
  }
  if (
    (yStartAt.isBefore(xStartAt) || yStartAt.isSame(xStartAt)) &&
    (yEndAt.isBefore(xEndAt) || yEndAt.isSame(xEndAt)) &&
    yEndAt.isAfter(xStartAt)
  ) {
    return true
  }
  if (xStartAt.isSame(yStartAt) && xEndAt.isSame(yEndAt)) return true
  if (yStartAt.isAfter(xStartAt) && yEndAt.isBefore(xEndAt)) return true
  if (yStartAt.isBefore(xStartAt) && yEndAt.isAfter(xEndAt)) return true
  return false
}

export const isWindows = (): boolean => {
  if (typeof navigator === "undefined") return false
  return /Windows/i.test(navigator.userAgent)
}
