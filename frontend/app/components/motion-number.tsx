import * as React from "react"
import { AnimatePresence, motion } from "motion/react"

import { cn } from "~/lib/utils"

type MotionNumberProps = {
  value: string
  className?: string
  /** 单字符之间的 stagger 间隔（秒），默认 0.04s */
  stagger?: number
}

/**
 * MotionNumber — 字符级 spring pop-in 动画的数字 / 价格展示组件。
 *
 * - 把字符串拆成逐位 motion.span，相同位置上字符未变 → 元素复用、不动画；
 *   字符变化 → 旧元素退场（blur + 下移 + 淡出），新元素进场（blur + 上滑 + 淡入）。
 * - 通过 mode="popLayout" 让旧字符离场不阻塞新字符进入，长度变化时（"100" ↔ "1000"）也能稳定衔接。
 * - 无障碍：保留 aria-label = 完整字符串。
 *
 * 参考 transitions-dev #02 number-pop-in。
 */
export function MotionNumber({
  value,
  className,
  stagger = 0.04,
}: MotionNumberProps) {
  const chars = React.useMemo(() => value.split(""), [value])
  return (
    <span
      className={cn("inline-flex tabular-nums leading-none", className)}
      aria-label={value}
    >
      {chars.map((ch, i) => (
        <span
          key={i}
          className="relative inline-flex justify-center overflow-hidden"
          style={{ minWidth: ch === "." || ch === "," ? "0.3em" : "0.6em" }}
        >
          <AnimatePresence mode="popLayout" initial={false}>
            <motion.span
              key={`${i}-${ch}`}
              initial={{ y: -10, opacity: 0, filter: "blur(2px)" }}
              animate={{ y: 0, opacity: 1, filter: "blur(0px)" }}
              exit={{ y: 10, opacity: 0, filter: "blur(2px)" }}
              transition={{
                type: "spring",
                stiffness: 320,
                damping: 30,
                delay: i * stagger,
              }}
              className="inline-block"
            >
              {ch}
            </motion.span>
          </AnimatePresence>
        </span>
      ))}
    </span>
  )
}
