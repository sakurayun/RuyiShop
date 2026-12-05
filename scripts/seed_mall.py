"""
读取 docs/积分兑换商品/成本计算表.xlsx 并写入积分商城商品表。

用法：
    python scripts/seed_mall.py --inspect
        只读，列出 merchants / currencies / 现有商品概况，不写任何数据。

    python scripts/seed_mall.py --merchant <code> [--currency points] [--listed] [--apply]
        --apply 才会真正写入。不带 --apply 是 dry-run，打印 SQL 与计划但不提交。

幂等：以 product.code 为锚（pm-001 ~ pm-048），ON CONFLICT DO NOTHING。
事务：全部 48 条在同一个事务里，失败回滚。
单 SKU 单价：每个 product 只生成 1 个 SKU（无规格轴），1 条 sku_price（积分）。
"""
import argparse
import hashlib
import os
import sys
import io
import openpyxl
import psycopg2
import psycopg2.extras
import yaml

sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8')

# 数字/服务类商品（无实物，无库存上限）
VIRTUAL_NAMES = {
    '鼠标指针', '电脑输入法', '往期壁纸', '往期动态壁纸',
    '专属铃声30s', '画头像', '指定一长直播时间内容',
}
VIRTUAL_STOCK = 9999
PHYSICAL_STOCK = 999  # 实物默认库存（避免下单时 available stock 不足）

XLSX_PATH = 'docs/积分兑换商品/成本计算表.xlsx'
CONFIG_PATH = 'backend/config.dev.yaml'
LOCAL_CONFIG_PATH = 'backend/config.local.yaml'  # 已 gitignore，放本机的数据库密码


def load_db_config():
    """数据库连接参数：config.dev.yaml → config.local.yaml（如存在）→ 环境变量 DATABASE_*，后者覆盖前者。
    被跟踪的 config.dev.yaml 不再带密码：用环境变量 DATABASE_PASSWORD 或 config.local.yaml 提供。"""
    db = {}
    for path in (CONFIG_PATH, LOCAL_CONFIG_PATH):
        if os.path.exists(path):
            with open(path, 'r', encoding='utf-8') as f:
                db.update((yaml.safe_load(f) or {}).get('database') or {})
    for key in ('host', 'port', 'user', 'password', 'dbname'):
        val = os.environ.get('DATABASE_' + key.upper())
        if val:
            db[key] = val
    if not db.get('password'):
        print('⚠ 没有数据库密码：设置环境变量 DATABASE_PASSWORD，或写在 backend/config.local.yaml 的 database.password',
              file=sys.stderr)
    return dict(
        host=db.get('host'), port=db.get('port'), user=db.get('user'),
        password=db.get('password') or '', dbname=db.get('dbname'),
    )


def read_excel():
    """返回 [(序号, 名称, 数量, 成本, 积分)]，仅含成本+积分都有值的行。
    积分用 D 列(成本)实时算，避免依赖 Excel 公式缓存：积分 = ceil(ceil(成本/0.09)/5)*5
    """
    import math
    wb = openpyxl.load_workbook(XLSX_PATH, data_only=True)
    ws = wb.active
    items = []
    for r in range(2, ws.max_row + 1):
        seq  = ws.cell(r, 1).value
        name = ws.cell(r, 2).value
        qty  = ws.cell(r, 3).value or 1
        cost = ws.cell(r, 4).value
        if not name or cost is None:
            continue
        cost = float(cost)
        raw_pts = math.ceil(cost / 0.09)
        pts = math.ceil(raw_pts / 5) * 5  # 取整到 5 的倍数
        items.append((int(seq) if seq else r-1, str(name).strip(), int(qty), cost, pts))
    return items


def inspect(conn):
    cur = conn.cursor()
    cur.execute("select id, code, name, is_enabled from merchants order by id")
    print('=== merchants ===')
    for r in cur.fetchall():
        print(f'  id={r[0]:>3}  code={r[1]:<20} name={r[2]}  enabled={r[3]}')

    cur.execute("select id, code, name, symbol, decimal_places, is_enabled from currencies order by id")
    print('\n=== currencies ===')
    for r in cur.fetchall():
        print(f'  id={r[0]:>3}  code={r[1]:<10} name={r[2]:<10} symbol={r[3]} dp={r[4]} enabled={r[5]}')

    cur.execute("select count(*) from products")
    print(f'\n=== products: total {cur.fetchone()[0]} ===')
    cur.execute("select id, code, name, status, product_type from products order by id desc limit 10")
    for r in cur.fetchall():
        print(f'  id={r[0]:>4} code={r[1]:<20} status={r[3]:<10} type={r[4]:<10} name={r[2]}')

    cur.execute("select count(*) from products where code like 'pm-%%'")
    n = cur.fetchone()[0]
    print(f'\nseed 锚定 code 前缀 "pm-" 的现有商品数：{n}')

    # 校验 pm-* 商品的 SKU / 价 完整度
    cur.execute("""
        select p.code, p.name,
               (select count(*) from skus s where s.product_id=p.id) as sku_cnt,
               (select count(*) from sku_prices sp
                  join skus s on s.id=sp.sku_id where s.product_id=p.id) as price_cnt
        from products p
        where p.code like 'pm-%%'
        order by p.code
    """)
    rows = cur.fetchall()
    bad = [r for r in rows if r[2] == 0 or r[3] == 0]
    print(f'\n=== pm-* 完整度核查（共 {len(rows)} 个商品） ===')
    if bad:
        print(f'⚠️ {len(bad)} 个商品缺 SKU 或 SKU 价：')
        for r in bad:
            print(f'  {r[0]:<8} sku={r[2]} price={r[3]} | {r[1]}')
    else:
        print('✅ 全部 pm-* 商品都有至少 1 个 SKU 和 1 条价格')


def make_combo_hash(product_code: str) -> str:
    return hashlib.sha256(f'{product_code}::default'.encode()).hexdigest()[:32]


def apply_seed(conn, items, merchant_code, currency_code, listed):
    cur = conn.cursor()

    # 1. 解析 merchant
    cur.execute("select id from merchants where code=%s", (merchant_code,))
    row = cur.fetchone()
    if not row:
        raise SystemExit(f'merchant code={merchant_code!r} 不存在，请先 --inspect 看看')
    merchant_id = row[0]

    # 2. 解析 currency
    cur.execute("select id, decimal_places from currencies where code=%s", (currency_code,))
    row = cur.fetchone()
    if not row:
        raise SystemExit(f'currency code={currency_code!r} 不存在')
    currency_id, currency_dp = row[0], row[1]

    print(f'merchant_id={merchant_id} ({merchant_code})')
    print(f'currency_id={currency_id} ({currency_code}, decimal_places={currency_dp})')
    print(f'product status: {"listed" if listed else "draft"}')
    print(f'共 {len(items)} 条待写入\n')

    status = 'listed' if listed else 'draft'

    inserted_p, inserted_s, inserted_sp, skipped = 0, 0, 0, 0
    for seq, name, qty, cost, pts in items:
        code = f'pm-{seq:03d}'
        is_virtual = name in VIRTUAL_NAMES
        ptype = 'virtual' if is_virtual else 'physical'
        stock = VIRTUAL_STOCK if is_virtual else PHYSICAL_STOCK

        # product
        cur.execute("""
            INSERT INTO products
              (created_at, updated_at, merchant_id, code, name, subtitle, category,
               product_type, cover_url, brief, detail_md, delivery_note,
               status, sort_order, created_by_user_id, spec_snapshot)
            VALUES (now(), now(), %s, %s, %s, '', '',
                    %s, '', '', '', '',
                    %s, %s, 0, '{}')
            ON CONFLICT (code) DO NOTHING
            RETURNING id
        """, (merchant_id, code, name, ptype, status, seq))
        row = cur.fetchone()
        if not row:
            # 已存在，跳过该条整体
            cur.execute("select id from products where code=%s", (code,))
            row = cur.fetchone()
            skipped += 1
            print(f'  [skip] {code} {name} 已存在(id={row[0]})')
            continue
        product_id = row[0]
        inserted_p += 1

        # sku（无规格轴：combo_hash 用稳定字符串）
        sku_code = f'{code}-default'
        combo = make_combo_hash(code)
        cur.execute("""
            INSERT INTO skus
              (created_at, updated_at, product_id, code, combo_hash, status,
               stock_total, stock_reserved, stock_version, safety_stock, weight_gram, extra_meta)
            VALUES (now(), now(), %s, %s, %s, 'active',
                    %s, 0, 0, 0, 0, '{}')
            ON CONFLICT (code) DO NOTHING
            RETURNING id
        """, (product_id, sku_code, combo, stock))
        row = cur.fetchone()
        if not row:
            cur.execute("select id from skus where code=%s", (sku_code,))
            row = cur.fetchone()
        sku_id = row[0]
        inserted_s += 1

        # sku_price（积分；price 类型 numeric(18,2)，pts 是 int 直接传字符串）
        cur.execute("""
            INSERT INTO sku_prices
              (created_at, updated_at, sku_id, currency_id, price, compare_at_price, is_enabled)
            VALUES (now(), now(), %s, %s, %s::numeric, NULL, true)
            ON CONFLICT (sku_id, currency_id) DO UPDATE SET price = EXCLUDED.price, updated_at = now()
        """, (sku_id, currency_id, str(pts)))
        inserted_sp += 1

        print(f'  [ok]   {code} {name:<22} type={ptype:<8} stock={stock:<5} 价={pts}积分')

    print(f'\n汇总：products 新增 {inserted_p}，skus 新增 {inserted_s}，sku_prices upsert {inserted_sp}，已存在跳过 {skipped}')


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--inspect', action='store_true', help='只读探查')
    ap.add_argument('--merchant', help='merchant code')
    ap.add_argument('--currency', default='points', help='currency code (默认 points)')
    ap.add_argument('--listed', action='store_true', help='直接上架（默认 draft）')
    ap.add_argument('--apply', action='store_true', help='真实提交事务（默认 dry-run）')
    ap.add_argument('--restock', type=int, metavar='N',
                    help='只补库存：把所有 pm-* 物理 SKU 的 stock_total 改为 N（不创建商品；需 --apply 才提交）')
    args = ap.parse_args()

    db_cfg = load_db_config()
    conn = psycopg2.connect(**db_cfg)

    if args.inspect:
        inspect(conn)
        conn.close()
        return

    if args.restock is not None:
        cur = conn.cursor()
        cur.execute("""
            UPDATE skus s
               SET stock_total = %s,
                   stock_version = stock_version + 1,
                   updated_at = now()
              FROM products p
             WHERE s.product_id = p.id
               AND p.code LIKE 'pm-%%'
               AND p.product_type = 'physical'
               AND s.stock_total < %s
            RETURNING s.code, s.stock_total
        """, (args.restock, args.restock))
        rows = cur.fetchall()
        print(f'更新 {len(rows)} 个物理 SKU 的 stock_total → {args.restock}')
        for r in rows[:10]:
            print(f'  {r[0]} → {r[1]}')
        if len(rows) > 10:
            print(f'  ...另 {len(rows)-10} 条')
        if args.apply:
            conn.commit()
            print('✅ 已 commit')
        else:
            conn.rollback()
            print('⚠️  dry-run 已回滚（加 --apply 才会真改）')
        conn.close()
        return

    if not args.merchant:
        ap.error('需要 --merchant <code>，先 --inspect 看可用商家')

    items = read_excel()
    print(f'Excel 解析出 {len(items)} 条有效商品（成本+积分齐全）\n')

    try:
        apply_seed(conn, items, args.merchant, args.currency, args.listed)
        if args.apply:
            conn.commit()
            print('\n✅ 已 commit')
        else:
            conn.rollback()
            print('\n⚠️  dry-run 已回滚（加 --apply 才会真写）')
    except Exception as e:
        conn.rollback()
        raise
    finally:
        conn.close()


if __name__ == '__main__':
    main()
