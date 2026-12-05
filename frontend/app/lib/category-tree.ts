import type { ProductCategory } from "~/lib/api/mall"

export type CategoryNode = ProductCategory & { children: CategoryNode[] }

/** 把扁平分类列表组装成森林。无父或父不存在的节点视为顶级。
 *  保持原有 sort_order/id 顺序（输入应已排序）。 */
export function buildTree(rows: ProductCategory[]): CategoryNode[] {
  const byId = new Map<number, CategoryNode>()
  for (const r of rows) byId.set(r.id, { ...r, children: [] })
  const roots: CategoryNode[] = []
  for (const r of rows) {
    const node = byId.get(r.id)!
    const parent = r.parent_id != null ? byId.get(r.parent_id) : null
    if (parent) parent.children.push(node)
    else roots.push(node)
  }
  return roots
}

/** 整棵树按后台分类管理里看到的顺序展开：先父后子，同级按 sort_order / id（前序遍历）。 */
export function flattenTree(roots: CategoryNode[]): CategoryNode[] {
  const out: CategoryNode[] = []
  const walk = (nodes: CategoryNode[]) => {
    const sorted = [...nodes].sort((a, b) => a.sort_order - b.sort_order || a.id - b.id)
    for (const n of sorted) {
      out.push(n)
      walk(n.children)
    }
  }
  walk(roots)
  return out
}

/** 返回 root 自身 + 所有后代节点。深度优先。 */
export function descendantIds(roots: CategoryNode[], id: number): number[] {
  const start = findNode(roots, id)
  if (!start) return []
  const out: number[] = []
  const stack: CategoryNode[] = [start]
  while (stack.length) {
    const n = stack.pop()!
    out.push(n.id)
    for (const c of n.children) stack.push(c)
  }
  return out
}

/** 从 roots 出发到达 id 的路径（含 id 节点）；找不到返回空数组。 */
export function findPath(
  roots: CategoryNode[],
  id: number,
): CategoryNode[] {
  const path: CategoryNode[] = []
  function dfs(nodes: CategoryNode[]): boolean {
    for (const n of nodes) {
      path.push(n)
      if (n.id === id) return true
      if (dfs(n.children)) return true
      path.pop()
    }
    return false
  }
  return dfs(roots) ? path.slice() : []
}

export function findNode(
  roots: CategoryNode[],
  id: number,
): CategoryNode | null {
  for (const r of roots) {
    if (r.id === id) return r
    const inChild = findNode(r.children, id)
    if (inChild) return inChild
  }
  return null
}
