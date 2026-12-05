import dayjs from "dayjs"
import utc from "dayjs/plugin/utc"

// utc 插件提供 utcOffset 的 setter 形式（dayjs(...).utcOffset(480)）。
dayjs.extend(utc)

export default dayjs
export type { ConfigType, Dayjs } from "dayjs"
