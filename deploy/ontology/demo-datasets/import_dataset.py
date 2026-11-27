#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""演示数据集一键导入器(WeKnora 建模中心)。

用法:
  python3 import_dataset.py exchange-recovery --user admin@x --pass xxxx
  python3 import_dataset.py exchange-recovery --token <jwt>
  python3 import_dataset.py exchange-recovery --reset        # 一键还原

行为(全部按名字幂等,可重复执行):
  1. MySQL 建库建表并装载 seed/*.csv(经 docker exec <container> mysql)
  2. 建模中心:连接 → 域 → 对象/属性绑定 → 关系 → 口径 → 词表 → 行动 → 发布
  3. 知识库(可选)+ 文档索引
  4. 独立智能体(绑定本数据集的域与知识库)

每个数据集一个目录:manifest.json + seed/*.csv + policies/*.md。
凭据不落盘:密码经 API AES-GCM 加密存储;MySQL 口令从环境变量读。
"""
import argparse
import csv
import json
import os
import re
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

BASE = os.environ.get("WEKNORA_BASE_URL", "http://localhost:8080")
API = BASE + "/api/v1"
TOKEN = ""
USER_ID = ""
TENANT_ID = 0


def api(method, path, body=None, headers=None, raw=False):
    url = API + path if path.startswith("/") else path
    data = None
    hdr = {"Authorization": "Bearer " + TOKEN}
    # 多空间交付(空间=受众):WEKNORA_TENANT_ID 指定目标空间(须为本账号成员空间)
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
        with urllib.request.urlopen(req, timeout=120) as resp:
            payload = resp.read()
    except urllib.error.HTTPError as e:
        detail = e.read().decode(errors="replace")[:300]
        raise SystemExit(f"API {method} {path} -> HTTP {e.code}: {detail}")
    if raw:
        return payload
    try:
        return json.loads(payload)
    except Exception:
        return {}


def unwrap(d):
    """响应可能是 {data:...} 或裸数组/裸对象。"""
    if isinstance(d, dict) and "data" in d and not isinstance(d["data"], (str, int)):
        return d["data"]
    return d


def find_by(items, key, value):
    for it in items or []:
        if str(it.get(key, "")) == value:
            return it
    return None


def connection_password(args, existing):
    """已有连接仅在用户显式提供密码时更新凭据。"""
    if existing and not getattr(args, "mysql_password_explicit", False):
        return None
    return args.mysql_password


def login(user, password):
    global TOKEN, USER_ID, TENANT_ID
    d = unwrap(api("POST", "/auth/login", {"email": user, "password": password}))
    TOKEN = d.get("token", "")
    if not TOKEN:
        raise SystemExit("登录失败:未取到 token")
    USER_ID = str((d.get("user") or {}).get("id", ""))
    TENANT_ID = (d.get("active_tenant") or {}).get("id", 0) or 0


def resolve_current_identity():
    """token-only 导入时补当前用户ID;不读取任何本地凭据。"""
    global USER_ID, TENANT_ID
    if USER_ID:
        return
    d = unwrap(api("GET", "/auth/me")) or {}
    user = d.get("user") if isinstance(d, dict) else None
    USER_ID = str((user or d or {}).get("id", ""))
    tenant = (user or {}).get("tenantId") or (d.get("active_tenant") or {}).get("id")
    TENANT_ID = tenant or TENANT_ID


# ---------- MySQL 种子装载 ----------

def infer_sql_type(col, sample):
    c = col.lower()
    if re.search(r"(^|_)(id|count|size|duration|qty|num)($|_)", c) or c.endswith("_sum"):
        return "BIGINT"
    if re.search(r"time|date|_at$", c):
        return "DATETIME"
    if c.startswith("is_"):
        return "TINYINT(1)"
    if c in ("metadata", "details", "verification_details", "report_details", "properties"):
        return "JSON"
    return "VARCHAR(255)"


def mysql_exec(container, user, password, sql, use_schema=""):
    if use_schema:
        sql = f"USE `{use_schema}`;\n" + sql
    with tempfile.NamedTemporaryFile("w", suffix=".sql", delete=False, encoding="utf-8") as f:
        f.write(sql)
        path = f.name
    try:
        cmd = ["docker", "exec", "-i", container, "mysql", f"-u{user}", f"-p{password}",
               "--default-character-set=utf8mb4"]
        with open(path, "rb") as fh:
            r = subprocess.run(cmd, stdin=fh, capture_output=True, text=True)
        if r.returncode != 0:
            raise SystemExit(f"MySQL 执行失败: {r.stderr[:500]}")
    finally:
        os.unlink(path)


def mysql_query(container, user, password, sql):
    r = subprocess.run(["docker", "exec", container, "mysql", f"-u{user}", f"-p{password}",
                        "--default-character-set=utf8mb4", "-N", "-B", "-e", sql],
                       capture_output=True, text=True)
    return r.stdout.strip() if r.returncode == 0 else ""


def mysql_query_checked(container, user, password, sql):
    """查询失败必须报错,不能把 docker/连接故障误判为"表不存在"。"""
    r = subprocess.run(["docker", "exec", container, "mysql", f"-u{user}", f"-p{password}",
                        "--default-character-set=utf8mb4", "-N", "-B", "-e", sql],
                       capture_output=True, text=True)
    if r.returncode != 0:
        raise SystemExit(f"MySQL 查询失败: {r.stderr[:500]}")
    return r.stdout.strip()


def existing_tables(manifest, args):
    schema = manifest["mysql_schema"]
    tables = list((manifest.get("tables") or {}).keys())
    if not tables:
        return True
    quoted = ",".join("'" + t.replace("'", "''") + "'" for t in tables)
    out = mysql_query_checked(
        args.mysql_container, args.mysql_user, args.mysql_password,
        f"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='{schema}' "
        f"AND table_name IN ({quoted})")
    try:
        return int(out or "0") == len(tables)
    except ValueError:
        return False


def seed_mysql(manifest, args):
    schema = manifest["mysql_schema"]
    if getattr(args, "no_seed", False):
        print("[1/6] 跳过 MySQL 写入(--no-seed)")
        return
    if not getattr(args, "reseed", False) and existing_tables(manifest, args):
        # 默认保护已有数据:检测到演示表齐全就只沿用,不 DROP/覆盖。
        print(f"[1/6] MySQL 演示表已存在,跳过写入: {schema}(需要重建请显式 --reseed)")
        return
    mysql_exec(args.mysql_container, args.mysql_user, args.mysql_password,
               f"CREATE DATABASE IF NOT EXISTS `{schema}` DEFAULT CHARACTER SET utf8mb4;")
    seed_dir = os.path.join(args.dataset_dir, "seed")
    overrides = (manifest.get("seed", {}) or {}).get("columnTypes", {}) or {}
    for tbl, spec in (manifest.get("tables") or {}).items():
        cols = spec["columns"]  # [{name, type}] 顺序即 CSV 列序
        pk = spec.get("pk", "id")
        col_defs = ", ".join(f"`{c['name']}` {overrides.get(c['name']) or c['type'] or infer_sql_type(c['name'], '')}" for c in cols)
        ddl = (f"DROP TABLE IF EXISTS `{tbl}`;\n"
               f"CREATE TABLE `{tbl}` ({col_defs}, PRIMARY KEY (`{pk}`)) "
               f"DEFAULT CHARACTER SET utf8mb4;")
        mysql_exec(args.mysql_container, args.mysql_user, args.mysql_password, ddl, use_schema=schema)
        csv_path = os.path.join(seed_dir, spec["csv"])
        rows = []
        with open(csv_path, encoding="utf-8-sig", newline="") as fh:
            reader = csv.reader(fh)
            header = next(reader)
            expected = [c["name"] for c in cols]
            if [h.strip() for h in header] != expected:
                raise SystemExit(f"seed 表头与 manifest 列不一致: {tbl}: CSV={header} manifest={expected}")
            for raw in reader:
                if not any(v.strip() for v in raw):
                    continue
                vals = []
                for i, c in enumerate(cols):
                    v = raw[i] if i < len(raw) else None
                    v = v.strip() if isinstance(v, str) else v
                    if v is None or v == "":
                        vals.append("NULL")
                    elif re.match(r"(BIGINT|TINYINT)", (overrides.get(c["name"]) or c["type"] or "").upper()):
                        vals.append(str(int(v) if str(v).lstrip("-").isdigit() else (1 if str(v).upper() in ("TRUE", "是") else 0)))
                    else:
                        s = str(v).replace("\\", "\\\\").replace("'", "''")
                        vals.append(f"'{s}'")
                rows.append(f"({', '.join(vals)})")
        if rows:
            names = ", ".join(f"`{c['name']}`" for c in cols)
            # 分批 REPLACE(幂等:同主键覆盖)
            for i in range(0, len(rows), 200):
                batch = rows[i:i + 200]
                mysql_exec(args.mysql_container, args.mysql_user, args.mysql_password,
                           f"REPLACE INTO `{tbl}` ({names}) VALUES\n" + ",\n".join(batch) + ";", use_schema=schema)
        print(f"  [seed] {schema}.{tbl}: {len(rows)} 行")
    n = mysql_query(args.mysql_container, args.mysql_user, args.mysql_password,
                    f"SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='{schema}'")
    print(f"[1/6] MySQL 就绪: {schema} ({n} 张表)")


def drop_mysql(manifest, args):
    schema = manifest["mysql_schema"]
    mysql_exec(args.mysql_container, args.mysql_user, args.mysql_password, f"DROP DATABASE IF EXISTS `{schema}`;")
    print(f"[reset] MySQL 库 {schema} 已删除")


# ---------- 建模中心 ----------

def upsert_connection(manifest, args):
    """创建或更新数据库连接，返回连接 ID"""
    conn = manifest["connection"]
    existing = find_by(unwrap(api("GET", "/ontology/connections")), "name", conn["name"])
    body = {"name": conn["name"], "kind": "db", "dbType": conn.get("dbType", "mysql"),
            "host": os.environ.get("DEMO_DB_HOST") or conn["host"],
            "port": int(os.environ.get("DEMO_DB_PORT") or conn["port"]),
            "database": conn["database"],
            "username": conn["username"]}
    password = connection_password(args, existing)
    if password is not None:
        body["password"] = password
    if existing:
        api("PUT", f"/ontology/connections/{existing['id']}", body)
        cid = existing["id"]
        print(f"[2/6] 连接已存在,已更新: {conn['name']}")
    else:
        cid = (unwrap(api("POST", "/ontology/connections", body)) or {}).get("id", "")
        print(f"[2/6] 连接已创建: {conn['name']}")
    # 刷新结构快照(rules 行动的列白名单依赖它)
    try:
        api("POST", f"/ontology/connections/{cid}/refresh-structure", {})
    except SystemExit:
        print("  ⚠ 结构刷新失败(行动校验可能受阻)")
    return cid


def upsert_api_connections(manifest, args):
    """创建或更新 API 连接，返回 {name: id} 映射"""
    api_conns = manifest.get("api_connections", [])
    if not api_conns:
        return {}
    
    conn_ids = {}
    existing_conns = unwrap(api("GET", "/ontology/connections")) or []
    
    for api_conn in api_conns:
        existing = find_by(existing_conns, "name", api_conn["name"])
        body = {
            "name": api_conn["name"],
            "kind": "api",
            "dbType": "api",
            "url": api_conn["url"],
            "authType": api_conn.get("authType", "none"),
            "description": api_conn.get("description", "")
        }
        
        if existing:
            api("PUT", f"/ontology/connections/{existing['id']}", body)
            cid = existing["id"]
            print(f"[2/6] API 连接已存在,已更新: {api_conn['name']}")
        else:
            cid = (unwrap(api("POST", "/ontology/connections", body)) or {}).get("id", "")
            print(f"[2/6] API 连接已创建: {api_conn['name']}")
        
        # 刷新结构快照
        try:
            api("POST", f"/ontology/connections/{cid}/refresh-structure", {})
        except SystemExit:
            print(f"  ⚠ API 连接结构刷新失败: {api_conn['name']}")
        
        conn_ids[api_conn["name"]] = cid
    
    return conn_ids


def upsert_domain(manifest):
    dom = manifest["domain"]
    existing = find_by(unwrap(api("GET", "/ontology/domains")), "name", dom["name"])
    if existing:
        ensure_viewer_role_grant(existing["id"])
        print(f"[3/6] 域已存在: {dom['name']}")
        return existing["id"]
    d = unwrap(api("POST", "/ontology/domains",
                   {"name": dom["name"], "description": dom.get("description", ""),
                    "status": "active", "audience": "internal", "ownerName": dom.get("ownerName", "admin")}))
    ensure_viewer_role_grant(d["id"])
    print(f"[3/6] 域已创建: {dom['name']}")
    return d["id"]


def ensure_viewer_role_grant(domain_id):
    """空间=受众:给域挂一条 viewer 角色授权,空间成员(任意角色)即持域读权,
    无需逐用户授权;与 Cube 读取策略的空间成员复制配套。幂等。"""
    try:
        grants = unwrap(api("GET", f"/ontology/domains/{domain_id}/grants")) or []
    except RuntimeError:
        grants = []
    for g in grants:
        if g.get("subjectType") == "role" and g.get("subjectId") == "viewer" and g.get("role") == "viewer":
            return
    try:
        api("POST", f"/ontology/domains/{domain_id}/grants",
            {"subjectType": "role", "subjectId": "viewer", "subjectName": "空间成员(只读)", "role": "viewer"})
    except RuntimeError as e:
        print(f"  ⚠ viewer 角色授权写入失败(空间成员将无法读取域): {e}")


def upsert_csv_imports(manifest, domain_id, args):
    """按 manifest.csv_imports 直接调用真实 CSV 导入端点。

    连接按 tableName 幂等复用：DuckDB 文件由平台托管，重复上传同名表会导致
    行重复。清洗域时对象级联删除但连接保留，下次导入会复用既有 CSV 数据。
    """
    specs = manifest.get("csv_imports") or []
    if not specs:
        return
    conns = unwrap(api("GET", "/ontology/connections")) or []
    for spec in specs:
        table = spec["tableName"]
        if find_by(conns, "name", table):
            print(f"[1/6] CSV 数据源已存在，复用: {table}")
            continue
        path = os.path.join(args.dataset_dir, spec["file"])
        if not os.path.isfile(path):
            raise SystemExit(f"CSV 文件不存在: {path}")
        boundary = "----weknora-demo-csv-" + str(int(time.time() * 1000))
        with open(path, "rb") as fh:
            payload = fh.read()
        pre = (f"--{boundary}\r\n"
               f"Content-Disposition: form-data; name=\"domainId\"\r\n\r\n{domain_id}\r\n"
               f"--{boundary}\r\n"
               f"Content-Disposition: form-data; name=\"tableName\"\r\n\r\n{table}\r\n"
               f"--{boundary}\r\n"
               f"Content-Disposition: form-data; name=\"file\"; filename=\"{os.path.basename(path)}\"\r\n"
               "Content-Type: text/csv\r\n\r\n").encode()
        body = pre + payload + f"\r\n--{boundary}--\r\n".encode()
        d = unwrap(api("POST", "/ontology/connections/csv-import", body,
                       headers={"Content-Type": f"multipart/form-data; boundary={boundary}"})) or {}
        if not d.get("connectionId") or not d.get("objectId"):
            raise SystemExit(f"CSV 导入失败: {table}")
        obj = next((o for o in manifest["objects"] if o.get("csvImport") == table), None)
        if obj:
            api("PUT", f"/ontology/objects/{d['objectId']}", {
                "domainId": domain_id, "name": obj["name"],
                "description": obj.get("description", ""), "status": "draft"})
        print(f"[1/6] CSV 导入完成: {table}({d.get('rowCount')}行/{d.get('columnCount')}列)")


def upsert_objects(manifest, domain_id, conn_name, schema, api_conn_ids=None):
    objects = unwrap(api("GET", f"/ontology/domains/{domain_id}/objects")) or []
    name2id = {o["name"]: o["id"] for o in objects}
    result = {}
    for spec in manifest["objects"]:
        name = spec["name"]
        desc = spec.get("description", "")
        oid = name2id.get(name)
        if not oid:
            d = unwrap(api("POST", "/ontology/objects",
                           {"domainId": domain_id, "name": name, "description": desc, "status": "draft"}))
            oid = d["id"]
        else:
            api("PUT", f"/ontology/objects/{oid}", {"domainId": domain_id, "name": name,
                                                    "description": desc, "status": spec.get("status", "draft")})
        # API/CSV 对象必须显式绑定各自连接；普通数据库对象仍绑定主连接。
        if spec.get("api_connection"):
            bind_conn = spec["api_connection"]
        else:
            bind_conn = spec.get("connection") or conn_name
        # 属性(幂等:按名字 upsert,PUT 需全量)
        detail = unwrap(api("GET", f"/ontology/objects/{oid}")) or {}
        existing = {a["name"]: a for a in (detail.get("attributes") or [])}
        for a in spec["attributes"]:
            body = {"name": a["name"], "type": a["type"],
                    "required": bool(a.get("required")), "mask": a.get("mask", ""),
                    "bind": f"{bind_conn}.{spec['table']}.{a['column']}", "note": a.get("note", "")}
            if a["name"] in existing:
                old = existing[a["name"]]
                api("PUT", f"/ontology/attributes/{old['id']}", {**body, "vocabId": old.get("vocabId", "")})
            else:
                api("POST", f"/ontology/objects/{oid}/attributes", body)
        result[name] = oid
    print(f"[3/6] 对象+属性绑定完成: {len(result)} 个对象")
    return result


def upsert_relations(manifest, domain_id, object_ids):
    rels = unwrap(api("GET", f"/ontology/domains/{domain_id}/relations")) or []
    by_name = {r["name"]: r for r in rels}
    for spec in manifest.get("relations", []):
        if spec["name"] in by_name:
            continue
        created = unwrap(api("POST", "/ontology/relations", {
            "domainId": domain_id, "name": spec["name"],
            "fromObjectId": object_ids[spec["from"]], "toObjectId": object_ids[spec["to"]],
            "cardinality": spec.get("cardinality", "1:N"), "viaType": spec.get("viaType", "fk"),
            "viaNote": spec.get("viaNote", ""), "description": spec.get("description", ""),
            "status": "draft"})) or {}
        if created.get("id"):
            by_name[spec["name"]] = created
    print(f"[3/6] 关系就绪: {len(manifest.get('relations', []))} 条")
    return {name: r["id"] for name, r in by_name.items() if r.get("id")}


def upsert_metrics(manifest, domain_id, object_ids, state):
    created = state.setdefault("metrics", {})
    # 幂等:指标没有 GET 列表端点,借域导出包读已存在(重复运行不追加,历史脏数据也不会再翻倍)
    existing = set()
    pkg = unwrap(api("GET", f"/ontology/domains/{domain_id}/export")) or {}
    obj_name = {o.get("id"): o.get("name") for o in pkg.get("objects", [])}
    for m in (pkg.get("metrics") or []):
        existing.add((obj_name.get(m.get("objectId"), ""), (m.get("name") or "").lower()))
    for spec in manifest.get("metrics", []):
        if spec["name"] in created or (spec["object"], spec["name"].lower()) in existing:
            continue
        oid = object_ids[spec["object"]]
        d = unwrap(api("POST", f"/ontology/objects/{oid}/metrics",
                       {"name": spec["name"], "expr": spec["expr"], "window": spec.get("window", ""),
                        "ownerName": spec.get("ownerName", "")}))
        created[spec["name"]] = d.get("id", "")
    print(f"[3/6] 口径卡就绪: {len(manifest.get('metrics', []))} 张")


def object_members(object_id):
    """返回对象下 属性/指标 的 name -> 稳定ID 映射。"""
    detail = unwrap(api("GET", f"/ontology/objects/{object_id}")) or {}
    attrs = {a["name"]: a["id"] for a in (detail.get("attributes") or [])}
    metrics = {m["name"]: m["id"] for m in (detail.get("metrics") or [])}
    return attrs, metrics


def cube_scope_rows(filters, attrs, obj_name, what):
    """对象行域/指标口径的强类型过滤行;引用未知属性直接失败,不静默丢弃。"""
    rows = []
    for f in filters or []:
        aid = attrs.get(f.get("attribute"))
        if not aid:
            raise SystemExit(f"Cube {what}引用未知属性: {obj_name}.{f.get('attribute')}")
        rows.append({"attributeId": aid, "operator": f.get("operator", "equals"),
                     "values": [str(v) for v in f.get("values", [])]})
    return rows


def upsert_cube(manifest, object_ids, relation_ids):
    """显式 opt-in 的 Cube 映射与读取策略;manifest 无 cube 块时完全跳过。"""
    cube = manifest.get("cube")
    if not cube:
        return
    members = {}
    for obj_name, oid in object_ids.items():
        members[obj_name] = object_members(oid)
    for obj_name, spec in (cube.get("objects") or {}).items():
        oid = object_ids.get(obj_name)
        if not oid:
            raise SystemExit(f"Cube 映射引用未知对象: {obj_name}")
        attrs, metrics = members[obj_name]
        pk = spec.get("primaryKey")
        pk_names = pk if isinstance(pk, list) else [pk]
        metric_rows = []
        for m in spec.get("metrics", []):
            mid = metrics.get(m["metric"])
            if not mid:
                raise SystemExit(f"Cube 映射引用未知指标: {obj_name}.{m['metric']}")
            row = {"metricId": mid, "aggregation": m["aggregation"]}
            if m.get("attribute"):
                aid = attrs.get(m["attribute"])
                if not aid:
                    raise SystemExit(f"Cube 映射引用未知属性: {obj_name}.{m['attribute']}")
                row["attributeId"] = aid
            else:
                row["attributeId"] = ""
            scope = cube_scope_rows(m.get("filters"), attrs, obj_name, f"指标「{m['metric']}」口径过滤")
            if scope:
                row["filters"] = scope
            metric_rows.append(row)
        join_rows = []
        for j in spec.get("joins", []):
            rid = relation_ids.get(j["relation"])
            if not rid:
                raise SystemExit(f"Cube 映射引用未知关系: {j['relation']}")
            target = j.get("toObject")
            target_attrs = members.get(target, ({}, {}))[0]
            from_attr = attrs.get(j["fromAttribute"])
            to_attr = target_attrs.get(j["toAttribute"])
            if not from_attr or not to_attr or target not in object_ids:
                raise SystemExit(f"Cube 关系键未解析: {j['relation']}")
            join_rows.append({
                "relationId": rid, "toObjectId": object_ids[target],
                "fromAttributeId": from_attr, "toAttributeId": to_attr,
                "relationship": j.get("relationship", "many_to_one")})
        payload = {
            "primaryKeyAttributeIds": [attrs[n] for n in pk_names if attrs.get(n)],
            "metrics": metric_rows,
            "joins": join_rows,
        }
        where = cube_scope_rows(spec.get("where"), attrs, obj_name, "对象行域")
        if where:
            payload["where"] = where
        if not payload["primaryKeyAttributeIds"]:
            raise SystemExit(f"Cube 主键未解析: {obj_name}")
        try:
            api("PUT", f"/ontology/objects/{oid}/cube-mapping", payload)
        except RuntimeError as e:
            raise SystemExit(f"Cube 映射写入失败(部署可能未包含本次 Cube 改造): {e}")
    for obj_name, spec in (cube.get("policies") or {}).items():
        oid = object_ids.get(obj_name)
        if not oid:
            raise SystemExit(f"Cube 策略引用未知对象: {obj_name}")
        attrs, metrics = members[obj_name]
        subject = spec.get("subject", "@current")
        if subject == "@current":
            resolve_current_identity()
            subject = USER_ID
        if not subject:
            raise SystemExit("无法解析当前用户,不能创建 @current Cube 读取策略(请用 --user/--password)")
        payload = {
            "format": 1,
            "attributeIds": [attrs[n] for n in spec.get("attributes", []) if attrs.get(n)],
            "metricIds": [metrics[n] for n in spec.get("metrics", []) if metrics.get(n)],
            "allowAll": bool(spec.get("allowAll", False)),
            "filters": [{"attributeId": attrs[f["attribute"]], "operator": f["operator"],
                         "values": [str(v) for v in f.get("values", [])]}
                        for f in spec.get("filters", []) if f.get("attribute") in attrs],
        }
        try:
            api("PUT", f"/ontology/objects/{oid}/cube-policies/{subject}", payload)
        except RuntimeError as e:
            raise SystemExit(f"Cube 读取策略写入失败(部署可能未包含本次 Cube 改造): {e}")
        if spec.get("subject", "@current") == "@current":
            # 空间=受众:读取策略按用户存储,@current 只覆盖导入者。把同一份策略
            # 复制给本空间全部成员,空间成员才有治理查询权(引擎逐用户查策略行)。
            for uid in space_member_ids():
                if uid == subject:
                    continue
                try:
                    api("PUT", f"/ontology/objects/{oid}/cube-policies/{uid}", payload)
                except RuntimeError as e:
                    print(f"  ⚠ 成员 {uid[:8]} 读取策略复制失败: {e}")
    print(f"[3/6] Cube 映射/读取策略就绪: {len(cube.get('objects') or {})} 个对象")


def space_member_ids():
    """当前目标空间的全体成员 user_id(空间=受众;失败退化为仅导入者)。"""
    tid = os.environ.get("WEKNORA_TENANT_ID") or TENANT_ID
    if not tid:
        return []
    try:
        d = unwrap(api("GET", f"/tenants/{tid}/members")) or {}
        return [m["user_id"] for m in (d.get("members") or [])
                if m.get("status", "active") == "active"]
    except RuntimeError as e:
        print(f"  ⚠ 无法列举空间成员(tid={tid}),读取策略仅覆盖导入者: {e}")
        return []


def upsert_vocab(manifest, domain_id):
    for spec in manifest.get("vocabularies", []):
        # 硬校验:父级术语必须存在且先于子术语声明(逐条创建,父先建才挂得上)。
        seen = set()
        for t in spec.get("terms", []):
            parent = t.get("parent", "") or ""
            if parent:
                if parent not in seen:
                    names = [x.get("name") for x in spec.get("terms", [])]
                    if parent in names:
                        raise SystemExit(f"词表 {spec['name']}: 术语 {t['name']} 的父级 {parent} 声明在其之后,请先列父级")
                    raise SystemExit(f"词表 {spec['name']}: 术语 {t['name']} 的父级 {parent} 不存在")
            seen.add(t.get("name"))
        vs = unwrap(api("GET", f"/ontology/domains/{domain_id}/vocabularies")) or []
        # 列表项是 {vocabulary, terms} 包装结构(与工作台消费一致),name 在嵌套层——
        # 在包装层 find_by("name") 永远空串,导致幂等失效、每跑一遍新建一本(实测 8 份重复)
        v = next((x.get("vocabulary") for x in vs
                  if str((x.get("vocabulary") or {}).get("name", "")) == spec["name"]), None)
        if not v:
            v = unwrap(api("POST", "/ontology/vocabularies",
                           {"domainId": domain_id, "name": spec["name"], "purpose": spec.get("purpose", ""),
                            "initial": []}))
        terms = unwrap(api("GET", f"/ontology/vocabularies/{v['id']}/terms")) or []
        have = {t.get("label") or t.get("name") for t in terms}
        for t in spec.get("terms", []):
            if t["name"] in have:
                continue
            api("POST", f"/ontology/vocabularies/{v['id']}/terms",
                {"label": t["name"], "parentId": t.get("parent", "") or ""})
    print(f"[3/6] 词表就绪: {len(manifest.get('vocabularies', []))} 本")


def upsert_risk_types(manifest, state):
    rts = unwrap(api("GET", "/ontology/risk-types")) or []
    name2id = {r["name"]: r["id"] for r in rts}
    saved = state.setdefault("riskTypes", {})
    for spec in manifest.get("riskTypes", []):
        rid = name2id.get(spec["name"]) or saved.get(spec["name"])
        if rid:
            saved[spec["name"]] = rid
            continue
        d = unwrap(api("POST", "/ontology/risk-types", {
            "name": spec["name"], "level": spec.get("level", "mid"),
            "triggers": spec.get("triggers", ""), "policy": spec.get("policy", "")}))
        saved[spec["name"]] = d.get("id", "")
        name2id[spec["name"]] = d.get("id", "")
    print(f"[3/6] 风险登记表就绪: {len(manifest.get('riskTypes', []))} 条")


def upsert_actions(manifest, domain_id, object_ids, conn_id, state):
    acts = unwrap(api("GET", f"/ontology/domains/{domain_id}/actions")) or []
    existing = {a["name"]: a for a in acts}
    for spec in manifest.get("actions", []):
        body = {
            "domainId": domain_id, "name": spec["name"],
            "targetObjectId": object_ids[spec["object"]],
            "targetType": spec.get("targetType", "object"),
            "binding": spec["binding"],
            "bindingConfig": spec.get("bindingConfig") or None,
            "paramsSchema": spec.get("params") or [],
            "risk": spec.get("risk", "low"),
            "impact": spec.get("impact", ""),
            "riskTypeId": state.get("riskTypes", {}).get(spec.get("riskType", ""), ""),
            "approvalRequired": bool(spec.get("approvalRequired")),
            "description": spec.get("description", ""),
        }
        cfg = body["bindingConfig"]
        if cfg and cfg.get("connectionId") == "@self":
            cfg["connectionId"] = conn_id
        if spec["name"] in existing:
            # 已存在:仅补 riskTypeId/impact(rules 行动无密封凭据,可安全整体更新)
            want_rt = body["riskTypeId"]
            cur = existing[spec["name"]]
            if (want_rt and cur.get("riskTypeId") != want_rt) or (body["impact"] and not cur.get("impact")):
                upd = {**body}
                upd["bindingConfig"] = cur.get("bindingConfig")
                upd["paramsSchema"] = cur.get("paramsSchema")
                upd["conditions"] = cur.get("conditions")
                api("PUT", f"/ontology/actions/{cur['id']}", upd)
            continue
        api("POST", "/ontology/actions", body)
    print(f"[3/6] 行动就绪: {len(manifest.get('actions', []))} 个")


def upsert_cqs(manifest, domain_id, object_ids):
    for spec in manifest.get("cqs", []):
        api("POST", "/ontology/cqs", {
            "domainId": domain_id, "question": spec["question"],
            "answerable": spec.get("answerable", "auto"), "note": spec.get("note", ""),
            "objectRefs": [object_ids[o] for o in spec.get("objects", []) if o in object_ids]})
    print(f"[3/6] 能力问题就绪: {len(manifest.get('cqs', []))} 条")


def upsert_kb(manifest, args, state):
    kb = manifest.get("kb")
    if not kb:
        return None
    # 空 embedding 会让文档解析直接失败("model ID cannot be empty")。
    embedding_id = kb.get("embeddingModelId") or resolve_model("", want_type="Embedding") or ""
    kbs = unwrap(api("GET", "/knowledge-bases")) or []
    existing = find_by(kbs, "name", kb["name"])
    if existing:
        kid = existing["id"]
        if embedding_id and not existing.get("embedding_model_id"):
            detail = unwrap(api("GET", f"/knowledge-bases/{kid}")) or {}
            cfg = {"embedding_model_id": embedding_id}
            if detail.get("chunking_config"):
                cfg["chunking_config"] = detail["chunking_config"]
            api("PUT", f"/knowledge-bases/{kid}",
                {"name": kb["name"], "description": kb.get("description", ""), "config": cfg})
            print(f"  [kb] 已绑定向量模型: {embedding_id}")
    else:
        body = {"name": kb["name"], "description": kb.get("description", ""),
                "embedding_model_id": embedding_id}
        kid = (unwrap(api("POST", "/knowledge-bases", body)) or {}).get("id", "")
    # 文档按标题幂等上传
    have = {k.get("title") for k in (unwrap(api("GET", f"/knowledge-bases/{kid}/knowledge")) or [])}
    pdir = os.path.join(args.dataset_dir, "policies")
    if os.path.isdir(pdir):
        for fn in sorted(os.listdir(pdir)):
            if fn in have or not fn.endswith(".md"):
                continue
            path = os.path.join(pdir, fn)
            with open(path, "rb") as fh:
                payload = fh.read()
            boundary = "----demoimport" + str(int(time.time()))
            pre = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"{fn}\"\r\n"
                   f"Content-Type: text/markdown\r\n\r\n").encode()
            body = pre + payload + f"\r\n--{boundary}--\r\n".encode()
            api("POST", f"/knowledge-bases/{kid}/knowledge/file", body,
                headers={"Content-Type": f"multipart/form-data; boundary={boundary}"})
            print(f"  [kb] 已上传: {fn}")
            time.sleep(1)
    # 有界等待解析完成;失败只告警,不把未索引文档冒充可用证据。
        deadline = time.time() + 90
        docs = []
        while time.time() < deadline:
            docs = unwrap(api("GET", f"/knowledge-bases/{kid}/knowledge")) or []
            if not any(d.get("parse_status") in ("pending", "processing", "") for d in docs):
                break
            time.sleep(2)
        for d in docs:
            if d.get("parse_status") == "failed":
                print(f"  ⚠ 文档解析失败: {d.get('title')} — {d.get('error_message', '')}")
    print(f"[4/6] 知识库就绪: {kb['name']}")
    return kid


def resolve_model(substring, fallback="", want_type=""):
    """按名称子串+类型过滤选模型;want_type: KnowledgeQA / Rerank / Embedding。"""
    models = unwrap(api("GET", "/models")) or []
    items = models if isinstance(models, list) else models.get("items") or models.get("data") or []
    for m in items:
        if want_type and str(m.get("type", "")).lower() != want_type.lower():
            continue
        if substring.lower() in str(m.get("name", "")).lower():
            return m["id"]
    if want_type:  # 类型没命中就退化为只按类型取第一个
        for m in items:
            if str(m.get("type", "")).lower() == want_type.lower():
                return m["id"]
    return fallback


def upsert_agent(manifest, kb_id):
    ag = manifest.get("agent")
    if not ag:
        return
    agents = unwrap(api("GET", "/agents")) or []
    existing = find_by(agents, "name", ag["name"])
    # allowedTools:清单可声明的勾选式工具组(如 sim_* 沙盘推演);kg_* 属绑定注入,不走这里。
    allowed = ["thinking"] + (["search_knowledge"] if kb_id else [])
    for t in ag.get("allowedTools", []):
        if t not in allowed:
            allowed.append(t)
    cfg = {
        "agent_mode": "smart-reasoning",
        "system_prompt": ag["systemPrompt"],
        # 空 hint 表示"按类型取第一个",不能短路成空 model_id。
        "model_id": resolve_model(ag.get("chatModelHint") or "", want_type="KnowledgeQA") or "",
        "rerank_model_id": (resolve_model(ag.get("rerankModelHint") or "", want_type="Rerank") if kb_id else "") or "",
        "temperature": 0,
        "max_iterations": int(ag.get("maxIterations", 18)),
        "thinking": False,
        "citation_enabled": True,
        "allowed_tools": allowed,
        "kg_domains": [manifest["domain"]["name"]],
        "mcp_selection_mode": "none",
        "mcp_services": [],
        "kb_selection_mode": "selected" if kb_id else "none",
        "knowledge_bases": [kb_id] if kb_id else [],
    }
    if existing:
        api("PUT", f"/agents/{existing['id']}", {"name": ag["name"], "description": ag.get("description", ""),
                                                 "config": cfg})
        print(f"[5/6] 智能体已更新: {ag['name']}")
    else:
        api("POST", "/agents", {"name": ag["name"], "description": ag.get("description", ""), "config": cfg})
        print(f"[5/6] 智能体已创建: {ag['name']}")


def publish(manifest, strict=False):
    # 新空间首发布必然携带语义警告(对象从未画像,G2c)——按指纹逐轮确认重试,
    # 与门禁的 WarningAck 机制一致;机械 blocker 仍会显式失败。
    acks = []
    for attempt in range(12):
        try:
            d = unwrap(api("POST", "/ontology/versions/publish",
                           {"changelog": f"演示数据集导入: {manifest['title']}",
                            "acknowledgedWarnings": acks})) or {}
        except SystemExit as e:
            # 发布失败可能以 422 返回结构化 blockers;必须从错误文本里取指纹重试,
            # 不能让首轮语义警告挡住一键导入。
            msg = str(e)
            fps = re.findall(r"\b[0-9a-f]{16}\b", msg)
            if "语义口径警告" in msg and fps:
                acks = sorted(set(acks) | set(fps))
                print(f"  发布门禁:确认语义警告 {len(fps)} 个指纹后重试({attempt + 1}/12)")
                continue
            if strict:
                raise SystemExit(f"发布被阻塞(验收失败): {msg[:400]}")
            print("  ⚠ 发布门禁拦截:", msg[:400])
            return False
        if d.get("published"):
            print(f"[6/6] 发布: {d.get('version')} published=True")
            return True
        msg = json.dumps(d.get("blockers"), ensure_ascii=False)
        fps = re.findall(r"\b[0-9a-f]{16}\b", msg)
        if "语义口径警告" in msg and fps:
            acks = sorted(set(acks) | set(fps))
            print(f"  发布门禁:确认语义警告 {len(fps)} 个指纹后重试({attempt + 1}/12)")
            continue
        blockers = msg[:400]
        print("  ⚠ 发布门禁拦截:", blockers)
        if strict:
            raise SystemExit(f"发布被阻塞(验收失败): {blockers}")
        return False
    if strict:
        raise SystemExit("发布未完成(确认轮次用尽)")
    print("  ⚠ 发布未完成(确认轮次用尽)")
    return False


# ---------- reset ----------

def do_reset(manifest, args):
    print("== 一键还原 ==", manifest["id"])
    doms = unwrap(api("GET", "/ontology/domains")) or []
    d = find_by(doms, "name", manifest["domain"]["name"])
    if d:
        api("DELETE", f"/ontology/domains/{d['id']}")
        print("  域已删除:", d["name"])
    conns = unwrap(api("GET", "/ontology/connections")) or []
    c = find_by(conns, "name", manifest["connection"]["name"])
    if c:
        api("DELETE", f"/ontology/connections/{c['id']}")
        print("  连接已删除:", c["name"])
    agents = unwrap(api("GET", "/agents")) or []
    a = find_by(agents, "name", (manifest.get("agent") or {}).get("name", "@@"))
    if a:
        api("DELETE", f"/agents/{a['id']}")
        print("  智能体已删除:", a["name"])
    kbs = unwrap(api("GET", "/knowledge-bases")) or []
    k = find_by(kbs, "name", ((manifest.get("kb") or {}).get("name") or "@@"))
    if k:
        api("DELETE", f"/knowledge-bases/{k['id']}")
        print("  知识库已删除:", k["name"])
    drop_mysql(manifest, args)
    print("还原完成。")


# ---------- main ----------

def main():
    ap = argparse.ArgumentParser(description="WeKnora 演示数据集导入器")
    ap.add_argument("dataset", help="数据集目录名(含 manifest.json)")
    ap.add_argument("--datasets-root", default=os.path.join(os.path.dirname(os.path.abspath(__file__))))
    ap.add_argument("--user", default=os.environ.get("WEKNORA_USER", ""))
    ap.add_argument("--password", default=os.environ.get("WEKNORA_PASSWORD", ""))
    ap.add_argument("--token", default=os.environ.get("WEKNORA_TOKEN", ""))
    ap.add_argument("--mysql-container", default=os.environ.get("DEMO_MYSQL_CONTAINER", "cube-erp-test-mysql"))
    ap.add_argument("--mysql-user", default=os.environ.get("DEMO_DB_USER", "root"))
    ap.add_argument("--mysql-password", default=None,
                    help="MySQL 密码；更新已有连接时仅在显式提供时覆盖原密码")
    ap.add_argument("--reset", action="store_true", help="一键还原(删域/连接/智能体/知识库/库)")
    seed = ap.add_mutually_exclusive_group()
    seed.add_argument("--no-seed", action="store_true", help="完全跳过 MySQL 写入")
    seed.add_argument("--reseed", action="store_true", help="显式 DROP+重建演示表并重装 CSV")
    ap.add_argument("--strict-publish", action="store_true", help="发布被阻塞时非零退出")
    args = ap.parse_args()
    args.mysql_password_explicit = bool(args.mysql_password or os.environ.get("DEMO_DB_PASSWORD"))
    args.mysql_password = args.mysql_password or os.environ.get("DEMO_DB_PASSWORD") or "cube123"

    args.dataset_dir = os.path.join(args.datasets_root, args.dataset)
    manifest = json.load(open(os.path.join(args.dataset_dir, "manifest.json"), encoding="utf-8"))
    # 状态文件按目标空间隔离:空间 A 的指标/对象 ID 拿到空间 B 是毒数据
    # (幂等检查会按旧 ID 跳过创建)。多空间交付(WEKNORA_TENANT_ID)各存各的。
    _state_tid = os.environ.get("WEKNORA_TENANT_ID") or ""
    state_path = os.path.join(
        args.dataset_dir, f".import-state{('-' + _state_tid) if _state_tid else ''}.json")
    state = json.load(open(state_path)) if os.path.exists(state_path) else {}

    global TOKEN
    TOKEN = args.token
    if not TOKEN:
        if not (args.user and args.password):
            raise SystemExit("需要 --token 或 --user/--password(或环境变量 WEKNORA_TOKEN / WEKNORA_USER+WEKNORA_PASSWORD)")
        login(args.user, args.password)
        print("[0/6] 已登录")
    else:
        try:
            resolve_current_identity()
        except Exception:
            print("  ⚠ 无法解析当前用户ID;若 manifest 使用 @current Cube 策略将失败")

    if args.reset:
        do_reset(manifest, args)
        if os.path.exists(state_path):
            os.unlink(state_path)
        return

    print(f"== 导入数据集: {manifest['title']} ==")
    seed_mysql(manifest, args)
    conn_id = upsert_connection(manifest, args)
    api_conn_ids = upsert_api_connections(manifest, args)
    domain_id = upsert_domain(manifest)
    upsert_csv_imports(manifest, domain_id, args)
    object_ids = upsert_objects(manifest, domain_id, manifest["connection"]["name"], manifest["mysql_schema"], api_conn_ids)
    relation_ids = upsert_relations(manifest, domain_id, object_ids)
    upsert_metrics(manifest, domain_id, object_ids, state)
    upsert_cube(manifest, object_ids, relation_ids)
    upsert_vocab(manifest, domain_id)
    upsert_risk_types(manifest, state)
    upsert_actions(manifest, domain_id, object_ids, conn_id, state)
    upsert_cqs(manifest, domain_id, object_ids)
    kb_id = upsert_kb(manifest, args, state)
    upsert_agent(manifest, kb_id)
    publish(manifest, strict=args.strict_publish)
    json.dump(state, open(state_path, "w"))
    print("\n✅ 导入完成。演示问题见 questions.md,动线见 演示脚本.md")


if __name__ == "__main__":
    main()
