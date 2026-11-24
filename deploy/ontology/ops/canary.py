#!/usr/bin/env python3
"""check.sh 的端到端金丝雀:登录 → 取第一个已发布域 → 第一个带指标的映射对象
→ 发真实治理聚合查询。任何一环失败都非零退出(供 cron 告警)。
环境变量:BASE_URL / CANARY_USER / CANARY_PASSWORD / CANARY_TENANT(可选)。
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request

BASE = os.environ.get("BASE_URL", "http://localhost:8080").rstrip("/") + "/api/v1"
TENANT = os.environ.get("CANARY_TENANT", "")


def call(method, path, token="", body=None):
    req = urllib.request.Request(BASE + path, method=method)
    if token:
        req.add_header("Authorization", "Bearer " + token)
    if TENANT:
        req.add_header("X-Tenant-ID", str(TENANT))
    data = None
    if body is not None:
        req.add_header("Content-Type", "application/json")
        data = json.dumps(body).encode()
    try:
        with urllib.request.urlopen(req, data, timeout=15) as r:
            return r.status, json.loads(r.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"{method} {path} -> HTTP {e.code}: {e.read().decode(errors='replace')[:120]}")


def unwrap(d):
    if isinstance(d, dict) and isinstance(d.get("data"), dict) and "items" in d["data"]:
        return d["data"]["items"]
    if isinstance(d, dict) and "data" in d:
        return d["data"]
    return d


def main():
    _, login = call("POST", "/auth/login", body={
        "email": os.environ["CANARY_USER"], "password": os.environ["CANARY_PASSWORD"]})
    token = login.get("token") or ""
    if not token:
        raise RuntimeError("登录成功但未取到 token")

    _, domains = call("GET", "/ontology/domains", token)
    domains = domains if isinstance(domains, list) else (domains or {}).get("items") or []
    if not domains:
        raise RuntimeError("无任何业务域(金丝雀需要一个已发布的域)")
    want = os.environ.get("CANARY_DOMAIN", "").strip()
    dom = next((d for d in domains if d.get("name") == want), None) if want else None
    if dom is None:
        dom = domains[0]
        if want:
            print(f"[canary] 未找到域「{want}」,回退第一个域「{dom.get('name')}」", file=sys.stderr)

    _, objects = call("GET", f"/ontology/domains/{dom['id']}/objects", token)
    # ontology 读接口返回裸数组/裸对象;部分接口包 {"data": ...}。只在确有 data 键时解包。
    objects = objects.get("data") if isinstance(objects, dict) and "data" in objects else objects
    # 收集全部带指标对象,按运行时间戳轮换起点:Cube 对相同查询有结果缓存,
    # 源库停机时热查询会静默返回陈旧值(200),固定打一个点会永远绿。
    # 轮换能把查询散布到不同对象,降低被缓存掩盖的概率(不能根除,见 runbook §2.8)。
    candidates = []
    for o in objects or []:
        _, detail = call("GET", f"/ontology/objects/{o['id']}", token)
        if isinstance(detail, dict) and "data" in detail:
            detail = detail["data"]
        metrics = [m for m in (detail or {}).get("metrics", []) if m.get("id")]
        if metrics:
            candidates.append((o, metrics[0]))
    if not candidates:
        raise RuntimeError(f"域「{dom.get('name')}」下没有任何带指标的对象")
    idx = int(time.time()) % len(candidates)
    obj, metric = candidates[idx]

    st, _ = call("POST", f"/ontology/domains/{dom['id']}/cube-query", token,
                 {"kind": "aggregate", "objectId": obj["id"], "metricIds": [metric["id"]]})
    if st != 200:
        raise RuntimeError(f"治理聚合查询 HTTP {st}")
    print(f"域「{dom.get('name')}」/对象「{obj.get('name')}」/指标「{metric.get('name')}」聚合查询 200")


if __name__ == "__main__":
    try:
        main()
    except Exception as e:  # noqa: BLE001 — 探针把任何失败都转成告警
        print(str(e), file=sys.stderr)
        sys.exit(1)
