#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Odoo demo 数据补强（走 XML-RPC 正门，绝不直改表）。

补强目标（对应 acceptance.json 的考题设计）:
  1. 确认订单客户从 3 个补到 8 个，且含一对等额并列（验证排序确定性）
  2. Chicago 公司（company_id=2）从 0 单补到 2 单（行范围隔离演示的前提）
  3. 补 posted 客户发票（开票金额对账）
  4. 一笔订单 backdate 到 2026-09（时间边界考题）

幂等:全部以 origin='weknora-demo' / 合作社名搜索,重复执行不产生新数据。
凭据:只从环境变量读,不落盘。ODOO_URL/ODOO_DB/ODOO_USER/ODOO_PASSWORD。
"""
import os
import sys
import xmlrpc.client

URL = os.environ.get("ODOO_URL", "http://localhost:8069")
DB = os.environ.get("ODOO_DB", "odoo")
USER = os.environ.get("ODOO_USER", "admin")
PASSWORD = os.environ.get("ODOO_PASSWORD", "admin")
ORIGIN = "weknora-demo"

# (伙伴名, 是否Chicago公司, 街道/城市, 备注)
PARTNERS = [
    ("Harbor View Furnishings", False, "Portland", "SF 客户,等额并列 A"),
    ("Camden Hardware", False, "Austin", "SF 客户,等额并列 B"),
    ("Delta Office Supply", False, "Denver", "SF 客户,两单(一笔 backdate 到 9 月)"),
    ("Great Lakes Supply", True, "Chicago", "Chicago 客户"),
    ("Windy City Retail", True, "Chicago", "Chicago 客户"),
]

# (伙伴名, company_id, 下单日期, [(产品关键词, 数量, 单价)], 是否开票)
ORDERS = [
    ("Harbor View Furnishings", 1, "2026-11-05", [("Customizable", 1, 5000.00)], True),
    ("Camden Hardware", 1, "2026-11-12", [("Desk", 1, 5000.00)], False),
    ("Delta Office Supply", 1, "2026-09-15", [("Chair", 1, 3000.00)], False),
    ("Delta Office Supply", 1, "2026-11-15", [("Cabinet", 1, 1200.00)], True),
    ("Great Lakes Supply", 2, "2026-11-08", [("Customizable", 1, 8000.00)], True),
    ("Windy City Retail", 2, "2026-11-18", [("Desk", 1, 2500.00)], False),
]

CTX = {"allowed_company_ids": [1, 2]}


def connect():
    common = xmlrpc.client.ServerProxy(URL + "/xmlrpc/2/common")
    uid = common.authenticate(DB, USER, PASSWORD, {})
    if not uid:
        sys.exit(f"❌ Odoo 认证失败: {URL} db={DB} user={USER}")
    models = xmlrpc.client.ServerProxy(URL + "/xmlrpc/2/object")
    print(f"✅ Odoo 已连接: {URL} db={DB} uid={uid}")
    return uid, models


def call(uid, models, model, method, args, **kw):
    kw.setdefault("context", CTX)
    return models.execute_kw(DB, uid, PASSWORD, model, method, args, kw)


def search(uid, models, model, domain, limit=0, fields=("id",)):
    kw = {"fields": list(fields)}
    if limit:
        kw["limit"] = limit
    return call(uid, models, model, "search_read", [domain], **kw)


def ensure_partner(uid, models, name, city):
    found = search(uid, models, "res.partner", [("name", "=", name)])
    if found:
        return found[0]["id"], False
    pid = call(uid, models, "res.partner", "create", [{
        "name": name, "is_company": True, "customer_rank": 1,
        "street": "100 Demo Ave", "city": city, "country_id": False,
    }])
    print(f"  + 客户: {name} (id={pid})")
    return pid, True


def pick_product(uid, models, keyword):
    found = search(uid, models, "product.product",
                   [("product_tmpl_id.name", "ilike", keyword)], limit=1)
    if not found:
        found = search(uid, models, "product.product", [], limit=1)
    if not found:
        sys.exit("❌ 库里没有任何产品,demo 数据未装载?")
    return found[0]["id"]


def deliver_order(uid, models, oid):
    """先交货:校验订单的全部交货单(不开票就没有已交付数量)。"""
    picking_ids = call(uid, models, "sale.order", "read", [[oid]], fields=["picking_ids"])[0]["picking_ids"]
    for pid in picking_ids:
        pending = search(uid, models, "stock.picking",
                         [("id", "=", pid), ("state", "in", ["assigned", "confirmed", "waiting"])])
        if not pending:
            continue
        try:
            call(uid, models, "stock.picking", "button_validate", [[pid]])
            print(f"    + 交货单已校验: picking={pid}")
        except xmlrpc.client.Fault as e:
            print(f"    ⚠ 交货单 {pid} 校验失败: {str(e)[:120]}")


def invoice_order(uid, models, oid):
    """正门开票:交货 → sale.advance.payment.inv 向导(delivered) → 过账。"""
    order_name = call(uid, models, "sale.order", "read", [[oid]], fields=["name"])[0]["name"]
    posted = search(uid, models, "account.move",
                    [("invoice_origin", "=", order_name), ("state", "=", "posted")])
    if posted:
        print(f"    = 发票已过账,跳过: origin={order_name}")
        return
    deliver_order(uid, models, oid)
    wiz_ctx = {"active_ids": [oid], "active_model": "sale.order"}
    wiz = call(uid, models, "sale.advance.payment.inv", "create",
               [{"advance_payment_method": "delivered"}], context=wiz_ctx)
    try:
        # create_invoices 可能返回 None(XML-RPC 序列化 Fault),也可能因草稿
        # 已覆盖可开票数量而报"无可开票项"——发票实际已在,后续按 origin 找草稿过账。
        call(uid, models, "sale.advance.payment.inv", "create_invoices", [[wiz]], context=wiz_ctx)
    except xmlrpc.client.Fault as e:
        msg = str(e)
        if "cannot marshal None" not in msg and "没有可开发票" not in msg and "Nothing to invoice" not in msg:
            raise
    drafts = search(uid, models, "account.move",
                    [("move_type", "=", "out_invoice"), ("state", "=", "draft"),
                     ("invoice_origin", "=", order_name)])
    if drafts:
        call(uid, models, "account.move", "action_post", [[drafts[0]["id"]]])
        print(f"    + 发票已过账: {drafts[0]['id']} (origin={order_name})")
    else:
        print(f"    ⚠ 未找到 origin={order_name} 的草稿发票,跳过过账")


def ensure_order(uid, models, partner_id, company_id, date, lines, invoice):
    same = search(uid, models, "sale.order",
                  [("origin", "=", ORIGIN), ("partner_id", "=", partner_id),
                   ("company_id", "=", company_id), ("date_order", "=", date + " 10:00:00")])
    if same:
        oid = same[0]["id"]
        print(f"  = 订单已存在: order_id={oid} partner={partner_id} company={company_id}")
        if invoice:
            invoice_order(uid, models, oid)
        return oid, False
    cmd_lines = []
    for keyword, qty, price in lines:
        cmd_lines.append((0, 0, {"product_id": pick_product(uid, models, keyword),
                                 "product_uom_qty": qty, "price_unit": price}))
    oid = call(uid, models, "sale.order", "create", [{
        "partner_id": partner_id, "company_id": company_id,
        "date_order": date + " 10:00:00", "origin": ORIGIN,
        "order_line": cmd_lines,
    }])
    call(uid, models, "sale.order", "action_confirm", [[oid]])
    # Odoo 18 会把 create 里的 date_order 落成创建时间戳,确认后补写真实下单日期
    call(uid, models, "sale.order", "write", [[oid], {"date_order": date + " 10:00:00"}])
    print(f"  + 订单已确认: order_id={oid} company={company_id} date={date}")
    if invoice:
        invoice_order(uid, models, oid)
    return oid, True


def main():
    uid, models = connect()
    created_p = created_o = 0
    print("== 1/2 客户 ==")
    pids = {}
    for name, _chi, city, _note in PARTNERS:
        pids[name], created = ensure_partner(uid, models, name, city)
        created_p += int(created)
    print("== 2/2 订单(确认+按需开票) ==")
    for name, company_id, date, lines, invoice in ORDERS:
        _, created = ensure_order(uid, models, pids[name], company_id, date, lines, invoice)
        created_o += int(created)

    print("\n== 补强后核对 ==")
    confirmed = search(uid, models, "sale.order", [("state", "=", "sale")], fields=("company_id",))
    by_company = {}
    for o in confirmed:
        by_company[o["company_id"][0]] = by_company.get(o["company_id"][0], 0) + 1
    print(f"  已确认订单按公司: {by_company}")
    posted = search(uid, models, "account.move",
                    [("move_type", "=", "out_invoice"), ("state", "=", "posted")], fields=("id",))
    print(f"  posted 客户发票: {len(posted)} 张")
    partners_with_orders = search(uid, models, "sale.order",
                                  [("state", "=", "sale")], fields=("partner_id",))
    print(f"  有确认订单的客户: {len({o['partner_id'][0] for o in partners_with_orders})} 个")
    print(f"\n✅ 补强完成: 新建客户 {created_p}, 新建订单 {created_o} (重复执行幂等)")


if __name__ == "__main__":
    main()
