import type { CSSProperties, ReactNode } from "react"
import { useEffect, useRef, useState } from "react"
import { gsap } from "gsap"
import { useReducedMotion } from "motion/react"

export type BubbleMenuItem = {
  label: string
  href: string
  ariaLabel?: string
  rotation?: number
  /** 药丸左上的图标（可选）；建议复用对应页面在侧栏的同款图标以保持识别一致。 */
  icon?: ReactNode
  hoverStyles?: {
    bgColor?: string
    textColor?: string
  }
}

export type BubbleMenuProps = {
  // 是否仅渲染汉堡按钮（不渲染 logo 气泡）；按钮以 inline 形式嵌入到外部布局中。
  // 由调用方控制 isOpen / onToggle，便于跟其他 UI 联动。
  isOpen: boolean
  onToggle: () => void
  items: BubbleMenuItem[]
  className?: string
  style?: CSSProperties
  menuAriaLabel?: string
  menuBg?: string
  menuContentColor?: string
  animationEase?: string
  animationDuration?: number
  staggerDelay?: number
  // 触发按钮额外的 className（控制尺寸/形状）
  buttonClassName?: string
  // 透传给按钮的 onMouseEnter/Leave，用于联动跟随圆环文案。
  buttonProps?: React.ButtonHTMLAttributes<HTMLButtonElement>
  /** logo 内容（可选）；不传则不渲染 logo 气泡。 */
  logo?: ReactNode | string
}

export default function BubbleMenu({
  isOpen,
  onToggle,
  items,
  className,
  style,
  menuAriaLabel = "Toggle menu",
  menuBg = "#fff",
  menuContentColor = "#111",
  animationEase = "back.out(1.5)",
  animationDuration = 0.5,
  staggerDelay = 0.12,
  buttonClassName,
  buttonProps,
  logo,
}: BubbleMenuProps) {
  const [showOverlay, setShowOverlay] = useState(false)
  const overlayRef = useRef<HTMLDivElement>(null)
  const scrimRef = useRef<HTMLDivElement>(null)
  const bubblesRef = useRef<HTMLAnchorElement[]>([])
  const labelRefs = useRef<HTMLSpanElement[]>([])
  const reduce = useReducedMotion()
  // 菜单项较多时（如把整套商城功能页都下放到主菜单），超大药丸会在桌面被裁切、
  // 移动端底部点不到。>6 项自动切换为紧凑尺寸，配合可滚动遮罩兜底。
  const compact = items.length > 6

  useEffect(() => {
    if (isOpen) setShowOverlay(true)
  }, [isOpen])

  useEffect(() => {
    const overlay = overlayRef.current
    const scrim = scrimRef.current
    const bubbles = bubblesRef.current.filter(Boolean)
    const labels = labelRefs.current.filter(Boolean)
    if (!overlay || !bubbles.length) return

    if (isOpen) {
      gsap.set(overlay, { display: "flex" })
      gsap.killTweensOf([...bubbles, ...labels, scrim].filter(Boolean))
      // 降级：尊重 prefers-reduced-motion，直接定格到最终态，不做弹入/位移。
      if (reduce) {
        if (scrim) gsap.set(scrim, { autoAlpha: 1 })
        gsap.set(bubbles, { scale: 1, transformOrigin: "50% 50%" })
        gsap.set(labels, { y: 0, autoAlpha: 1 })
        return
      }
      if (scrim) {
        gsap.set(scrim, { autoAlpha: 0 })
        gsap.to(scrim, { autoAlpha: 1, duration: 0.4, ease: "power2.out" })
      }
      gsap.set(bubbles, { scale: 0, transformOrigin: "50% 50%" })
      gsap.set(labels, { y: 24, autoAlpha: 0 })

      bubbles.forEach((bubble, i) => {
        const delay = i * staggerDelay + gsap.utils.random(-0.05, 0.05)
        const tl = gsap.timeline({ delay })
        tl.to(bubble, {
          scale: 1,
          duration: animationDuration,
          ease: animationEase,
        })
        if (labels[i]) {
          tl.to(
            labels[i],
            {
              y: 0,
              autoAlpha: 1,
              duration: animationDuration,
              ease: "power3.out",
            },
            "-=" + animationDuration * 0.9,
          )
        }
      })
    } else if (showOverlay) {
      gsap.killTweensOf([...bubbles, ...labels, scrim].filter(Boolean))
      const finish = () => {
        gsap.set(overlay, { display: "none" })
        setShowOverlay(false)
      }
      if (reduce) {
        finish()
        return
      }
      if (scrim) gsap.to(scrim, { autoAlpha: 0, duration: 0.25, ease: "power2.in" })
      gsap.to(labels, {
        y: 24,
        autoAlpha: 0,
        duration: 0.2,
        ease: "power3.in",
      })
      gsap.to(bubbles, {
        scale: 0,
        duration: 0.2,
        ease: "power3.in",
        onComplete: finish,
      })
    }
  }, [isOpen, showOverlay, animationEase, animationDuration, staggerDelay, reduce])

  useEffect(() => {
    const handleResize = () => {
      if (isOpen) {
        const bubbles = bubblesRef.current.filter(Boolean)
        const isDesktop = window.innerWidth >= 900
        bubbles.forEach((bubble, i) => {
          const item = items[i]
          if (bubble && item) {
            const rotation = isDesktop ? (item.rotation ?? 0) : 0
            gsap.set(bubble, { rotation })
          }
        })
      }
    }
    window.addEventListener("resize", handleResize)
    return () => window.removeEventListener("resize", handleResize)
  }, [isOpen, items])

  return (
    <>
      <style>{`
        .bubble-menu .menu-line {
          transition: transform 0.3s ease, opacity 0.3s ease;
          transform-origin: center;
        }
        /* 品牌色磨砂背板：把整套菜单从“漂浮白块”收束成一个有意为之的深色聚焦面，
           顶部透出一抹品牌色光晕，提升白药丸的对比与高级感。 */
        .bubble-menu-scrim {
          background:
            radial-gradient(120% 90% at 50% -10%,
              color-mix(in oklab, var(--brand-primary) 32%, transparent) 0%,
              transparent 55%),
            rgba(10, 10, 14, 0.62);
          -webkit-backdrop-filter: blur(22px) saturate(135%);
          backdrop-filter: blur(22px) saturate(135%);
        }
        /* 不支持/关闭透明度时退化为实底，保证文字与药丸始终清晰。 */
        @media (prefers-reduced-transparency: reduce) {
          .bubble-menu-scrim {
            -webkit-backdrop-filter: none;
            backdrop-filter: none;
            background:
              radial-gradient(120% 90% at 50% -10%,
                color-mix(in oklab, var(--brand-primary) 38%, transparent) 0%,
                transparent 55%),
              rgba(10, 10, 14, 0.94);
          }
        }
        /* 图标芯片：静态带本项强调色的浅色底；药丸 hover 填充强调色时翻成白色描边。 */
        .bubble-menu-items .pill-icon {
          display: inline-flex;
          align-items: center;
          justify-content: center;
          border-radius: 1rem;
          background: color-mix(in oklab, var(--hover-bg) 16%, transparent);
          color: var(--hover-bg);
          transition: background-color .3s ease, color .3s ease, transform .3s ease;
        }
        .bubble-menu-items .pill-link:hover .pill-icon {
          background: rgba(255, 255, 255, 0.24);
          color: #fff;
        }
        @media (min-width: 900px) {
          .bubble-menu-items .pill-link {
            transform: rotate(var(--item-rot));
          }
          .bubble-menu-items .pill-link:hover {
            transform: rotate(var(--item-rot)) translateY(-3px) scale(1.035);
            background: var(--hover-bg) !important;
            color: var(--hover-color) !important;
            box-shadow: 0 22px 48px -16px color-mix(in oklab, var(--hover-bg) 70%, #000);
          }
          .bubble-menu-items .pill-link:active {
            transform: rotate(var(--item-rot)) translateY(-1px) scale(.99);
          }
        }
        @media (max-width: 899px) {
          .bubble-menu-items .pill-list {
            row-gap: 14px;
          }
          .bubble-menu-items .pill-list .pill-col {
            flex: 0 0 100% !important;
            margin-left: 0 !important;
            overflow: visible;
          }
          .bubble-menu-items .pill-link {
            min-height: 72px !important;
          }
          .bubble-menu-items .pill-link:active {
            transform: scale(.97);
            background: var(--hover-bg);
            color: var(--hover-color);
          }
        }
        @media (prefers-reduced-motion: reduce) {
          .bubble-menu-items .pill-link,
          .bubble-menu-items .pill-icon {
            transition: none !important;
          }
        }
      `}</style>

      <div
        className={["bubble-menu inline-flex items-center gap-3", className]
          .filter(Boolean)
          .join(" ")}
        style={style}
      >
        {logo ? (
          <div
            className="bubble logo-bubble inline-flex items-center justify-center rounded-full bg-white shadow-[0_4px_16px_rgba(0,0,0,0.12)] h-12 md:h-14 px-4 md:px-6 will-change-transform"
            style={{ background: menuBg }}
            aria-label="Logo"
          >
            {typeof logo === "string" ? (
              <img
                src={logo}
                alt="Logo"
                className="bubble-logo max-h-[60%] max-w-full object-contain block"
              />
            ) : (
              logo
            )}
          </div>
        ) : null}
        <button
          type="button"
          className={[
            "bubble toggle-bubble menu-btn inline-flex flex-col items-center justify-center rounded-full bg-white shadow-[0_4px_16px_rgba(0,0,0,0.12)] w-10 h-10 md:w-12 md:h-12 border-0 cursor-pointer p-0 will-change-transform",
            isOpen ? "open" : "",
            buttonClassName,
          ]
            .filter(Boolean)
            .join(" ")}
          onClick={onToggle}
          aria-label={menuAriaLabel}
          aria-pressed={isOpen}
          style={{ background: menuBg }}
          {...buttonProps}
        >
          <span
            className="menu-line block mx-auto rounded-[2px]"
            style={{
              width: 22,
              height: 2,
              background: menuContentColor,
              transform: isOpen ? "translateY(4px) rotate(45deg)" : "none",
            }}
          />
          <span
            className="menu-line short block mx-auto rounded-[2px]"
            style={{
              marginTop: "6px",
              width: 22,
              height: 2,
              background: menuContentColor,
              transform: isOpen ? "translateY(-4px) rotate(-45deg)" : "none",
            }}
          />
        </button>
      </div>

      {showOverlay && (
        <div
          ref={overlayRef}
          className="bubble-menu-items fixed inset-0 z-[1000] flex justify-center overflow-y-auto overscroll-contain px-2 py-16 md:py-12"
          aria-hidden={!isOpen}
          onClick={() => {
            // 点击药丸之外的空白区域关闭菜单（药丸自身的 onClick 已负责关闭）。
            if (isOpen) onToggle()
          }}
        >
          {/* 品牌色磨砂背板：固定铺满视口（不随列表滚动），pointer-events-none 让点击穿透到
              遮罩本体以触发关闭。GSAP 控制其淡入淡出。 */}
          <div
            ref={scrimRef}
            aria-hidden
            className="bubble-menu-scrim pointer-events-none fixed inset-0 -z-10"
          />
          <ul
            className="pill-list list-none m-0 my-auto px-2 sm:px-4 w-full max-w-[1040px] mx-auto flex flex-wrap justify-center gap-x-0 gap-y-6 md:gap-y-9"
            role="menu"
            aria-label="Menu links"
            onClick={(e) => e.stopPropagation()}
            style={
              compact
                ? ({
                    ["--pill-min-h"]: "92px",
                    ["--pill-pad-y"]: "clamp(0.6rem, 1vw, 1.25rem)",
                    ["--pill-fs"]: "clamp(1.05rem, 1.5vw, 1.6rem)",
                  } as CSSProperties)
                : undefined
            }
          >
            {items.map((item, idx) => (
              <li
                key={idx}
                role="none"
                className="pill-col flex justify-center items-stretch [flex:0_0_calc(100%/3)] box-border px-2 md:px-3"
              >
                <a
                  role="menuitem"
                  href={item.href}
                  aria-label={item.ariaLabel || item.label}
                  className="pill-link group w-full rounded-[999px] no-underline bg-white text-inherit shadow-[0_14px_36px_-14px_rgba(0,0,0,0.6)] ring-1 ring-black/5 flex items-center justify-center gap-2.5 md:gap-3.5 relative transition-[background,color,box-shadow] duration-300 ease-in-out box-border whitespace-nowrap overflow-hidden"
                  style={
                    {
                      ["--item-rot"]: `${item.rotation ?? 0}deg`,
                      ["--pill-bg"]: menuBg,
                      ["--pill-color"]: menuContentColor,
                      ["--hover-bg"]: item.hoverStyles?.bgColor || "#f3f4f6",
                      ["--hover-color"]:
                        item.hoverStyles?.textColor || menuContentColor,
                      background: "var(--pill-bg)",
                      color: "var(--pill-color)",
                      minHeight: "var(--pill-min-h, 160px)",
                      padding: "var(--pill-pad-y, clamp(1.5rem, 3vw, 8rem)) 0",
                      fontSize: "var(--pill-fs, clamp(1.5rem, 4vw, 4rem))",
                      fontWeight: 400,
                      willChange: "transform",
                    } as CSSProperties
                  }
                  ref={(el) => {
                    if (el) bubblesRef.current[idx] = el
                  }}
                  onClick={() => onToggle()}
                >
                  {item.icon ? (
                    <span
                      className="pill-icon shrink-0 size-9 md:size-11"
                      aria-hidden
                    >
                      {item.icon}
                    </span>
                  ) : null}
                  <span
                    className="pill-label inline-block font-bold leading-[1.2]"
                    style={{ willChange: "transform, opacity" }}
                    ref={(el) => {
                      if (el) labelRefs.current[idx] = el
                    }}
                  >
                    {item.label}
                  </span>
                </a>
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  )
}
