#!/usr/bin/env python3
"""Mock IoT 传感器 API — 设备实时状态监控。

端口 18778, 提供以下端点:
  GET /api/sensors/{equipment_id}      — 单设备实时传感器数据
  GET /api/sensors?status=alarm        — 按状态筛选所有设备
  GET /api/sensors/summary             — 设备状态汇总
"""
import json
import math
import random
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

# 15 台设备的传感器模拟数据
EQUIPMENT_SENSORS = {
    "EQ-001": {"name": "数控车床A1", "type": "CNC机床", "vibration": 2.1, "temperature": 52, "current_load": 65, "runtime_hours": 4520, "status": "normal"},
    "EQ-002": {"name": "数控铣床A2", "type": "CNC机床", "vibration": 3.8, "temperature": 68, "current_load": 82, "runtime_hours": 3890, "status": "warning"},
    "EQ-003": {"name": "立式加工中心B1", "type": "CNC机床", "vibration": 1.5, "temperature": 48, "current_load": 55, "runtime_hours": 2150, "status": "normal"},
    "EQ-004": {"name": "五轴加工中心B2", "type": "CNC机床", "vibration": 1.2, "temperature": 45, "current_load": 70, "runtime_hours": 1280, "status": "normal"},
    "EQ-005": {"name": "数控车床C1", "type": "CNC机床", "vibration": 4.8, "temperature": 78, "current_load": 92, "runtime_hours": 5680, "status": "alarm"},
    "EQ-006": {"name": "液压冲压机D1", "type": "冲压设备", "vibration": 3.2, "temperature": 58, "current_load": 72, "runtime_hours": 3200, "status": "warning"},
    "EQ-007": {"name": "液压冲压机D2", "type": "冲压设备", "vibration": 2.0, "temperature": 50, "current_load": 60, "runtime_hours": 2450, "status": "normal"},
    "EQ-008": {"name": "伺服冲压机E1", "type": "冲压设备", "vibration": 1.8, "temperature": 46, "current_load": 58, "runtime_hours": 1680, "status": "normal"},
    "EQ-009": {"name": "自动冲压线E2", "type": "冲压设备", "vibration": 2.5, "temperature": 55, "current_load": 75, "runtime_hours": 890, "status": "normal"},
    "EQ-010": {"name": "焊接机器人F1", "type": "焊接设备", "vibration": 1.0, "temperature": 42, "current_load": 68, "runtime_hours": 3560, "status": "normal"},
    "EQ-011": {"name": "焊接机器人F2", "type": "焊接设备", "vibration": 1.3, "temperature": 44, "current_load": 62, "runtime_hours": 2780, "status": "normal"},
    "EQ-012": {"name": "装配线G1", "type": "装配设备", "vibration": 3.5, "temperature": 62, "current_load": 85, "runtime_hours": 6120, "status": "warning"},
    "EQ-013": {"name": "装配线G2", "type": "装配设备", "vibration": 1.6, "temperature": 47, "current_load": 52, "runtime_hours": 1950, "status": "normal"},
    "EQ-014": {"name": "三坐标测量仪H1", "type": "检测设备", "vibration": 0.5, "temperature": 22, "current_load": 30, "runtime_hours": 1120, "status": "normal"},
    "EQ-015": {"name": "视觉检测系统H2", "type": "检测设备", "vibration": 0.3, "temperature": 28, "current_load": 25, "runtime_hours": 560, "status": "normal"},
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


class Handler(BaseHTTPRequestHandler):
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
