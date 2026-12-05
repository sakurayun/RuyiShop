import * as React from "react"
import { useSearchParams } from "react-router"

// 商城搜索的轻量上下文。独立模块化是为了避免随路由模块（_layout.tsx）一起被 HMR 替换 ——
// 否则 _layout 重新加载会创建一份新的 Context 对象，而页面（hall.tsx 等）持有的是旧引用，
// useMallSearch 读取到 null 触发 "must be used within MallSearchProvider"。

type MallSearchValue = {
  query: string
  setQuery: (v: string) => void
  debouncedQuery: string
  /** 当前选中的分类 id；null 表示"全部"。 */
  categoryId: number | null
  setCategoryId: (id: number | null) => void
}

const MallSearchContext = React.createContext<MallSearchValue | null>(null)

export function MallSearchProvider({ children }: { children: React.ReactNode }) {
  const [query, setQuery] = React.useState("")
  const [debouncedQuery, setDebouncedQuery] = React.useState("")
  const [searchParams, setSearchParams] = useSearchParams()
  // 分类由地址栏驱动，使外部分类链接、刷新及前进后退保持一致。
  const rawCategoryId = searchParams.get("category_id") ?? ""
  const parsedCategoryId = /^\d+$/.test(rawCategoryId)
    ? Number(rawCategoryId)
    : NaN
  const categoryId =
    Number.isSafeInteger(parsedCategoryId) && parsedCategoryId > 0
      ? parsedCategoryId
      : null
  const setCategoryId = React.useCallback(
    (id: number | null) => {
      setSearchParams((previous) => {
        const next = new URLSearchParams(previous)
        if (id != null && Number.isSafeInteger(id) && id > 0) {
          next.set("category_id", String(id))
        } else {
          next.delete("category_id")
        }
        return next
      })
    },
    [setSearchParams],
  )
  React.useEffect(() => {
    const id = window.setTimeout(() => setDebouncedQuery(query.trim()), 250)
    return () => window.clearTimeout(id)
  }, [query])
  const value = React.useMemo<MallSearchValue>(
    () => ({ query, setQuery, debouncedQuery, categoryId, setCategoryId }),
    [query, debouncedQuery, categoryId, setCategoryId],
  )
  return (
    <MallSearchContext.Provider value={value}>
      {children}
    </MallSearchContext.Provider>
  )
}

export function useMallSearch(): MallSearchValue {
  const ctx = React.useContext(MallSearchContext)
  if (!ctx) {
    throw new Error("useMallSearch must be used within MallSearchProvider")
  }
  return ctx
}
