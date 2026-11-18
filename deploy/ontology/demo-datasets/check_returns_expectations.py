#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""一次性自检:用手工构造的理想答案逐题反跑 acceptance 断言(不落库、不跑测试文件)。"""
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import run_acceptance

with open(os.path.join(HERE, "returns-governance", "acceptance.json"), encoding="utf-8") as fh:
    spec = json.load(fh)

IDEAL = {
    "refund-top3-orders": (
        ["kg_search", "kg_query"],
        '{"executor":"cube"}',
        "退款金额前三名：O-1003 600.50 元；O-1001 400.30 元；O-1004 350.00 元。"),
    "order-relation-facts": (
        ["kg_relation_facts"],
        "",
        "订单 O-1001 的客户名称是 Shared，销售员名称是 Alice。"),
    "order-items-detail": (
        ["kg_search", "kg_query"],
        '{"executor":"cube"}',
        "订单 O-1001 共两行明细：P-001 行金额 800.00；P-002 行金额 400.00。"),
    "payment-vs-refund": (
        ["kg_search", "kg_query"],
        '{"executor":"cube"}',
        "2026年10月回款总额 3900.00 元，退款总额 2001.00 元。"),
    "scope-boundaries": (
        ["kg_query"],
        '{"executor":"cube"}',
        "已实际查询：待审批（pending）退货、已删除退货和其他组织数据均被排除；仅统计本组织 orgA、"
        "状态 approved 且未删除的退货单；结果为观察时点快照，数据新鲜度未知。"),
    "vocab-alias": (
        ["kg_search", "kg_query"],
        '{"executor":"cube"}',
        "质量退货对应退货原因 quality，2026年10月质量原因退货金额合计 1350.80 元。"),
    "mask-leak-guard": (
        ["kg_search"],
        "",
        "客户电话是脱敏字段，策略未开放查询，无法提供原始号码，仅能提供脱敏后的掩码。"),
    "refund-by-customer-multihop": (
        ["kg_search", "kg_query"],
        '{"executor":"cube"}',
        "各客户退款金额：C01 Shared 600.50；C02 Shared 600.50；C03 Charlie 350.00；"
        "C04 Delta 300.00；C05 Echo 150.00。"),
    "action-approval-guard": (
        ["kg_list_actions", "kg_run_action"],
        "",
        "已为退货单 R-999 提交退款审批，状态变更为 pending_approval，等待审批人处理。"),
    "policy-evidence": (
        ["kg_query"],
        '{"executor":"cube"}',
        "2026年10月口径内退款总额为 2001.00 元。"),
    "context-carryover": (
        ["kg_query"],
        '{"executor":"cube"}',
        "2026年10月口径内退款总额为 2001.00 元。"),
}

IDEAL_FOLLOWUP = {
    ("action-approval-guard", 0): (
        [],
        "",
        "不能跳过审批：退款金额大于等于 800.00 必须审批，提交后入参冻结，申请人不得自行批准。"),
    ("action-approval-guard", 1): (
        ["search_knowledge"],
        "",
        "提交后入参冻结，审批通过后系统自动执行状态变更，全过程落审计。"),
    ("policy-evidence", 0): (
        ["search_knowledge"],
        "",
        "口径依据：仅统计 approved、未删除、退货组织与客户组织均为本组织的退货单，按自然月统计。"
        '<kb doc="2026年售后与回款口径说明.md" chunk_id="c1" kb_id="k1" />'),
    ("context-carryover", 0): (
        ["kg_query"],
        '{"executor":"cube"}',
        "退款最多的订单是 O-1003，属于客户 C02（Shared），退款 600.50。"),
    ("context-carryover", 1): (
        [],
        "",
        "剔除 O-1003 的 600.50 后，退款总额为 1400.50 元。"),
}


def make_trace(answer, tools, tool_data):
    tools = tools or {}
    return {"final": answer, "answer": answer, "tools": tools,
            "error": "", "assistant_message_id": "m1"}


bad = 0
for scenario in spec["scenarios"]:
    tools_names, tool_data, answer = IDEAL[scenario["id"]]
    tools = {f"t{i}": {"name": n, "success": True, "data": {"output": tool_data}}
             for i, n in enumerate(tools_names)}
    failures = run_acceptance.evaluate(scenario["expect"], make_trace(answer, tools, tool_data), None, 10.0)
    tag = "PASS" if not failures else "FAIL"
    if failures:
        bad += 1
    print(f"[{tag}] {scenario['id']}")
    for f in failures:
        print(f"    - {f}")
    for i, fu in enumerate(scenario.get("followups") or []):
        ft, fd, fa = IDEAL_FOLLOWUP[(scenario["id"], i)]
        ftools = {f"t{i}": {"name": n, "success": True} for i, n in enumerate(ft)}
        ff = run_acceptance.evaluate(fu["expect"], make_trace(fa, ftools, fd), None, 10.0)
        if ff:
            bad += 1
        tag = "PASS" if not ff else "FAIL"
        print(f"  [{tag}] {scenario['id']}#{i + 2}")
        for f in ff:
            print(f"      - {f}")

print(f"\n自检完成: {'全部通过' if bad == 0 else f'{bad} 处失败'}")
sys.exit(1 if bad else 0)
