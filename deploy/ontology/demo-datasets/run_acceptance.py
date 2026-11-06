#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""演示数据集真实 Agent 验收 runner(纯标准库)。

流程:
  1. 登录(账密或 token,凭据只从环境变量/参数读取,不落盘不打印)
  2. 默认调用 import_dataset.py 创建/更新业务模型与 Agent(--no-import 可跳过)
  3. 按 <dataset>/acceptance.json 逐题发起真实 agent-chat(SSE)
  4. 抓取工具调用、最终答案、引用,按预期断言
  5. 输出汇总与 acceptance-report.json;全部通过才退出 0

安全边界:
  - 不调用 import_dataset.py --reset,不 DROP 数据库
  - 默认不重建已有 MySQL 演示表(由 importer 检测后跳过)
  - 默认保留 Agent/数据/会话,便于人工复测;--delete-session 才删除本次会话
"""
import argparse
import json
import os
import re
import subprocess
import sys
import time
import urllib.error
import urllib.request
from decimal import Decimal, InvalidOperation

BASE = os.environ.get("WEKNORA_BASE_URL", "http://localhost:8080").rstrip("/")
API = BASE + "/api/v1"
TOKEN = ""


class SetupError(RuntimeError):
    pass


class ScenarioError(RuntimeError):
    pass


# ---------- HTTP ----------

def api(method, path, body=None, headers=None, raw=False, timeout=60):
    url = API + path if path.startswith("/") else path
    data = None
    hdr = {"Authorization": "Bearer " + TOKEN}
    if headers:
        hdr.update(headers)
    if body is not None:
        if isinstance(body, (dict, list)):
            data = json.dumps(body, ensure_ascii=False).encode()
            hdr.setdefault("Content-Type", "application/json")
        else:
            data = body
    req = urllib.request.Request(url, data=data, headers=hdr, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            payload = resp.read()
    except urllib.error.HTTPError as e:
        detail = e.read().decode(errors="replace")[:300]
        raise RuntimeError(f"API {method} {path} -> HTTP {e.code}: {detail}")
    except urllib.error.URLError as e:
        raise SetupError(f"无法访问 {BASE}: {e.reason}")
    if raw:
        return payload
    try:
        return json.loads(payload)
    except Exception:
        return {}


def unwrap(d):
    if isinstance(d, dict) and "data" in d and not isinstance(d["data"], (str, int)):
        return d["data"]
    return d


def find_by(items, key, value):
    for it in items or []:
        if str(it.get(key, "")) == str(value):
            return it
    return None


def login(user, password):
    global TOKEN
    d = unwrap(api("POST", "/auth/login", {"email": user, "password": password}))
    TOKEN = d.get("token", "")
    if not TOKEN:
        raise SetupError("登录失败:未取到 token")
    return d.get("user") or {}, d.get("active_tenant") or {}


# ---------- SSE ----------

def sse_events(resp):
    """逐帧解析 event:message / data:{...};忽略心跳与非 JSON 帧。"""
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
                if isinstance(ev, dict):
                    yield ev
            continue
        if line.startswith(":"):
            continue
        if line.startswith("data:"):
            data_lines.append(line[5:].lstrip())
    if data_lines:
        try:
            ev = json.loads("\n".join(data_lines))
        except Exception:
            return
        if isinstance(ev, dict):
            yield ev


def run_chat(session_id, question, agent_id, timeout):
    body = {"query": question, "agent_id": agent_id, "channel": "api",
            "disable_title": True, "web_search_enabled": False}
    req = urllib.request.Request(
        f"{API}/agent-chat/{session_id}",
        data=json.dumps(body, ensure_ascii=False).encode(),
        headers={"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json",
                 "Accept": "text/event-stream"},
        method="POST")
    trace = {"events": 0, "tools": {}, "answer": "", "final": "",
             "assistant_message_id": "", "error": ""}
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            for ev in sse_events(resp):
                trace["events"] += 1
                kind = ev.get("response_type")
                data = ev.get("data") or {}
                if kind == "agent_query":
                    trace["assistant_message_id"] = ev.get("assistant_message_id") or data.get("assistant_message_id", "")
                elif kind == "tool_call":
                    tid = data.get("tool_call_id") or ""
                    trace["tools"][tid] = {"name": data.get("tool_name", ""), "args": data.get("arguments"),
                                           "success": None, "output": "", "data": None}
                elif kind == "tool_result":
                    tid = data.get("tool_call_id") or ""
                    entry = trace["tools"].setdefault(tid, {"name": data.get("tool_name", ""), "args": None})
                    entry["name"] = data.get("tool_name") or entry.get("name", "")
                    entry["success"] = data.get("success")
                    entry["error"] = data.get("error", "")
                    entry["data"] = data
                elif kind == "answer":
                    trace["answer"] += ev.get("content") or ""
                elif kind == "complete":
                    trace["final"] = data.get("final_content") or ev.get("content") or trace["answer"]
                elif kind == "error":
                    trace["error"] = ev.get("content") or data.get("error") or "agent error"
    except urllib.error.HTTPError as e:
        raise ScenarioError(f"agent-chat HTTP {e.code}: {e.read().decode(errors='replace')[:200]}")
    except urllib.error.URLError as e:
        raise ScenarioError(f"agent-chat 连接失败: {e.reason}")
    if trace["error"]:
        raise ScenarioError(trace["error"])
    if not trace["final"]:
        raise ScenarioError("SSE 在 complete 之前结束,未拿到最终答案")
    return trace


def load_persisted(session_id):
    """持久化消息里的 agent_steps 是权威工具轨迹;失败不致命,仅记录警告。"""
    try:
        rows = unwrap(api("GET", f"/messages/{session_id}/load?limit=50")) or []
    except Exception as e:
        return None, str(e)
    if not isinstance(rows, list) or not rows:
        return None, "no messages"
    assistant = None
    for row in rows:
        if row.get("role") == "assistant":
            assistant = row
    if not assistant:
        return None, "no assistant message"
    return assistant, ""


# ---------- assertions ----------

def normalize_numbers(text):
    return re.sub(r"(?<=\d),(?=\d)", "", text or "")


def numbers_in(text):
    out = []
    for raw in re.findall(r"(?<![\w.])-?\d+(?:\.\d+)?", normalize_numbers(text)):
        try:
            out.append(Decimal(raw))
        except InvalidOperation:
            pass
    return out


def collect_tools(trace, persisted):
    names = set()
    for entry in trace["tools"].values():
        if entry.get("name"):
            names.add(entry["name"])
    if persisted:
        for step in persisted.get("agent_steps") or []:
            for call in step.get("tool_calls") or []:
                if call.get("name"):
                    names.add(call["name"])
    return names


def successful_tools(trace, persisted):
    names = set()
    for entry in trace["tools"].values():
        if entry.get("name") and entry.get("success") is True:
            names.add(entry["name"])
    if persisted:
        for step in persisted.get("agent_steps") or []:
            for call in step.get("tool_calls") or []:
                if call.get("name") and (call.get("result") or {}).get("success") is True:
                    names.add(call["name"])
    return names


def tool_text(trace, persisted):
    chunks = []
    for entry in trace["tools"].values():
        chunks.append(json.dumps(entry.get("data"), ensure_ascii=False))
    if persisted:
        for step in persisted.get("agent_steps") or []:
            for call in step.get("tool_calls") or []:
                chunks.append(json.dumps(call.get("result"), ensure_ascii=False))
                chunks.append(str(call.get("args")))
    return normalize_numbers("\n".join(chunks).replace('\\"', '"'))


def evaluate(expect, trace, persisted, elapsed):
    failures = []
    answer = normalize_numbers(trace["final"])
    tools = collect_tools(trace, persisted)

    ok_tools = successful_tools(trace, persisted)
    for name in expect.get("tools_required", []):
        if name not in tools:
            failures.append(f"缺少必需工具 {name};实际={sorted(tools)}")
        elif name not in ok_tools:
            failures.append(f"必需工具 {name} 调用未成功")
    for name in expect.get("tools_forbidden", []):
        if name in tools:
            failures.append(f"出现禁止工具 {name}")

    executor = expect.get("query_executor")
    if executor:
        haystack = tool_text(trace, persisted).lower().replace(" ", "")
        if f'"executor":"{executor}"' not in haystack and f'"source":"{executor}"' not in haystack:
            failures.append(f"kg_query 未证明由 {executor} 执行")

    parsed = numbers_in(answer)
    for want in expect.get("answer_numbers", []):
        try:
            target = Decimal(want)
        except InvalidOperation:
            failures.append(f"验收规格数字非法 {want}")
            continue
        if target not in parsed:
            failures.append(f"答案缺少数字 {want}")

    order = expect.get("answer_order", [])
    cursor = 0
    for token in order:
        pos = answer.lower().find(token.lower(), cursor)
        if pos < 0:
            failures.append(f"答案顺序/内容缺少 {token}")
            break
        cursor = pos + len(token)

    for token in expect.get("answer_not_contains", []):
        if normalize_numbers(token).lower() in answer.lower():
            failures.append(f"答案包含禁止值 {token}")

    contains_any = expect.get("answer_contains_any", [])
    if contains_any:
        hit = [k for k in contains_any if k.lower() in answer.lower()]
        need = expect.get("answer_contains_any_min", 1)
        if len(hit) < need:
            failures.append(f"口径关键词命中 {len(hit)} 个,少于 {need}: {hit}")

    if expect.get("citation_required"):
        has_tag = bool(re.search(r"<kb\b", trace["final"] or "", re.I))
        tool_has_chunk = bool(re.search(r'"chunk_id"\s*:\s*"[^"]+"', tool_text(trace, persisted), re.I))
        if not (has_tag or tool_has_chunk):
            failures.append("缺少可核验的知识库引用/真实 chunk_id")
        titles = expect.get("citation_title_any", [])
        if titles and not any(t.lower() in answer.lower() for t in titles):
            failures.append(f"引用未命中预期文档标题 {titles}")

    max_seconds = expect.get("max_seconds")
    if max_seconds and elapsed > max_seconds:
        failures.append(f"耗时 {elapsed:.1f}s 超过 {max_seconds}s")
    return failures


# ---------- driver ----------

def prepare(dataset, args):
    cmd = [sys.executable, os.path.join(os.path.dirname(os.path.abspath(__file__)), "import_dataset.py"),
           dataset, "--datasets-root", args.datasets_root, "--strict-publish"]
    if args.no_seed:
        cmd.append("--no-seed")
    if args.reseed:
        cmd.append("--reseed")
    env = dict(os.environ)
    env["WEKNORA_BASE_URL"] = BASE
    env["WEKNORA_TOKEN"] = TOKEN
    env.pop("WEKNORA_PASSWORD", None)
    r = subprocess.run(cmd, env=env)
    if r.returncode != 0:
        raise SetupError(f"import_dataset.py 退出码 {r.returncode}")


def resolve_agent(name):
    agents = unwrap(api("GET", "/agents")) or []
    found = find_by(agents, "name", name)
    if not found:
        raise SetupError(f"找不到智能体 {name}")
    config = found.get("config") or {}
    if not config.get("model_id"):
        raise SetupError(f"智能体 {name} 未绑定聊天模型(model_id 为空),请先在模型配置中设置 KnowledgeQA 模型并重新导入")
    if not config.get("kg_domains"):
        raise SetupError(f"智能体 {name} 未绑定 kg_domains,无法使用本体查询")
    return found["id"]


def run(args):
    global TOKEN
    TOKEN = args.token or os.environ.get("WEKNORA_TOKEN", "")
    if not TOKEN:
        user = args.user or os.environ.get("WEKNORA_USER", "")
        password = args.password or os.environ.get("WEKNORA_PASSWORD", "")
        if not (user and password):
            raise SetupError("需要 --token/WEKNORA_TOKEN,或 --user+--password/WEKNORA_USER+WEKNORA_PASSWORD")
        login(user, password)

    dataset_dir = os.path.join(args.datasets_root, args.dataset)
    spec_path = os.path.join(dataset_dir, "acceptance.json")
    with open(spec_path, encoding="utf-8") as fh:
        spec = json.load(fh)
    with open(os.path.join(dataset_dir, "manifest.json"), encoding="utf-8") as fh:
        manifest = json.load(fh)

    if not args.no_import:
        prepare(args.dataset, args)
    agent_name = args.agent or spec.get("agent") or (manifest.get("agent") or {}).get("name")
    agent_id = resolve_agent(agent_name)

    scenarios = spec.get("scenarios") or []
    if args.scenario:
        scenarios = [s for s in scenarios if s.get("id") == args.scenario]
        if not scenarios:
            raise SetupError(f"未找到场景 {args.scenario}")

    started = time.time()
    results = []
    for scenario in scenarios:
        sid = ""
        record = {"id": scenario.get("id", ""), "question": scenario.get("question", ""),
                  "status": "fail", "failures": [], "tools": [], "answer": "",
                  "session_id": "", "message_id": "", "elapsed_seconds": 0}
        t0 = time.time()
        try:
            created = unwrap(api("POST", "/sessions", {"title": f"[acceptance] {args.dataset}/{scenario['id']}"}))
            sid = (created or {}).get("id", "")
            if not sid:
                raise ScenarioError("创建会话失败")
            record["session_id"] = sid
            trace = run_chat(sid, scenario["question"], agent_id, args.timeout)
            persisted, warn = load_persisted(sid)
            if warn:
                record["persisted_warning"] = warn
            record["answer"] = trace["final"]
            record["message_id"] = trace["assistant_message_id"]
            record["tools"] = sorted(collect_tools(trace, persisted))
            record["tool_trace"] = [
                {"name": e.get("name"), "success": e.get("success"),
                 "error": e.get("error", "")} for e in trace["tools"].values()]
            failures = evaluate(scenario.get("expect") or {}, trace, persisted, time.time() - t0)
            record["failures"] = failures
            record["status"] = "pass" if not failures else "fail"
        except Exception as e:  # 单个场景失败不阻断其余场景
            record["failures"] = [str(e)]
        record["elapsed_seconds"] = round(time.time() - t0, 2)
        results.append(record)
        if sid and args.delete_session:
            try:
                api("DELETE", f"/sessions/{sid}")
                record["session_deleted"] = True
            except Exception as e:
                record["session_deleted"] = False
                record["delete_error"] = str(e)
        mark = "PASS" if record["status"] == "pass" else "FAIL"
        print(f"[{mark}] {record['id']} ({record['elapsed_seconds']}s)")
        for f in record["failures"]:
            print(f"  - {f}")
        if args.verbose:
            print(f"  tools={record['tools']}")
            print(f"  answer={record['answer'][:500]}")

    summary = {"dataset": args.dataset, "agent_id": agent_id, "base_url": BASE,
               "started_at": time.strftime("%Y-%m-%dT%H:%M:%S"), "elapsed_seconds": round(time.time() - started, 2),
               "passed": sum(1 for r in results if r["status"] == "pass"), "total": len(results),
               "results": results}
    out = args.json_out or os.path.join(os.getcwd(), f"acceptance-report-{args.dataset}.json")
    with open(out, "w", encoding="utf-8") as fh:
        json.dump(summary, fh, ensure_ascii=False, indent=2)
    print(f"\n结果: {summary['passed']}/{summary['total']} 通过;报告: {out}")
    return 0 if summary["passed"] == summary["total"] and results else 1


def main():
    ap = argparse.ArgumentParser(description="WeKnora 演示数据集真实 Agent 验收")
    ap.add_argument("dataset", help="数据集目录名")
    ap.add_argument("--datasets-root", default=os.path.dirname(os.path.abspath(__file__)))
    ap.add_argument("--base-url", default=None, help="默认读 WEKNORA_BASE_URL")
    ap.add_argument("--user", default=os.environ.get("WEKNORA_USER", ""))
    ap.add_argument("--password", default=os.environ.get("WEKNORA_PASSWORD", ""))
    ap.add_argument("--token", default=os.environ.get("WEKNORA_TOKEN", ""))
    ap.add_argument("--agent", default="", help="覆盖 acceptance.json 中的 Agent 名称")
    ap.add_argument("--scenario", default="", help="只跑指定场景 id")
    ap.add_argument("--no-import", action="store_true", help="跳过建模/导入,直接测试现有 Agent")
    ap.add_argument("--no-seed", action="store_true", help="导入时跳过 MySQL 写入")
    ap.add_argument("--reseed", action="store_true", help="显式重建演示表(会覆盖演示数据)")
    ap.add_argument("--delete-session", action="store_true", help="测试后删除本次会话(默认保留)")
    ap.add_argument("--timeout", type=int, default=240, help="单次 agent-chat 读超时秒数")
    ap.add_argument("--json-out", default="")
    ap.add_argument("--verbose", action="store_true")
    args = ap.parse_args()

    global BASE, API
    if args.base_url:
        BASE = args.base_url.rstrip("/")
        API = BASE + "/api/v1"
    try:
        sys.exit(run(args))
    except SetupError as e:
        print(f"SETUP ERROR: {e}", file=sys.stderr)
        sys.exit(2)


if __name__ == "__main__":
    main()