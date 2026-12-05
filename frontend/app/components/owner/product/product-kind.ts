import type { ProductCategory } from "~/lib/api/mall"

/**
 * 商品种类（由分类决定，和后端 mall_product_readiness.go 的 Kind 一致）：
 * 决定交付方式——应用程序发版本、Deck 插件传插件包，其余是普通虚拟 / 实体商品。
 */
export type ProductKind = "application" | "deck_plugin" | "generic"

/** 从商品分类往上到根的分类编码。 */
export function categoryChain(cats: ProductCategory[] | undefined, categoryId: number | null | undefined): string[] {
  if (!categoryId || !cats?.length) return []
  const byId = new Map(cats.map((c) => [c.id, c]))
  const chain: string[] = []
  let cur = byId.get(categoryId)
  while (cur && chain.length < 64) {
    chain.push(cur.code)
    cur = cur.parent_id ? byId.get(cur.parent_id) : undefined
  }
  return chain
}

export function productKindOf(cats: ProductCategory[] | undefined, categoryId: number | null | undefined): ProductKind {
  if (!categoryId || !cats?.length) return "generic"
  const chain = categoryChain(cats, categoryId)
  if (chain.includes("deck_plugin")) return "deck_plugin"
  if (chain.includes("application")) return "application"
  return "generic"
}

export const KIND_DELIVERY_HINT: Record<ProductKind, string> = {
  application: "买家购买后下载安装包、获得授权。上架前要发布至少一个带安装包的版本。",
  deck_plugin: "买家购买后获得插件。上架前要上传至少一个插件版本。",
  generic: "",
}
