#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""并发语义检索实机检查(纯标准库)。

目的:发布视图跨请求复用语义索引(published_view_cache)后,多个会话同时做
kg_search/kg_catalog 是否仍全部成功——尤其"刚发布完、N 个请求同时冷启动重建"
的最危险窗口。

流程:
  1. 登录(账密或 token)
  2. 可选 --republish-first:先发布一个新版本,使视图缓存整体失效
  3. 并发发起 N 个 agent-chat(每个独立会话,轻量检索问题)
  4. 断言:全部拿到 complete、无 error 帧、无失败的工具调用
  5. 输出每请求耗时与总墙钟;全部成功才退出 0

用法:
  WEKNORA_USER=... WEKNORA_PASSWORD=... python3 -I run_concurrent_check.py \
      --agent 供应链决策助手 -n 4 --republish-first
"""
import argparse
import json
import os
import sys
import time
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor

BASE = os.environ.get("WEKNORA_BASE_URL", "http://localhost:8080").rstrip("/")
API = BASE + "/api/v1"
TOKEN = ""

DEFAULT_QUESTION = "用 kg_search 查一下当前绑定的业务域里有哪些业务对象，只列对象名称即可，不要查询数据。"


def api(method, path, body=None, timeout=60, stream=False):
    data = json.dumps(body, ensure_ascii=False).encode() if body is not None else None
    req = urllib.request.Request(API + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + TOKEN,
                                          "Content-Type": "application/json",
                                          "Accept": "text/event-stream"})
    try:
        resp = urllib.request.urlopen(req, timeout=timeout)
        if stream:
            return resp
        with resp:
            return json.loads(resp.read() or b"{}")
    except urllib.error.HTTPError as e:
        raise RuntimeError(f"API {method} {path} -> HTTP {e.code}: {e.read().decode(errors='replace')[:200]}")


def unwrap(d):
    return d.get("data") if isinstance(d, dict) and isinstance(d.get("data"), (dict, list)) else d


def login(user, password, token):
    global TOKEN
    if token:
        TOKEN = token
        return
    d = unwrap(api("POST", "/auth/login", {"email": user, "password": password})) or {}
    TOKEN = d.get("token", "")
    if not TOKEN:
        raise SystemExit("登录失败:未取到 token")


def republish(changelog):
    d = unwrap(api("POST", "/ontology/versions/publish", {"changelog": changelog}, timeout=120)) or {}
    print(f"[republish] version={d.get('version')} published={d.get('published')}")
    if not d.get("published"):
        raise SystemExit("重新发布未通过,缓存冷启动前提不成立")


def run_one(agent_id, question, timeout, idx):
    t0 = time.time()
    rec = {"idx": idx, "ok": False, "answer": "", "tool_errors": [], "elapsed": 0.0}
    try:
        created = unwrap(api("POST", "/sessions", {"title": f"[concurrency-check] #{idx} {time.strftime('%H:%M:%S')}"})) or {}
        sid = created.get("id", "")
        if not sid:
            raise RuntimeError("创建会话失败")
        body = {"query": question, "agent_id": agent_id, "channel": "api",
                "disable_title": True, "web_search_enabled": False}
        with api("POST", f"/agent-chat/{sid}", body, timeout=timeout, stream=True) as resp:
            data_lines = []
            for raw in resp:
                line = raw.decode("utf-8", errors="replace").rstrip("\r\n")
                if line == "":
                    if data_lines:
                        payload = "\n".join(data_lines)
                        data_lines = []
                        try:
                            ev = json.loads(payload)
                        except Exception:
                            continue
                        if not isinstance(ev, dict):
                            continue
                        kind = ev.get("response_type")
                        data = ev.get("data") or {}
                        if kind == "complete":
                            rec["answer"] = data.get("final_content") or ev.get("content") or ""
                        elif kind == "error":
                            rec["tool_errors"].append("SSE error: " + str(ev.get("content") or data.get("error"))[:200])
                        elif kind == "tool_result":
                            if data.get("success") is False:
                                rec["tool_errors"].append(
                                    f"工具 {data.get('tool_name')} 失败: {str(data.get('error'))[:150]}")
                    continue
                if line.startswith("data:"):
                    data_lines.append(line[5:].lstrip())
        rec["ok"] = bool(rec["answer"]) and not rec["tool_errors"]
    except Exception as e:
        rec["tool_errors"].append(str(e)[:200])
    rec["elapsed"] = round(time.time() - t0, 1)
    return rec


def main():
    ap = argparse.ArgumentParser(description="并发语义检索实机检查")
    ap.add_argument("--agent", required=True, help="智能体名称")
    ap.add_argument("-n", "--concurrency", type=int, default=4)
    ap.add_argument("--question", default=DEFAULT_QUESTION)
    ap.add_argument("--republish-first", action="store_true",
                    help="先发布新版本使视图缓存失效,测并发冷启动重建窗口")
    ap.add_argument("--timeout", type=int, default=240)
    ap.add_argument("--verbose", action="store_true")
    ap.add_argument("--user", default=os.environ.get("WEKNORA_USER", ""))
    ap.add_argument("--password", default=os.environ.get("WEKNORA_PASSWORD", ""))
    ap.add_argument("--token", default=os.environ.get("WEKNORA_TOKEN", ""))
    args = ap.parse_args()

    login(args.user, args.password, args.token)
    agents = unwrap(api("GET", "/agents")) or []
    found = next((a for a in agents if a.get("name") == args.agent), None)
    if not found:
        raise SystemExit(f"找不到智能体 {args.agent}")
    agent_id = found["id"]

    if args.republish_first:
        republish("并发检查:发布新版本使发布视图缓存失效")

    print(f"[run] 并发 {args.concurrency} 个会话,问题: {args.question[:50]}…")
    t0 = time.time()
    with ThreadPoolExecutor(max_workers=args.concurrency) as pool:
        results = list(pool.map(lambda i: run_one(agent_id, args.question, args.timeout, i),
                                range(args.concurrency)))
    wall = round(time.time() - t0, 1)

    for r in results:
        mark = "PASS" if r["ok"] else "FAIL"
        print(f"[{mark}] #{r['idx']} ({r['elapsed']}s)")
        for e in r["tool_errors"]:
            print(f"    - {e}")
        if args.verbose:
            print(f"    answer={r['answer'][:200]}")
    ok = sum(1 for r in results if r["ok"])
    print(f"\n结果: {ok}/{len(results)} 成功;总墙钟 {wall}s(含并发排队)")
    return 0 if ok == len(results) else 1


if __name__ == "__main__":
    sys.exit(main())
