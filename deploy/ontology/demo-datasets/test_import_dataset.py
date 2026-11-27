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




class CsvImportTest(unittest.TestCase):
    def setUp(self):
        import tempfile
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        with open(f"{self.tmp.name}/failure_record.csv", "w", encoding="utf-8") as fh:
            fh.write("failure_id,equipment_id\nF-001,EQ-001\nF-002,EQ-002\n")

    def test_reuses_existing_csv_connection_without_duplicate_upload(self):
        manifest = {
            "csv_imports": [{"tableName": "failure_record", "file": "failure_record.csv"}],
            "objects": [],
        }
        args = argparse.Namespace(dataset_dir=self.tmp.name)
        calls = []

        def fake_api(method, path, body=None, headers=None, raw=False):
            calls.append((method, path))
            self.assertEqual(path, "/ontology/connections")
            return {"data": [{"id": "csv-conn", "name": "failure_record"}]}

        with patch.object(import_dataset, "api", side_effect=fake_api):
            import_dataset.upsert_csv_imports(manifest, "domain-1", args)
        self.assertEqual(calls, [("GET", "/ontology/connections")])

    def test_uploads_csv_and_renames_generated_object(self):
        manifest = {
            "csv_imports": [{"tableName": "failure_record", "file": "failure_record.csv"}],
            "objects": [{
                "name": "故障记录",
                "description": "历史故障记录",
                "csvImport": "failure_record",
            }],
        }
        args = argparse.Namespace(dataset_dir=self.tmp.name)
        calls = []
        uploads = []

        def fake_api(method, path, body=None, headers=None, raw=False):
            calls.append((method, path, body))
            if method == "GET":
                return {"data": []}
            if path == "/ontology/connections/csv-import":
                self.assertIn("multipart/form-data; boundary=", headers["Content-Type"])
                uploads.append(body)
                return {"data": {"connectionId": "csv-conn", "objectId": "csv-object",
                                 "rowCount": 2, "columnCount": 2}}
            if path == "/ontology/objects/csv-object":
                return {}
            raise AssertionError((method, path))

        with patch.object(import_dataset, "api", side_effect=fake_api):
            import_dataset.upsert_csv_imports(manifest, "domain-1", args)
        self.assertEqual(calls[0][:2], ("GET", "/ontology/connections"))
        self.assertEqual(calls[1][:2], ("POST", "/ontology/connections/csv-import"))
        self.assertEqual(calls[2][:2], ("PUT", "/ontology/objects/csv-object"))
        self.assertEqual(calls[2][2]["name"], "故障记录")
        self.assertEqual(calls[2][2]["status"], "draft")
        self.assertEqual(len(uploads), 1)

    def test_csv_object_uses_declared_connection(self):
        manifest = {
            "connection": {"name": "demo-db"},
            "objects": [{
                "name": "故障记录",
                "description": "历史故障记录",
                "connection": "failure_record",
                "table": "failure_record",
                "attributes": [{"name": "故障编号", "column": "failure_id", "type": "string"}],
            }],
        }
        calls = []

        def fake_api(method, path, body=None, headers=None, raw=False):
            calls.append((method, path, body))
            if method == "GET" and path == "/ontology/domains/domain-1/objects":
                return {"data": []}
            if method == "POST" and path == "/ontology/objects":
                return {"data": {"id": "object-1"}}
            if method == "GET" and path == "/ontology/objects/object-1":
                return {"data": {"attributes": []}}
            if path == "/ontology/objects/object-1/attributes":
                return {"data": {}}
            raise AssertionError((method, path))

        with patch.object(import_dataset, "api", side_effect=fake_api):
            object_ids = import_dataset.upsert_objects(manifest, "domain-1", "demo-db", "demo")
        self.assertEqual(object_ids, {"故障记录": "object-1"})
        self.assertEqual(calls[-1][2]["bind"], "failure_record.failure_record.failure_id")


if __name__ == "__main__":
    unittest.main()
