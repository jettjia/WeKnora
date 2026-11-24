#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""import_dataset.py 的离线回归测试。"""
import argparse
import unittest
from unittest.mock import patch

import import_dataset


class ConnectionPasswordTest(unittest.TestCase):
    def setUp(self):
        self.manifest = {
            "connection": {
                "name": "demo-db", "host": "localhost", "port": 3306,
                "database": "demo", "username": "root",
            },
        }

    def upsert_body(self, existing, explicit=False):
        args = argparse.Namespace(mysql_password="cube123", mysql_password_explicit=explicit)
        existing_connection = {"id": "conn-1", "name": "demo-db"} if existing else None
        calls = []

        def fake_api(method, path, body=None, headers=None, raw=False):
            calls.append((method, path, body))
            if method == "GET":
                return {"data": [existing_connection] if existing else []}
            if method == "POST":
                return {"data": {"id": "conn-new"}}
            return {}

        with patch.object(import_dataset, "api", side_effect=fake_api):
            import_dataset.upsert_connection(self.manifest, args)
        return next(body for method, _, body in calls if method in ("POST", "PUT"))

    def test_existing_connection_keeps_password_by_default(self):
        body = self.upsert_body(existing=True)
        self.assertNotIn("password", body)

    def test_existing_connection_password_changes_when_explicit(self):
        body = self.upsert_body(existing=True, explicit=True)
        self.assertEqual(body["password"], "cube123")

    def test_new_connection_receives_effective_password(self):
        body = self.upsert_body(existing=False)
        self.assertEqual(body["password"], "cube123")


if __name__ == "__main__":
    unittest.main()
