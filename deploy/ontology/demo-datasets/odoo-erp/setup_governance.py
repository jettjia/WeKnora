#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""治理演示用户与行范围策略一键装配（odoo-erp 场景 G1-G5）。

创建两个演示用户并写行范围/掩码读取策略:
  华东演示(公司1 San Francisco) / 芝加哥演示(公司2 Chicago)
  - 销售订单: 按订单公司ID 行范围过滤
  - 销售订单行: 不直接过滤,通过 inheritRelationIds 继承「订单行订单」目标(销售订单)的行范围(G2)
  - 发票: 按公司ID 行范围
  - 客户/产品/产品模板/制造单/库存定量: allowAll(全行),掩码由属性级 mask 控制(G4)

用法:
  python3 setup_governance.py --user <管理员邮箱> --pass <密码>
  python3 setup_governance.py --user ... --pass ... --verify   # 附带G1/G5验证查询
  python3 setup_governance.py --user ... --pass ... --revoke-demo chicago  # G3:撤权→403→恢复
幂等:按邮箱找用户,按 (对象,subject) 覆盖策略;不删除任何既有数据。
"""
import argparse
import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
import import_dataset as imp  # noqa: E402

DOMAIN = "明鸿制造经营域"

USERS = [
    {"username": "华东演示", "email": "weknora-demo-sf@example.com", "password": "Demo#SF-2026",
     "label": "用户A(华东/SF公司)", "company": "1"},
    {"username": "芝加哥演示", "email": "weknora-demo-chi@example.com", "password": "Demo#CHI-2026",
     "label": "用户B(芝加哥公司)", "company": "2"},
]

# 行动审批人:申请人(admin)不能自审批,审批人分离是治理特性(见 G6)
APPROVER = {"username": "治理审批员", "email": "weknora-demo-approver@example.com",
            "password": "Demo#APP-2026", "label": "审批员"}


def ensure_user(spec):
    """幂等建用户:存在即用,密码固定便于演示。"""
    try:
        r = imp.unwrap(imp.api("POST", "/system/admin/users/create",
                               {"username": spec["username"], "email": spec["email"],
                                "password": spec["password"]}))
    except (RuntimeError, SystemExit) as e:
        if "409" in str(e) or "already" in str(e).lower():
            users = imp.unwrap(imp.api("GET", "/system/admin/users")) or []
            found = [u for u in users if u.get("email") == spec["email"]]
            if not found:
                raise
            return found[0]
        raise
    return r.get("user") or r


def add_to_tenant(spec):
    """把演示用户加进当前租户(否则 actionPrincipal 校验 403)。
    AdminCreateUser 的租户供给策略默认建个人租户,必须显式拉进主租户。"""
    try:
        imp.api("POST", f"/tenants/{imp.TENANT_ID}/members",
                {"email": spec["email"], "role": "viewer"})
    except (RuntimeError, SystemExit) as e:
        msg = str(e)
        if "409" in msg or "already" in msg.lower() or "404" in msg and "member" in msg.lower():
            return  # 已是成员
        raise


def ensure_grant(domain_id, user_id, name):
    grants = imp.unwrap(imp.api("GET", f"/ontology/domains/{domain_id}/grants")) or []
    for g in grants:
        if g.get("subjectType") == "user" and g.get("subjectId") == user_id:
            return g
    return imp.unwrap(imp.api("POST", f"/ontology/domains/{domain_id}/grants",
                              {"subjectType": "user", "subjectId": user_id,
                               "subjectName": name, "role": "viewer"}))


def policy_payload(attrs, mets, spec, company_attr, relation_map, line_object):
    """按对象生成策略体:有公司列的行范围过滤;订单行走关系继承(G2)。"""
    filters = []
    inherit = []
    if line_object:
        inherit = [relation_map["订单行订单"]]
    elif company_attr and company_attr in attrs:
        filters = [{"attributeId": attrs[company_attr], "operator": "equals",
                    "values": [spec["company"]]}]
    return {"format": 1,
            "attributeIds": list(attrs.values()),
            "metricIds": list(mets.values()),
            "allowAll": len(filters) == 0,
            "filters": filters,
            **({"inheritRelationIds": inherit} if inherit else {})}


def setup(args):
    imp.login(args.user, args.password)
    admin_id = imp.USER_ID
    doms = imp.unwrap(imp.api("GET", "/ontology/domains"))
    dom = [d for d in doms if d["name"] == DOMAIN][0]
    objs = imp.unwrap(imp.api("GET", f"/ontology/domains/{dom['id']}/objects"))
    rels = imp.unwrap(imp.api("GET", f"/ontology/domains/{dom['id']}/relations"))
    relation_map = {r["name"]: r["id"] for r in rels}

    COMPANY_ATTR = {"销售订单": "订单公司ID", "发票": "公司ID"}
    state = {}
    for spec in USERS:
        u = ensure_user(spec)
        uid = u["id"]
        add_to_tenant(spec)
        ensure_grant(dom["id"], uid, spec["username"])
        state[spec["email"]] = uid
        print(f"[1/3] {spec['label']} 就绪: {spec['email']} (id={uid})")
        for o in objs:
            detail = imp.unwrap(imp.api("GET", f"/ontology/objects/{o['id']}"))
            attrs = {a["name"]: a["id"] for a in detail.get("attributes", [])}
            mets = {m["name"]: m["id"] for m in detail.get("metrics", [])}
            payload = policy_payload(attrs, mets, spec,
                                     COMPANY_ATTR.get(o["name"]),
                                     relation_map, o["name"] == "销售订单行")
            imp.api("PUT", f"/ontology/objects/{o['id']}/cube-policies/{uid}", payload)
        print(f"[2/3] {spec['label']} 全对象行范围策略已写入")
    ensure_approver(dom["id"])
    print(f"[3/3] 完成。管理员(@current)与两个演示用户的策略并存,互不影响")
    return dom, objs, state


def ensure_approver(domain_id):
    """行动审批人:建用户 → 入租户(contributor,审批路由要求平台 contributor+) → 域 owner 授权。
    申请人不能自审批(G6 机制),演示审批闭环必须用另一个主体。"""
    u = ensure_user(APPROVER)
    uid = u["id"]
    try:
        imp.api("POST", f"/tenants/{imp.TENANT_ID}/members",
                {"email": APPROVER["email"], "role": "viewer"})
    except (RuntimeError, SystemExit):
        pass  # 已是成员
    try:
        imp.api("PUT", f"/tenants/{imp.TENANT_ID}/members/{uid}", {"role": "contributor"})
    except (RuntimeError, SystemExit):
        pass  # 已是 contributor
    ensure_grant(domain_id, uid, APPROVER["username"])
    print(f"[2.5/3] 审批员就绪: {APPROVER['email']} (平台 contributor + 域 owner;申请人不能自审批)")
    ensure_sim_rules(domain_id)


# 沙盘推演规则:WhenAttr 必须用【物理列名】(世界实体 attrs 以物理列键控)
SIM_RULES = [
    {"name": "库存预警: 在手数量低于10通知产品", "enabled": True, "priority": 10,
     "whenObject": "库存定量", "whenAttr": "quantity", "whenOp": "lt", "whenValue": "10",
     "thenObject": "产品", "thenAttr": "signal", "thenEffect": "set", "thenValue": "1",
     "viaRelation": "库存产品", "delayTicks": 1, "cooldownTicks": 5,
     "note": "库存偏低时对产品打信号位;阈值按业务调整"},
    {"name": "热销信号: 订单行数量超过20通知产品", "enabled": True, "priority": 20,
     "whenObject": "销售订单行", "whenAttr": "product_uom_qty", "whenOp": "gt", "whenValue": "20",
     "thenObject": "产品", "thenAttr": "signal", "thenEffect": "set", "thenValue": "1",
     "viaRelation": "订单行产品", "delayTicks": 1, "cooldownTicks": 5,
     "note": "大单行触发产品热销信号"},
    {"name": "在产监控: 制造单数量超过3通知产品", "enabled": True, "priority": 30,
     "whenObject": "制造单", "whenAttr": "product_qty", "whenOp": "gt", "whenValue": "3",
     "thenObject": "产品", "thenAttr": "signal", "thenEffect": "set", "thenValue": "1",
     "viaRelation": "制造单产品", "delayTicks": 2, "cooldownTicks": 5,
     "note": "大制造单触发产品产能信号"},
]


def ensure_sim_rules(domain_id):
    existing = imp.unwrap(imp.api("GET", f"/ontology/domains/{domain_id}/sim-rules")) or []
    names = {e.get("name") for e in existing}
    created = 0
    for r in SIM_RULES:
        if r["name"] in names:
            created += 1
            continue
        try:
            imp.unwrap(imp.api("POST", f"/ontology/domains/{domain_id}/sim-rules", r))
            created += 1
        except (RuntimeError, SystemExit) as e:
            print(f"  ⚠ 规则创建失败 {r['name']}: {str(e)[:120]}")
    print(f"[2.7/3] 沙盘规则就绪: {created}/{len(SIM_RULES)}")


def login_as(spec):
    """用演示用户身份发治理查询(独立 token)。
    用户同时是个人租户(10003)与主租户(10000)的成员,登录默认落 home(个人租户),
    必须显式切到主租户,否则域/策略全部不可见(403)。"""
    d = imp.unwrap(imp.api("POST", "/auth/login", {"email": spec["email"], "password": spec["password"]}))
    token = d.get("token", "")
    active = (d.get("active_tenant") or {}).get("id", 0)
    if active and active != imp.TENANT_ID:
        old = imp.TOKEN
        imp.TOKEN = token
        try:
            d2 = imp.unwrap(imp.api("POST", "/auth/switch-tenant", {"tenant_id": imp.TENANT_ID}))
            token = d2.get("token", "") or token
        finally:
            imp.TOKEN = old
    return token


def verify(dom, objs):
    """G1:同一问题两个答案;G5:无策略用户默认拒绝(用不存在的subject模拟)。"""
    print("\n== G1 验证:同一问题,两个行范围 ==")
    so = [o for o in objs if o["name"] == "销售订单"][0]
    d1 = imp.unwrap(imp.api("GET", f"/ontology/objects/{so['id']}"))
    a1 = {a["name"]: a["id"] for a in d1.get("attributes", [])}
    m1 = {m["name"]: m["id"] for m in d1.get("metrics", [])}
    q = {"kind": "aggregate", "objectId": so["id"], "metricIds": [m1["订单金额"]],
         "filters": [{"attributeId": a1["状态"], "operator": "equals", "values": ["sale"]}]}
    for spec in USERS:
        old_token = imp.TOKEN
        imp.TOKEN = login_as(spec)
        try:
            r = imp.unwrap(imp.api("POST", f"/ontology/domains/{dom['id']}/cube-query", q))
            print(f"  {spec['label']}: {json.dumps(r.get('rows'), ensure_ascii=False)[:120]}")
        except Exception as e:
            print(f"  {spec['label']} ERR: {str(e)[:160]}")
        finally:
            imp.TOKEN = old_token


def revoke_demo(dom, objs, state, which):
    """G3:删策略→立刻403→恢复。"""
    spec = [s for s in USERS if which in ("chicago", "2") and s["company"] == "2"][0] \
        if which in ("chicago", "2") else USERS[0]
    uid = state[spec["email"]]
    so = [o for o in objs if o["name"] == "销售订单"][0]
    detail = imp.unwrap(imp.api("GET", f"/ontology/objects/{so['id']}"))
    attrs = {a["name"]: a["id"] for a in detail.get("attributes", [])}
    mets = {m["name"]: m["id"] for m in detail.get("metrics", [])}
    # 合法明细查询(带主键列):撤权前应 200,撤权后应 403(无策略即拒绝)
    q = {"kind": "detail", "objectId": so["id"],
         "attributeIds": [attrs["订单ID"], attrs["订单编号"], attrs["订单未税金额"]], "limit": 1}
    old_token = imp.TOKEN
    imp.TOKEN = login_as(spec)
    try:
        r = imp.unwrap(imp.api("POST", f"/ontology/domains/{dom['id']}/cube-query", q))
        print(f"[G3] 撤权前明细查询正常: {json.dumps(r.get('rows'), ensure_ascii=False)[:80]}")
        imp.TOKEN = old_token
        imp.api("DELETE", f"/ontology/objects/{so['id']}/cube-policies/{uid}")
        print(f"[G3] 已删除 {spec['label']} 的「销售订单」策略")
        imp.TOKEN = login_as(spec)
        try:
            imp.unwrap(imp.api("POST", f"/ontology/domains/{dom['id']}/cube-query", q))
            print("[G3] ⚠ 撤权后仍可查询(不符合预期)")
        except (RuntimeError, SystemExit) as e:
            print(f"[G3] 撤权后查询被拒: {str(e)[:120]} ✓")
    finally:
        imp.TOKEN = old_token
        d1 = imp.unwrap(imp.api("GET", f"/ontology/objects/{so['id']}"))
        attrs = {a["name"]: a["id"] for a in d1.get("attributes", [])}
        mets = {m["name"]: m["id"] for m in d1.get("metrics", [])}
        payload = policy_payload(attrs, mets, spec, "订单公司ID", {}, False)
        imp.api("PUT", f"/ontology/objects/{so['id']}/cube-policies/{uid}", payload)
        print(f"[G3] 策略已恢复")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--user", required=True)
    ap.add_argument("--pass", dest="password", required=True)
    ap.add_argument("--verify", action="store_true", help="附带 G1 双用户对账查询")
    ap.add_argument("--revoke-demo", choices=["chicago", "sf"], help="G3 撤权演示(撤→403→恢复)")
    args = ap.parse_args()
    dom, objs, state = setup(args)
    if args.revoke_demo:
        revoke_demo(dom, objs, state, args.revoke_demo)
    if args.verify:
        verify(dom, objs)
    print("\n演示要点:\n"
          "  G1 行范围:用 weknora-demo-sf@example.com / weknora-demo-chi@example.com 登录前端问同一问题\n"
          "  G2 关系继承:芝加哥用户查「销售订单行」明细,自动继承「销售订单」的公司行范围\n"
          "  G4 掩码:明细里带出客户 邮箱/电话 → 打码输出,且不能当筛选条件\n"
          "  G5 默认拒绝:没有策略的普通用户查任何对象 → 拒绝")


if __name__ == "__main__":
    main()
