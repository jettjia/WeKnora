#!/usr/bin/env python3
"""Mock 物流开放平台 API — 供建模中心「物流开放平台(API)」连接探测/重读结构使用。
返回单个 JSON 对象,StructureFromJSON 展平后得到 code/message/data.* 共 10 列,
与连接 structure_snapshot 完全一致。端口 18777。"""
import json
from http.server import BaseHTTPRequestHandler, HTTPServer

PAYLOAD = {
    "code": 0,
    "message": "ok",
    "data": {
        "shipment_no": "SF2026100200093",
        "order_no": "SO-2026-00093",
        "courier": "顺丰速运",
        "courier_no": "SF1357990",
        "receiver_city": "杭州市",
        "amount": 15.0,
        "eta": "2026-10-04",
        "status": "运输中",
    },
}


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path.startswith("/api/shipments"):
            body = json.dumps(PAYLOAD, ensure_ascii=False).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        else:
            self.send_response(404)
            self.end_headers()

    def do_POST(self):
        # 写操作端点(行动 api 绑定演示/批次B 执行引擎):POST /api/shipments/{no}/reassign
        if self.path.startswith("/api/shipments/") and self.path.endswith("/reassign"):
            length = int(self.headers.get("Content-Length") or 0)
            payload = json.loads(self.rfile.read(length) or b"{}")
            body = json.dumps({"code": 0, "message": "改派已受理",
                               "data": {"shipment_no": self.path.split("/")[3], "carrier": payload.get("carrier", ""), "status": "已改派"}},
                              ensure_ascii=False).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        else:
            self.send_response(404)
            self.end_headers()

    def log_message(self, fmt, *args):
        pass


if __name__ == "__main__":
    HTTPServer(("0.0.0.0", 8000), Handler).serve_forever()
