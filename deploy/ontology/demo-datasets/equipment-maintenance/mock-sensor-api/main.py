#!/usr/bin/env python3
"""Mock IoT 传感器 API — 设备实时状态监控。

端口 18778, 提供以下端点:
  GET /api/sensors/{equipment_id}      — 单设备实时传感器数据
  GET /api/sensors?status=alarm        — 按状态筛选所有设备
  GET /api/sensors/summary             — 设备状态汇总
  POST /api/work-orders                — 演示 Action：创建维保工单并写入 MySQL
"""
import json
import os
import random
import re
import subprocess
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

# 15 台设备的传感器模拟数据
EQUIPMENT_SENSORS = {
    "EQ-001": {"name": "数控车床A1", "type": "CNC机床", "vibration": 2.1, "temperature": 52, "current_load": 65, "runtime_hours": 4520, "status": "normal"},
    "EQ-002": {"name": "数控铣床A2", "type": "CNC机床", "vibration": 3.8, "temperature": 68, "current_load": 82, "runtime_hours": 3890, "status": "warning"},
    "EQ-003": {"name": "立式加工中心A3", "type": "CNC机床", "vibration": 1.5, "temperature": 48, "current_load": 55, "runtime_hours": 2150, "status": "normal"},
    "EQ-004": {"name": "五轴加工中心A4", "type": "CNC机床", "vibration": 1.2, "temperature": 45, "current_load": 70, "runtime_hours": 1280, "status": "normal"},
    "EQ-005": {"name": "数控车床B5", "type": "CNC机床", "vibration": 4.8, "temperature": 78, "current_load": 92, "runtime_hours": 5680, "status": "alarm"},
    "EQ-006": {"name": "数控铣床B6", "type": "CNC机床", "vibration": 3.2, "temperature": 58, "current_load": 72, "runtime_hours": 3200, "status": "warning"},
    "EQ-007": {"name": "立式加工中心B7", "type": "CNC机床", "vibration": 2.0, "temperature": 50, "current_load": 60, "runtime_hours": 2450, "status": "normal"},
    "EQ-008": {"name": "五轴加工中心B8", "type": "CNC机床", "vibration": 1.8, "temperature": 46, "current_load": 58, "runtime_hours": 1680, "status": "normal"},
    "EQ-009": {"name": "数控车床C9", "type": "CNC机床", "vibration": 2.5, "temperature": 55, "current_load": 75, "runtime_hours": 890, "status": "normal"},
    "EQ-010": {"name": "数控铣床C10", "type": "CNC机床", "vibration": 1.0, "temperature": 42, "current_load": 68, "runtime_hours": 3560, "status": "normal"},
    "EQ-011": {"name": "立式加工中心C1", "type": "CNC机床", "vibration": 1.3, "temperature": 44, "current_load": 62, "runtime_hours": 2780, "status": "normal"},
    "EQ-012": {"name": "装配线G1", "type": "装配设备", "vibration": 3.5, "temperature": 62, "current_load": 85, "runtime_hours": 6120, "status": "warning"},
    "EQ-013": {"name": "数控车床D3", "type": "CNC机床", "vibration": 1.6, "temperature": 47, "current_load": 52, "runtime_hours": 1950, "status": "normal"},
    "EQ-014": {"name": "数控铣床D4", "type": "CNC机床", "vibration": 0.5, "temperature": 22, "current_load": 30, "runtime_hours": 1120, "status": "normal"},
    "EQ-015": {"name": "立式加工中心D5", "type": "CNC机床", "vibration": 0.3, "temperature": 28, "current_load": 25, "runtime_hours": 560, "status": "normal"},
}


def jitter(val, pct=0.05):
    """给传感器值加一点随机抖动,模拟真实数据。"""
    return round(val * (1 + random.uniform(-pct, pct)), 1)


def build_sensor_payload(eid):
    base = EQUIPMENT_SENSORS.get(eid)
    if not base:
        return None
    ts = time.strftime("%Y-%m-%dT%H:%M:%S", time.localtime())
    return {
        "equipment_id": eid,
        "equipment_name": base["name"],
        "equipment_type": base["type"],
        "timestamp": ts,
        "vibration": jitter(base["vibration"]),
        "temperature": jitter(base["temperature"]),
        "current_load": jitter(base["current_load"]),
        "runtime_hours": base["runtime_hours"] + random.randint(0, 2),
        "status": base["status"],
        "thresholds": {
            "vibration_warning": 2.5,
            "vibration_alarm": 4.5,
            "temperature_warning": 65,
            "temperature_alarm": 75,
            "load_warning": 80,
            "load_alarm": 90,
        }
    }


def create_work_order(payload):
    """Demo-only governed API action target: append a work_order row in MySQL.

    The fixture uses the same seeded MySQL container as the ontology data source.
    Identifiers are strictly restricted and values are escaped; this endpoint is
    intended for the local demo dataset, not for production deployments.
    """
    required = ["work_order_id", "equipment_id", "order_type", "priority", "description", "created_by"]
    missing = [k for k in required if not str(payload.get(k, "")).strip()]
    if missing:
        raise ValueError("缺少必填参数: " + ", ".join(missing))
    work_order_id = payload["work_order_id"]
    equipment_id = payload["equipment_id"]
    if not re.match(r"^[A-Za-z0-9_-]{1,50}$", work_order_id):
        raise ValueError("work_order_id 仅允许字母数字、下划线和中划线")
    if not re.match(r"^EQ-\d{3}$", equipment_id):
        raise ValueError("equipment_id 必须形如 EQ-005")
    order_type = payload["order_type"]
    priority = payload["priority"]
    if order_type not in ("预防性维保", "纠正性维保", "改善性维保"):
        raise ValueError("order_type 不在允许枚举内")
    if priority not in ("urgent", "high", "normal", "low"):
        raise ValueError("priority 不在允许枚举内")
    description = str(payload["description"])[:500]
    created_by = str(payload["created_by"])[:100]
    estimated_cost = float(payload.get("estimated_cost", 0) or 0)
    if estimated_cost < 0 or estimated_cost > 1000000:
        raise ValueError("estimated_cost 超出范围")
    planned_start = str(payload.get("planned_start", "") or time.strftime("%Y-%m-%d %H:%M:%S"))
    planned_end = str(payload.get("planned_end", "") or planned_start)
    container = os.environ.get("DEMO_MYSQL_CONTAINER", "cube-erp-test-mysql")
    user = os.environ.get("DEMO_DB_USER", "root")
    password = os.environ.get("DEMO_DB_PASSWORD", "cube123")

    def esc(v):
        return str(v).replace("\\", "\\\\").replace("'", "''")

    def exec_sql(sql):
        result = subprocess.run(
            ["docker", "exec", "-i", container, "mysql", f"-u{user}", f"-p{password}",
             "--default-character-set=utf8mb4", "-N", "-B"],
            input=f"USE demo_maintenance;\n{sql}", text=True, capture_output=True, timeout=15)
        if result.returncode != 0:
            raise RuntimeError(result.stderr.strip()[-300:])
        return result.stdout

    existed = exec_sql(f"SELECT COUNT(*) FROM work_order WHERE work_order_id='{esc(work_order_id)}'").strip()
    if existed not in ("0", ""):
        raise ValueError("工单编号已存在")
    exec_sql(
        "INSERT INTO work_order "
        "(work_order_id, equipment_id, order_type, priority, description, created_by, created_at, "
        "assigned_to, status, planned_start, planned_end, actual_start, actual_end, parts_used, "
        "estimated_cost, actual_cost) VALUES "
        f"('{esc(work_order_id)}', '{esc(equipment_id)}', '{esc(order_type)}', '{esc(priority)}', "
        f"'{esc(description)}', '{esc(created_by)}', NOW(), '', 'pending', "
        f"'{esc(planned_start)}', '{esc(planned_end)}', NULL, NULL, '', "
        f"{estimated_cost:.2f}, NULL)")
    return {
        "work_order_id": work_order_id,
        "equipment_id": equipment_id,
        "order_type": order_type,
        "priority": priority,
        "status": "pending",
    }


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path.split("?")[0] != "/api/work-orders":
            self._json_response({"code": 404, "message": "Not Found"}, 404)
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
            payload = json.loads(self.rfile.read(length) or b"{}")
        except Exception:
            self._json_response({"code": 400, "message": "请求不是有效 JSON"}, 400)
            return
        try:
            created = create_work_order(payload)
        except (ValueError, RuntimeError) as exc:
            self._json_response({"code": 400, "message": str(exc)}, 400)
            return
        self._json_response({"code": 0, "data": created})

    def do_GET(self):
        path = self.path.split("?")[0]
        query = self.path.split("?")[1] if "?" in self.path else ""

        if path.startswith("/api/sensors/summary"):
            summary = {"normal": 0, "warning": 0, "alarm": 0, "total": len(EQUIPMENT_SENSORS), "timestamp": time.strftime("%Y-%m-%dT%H:%M:%S")}
            for v in EQUIPMENT_SENSORS.values():
                summary[v["status"]] += 1
            self._json_response({"code": 0, "data": summary})

        elif path.startswith("/api/sensors/"):
            eid = path.split("/")[-1]
            payload = build_sensor_payload(eid)
            if payload:
                self._json_response({"code": 0, "data": payload})
            else:
                self._json_response({"code": 404, "message": f"设备 {eid} 不存在"}, 404)

        elif path == "/api/sensors":
            status_filter = None
            if "status=" in query:
                status_filter = query.split("status=")[1].split("&")[0]
            results = []
            for eid in EQUIPMENT_SENSORS:
                p = build_sensor_payload(eid)
                if status_filter and p["status"] != status_filter:
                    continue
                results.append(p)
            self._json_response({"code": 0, "data": results, "total": len(results)})

        else:
            self._json_response({"code": 404, "message": "Not Found"}, 404)

    def _json_response(self, body, status=200):
        data = json.dumps(body, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def log_message(self, fmt, *args):
        pass


if __name__ == "__main__":
    print("Mock Sensor API running on port 18778")
    HTTPServer(("0.0.0.0", 18778), Handler).serve_forever()
