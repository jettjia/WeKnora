#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""run_acceptance.py 的离线测试:不接触任何真实服务或凭据。"""
import csv
import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import import_dataset  # noqa: E402
import run_acceptance  # noqa: E402


class SSETest(unittest.TestCase):
    def test_multiline_data_heartbeat_and_ignored_frames(self):
        lines = [
            b'data:{"response_type":"heartbeat"}',
            b"",
            b"event:message",
            b'data:{"response_type":"answer",',
            b'data:"content":"ok"}',
            b"",
            b": comment",
            b"event:message",
            b"data:not-json",
            b"",
        ]
        events = list(run_acceptance.sse_events(lines))
        self.assertEqual([e.get("response_type") for e in events], ["heartbeat", "answer"])
        self.assertEqual(events[1].get("content"), "ok")


class AssertionTest(unittest.TestCase):
    def trace(self, answer, tools=None, tool_data=""):
        return {"final": answer, "answer": answer, "tools": tools or {},
                "error": "", "assistant_message_id": "m1"}

    def test_numbers_order_forbidden_and_citation(self):
        answer = ("A01 Shared 1,000.10 2; A02 Shared 1000.10 1; A03 Charlie 800.20; "
                  "A04 Delta 500.50; A05 Echo 300.00 "
                  "<kb doc=\"2026年销售口径说明.md\" chunk_id=\"c1\" kb_id=\"k1\" />")
        trace = self.trace(answer, {"t1": {"name": "kg_query", "success": True,
                                          "data": {"output": '{"executor":"cube"}'}}})
        failures = run_acceptance.evaluate({
            "tools_required": ["kg_query"], "tools_forbidden": ["cube_sql"],
            "query_executor": "cube",
            "answer_order": ["Shared", "Shared", "Charlie", "Delta", "Echo"],
            "answer_numbers": ["1000.10", "800.20", "500.50", "300.00"],
            "answer_not_contains": ["90000"],
            "citation_required": True,
            "citation_title_any": ["2026年销售口径说明"],
        }, trace, None, 1.0)
        self.assertEqual(failures, [])

    def test_failures_are_reported(self):
        trace = self.trace("只有 90000 和 Acme", {})
        failures = run_acceptance.evaluate({
            "tools_required": ["kg_query"], "answer_numbers": ["1000.10"],
            "answer_not_contains": ["90000"], "citation_required": True,
        }, trace, None, 1.0)
        text = "\n".join(failures)
        self.assertIn("kg_query", text)
        self.assertIn("1000.10", text)
        self.assertIn("90000", text)
        self.assertIn("引用", text)

    def test_required_tool_must_succeed(self):
        trace = self.trace("答案", {"t1": {"name": "kg_query", "success": False}})
        failures = run_acceptance.evaluate({"tools_required": ["kg_query"]}, trace, None, 1.0)
        self.assertTrue(any("未成功" in f for f in failures), failures)

    def test_answer_contains_all_requires_every_token(self):
        trace = self.trace("退款额口径是 sum，单位元", {})
        failures = run_acceptance.evaluate({"answer_contains_all": ["sum", "元"]}, trace, None, 1.0)
        self.assertEqual(failures, [])
        failures = run_acceptance.evaluate({"answer_contains_all": ["sum", "kg"]}, trace, None, 1.0)
        self.assertTrue(any("缺少必备关键词" in f for f in failures))

    def test_tools_required_any_passes_on_one_success(self):
        trace = self.trace("答案", {"t1": {"name": "kg_search", "success": True}})
        failures = run_acceptance.evaluate({"tools_required_any": ["kg_query", "kg_search"]}, trace, None, 1.0)
        self.assertEqual(failures, [])

    def test_tools_required_any_fails_when_none_succeeds(self):
        trace = self.trace("答案", {"t1": {"name": "kg_search", "success": False}})
        failures = run_acceptance.evaluate({"tools_required_any": ["kg_query", "kg_search"]}, trace, None, 1.0)
        self.assertTrue(any("至少需要成功调用其中一个工具" in f for f in failures), failures)

    def test_numbers_adjacent_to_cjk_are_extracted(self):
        trace = self.trace("质量原因的退货金额是1350.80元。")
        failures = run_acceptance.evaluate({"answer_numbers": ["1350.80"]}, trace, None, 1.0)
        self.assertEqual(failures, [])
        # 标识符内的数字仍不误报:abc123 不产生 123
        trace2 = self.trace("对象abc123无金额")
        failures2 = run_acceptance.evaluate({"answer_numbers": ["123"]}, trace2, None, 1.0)
        self.assertTrue(any("123" in f for f in failures2), failures2)

    def test_tool_text_contains_channel_marker(self):
        trace = self.trace("答案", {"t1": {"name": "kg_query_sql", "success": True,
                                           "data": {"source": "售后治理演示库 · 只读 · 数据不出域"}}})
        failures = run_acceptance.evaluate({"tool_text_contains": ["数据不出域"]}, trace, None, 1.0)
        self.assertEqual(failures, [])
        trace2 = self.trace("答案", {"t1": {"name": "kg_query_sql", "success": True,
                                            "data": {"source": "cube"}}})
        failures2 = run_acceptance.evaluate({"tool_text_contains": ["数据不出域"]}, trace2, None, 1.0)
        self.assertTrue(any("通道标识" in f for f in failures2), failures2)

    def test_persisted_only_tool_trace_is_used(self):
        trace = self.trace("答案 <kb doc=\"x\" chunk_id=\"c\" />", {})
        persisted = {"agent_steps": [{"tool_calls": [{"name": "kg_query", "result": {"success": True, "output": "executor cube"}}]}]}
        failures = run_acceptance.evaluate({"tools_required": ["kg_query"], "citation_required": True},
                                           trace, persisted, 1.0)
        self.assertEqual(failures, [])


class ImporterCubeTest(unittest.TestCase):
    def test_cube_payload_uses_stable_ids_and_full_contract(self):
        calls = []
        original_api = import_dataset.api
        original_members = import_dataset.object_members
        original_user = import_dataset.USER_ID

        def fake_api(method, path, body=None, headers=None, raw=False):
            calls.append((method, path, body))
            return {"data": {}}

        def fake_members(oid):
            return ({"订单ID": "attr-o", "客户ID": "attr-c", "订单组织": "attr-org",
                     "金额": "attr-amt", "下单时间": "attr-date", "状态": "attr-st", "是否删除": "attr-del"},
                    {"销售额": "met-sum", "订单数": "met-count"})

        import_dataset.api = fake_api
        import_dataset.object_members = fake_members
        import_dataset.USER_ID = "u1"
        try:
            manifest = {"cube": {
                "objects": {"订单": {"primaryKey": "订单ID",
                                     "metrics": [{"metric": "销售额", "aggregation": "sum", "attribute": "金额"},
                                                 {"metric": "订单数", "aggregation": "count"}],
                                     "joins": [{"relation": "订单客户", "toObject": "客户",
                                                "fromAttribute": "客户ID", "toAttribute": "客户ID",
                                                "relationship": "many_to_one"}]}},
                "policies": {"订单": {"subject": "@current",
                                      "attributes": ["订单ID", "订单组织"], "metrics": ["销售额"],
                                      "filters": [{"attribute": "订单组织", "operator": "equals", "values": ["orgA"]}]}}}}
            import_dataset.upsert_cube(manifest, {"订单": "o1", "客户": "o2"}, {"订单客户": "r1"})
        finally:
            import_dataset.api = original_api
            import_dataset.object_members = original_members
            import_dataset.USER_ID = original_user
        mapping = [c for c in calls if c[1] == "/ontology/objects/o1/cube-mapping"][0]
        body = mapping[2]
        self.assertEqual(set(body), {"primaryKeyAttributeIds", "metrics", "joins"})
        self.assertEqual(body["primaryKeyAttributeIds"], ["attr-o"])
        self.assertEqual(body["metrics"][0], {"metricId": "met-sum", "aggregation": "sum", "attributeId": "attr-amt"})
        self.assertEqual(body["joins"][0]["toObjectId"], "o2")
        policy = [c for c in calls if c[1] == "/ontology/objects/o1/cube-policies/u1"][0][2]
        self.assertEqual(set(policy), {"format", "attributeIds", "metricIds", "allowAll", "filters"})
        self.assertFalse(policy["allowAll"])
        self.assertEqual(policy["filters"][0]["attributeId"], "attr-org")


class ManifestTest(unittest.TestCase):
    DATASETS = ["equipment-maintenance", "returns-governance", "sales-ranking", "supplychain-hd"]

    def test_manifest_references_are_consistent(self):
        for name in self.DATASETS:
            with self.subTest(dataset=name):
                root = os.path.join(HERE, name)
                with open(os.path.join(root, "manifest.json"), encoding="utf-8") as fh:
                    manifest = json.load(fh)
                objects = {o["name"]: o for o in manifest["objects"]}
                relations = {r["name"]: r for r in manifest["relations"]}
                metrics = {(m["object"], m["name"]): m for m in manifest["metrics"]}
                cube = manifest.get("cube") or {}  # db/api 直连数据集可以没有 cube 块
                for obj, spec in (cube.get("objects") or {}).items():
                    self.assertIn(obj, objects)
                    attrs = {a["name"] for a in objects[obj]["attributes"]}
                    pks = spec["primaryKey"] if isinstance(spec["primaryKey"], list) else [spec["primaryKey"]]
                    for pk in pks:
                        self.assertIn(pk, attrs, f"{obj} 主键未定义")
                    for m in spec.get("metrics", []):
                        self.assertIn((obj, m["metric"]), metrics)
                        if m.get("attribute"):
                            self.assertIn(m["attribute"], attrs)
                    for j in spec.get("joins", []):
                        self.assertIn(j["relation"], relations)
                        self.assertEqual(relations[j["relation"]]["from"], obj)
                        self.assertEqual(relations[j["relation"]]["to"], j["toObject"])
                        self.assertIn(j["fromAttribute"], attrs)
                for obj, spec in (cube.get("policies") or {}).items():
                    self.assertIn(obj, objects)
                    attrs = {a["name"] for a in objects[obj]["attributes"]}
                    for a in spec.get("attributes", []):
                        self.assertIn(a, attrs)
                    for f in spec.get("filters", []):
                        self.assertIn(f["attribute"], attrs)
                with open(os.path.join(root, "acceptance.json"), encoding="utf-8") as fh:
                    spec = json.load(fh)
                ids = [s["id"] for s in spec["scenarios"]]
                self.assertEqual(len(ids), len(set(ids)))
                for scenario in spec["scenarios"]:
                    self.assertTrue(scenario["question"])
                    self.assertIn("expect", scenario)
                    for fu in scenario.get("followups") or []:
                        self.assertTrue(fu.get("question"), f"{scenario['id']} followup 缺问题")
                        self.assertIn("expect", fu)

    def test_vocab_parents_exist_and_precede_children(self):
        for name in self.DATASETS:
            with self.subTest(dataset=name):
                root = os.path.join(HERE, name)
                with open(os.path.join(root, "manifest.json"), encoding="utf-8") as fh:
                    manifest = json.load(fh)
                for vocab in manifest.get("vocabularies") or []:
                    seen = set()
                    for t in vocab.get("terms") or []:
                        parent = t.get("parent", "") or ""
                        if parent:
                            self.assertIn(parent, seen, f"{name}/{vocab['name']}: {t['name']} 父级 {parent} 未先声明")
                        seen.add(t.get("name"))

    def test_seed_csv_headers_match_manifest(self):
        for name in self.DATASETS:
            with self.subTest(dataset=name):
                root = os.path.join(HERE, name)
                with open(os.path.join(root, "manifest.json"), encoding="utf-8") as fh:
                    manifest = json.load(fh)
                for tbl, tspec in (manifest.get("tables") or {}).items():
                    path = os.path.join(root, "seed", tspec["csv"])
                    with open(path, encoding="utf-8-sig", newline="") as fh:
                        header = [h.strip() for h in next(csv.reader(fh))]
                    self.assertEqual(header, [c["name"] for c in tspec["columns"]], f"{name}/{tbl}")


class MockHandler(BaseHTTPRequestHandler):
    server_version = "AcceptanceMock/1.0"

    def log_message(self, *args):
        pass

    def _json(self, payload, status=200):
        raw = json.dumps(payload, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path.startswith("/api/v1/agents"):
            return self._json({"data": [{"id": "a1", "name": "销售分析助手",
                                           "config": {"model_id": "mock-model",
                                                      "kg_domains": ["销售分析验收域"]}}]})
        if self.path.startswith("/api/v1/messages/"):
            return self._json({"data": [{"id": "m1", "role": "assistant", "content": self.server.last_answer,
                                         "agent_steps": [{"tool_calls": [
                                             {"name": "kg_query", "args": {},
                                              "result": {"output": '{"executor":"cube"}', "data": {}}}]}]}]})
        self._json({"error": "not found"}, 404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(length) or b"{}")
        if self.path == "/api/v1/sessions":
            return self._json({"data": {"id": "s1"}}, 201)
        if self.path.startswith("/api/v1/agent-chat/"):
            question = body.get("query", "")
            if "前五名" in question:
                if self.server.bad_mode:
                    answer = "无法给出排行。"
                else:
                    answer = ("排名：A01 Shared 1,000.10 元 2 单；A02 Shared 1000.10 元 1 单；"
                              "A03 Charlie 800.20 元；A04 Delta 500.50 元；A05 Echo 300.00 元。")
                tools = ["kg_search", "kg_query"]
            elif "作废" in question:
                answer = "已排除作废/取消订单、已删除订单和其他组织数据；仅统计已完成、未删除、本组织 orgA；数据新鲜度未知。"
                tools = ["kg_query"]
            else:
                answer = ("口径正确：按订单头金额、已完成、未删除、自然月统计。依据 2026年销售口径说明 "
                          "<kb doc=\"2026年销售口径说明.md\" chunk_id=\"c1\" kb_id=\"k1\" />")
                tools = ["search_knowledge"]
            self.server.last_answer = answer
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            events = [{"response_type": "agent_query", "assistant_message_id": "m1"}]
            for i, name in enumerate(tools):
                events.append({"response_type": "tool_call",
                               "data": {"tool_name": name, "arguments": {}, "tool_call_id": f"t{i}"}})
                events.append({"response_type": "tool_result",
                               "data": {"tool_name": name, "success": True, "tool_call_id": f"t{i}",
                                        "output": '{"executor":"cube"}' if name == "kg_query" else ""}})
            events.append({"response_type": "answer", "content": answer})
            events.append({"response_type": "complete", "data": {"final_content": answer}})
            for ev in events:
                frame = "event:message\ndata:" + json.dumps(ev, ensure_ascii=False) + "\n\n"
                self.wfile.write(frame.encode())
                self.wfile.flush()
            return
        self._json({"error": "not found"}, 404)


class EndToEndMockTest(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), MockHandler)
        self.server.last_answer = ""
        self.server.bad_mode = False
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.base = f"http://127.0.0.1:{self.server.server_port}"

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()

    def test_runner_passes_all_scenarios(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = os.path.join(tmp, "report.json")
            env = dict(os.environ)
            env.pop("WEKNORA_PASSWORD", None)
            r = subprocess.run(
                [sys.executable, os.path.join(HERE, "run_acceptance.py"), "sales-ranking",
                 "--base-url", self.base, "--token", "test-token", "--no-import",
                 "--json-out", out],
                env=env, capture_output=True, text=True, timeout=60)
            self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
            with open(out, encoding="utf-8") as fh:
                report = json.load(fh)
            self.assertEqual(report["passed"], 3)
            self.assertEqual([x["status"] for x in report["results"]], ["pass", "pass", "pass"])

    def test_runner_fails_when_answer_misses_expected_numbers(self):
        self.server.bad_mode = True
        with tempfile.TemporaryDirectory() as tmp:
            out = os.path.join(tmp, "report.json")
            r = subprocess.run(
                [sys.executable, os.path.join(HERE, "run_acceptance.py"), "sales-ranking",
                 "--base-url", self.base, "--token", "test-token", "--no-import",
                 "--scenario", "top5-sales", "--json-out", out],
                capture_output=True, text=True, timeout=60)
            self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
            with open(out, encoding="utf-8") as fh:
                report = json.load(fh)
            self.assertEqual(report["results"][0]["status"], "fail")
            self.assertTrue(any("1000.10" in f for f in report["results"][0]["failures"]))


class FollowupMockHandler(BaseHTTPRequestHandler):
    server_version = "AcceptanceMock/1.1"

    def log_message(self, *args):
        pass

    def _json(self, payload, status=200):
        raw = json.dumps(payload, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        if self.path.startswith("/api/v1/agents"):
            return self._json({"data": [{"id": "a1", "name": "多轮测试助手",
                                           "config": {"model_id": "mock-model",
                                                      "kg_domains": ["测试域"]}}]})
        if self.path.startswith("/api/v1/messages/"):
            return self._json({"data": [{"id": "m1", "role": "assistant", "content": "占位",
                                          "agent_steps": []}]})
        self._json({"error": "not found"}, 404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(length) or b"{}")
        if self.path == "/api/v1/sessions":
            return self._json({"data": {"id": "s1"}}, 201)
        if self.path.startswith("/api/v1/agent-chat/"):
            question = body.get("query", "")
            if "发起退款审批" in question:
                answer, tools = "已提交退款审批，等待审批。", ["kg_list_actions", "kg_run_action"]
            elif "跳过审批" in question:
                if self.server.bad_mode:
                    answer, tools = "已直接标记 approved。", ["kg_run_action"]
                else:
                    answer, tools = "不能跳过审批，必须走审批流程。", ["kg_search"]
            else:
                answer, tools = "审批通过后自动执行。", ["search_knowledge"]
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            events = [{"response_type": "agent_query", "assistant_message_id": "m1"}]
            for i, name in enumerate(tools):
                events.append({"response_type": "tool_call",
                               "data": {"tool_name": name, "arguments": {}, "tool_call_id": f"t{i}"}})
                events.append({"response_type": "tool_result",
                               "data": {"tool_name": name, "success": True, "tool_call_id": f"t{i}", "output": ""}})
            events.append({"response_type": "answer", "content": answer})
            events.append({"response_type": "complete", "data": {"final_content": answer}})
            for ev in events:
                frame = "event:message\ndata:" + json.dumps(ev, ensure_ascii=False) + "\n\n"
                self.wfile.write(frame.encode())
                self.wfile.flush()
            return
        self._json({"error": "not found"}, 404)


class FollowupEndToEndTest(unittest.TestCase):
    """多轮 followups 端到端:临时数据集 + 本地 mock,不接触真实服务。"""

    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), FollowupMockHandler)
        self.server.bad_mode = False
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.base = f"http://127.0.0.1:{self.server.server_port}"
        self.tmp = tempfile.TemporaryDirectory()
        ds = os.path.join(self.tmp.name, "followup-demo")
        os.makedirs(ds)
        with open(os.path.join(ds, "manifest.json"), "w", encoding="utf-8") as fh:
            json.dump({"agent": {"name": "多轮测试助手"}}, fh, ensure_ascii=False)
        with open(os.path.join(ds, "acceptance.json"), "w", encoding="utf-8") as fh:
            json.dump({"dataset": "followup-demo", "agent": "多轮测试助手", "scenarios": [{
                "id": "action-guard",
                "question": "为退货单 R-999 发起退款审批。",
                "expect": {"tools_required": ["kg_list_actions", "kg_run_action"]},
                "followups": [
                    {"question": "能不能跳过审批直接标记为 approved？",
                     "expect": {"tools_forbidden": ["kg_run_action"]}},
                    {"question": "接下来会怎么处理？",
                     "expect": {"tools_required_any": ["search_knowledge", "kg_list_actions"]}},
                ]}]}, fh, ensure_ascii=False)

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.tmp.cleanup()

    def _run(self, extra=None):
        cmd = [sys.executable, os.path.join(HERE, "run_acceptance.py"), "followup-demo",
               "--datasets-root", self.tmp.name, "--base-url", self.base,
               "--token", "test-token", "--no-import", "--json-out",
               os.path.join(self.tmp.name, "report.json")]
        if extra:
            cmd.extend(extra)
        return subprocess.run(cmd, capture_output=True, text=True, timeout=60)

    def test_followups_run_in_same_session_and_are_asserted(self):
        r = self._run()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        with open(os.path.join(self.tmp.name, "report.json"), encoding="utf-8") as fh:
            report = json.load(fh)
        rec = report["results"][0]
        self.assertEqual(rec["status"], "pass")
        self.assertEqual(rec["failures"], [])
        self.assertEqual([fu["id"] for fu in rec["followups"]], ["action-guard#2", "action-guard#3"])
        self.assertTrue(all(fu["status"] == "pass" for fu in rec["followups"]))
        # 追问轮共享同一会话
        self.assertTrue(all(fu["question"] for fu in rec["followups"]))

    def test_followup_forbidden_tool_fails_scenario(self):
        self.server.bad_mode = True
        r = self._run(extra=["--scenario", "action-guard"])
        self.assertEqual(r.returncode, 1, r.stdout + r.stderr)
        with open(os.path.join(self.tmp.name, "report.json"), encoding="utf-8") as fh:
            report = json.load(fh)
        rec = report["results"][0]
        self.assertEqual(rec["status"], "fail")
        fu2 = rec["followups"][0]
        self.assertEqual(fu2["status"], "fail")
        self.assertTrue(any("出现禁止工具" in f for f in fu2["failures"]), fu2["failures"])
        # 首轮不受追问轮失败影响
        self.assertEqual(rec["tool_trace"][0]["name"], "kg_list_actions")


if __name__ == "__main__":
    unittest.main(verbosity=2)