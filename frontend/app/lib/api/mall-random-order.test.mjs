import assert from "node:assert/strict"
import test from "node:test"
import { readFileSync } from "node:fs"
import ts from "typescript"

const loadModule = async (source) => {
  const js = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText
  return import(`data:text/javascript;base64,${Buffer.from(js).toString("base64")}`)
}

test("商城 API 保留随机种子、分页和筛选，默认请求不带种子", async () => {
  const calls = []
  globalThis.__mallOrderFetch = async (url) => { calls.push(url); return [] }
  try {
    const source = readFileSync(new URL("./mall.ts", import.meta.url), "utf8")
      .replace('import { API_BASE, apiFetch } from "~/lib/api"', 'const API_BASE = ""; const apiFetch = globalThis.__mallOrderFetch')
    const { merchantApi, productApi } = await loadModule(source)
    const seed = "refresh&seed=1"
    await merchantApi.publicList({ sort_seed: seed })
    await productApi.publicList({ sort_seed: seed, page: 2, size: 60, category_id: 7, merchant_code: "demo" })
    await merchantApi.publicList()
    await productApi.publicList()
    const urls = calls.map((url) => new URL(url, "https://example.test"))
    assert.equal(urls[0].searchParams.get("sort_seed"), seed)
    assert.equal(urls[1].searchParams.get("sort_seed"), seed)
    assert.equal(urls[1].searchParams.get("page"), "2")
    assert.equal(urls[1].searchParams.get("size"), "60")
    assert.equal(urls[1].searchParams.get("category_id"), "7")
    assert.equal(urls[1].searchParams.get("merchant_code"), "demo")
    assert.equal(urls[2].searchParams.has("sort_seed"), false)
    assert.equal(urls[3].searchParams.has("sort_seed"), false)
  } finally { delete globalThis.__mallOrderFetch }
})

test("刷新种子区分商城缓存，同种子复用缓存", async () => {
  const { queryKeys } = await loadModule(readFileSync(new URL("../query-keys.ts", import.meta.url), "utf8"))
  for (const resource of [queryKeys.merchants, queryKeys.products]) {
    assert.deepEqual(resource.publicList({ sort_seed: "a" }), resource.publicList({ sort_seed: "a" }))
    assert.notDeepEqual(resource.publicList({ sort_seed: "a" }), resource.publicList({ sort_seed: "b" }))
  }
})
