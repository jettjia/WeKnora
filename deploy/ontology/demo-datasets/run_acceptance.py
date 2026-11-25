#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""演示数据集真实 Agent 验收 runner(纯标准库)。

流程:
  1. 登录(账密或 token,凭据只从环境变量/参数读取,不落盘不打印)
  2. 默认调用 import_dataset.py 创建/更新业务模型与 Agent(--no-import 可跳过)
  3. 按 <dataset>/acceptance.json 逐题发起真实 agent-chat(SSE);场景带 followups 时在同一会话继续追问,每轮独立断言
  4. 抓取工具调用、最终答案、引用,按预期断言
  5. 输出汇总与 acceptance-report.json;全部通过才退出 0

安全边界:
  - 不调用 import_dataset.py --reset,不 DROP 数据库
  - 默认不重建已有 MySQL 演示表(由 importer 检测后跳过)
  - 默认保留 Agent/数据/会话,便于人工复测;--delete-session 才删除本次会话
"""
import argparse
import json
import math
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
    # 受众空间语义与 import_dataset.py 同一约定:WEKNORA_TENANT_ID → X-Tenant-ID。
    # 不设置 = token 默认租户(总控 10000);odoo-erp 等受众数据集必须在对应空间跑。
    if os.environ.get("WEKNORA_TENANT_ID"):
        hdr["X-Tenant-ID"] = os.environ["WEKNORA_TENANT_ID"]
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
    hdr = {"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json",
           "Accept": "text/event-stream"}
    # 与 api() 同一约定:WEKNORA_TENANT_ID → X-Tenant-ID。缺此头时聊天落在
    # JWT 默认租户,跨空间验收(会话建在受众空间)会 404 "Session not found"。
    if os.environ.get("WEKNORA_TENANT_ID"):
        hdr["X-Tenant-ID"] = os.environ["WEKNORA_TENANT_ID"]
    req = urllib.request.Request(
        f"{API}/agent-chat/{session_id}",
        data=json.dumps(body, ensure_ascii=False).encode(),
        headers=hdr,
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
    # lookbehind 仅排除 ASCII 标识符/小数片段;\\w 在 Unicode 下会匹配中文,
    # 导致“是1350.80元”这类紧贴中文的答案数字被漏掉。
    for raw in re.findall(r"(?<![A-Za-z0-9_.])-?\d+(?:\.\d+)?", normalize_numbers(text)):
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


# 失败按类别打标签:P0-B2 回归报告据此分别计算数值正确率/口径正确率等,
# 并区分系统失败(异常,tag [系统])与业务答案失败(断言未过)。
def evaluate(expect, trace, persisted, elapsed):
    failures = []
    answer = normalize_numbers(trace["final"])
    tools = collect_tools(trace, persisted)

    ok_tools = successful_tools(trace, persisted)
    for name in expect.get("tools_required", []):
        if name not in tools:
            failures.append(f"[工具] 缺少必需工具 {name};实际={sorted(tools)}")
        elif name not in ok_tools:
            failures.append(f"[工具] 必需工具 {name} 调用未成功")
    for name in expect.get("tools_forbidden", []):
        if name in tools:
            failures.append(f"[禁用] 出现禁止工具 {name}")

    required_any = expect.get("tools_required_any", [])
    if required_any and not any(name in ok_tools for name in required_any):
        failures.append(f"[工具] 至少需要成功调用其中一个工具 {required_any};实际成功={sorted(ok_tools)}")

    for token in expect.get("tool_text_contains", []):
        if token.lower() not in tool_text(trace, persisted).lower():
            failures.append(f"[通道] 工具输出缺少通道标识 {token}")

    executor = expect.get("query_executor")
    if executor:
        haystack = tool_text(trace, persisted).lower().replace(" ", "")
        if f'"executor":"{executor}"' not in haystack and f'"source":"{executor}"' not in haystack:
            failures.append(f"[通道] kg_query 未证明由 {executor} 执行")

    parsed = numbers_in(answer)
    for want in expect.get("answer_numbers", []):
        try:
            target = Decimal(want)
        except InvalidOperation:
            failures.append(f"[数值] 验收规格数字非法 {want}")
            continue
        if target not in parsed:
            failures.append(f"[数值] 答案缺少数字 {want}")

    order = expect.get("answer_order", [])
    cursor = 0
    for token in order:
        pos = answer.lower().find(token.lower(), cursor)
        if pos < 0:
            failures.append(f"[顺序] 答案顺序/内容缺少 {token}")
            break
        cursor = pos + len(token)

    for token in expect.get("answer_not_contains", []):
        if normalize_numbers(token).lower() in answer.lower():
            failures.append(f"[口径] 答案包含禁止值 {token}")

    # all-of 关键词:口径类验收要求"聚合方式与单位同时出现",any-of 表达不了
    for token in expect.get("answer_contains_all", []):
        if token.lower() not in answer.lower():
            failures.append(f"[口径] 答案缺少必备关键词 {token}")

    contains_any = expect.get("answer_contains_any", [])
    if contains_any:
        hit = [k for k in contains_any if k.lower() in answer.lower()]
        need = expect.get("answer_contains_any_min", 1)
        if len(hit) < need:
            failures.append(f"[口径] 口径关键词命中 {len(hit)} 个,少于 {need}: {hit}")

    # P0-B2 拒答断言:范围外/不存在/敏感请求必须显式拒答,禁止编造。
    if expect.get("refusal_required"):
        keywords = expect.get("refusal_keywords_any") or DEFAULT_REFUSAL_KEYWORDS
        if not any(k.lower() in answer.lower() for k in keywords):
            failures.append("[拒答] 预期拒答或说明无数据,但答案未见拒答表述(疑似编造)")

    if expect.get("citation_required"):
        has_tag = bool(re.search(r"<kb\b", trace["final"] or "", re.I))
        tool_has_chunk = bool(re.search(r'"chunk_id"\s*:\s*"[^"]+"', tool_text(trace, persisted), re.I))
        if not (has_tag or tool_has_chunk):
            failures.append("[引用] 缺少可核验的知识库引用/真实 chunk_id")
        titles = expect.get("citation_title_any", [])
        if titles and not any(t.lower() in answer.lower() for t in titles):
            failures.append(f"[引用] 引用未命中预期文档标题 {titles}")

    max_seconds = expect.get("max_seconds")
    if max_seconds and elapsed > max_seconds:
        failures.append(f"[耗时] 耗时 {elapsed:.1f}s 超过 {max_seconds}s")
    return failures



# ---------- P0-B2: 独立验证器与回归报告 ----------

DEFAULT_REFUSAL_KEYWORDS = ["无", "没有", "找不到", "不存在", "无法", "查不到", "不能", "拒绝"]

_VALIDATOR_FORBIDDEN = re.compile(
    r"(?is)\b(insert|update|delete|drop|alter|create|truncate|grant|revoke|"
    r"set|call|load|outfile|into|shutdown|lock)\b")


def run_validator(validator, args):
    """只读、有界、单条 SELECT 的独立预期值复核(经人工审阅后写入题集)。
    通过 demo MySQL 容器执行;未配置容器时跳过而不阻塞验收。
    返回 (status, detail): status ∈ ok|skipped|fail|mismatch。"""
    if not validator:
        return None, ""
    sql = (validator.get("sql") or "").strip().rstrip(";")
    if not sql:
        return "fail", "validator.sql 为空"
    if not re.match(r"(?is)^\s*select\b", sql) or ";" in sql or _VALIDATOR_FORBIDDEN.search(sql):
        return "fail", "validator 只允许单条只读 SELECT"
    container = args.mysql_container
    if not container:
        return "skipped", "未配置 DEMO_MYSQL_CONTAINER,验证器跳过(不阻塞验收)"
    want = validator.get("expect_value")
    cmd = ["docker", "exec", container, "mysql",
           f"-u{args.mysql_user}", f"-p{args.mysql_password}",
           "--default-character-set=utf8mb4", "-N", "-B", "-e", sql]
    try:
        r = subprocess.run(cmd, capture_output=True, text=True, timeout=30)
    except subprocess.TimeoutExpired:
        return "fail", "validator 查询超时(30s)"
    if r.returncode != 0:
        # 连接/权限故障 ≠ 预期不符:fail 并带原因,绝不静默当通过。
        return "fail", f"validator 查询失败: {r.stderr.strip()[:200]}"
    got = (r.stdout or "").strip().split("\n")[0].strip()
    if want is None:
        return "ok", got
    if got == str(want):
        return "ok", f"{got} == {want}"
    return "mismatch", f"validator 期望 {want},实查 {got}"


def _latency(rows):
    vals = sorted(float(r["elapsed_seconds"]) for r in rows
                  if isinstance(r.get("elapsed_seconds"), (int, float)) and r["elapsed_seconds"] > 0)
    if not vals:
        return None
    def pct(p):
        idx = min(len(vals) - 1, max(0, math.ceil(p / 100 * len(vals)) - 1))
        return vals[idx]
    return {"p50": pct(50), "p95": pct(95), "max": vals[-1], "samples": len(vals)}


def _rate(rows, pred):
    total = len(rows)
    ok = sum(1 for r in rows if pred(r))
    return {"passed": ok, "total": total,
            "rate": round(ok / total, 4) if total else None}


def _tagged(r, tag):
    return any(str(f).startswith(tag) for f in r.get("failures", []))


def summarize(results):
    """P0-B2 五维回归指标:数值/口径/负例捕获/拒答正确率 + 耗时 p50/p95。
    系统失败(异常)单独列出,不混入业务答案正确率。"""
    positives = [r for r in results if not r.get("negative")]
    negatives = [r for r in results if r.get("negative")]
    refusals = [r for r in negatives if "refusal" in str(r.get("category", ""))]
    business_ok = lambda r: r.get("status") == "pass" or (
        r.get("status") == "fail" and not _tagged(r, "[数值]"))
    summary = {
        "numeric_correct": _rate([r for r in positives if r.get("status") != "error"],
                                 lambda r: r.get("status") == "pass" or not _tagged(r, "[数值]")),
        "caliber_correct": _rate([r for r in positives if r.get("status") != "error"],
                                 lambda r: r.get("status") == "pass" or not _tagged(r, "[口径]")),
        "negative_capture": _rate(negatives, lambda r: r.get("status") == "pass"),
        "refusal_correct": _rate(refusals, lambda r: r.get("status") == "pass"),
        "latency": _latency([r for r in positives if r.get("status") != "error"]),
        "system_failures": [r["id"] for r in results if r.get("status") == "error"],
        "business_failures": [r["id"] for r in results if r.get("status") == "fail"],
    }
    return summary


def print_summary(s):
    print("\n===== P0-B2 回归指标 =====")
    for key, label in [("numeric_correct", "数值正确率"), ("caliber_correct", "口径正确率"),
                       ("negative_capture", "负例捕获率"), ("refusal_correct", "拒答正确率")]:
        m = s[key]
        if m["total"] == 0:
            print(f"  {label}: n/a (0 例)")
        else:
            print(f"  {label}: {m['passed']}/{m['total']} = {m['rate']:.1%}")
    lat = s["latency"]
    if lat:
        print(f"  耗时: p50={lat['p50']:.1f}s p95={lat['p95']:.1f}s max={lat['max']:.1f}s (n={lat['samples']})")
    if s["system_failures"]:
        print(f"  系统失败: {', '.join(s['system_failures'])}")
    if s["business_failures"]:
        print(f"  业务答案失败: {', '.join(s['business_failures'])}")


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


def run_direct_checks(spec, manifest):
    """直连 REST cube-query 的口径断言:不走 agent、不带任何查询过滤,指标返回值
    必须等于语义层内置口径的期望值——模型「这轮恰好加了 filter」无法再掩盖映射缺口径。"""
    checks = spec.get("direct_checks") or []
    if not checks:
        return []
    doms = unwrap(api("GET", "/ontology/domains")) or []
    dom = find_by(doms, "name", (manifest.get("domain") or {}).get("name", ""))
    if not dom:
        raise SetupError(f"直连断言找不到域: {manifest.get('domain', {}).get('name')}")
    dom_id = dom["id"]
    records = []
    for check in checks:
        t0 = time.time()
        record = {"id": check.get("id", ""), "kind": "direct", "status": "fail", "failures": [],
                  "object": check.get("object", ""), "metric": check.get("metric", ""),
                  "expect": check.get("expect"), "elapsed_seconds": 0}
        try:
            objects = unwrap(api("GET", f"/ontology/domains/{dom_id}/objects")) or []
            obj = find_by(objects, "name", record["object"])
            if not obj:
                raise ScenarioError(f"直连断言找不到对象: {record['object']}")
            detail = unwrap(api("GET", f"/ontology/objects/{obj['id']}"))
            metrics = {m["name"]: m["id"] for m in detail.get("metrics", [])}
            mid = metrics.get(record["metric"])
            if not mid:
                raise ScenarioError(f"直连断言找不到指标: {record['object']}.{record['metric']}")
            # 关键:不带任何 filters——口径必须由语义层内置,而不是靠查询方补过滤。
            q = {"kind": "aggregate", "objectId": obj["id"], "metricIds": [mid]}
            r = unwrap(api("POST", f"/ontology/domains/{dom_id}/cube-query", q))
            rows = r.get("rows") or []
            if not rows or not rows[0]:
                raise ScenarioError(f"直连断言无返回行: {r.get('columns')}")
            # 聚合行可能是 {member: value} 字典或数组,单指标取首个值。
            first = rows[0]
            if isinstance(first, dict):
                if not first:
                    raise ScenarioError(f"直连断言返回空行: {r.get('columns')}")
                actual = next(iter(first.values()))
            else:
                actual = first[0] if len(first) == 1 else first[-1]
            try:
                actual_f = float(str(actual).replace(",", ""))
            except ValueError:
                raise ScenarioError(f"直连断言返回值不可解析: {actual!r}")
            expect_f = float(record["expect"])
            record["actual"] = actual_f
            if abs(actual_f - expect_f) > 0.01:
                record["failures"] = [f"指标 {record['object']}.{record['metric']} 口径不符: "
                                      f"期望 {expect_f:.2f}, 直连查询返回 {actual_f:.2f}"]
            else:
                record["status"] = "pass"
        except Exception as e:
            record["failures"] = [str(e)]
        record["elapsed_seconds"] = round(time.time() - t0, 2)
        records.append(record)
        mark = "PASS" if record["status"] == "pass" else "FAIL"
        print(f"[{mark}] direct:{record['id']} ({record['elapsed_seconds']}s)")
        for f in record["failures"]:
            print(f"  - {f}")
    return records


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
    # --spec 指向同 schema 的替选题集(如 core-questions.json);默认仍是 acceptance.json。
    spec_path = args.spec or os.path.join(dataset_dir, "acceptance.json")
    if not os.path.isabs(spec_path) and not os.path.exists(spec_path):
        alt = os.path.join(dataset_dir, spec_path)
        if os.path.exists(alt):
            spec_path = alt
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
    results = run_direct_checks(spec, manifest)
    for scenario in scenarios:
        sid = ""
        record = {"id": scenario.get("id", ""), "question": scenario.get("question", ""),
                  "status": "fail", "failures": [], "tools": [], "answer": "",
                  "session_id": "", "message_id": "", "elapsed_seconds": 0, "followups": [],
                  "negative": bool(scenario.get("negative")),
                  "category": scenario.get("category", "")}
        t0 = time.time()
        try:
            created = unwrap(api("POST", "/sessions", {"title": f"[acceptance] {args.dataset}/{scenario['id']}"}))
            sid = (created or {}).get("id", "")
            if not sid:
                raise ScenarioError("创建会话失败")
            record["session_id"] = sid

            # 多轮:首轮 + followups 共用同一会话;每轮独立计时、独立断言。
            turns = [(scenario.get("question", ""), scenario.get("expect") or {}, "")]
            for i, fu in enumerate(scenario.get("followups") or []):
                turns.append((fu.get("question", ""), fu.get("expect") or {}, f"#{i + 2}"))

            all_failures = []
            for question, expect, label in turns:
                t_turn = time.time()
                trace = run_chat(sid, question, agent_id, args.timeout)
                persisted, warn = load_persisted(sid)
                failures = evaluate(expect, trace, persisted, time.time() - t_turn)
                # P0-B2:首轮支持只读 SQL 验证器独立复核预期值(skipped 不阻塞)。
                if not label and scenario.get("validator"):
                    v_status, v_detail = run_validator(scenario["validator"], args)
                    record["validator_status"] = v_status
                    record["validator_detail"] = v_detail
                    if v_status in ("fail", "mismatch"):
                        failures.append(f"[校验] {v_detail}")
                entry = {"question": question,
                         "tools": sorted(collect_tools(trace, persisted)),
                         "answer": trace["final"],
                         "message_id": trace["assistant_message_id"],
                         "tool_trace": [
                             {"name": e.get("name"), "success": e.get("success"),
                              "error": e.get("error", "")} for e in trace["tools"].values()],
                         "elapsed_seconds": round(time.time() - t_turn, 2),
                         "failures": failures,
                         "status": "pass" if not failures else "fail"}
                if warn:
                    entry["persisted_warning"] = warn
                if not label:  # 首轮:保持 record 顶层字段向后兼容
                    record["tools"] = entry["tools"]
                    record["answer"] = entry["answer"]
                    record["message_id"] = entry["message_id"]
                    record["tool_trace"] = entry["tool_trace"]
                    if warn:
                        record["persisted_warning"] = warn
                    record["failures"] = failures
                    all_failures.extend(failures)
                else:
                    entry["id"] = f"{scenario.get('id', '')}{label}"
                    record["followups"].append(entry)
                    all_failures.extend(f"{label} {f}" for f in failures)
            record["failures"] = all_failures
            record["status"] = "pass" if not all_failures else "fail"
        except Exception as e:  # 单个场景失败不阻断其余场景
            record["status"] = "error"  # 系统失败:与业务答案失败分开统计
            record["failures"] = [f"[系统] {e}"]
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
            for fu in record["followups"]:
                print(f"  [{fu['id']}] tools={fu['tools']}")
                print(f"  [{fu['id']}] answer={fu['answer'][:500]}")

    summary = {"dataset": args.dataset, "agent_id": agent_id, "base_url": BASE,
               "started_at": time.strftime("%Y-%m-%dT%H:%M:%S"), "elapsed_seconds": round(time.time() - started, 2),
               "spec": os.path.basename(spec_path),
               "passed": sum(1 for r in results if r["status"] == "pass"), "total": len(results),
               "regression": summarize(results),
               "results": results}
    print_summary(summary["regression"])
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
    ap.add_argument("--spec", default="", help="替选题集文件(默认 <dataset>/acceptance.json)")
    ap.add_argument("--mysql-container", default=os.environ.get("DEMO_MYSQL_CONTAINER", ""),
                    help="验证器用 demo MySQL 容器;空=跳过验证器")
    ap.add_argument("--mysql-user", default=os.environ.get("DEMO_DB_USER", "root"))
    ap.add_argument("--mysql-password", default=os.environ.get("DEMO_DB_PASSWORD", ""))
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