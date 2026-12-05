"""
按 scripts/categories.yaml 批量给商品挂分类。

用法：
    python scripts/assign_categories.py --inspect
        只读：列出现有分类树 + 每个分类下的商品数 + 未分类商品。

    python scripts/assign_categories.py
        dry-run：解析 yaml，打印将要建/改/挂的内容，事务回滚。

    python scripts/assign_categories.py --apply
        真正提交。

设计：
    - 幂等：分类用 code 唯一，重复执行只 upsert 不报错；商品 category_id 强制覆盖到目标值。
    - 安全：cycle 检测（A 的 parent 是 A 自己或后代）会拒绝。
    - 局部：yaml 里没出现的商品不动；要清空的商品放 unassign 列表。
    - 不写：分类 sort_order / name 用 yaml 里的值覆盖现存值（方便统一调整）。
"""
import argparse
import io
import os
import sys
from collections import defaultdict, deque
from typing import Any

import psycopg2
import psycopg2.extras
import yaml

sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding="utf-8")

CONFIG_PATH = "backend/config.dev.yaml"
LOCAL_CONFIG_PATH = "backend/config.local.yaml"  # 已 gitignore，放本机的数据库密码
YAML_PATH = "scripts/categories.yaml"


def load_db_config():
    """数据库连接参数：config.dev.yaml → config.local.yaml（如存在）→ 环境变量 DATABASE_*，后者覆盖前者。
    被跟踪的 config.dev.yaml 不再带密码：用环境变量 DATABASE_PASSWORD 或 config.local.yaml 提供。"""
    db = {}
    for path in (CONFIG_PATH, LOCAL_CONFIG_PATH):
        if os.path.exists(path):
            with open(path, "r", encoding="utf-8") as f:
                db.update((yaml.safe_load(f) or {}).get("database") or {})
    for key in ("host", "port", "user", "password", "dbname"):
        val = os.environ.get("DATABASE_" + key.upper())
        if val:
            db[key] = val
    if not db.get("password"):
        print("⚠ 没有数据库密码：设置环境变量 DATABASE_PASSWORD，或写在 backend/config.local.yaml 的 database.password",
              file=sys.stderr)
    return dict(
        host=db.get("host"), port=db.get("port"), user=db.get("user"),
        password=db.get("password") or "", dbname=db.get("dbname"),
    )


def load_yaml(path: str = YAML_PATH) -> dict[str, Any]:
    with open(path, "r", encoding="utf-8") as f:
        data = yaml.safe_load(f) or {}
    cats = data.get("categories") or []
    if not isinstance(cats, list):
        raise SystemExit("categories.yaml: categories 必须是列表")
    seen: set[str] = set()
    for c in cats:
        code = c.get("code")
        if not code or not isinstance(code, str):
            raise SystemExit(f"categories.yaml: 缺少 code 字段：{c}")
        if code in seen:
            raise SystemExit(f"categories.yaml: 重复 code = {code}")
        seen.add(code)
        if not c.get("name"):
            raise SystemExit(f"categories.yaml: {code} 缺少 name")
    # parent 引用必须存在
    for c in cats:
        p = c.get("parent")
        if p and p not in seen:
            raise SystemExit(f"categories.yaml: {c['code']} 的 parent={p!r} 找不到对应的 code")
    # 检测父子环
    parent_map = {c["code"]: c.get("parent") for c in cats}
    for code in parent_map:
        seen2 = set()
        cur = code
        while cur:
            if cur in seen2:
                raise SystemExit(f"categories.yaml: 检测到循环引用，起点 {code}")
            seen2.add(cur)
            cur = parent_map.get(cur)
    return data


def inspect(conn):
    cur = conn.cursor()
    cur.execute("""
        SELECT id, parent_id, code, name, sort_order, is_enabled
        FROM product_categories
        ORDER BY COALESCE(parent_id, 0), sort_order, id
    """)
    rows = cur.fetchall()
    print(f"=== product_categories ({len(rows)} 条) ===")
    by_id = {r[0]: r for r in rows}
    children: dict[int | None, list] = defaultdict(list)
    for r in rows:
        children[r[1]].append(r)

    def walk(parent_id, depth):
        for r in children.get(parent_id, []):
            id_, _, code, name, sort_order, enabled = r
            tag = "" if enabled else " [disabled]"
            cur2 = conn.cursor()
            cur2.execute("SELECT count(*) FROM products WHERE category_id = %s", (id_,))
            n = cur2.fetchone()[0]
            print(f"{'  ' * depth}- {code:<14} {name}  · 商品 {n}{tag}  (#{id_})")
            walk(id_, depth + 1)

    walk(None, 0)

    cur.execute("SELECT count(*) FROM products WHERE category_id IS NULL")
    n = cur.fetchone()[0]
    print(f"\n未分类商品：{n}")
    if n:
        cur.execute(
            "SELECT code, name FROM products WHERE category_id IS NULL ORDER BY code LIMIT 20"
        )
        for r in cur.fetchall():
            print(f"  {r[0]:<10} {r[1]}")
        if n > 20:
            print(f"  …另 {n - 20} 条")


def upsert_categories(conn, yaml_data, *, dry_run: bool):
    """
    对每个 yaml 节点：
      - 若 code 不存在：INSERT
      - 若存在：UPDATE name / sort_order / parent_id / is_enabled = true
    """
    cats = yaml_data.get("categories") or []
    cur = conn.cursor()

    # 先把现有 code → id 全捞
    cur.execute("SELECT id, code FROM product_categories")
    code_to_id: dict[str, int] = {r[1]: r[0] for r in cur.fetchall()}

    # 拓扑序：父先于子（这样写 parent_id 时父一定已 upsert）
    parent_map = {c["code"]: c.get("parent") for c in cats}
    indeg = {c["code"]: 0 for c in cats}
    for c in cats:
        p = c.get("parent")
        if p:
            indeg[c["code"]] += 1
    order: list[str] = []
    q = deque(code for code, d in indeg.items() if d == 0)
    while q:
        code = q.popleft()
        order.append(code)
        for c in cats:
            if c.get("parent") == code:
                indeg[c["code"]] -= 1
                if indeg[c["code"]] == 0:
                    q.append(c["code"])
    if len(order) != len(cats):
        raise SystemExit("拓扑排序失败（环？）")

    by_code = {c["code"]: c for c in cats}
    inserted, updated = 0, 0
    for code in order:
        c = by_code[code]
        parent_code = c.get("parent")
        parent_id = code_to_id.get(parent_code) if parent_code else None
        name = c["name"]
        sort_order = int(c.get("sort_order", 0))
        icon_url = c.get("icon_url", "")
        if code in code_to_id:
            id_ = code_to_id[code]
            cur.execute("""
                UPDATE product_categories
                   SET name = %s,
                       parent_id = %s,
                       sort_order = %s,
                       icon_url = %s,
                       is_enabled = true,
                       updated_at = now()
                 WHERE id = %s
            """, (name, parent_id, sort_order, icon_url, id_))
            updated += 1
            print(f"  [up] {code:<14} {name}  parent={parent_code or '∅'}  sort={sort_order}")
        else:
            cur.execute("""
                INSERT INTO product_categories
                  (created_at, updated_at, parent_id, code, name, icon_url, sort_order, is_enabled)
                VALUES (now(), now(), %s, %s, %s, %s, %s, true)
                RETURNING id
            """, (parent_id, code, name, icon_url, sort_order))
            new_id = cur.fetchone()[0]
            code_to_id[code] = new_id
            inserted += 1
            print(f"  [+]  {code:<14} {name}  parent={parent_code or '∅'}  sort={sort_order}  -> id={new_id}")
    print(f"分类汇总：新增 {inserted}，更新 {updated}{'（dry-run）' if dry_run else ''}")
    return code_to_id


def assign_products(conn, yaml_data, code_to_id, *, dry_run: bool):
    cats = yaml_data.get("categories") or []
    cur = conn.cursor()
    # code → product id
    cur.execute("SELECT id, code FROM products")
    prod_code_to_id: dict[str, int] = {r[1]: r[0] for r in cur.fetchall()}

    plan: dict[int, set[str]] = defaultdict(set)  # category_id -> set of product codes
    missing: list[str] = []
    for c in cats:
        cid = code_to_id.get(c["code"])
        if cid is None:
            continue
        for pc in c.get("products") or []:
            if pc not in prod_code_to_id:
                missing.append(pc)
                continue
            plan[cid].add(pc)

    if missing:
        print(f"\n⚠️  以下 product code 未在 products 表里：{', '.join(sorted(set(missing)))}")

    affected = 0
    for cid, pcodes in plan.items():
        if not pcodes:
            continue
        ids = [prod_code_to_id[pc] for pc in pcodes]
        cur.execute(
            """
            UPDATE products
               SET category_id = %s, updated_at = now()
             WHERE id = ANY(%s)
               AND (category_id IS DISTINCT FROM %s)
            """,
            (cid, ids, cid),
        )
        n = cur.rowcount
        affected += n
        cat_name = next(c["name"] for c in cats if code_to_id.get(c["code"]) == cid)
        print(f"  [→] {cat_name:<10} ← {len(pcodes)} 个商品（实际更新 {n} 条）: "
              f"{', '.join(sorted(pcodes))}")

    # 处理 unassign
    unassign = yaml_data.get("unassign") or []
    if unassign:
        valid = [pc for pc in unassign if pc in prod_code_to_id]
        ids = [prod_code_to_id[pc] for pc in valid]
        if ids:
            cur.execute(
                "UPDATE products SET category_id = NULL, updated_at = now() "
                "WHERE id = ANY(%s) AND category_id IS NOT NULL",
                (ids,),
            )
            n = cur.rowcount
            affected += n
            print(f"  [×] 清空分类：{len(valid)} 个商品（实际更新 {n} 条）")

    print(f"商品汇总：实际改动 {affected} 条{'（dry-run）' if dry_run else ''}")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--inspect", action="store_true", help="只读探查")
    ap.add_argument("--apply", action="store_true", help="真实提交事务（默认 dry-run）")
    ap.add_argument("--yaml", default=YAML_PATH, help=f"分类配置文件，默认 {YAML_PATH}")
    args = ap.parse_args()

    db_cfg = load_db_config()
    conn = psycopg2.connect(**db_cfg)

    try:
        if args.inspect:
            inspect(conn)
            return

        yaml_data = load_yaml(args.yaml)
        print(f"已读取 {args.yaml}：{len(yaml_data.get('categories') or [])} 个分类节点\n")

        try:
            code_to_id = upsert_categories(conn, yaml_data, dry_run=not args.apply)
            print()
            assign_products(conn, yaml_data, code_to_id, dry_run=not args.apply)
            if args.apply:
                conn.commit()
                print("\n✅ 已 commit")
            else:
                conn.rollback()
                print("\n⚠️  dry-run 已回滚（加 --apply 才会真改）")
        except Exception:
            conn.rollback()
            raise
    finally:
        conn.close()


if __name__ == "__main__":
    main()
