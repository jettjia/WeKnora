import copy
import hashlib
import json
import multiprocessing
import sqlite3
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import asynccontextmanager
from uuid import uuid4

import pytest
from fastapi import FastAPI, Header, HTTPException
from fastapi.testclient import TestClient

from published_engine.app import install_published
from published_engine.models import MAX_BODY, ProjectionPackage, PublishedQuery, compact
from published_engine.store import ProjectionStore
from published_engine.workers import WorkerPool

BASE = "/api/weknora/published"
D1 = "11111111-1111-4111-8111-111111111111"
D2 = "22222222-2222-4222-8222-222222222222"
HEADERS = {"X-API-Key": "test-key"}
SHAPES = '''@prefix sh: <http://www.w3.org/ns/shacl#> .
@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .
<urn:shape> a sh:NodeShape ; sh:targetClass <urn:Person> ;
 sh:property [ sh:path <urn:name> ; sh:minCount 1 ; sh:datatype xsd:string ] .'''


def digest(domains):
    return hashlib.sha256(json.dumps(
        [[d[k] for k in ("domainId", "schemaTtl", "vocabTtl", "shapesTtl")] for d in domains],
        ensure_ascii=False, separators=(",", ":"),
    ).encode()).hexdigest()


def domain(id=D1, schema='<urn:old> <urn:p> "旧值<&>" .', vocab="", shapes=""):
    return dict(domainId=id, schemaTtl=schema, vocabTtl=vocab, shapesTtl=shapes)


def package(gen=1, domains=None, key="weknora-published-1"):
    domains = [domain()] if domains is None else domains
    return dict(key=key, generation=gen, versionId=str(uuid4()), version=f"v{gen}",
                snapshotHash="snap2_" + "a" * 24, payloadHash=digest(domains), domains=domains)


def receipt(p):
    return {k: v for k, v in p.items() if k != "domains"}


def query(client, p, sparql="SELECT ?s ?p ?o WHERE { ?s ?p ?o }", id=D1, **changes):
    return client.post(BASE + "/query", headers=HEADERS,
                       json={**receipt(p), "domainId": id, "query": sparql, **changes})


def make_app(path, workers=None):
    @asynccontextmanager
    async def lifespan(app):
        app.state.started = True
        yield
        app.state.stopped = True

    app = FastAPI(lifespan=lifespan)
    app.state.session = {"original": ["untouched"]}

    def auth(x_api_key: str = Header(default="")):
        if x_api_key != "test-key":
            raise HTTPException(401, "bad key")

    @app.get("/api/info")
    async def info():
        return {"version": "0.7.0", "capabilities": {"agent_memory": False, "existing": True}}

    @app.get("/api/graph")
    def graph():
        return app.state.session

    @app.get("/api/upstream-validation")
    def upstream_validation(count: int):
        return {"count": count}

    @app.get("/{full_path:path}")
    def catchall(full_path):
        raise HTTPException(404, "original catchall")

    original_routes = tuple(app.router.routes)
    install_published(app, auth, path, workers)
    assert all(r in app.router.routes for r in original_routes)
    return app


@pytest.fixture
def setup(tmp_path):
    app = make_app(tmp_path / "published.sqlite")
    with TestClient(app) as client:
        yield client, app


def publish(client, p):
    result = client.post(BASE + "/replace", headers=HEADERS, json=p)
    assert result.status_code == 200, result.text
    assert result.json() == receipt(p)
    return result


def test_wrapper_preserves_auth_info_lifespan_and_session(setup):
    client, app = setup
    assert app.state.started
    assert client.get("/healthz").status_code == 200
    assert client.get(BASE + "/capabilities").status_code == 401
    assert client.get(BASE + "/capabilities", headers=HEADERS).json() == {"published_projection_v1": True}
    assert client.get("/api/info").json() == {
        "version": "0.7.0", "capabilities": {"agent_memory": False, "existing": True, "published_projection_v1": True}}
    for path, method in [("/status?key=weknora-published-1", "get"), ("/query", "post"), ("/replace", "post")]:
        assert getattr(client, method)(BASE + path, **({"json": package()} if method == "post" else {})).status_code == 401
    assert client.post("/api/weknora/workspace/validate", json={"schemaTtl": "", "shapesTtl": ""}).status_code == 401
    assert client.get("/api/graph").json() == {"original": ["untouched"]}
    assert client.get("/unknown").status_code == 404


def test_new_route_validation_never_echoes_query_rdf_or_secret(setup):
    client, _ = setup
    secret = "secret-review-do-not-echo"
    p = package()
    cases = [
        (BASE + "/query", {**receipt(p), "domainId": D1, "query": secret * 1024}),
        (BASE + "/query", {**receipt(p), "domainId": D1, "query": {"secret": secret}}),
        (BASE + "/replace", {**p, "key": secret}),
        (BASE + "/replace", {**p, "generation": secret}),
        (BASE + "/replace", {**p, "domains": [domain(schema=secret)] * 257}),
        (BASE + "/replace", {**p, "domains": [{**domain(), "schemaTtl": {"secret": secret}}]}),
        ("/api/weknora/workspace/validate", {"schemaTtl": [secret], "shapesTtl": ""}),
        ("/api/weknora/workspace/validate", {"schemaTtl": "", "shapesTtl": "", secret: secret}),
    ]
    for path, payload in cases:
        response = client.post(path, headers=HEADERS, json=payload)
        assert response.status_code == 422, response.text
        assert secret not in response.text
        assert len(response.content) < 4096
        for detail in response.json()["detail"]:
            assert set(detail) == {"error", "loc"}
            assert detail["error"] == "Invalid request"
    response = client.get(BASE + "/status", headers=HEADERS, params={"key": secret})
    assert response.status_code == 422 and secret not in response.text
    # Original FastAPI validation handler and its behavior remain untouched.
    original = client.get("/api/upstream-validation", params={"count": secret})
    assert original.status_code == 422
    assert original.json()["detail"][0]["input"] == secret


def test_real_replace_deletes_entire_old_graph_and_domains(setup):
    client, app = setup
    p = package(domains=[domain(vocab='<urn:vocab> <urn:p> "v" .', shapes='<urn:shape> <urn:p> "s" .'), domain(D2)])
    publish(client, p)
    assert {r["s"] for r in query(client, p).json()["rows"]} == {"urn:old", "urn:vocab", "urn:shape"}
    new = package(2, [domain(schema='<urn:new> <urn:p> 3 .')])
    publish(client, new)
    assert query(client, new).json()["rows"] == [{"s": "urn:new", "p": "urn:p", "o": 3}]
    assert query(client, p).status_code == 409
    assert query(client, new, id=D2).status_code == 404
    assert client.get("/api/graph").json() == {"original": ["untouched"]}


def test_parse_failure_rolls_back_all_components_and_does_not_clear_session(setup):
    client, app = setup
    p = package()
    publish(client, p)
    for field in ("schemaTtl", "vocabTtl", "shapesTtl"):
        bad_domain = domain()
        bad_domain[field] = "not valid Turtle {"
        bad = package(2, [domain(D2), bad_domain])
        assert client.post(BASE + "/replace", headers=HEADERS, json=bad).status_code == 422
        assert client.get(BASE + "/status", headers=HEADERS, params={"key": p["key"]}).json() == receipt(p)
        answer = query(client, p)
        assert answer.status_code == 200, answer.text
        assert answer.json()["rows"][0]["s"] == "urn:old"
    assert app.state.session == {"original": ["untouched"]}


def test_empty_package_deletes_data_and_restart_retains_fence(tmp_path):
    path = tmp_path / "published.sqlite"
    with TestClient(make_app(path)) as client:
        p = package()
        publish(client, p)
        empty = package(4, [])
        publish(client, empty)
        assert query(client, empty).status_code == 404
    with TestClient(make_app(path)) as client:
        assert client.get(BASE + "/status", headers=HEADERS, params={"key": empty["key"]}).json() == receipt(empty)
        assert client.post(BASE + "/replace", headers=HEADERS, json=p).status_code == 409
        publish(client, empty)
        nonce = {**empty, "versionId": str(uuid4())}
        assert client.post(BASE + "/replace", headers=HEADERS, json=nonce).status_code == 409


def test_digest_computed_idempotency_and_all_receipt_fields(setup):
    client, _ = setup
    p = package()
    assert p["payloadHash"] == ProjectionPackage(**p).computed_hash()
    publish(client, p)
    publish(client, p)
    tampered = copy.deepcopy(p)
    tampered["domains"][0]["schemaTtl"] = '<urn:tampered> <urn:p> "x" .'
    assert client.post(BASE + "/replace", headers=HEADERS, json=tampered).status_code == 422
    tampered["payloadHash"] = digest(tampered["domains"])
    assert client.post(BASE + "/replace", headers=HEADERS, json=tampered).status_code == 409
    for field, value in {"generation": 2, "versionId": str(uuid4()), "version": "wrong", "snapshotHash": "snap2_" + "b"*24, "payloadHash": "0"*64, "key": "weknora-published-2"}.items():
        assert query(client, p, **{field: value}).status_code == 409


def test_domain_and_tenant_never_union_or_follow_foreign_edges(setup):
    client, _ = setup
    p = package(domains=[domain(schema='<urn:a> <urn:link> <urn:b> .'), domain(D2, '<urn:b> <urn:secret> "hidden" .')])
    publish(client, p)
    foreign = package(key="weknora-published-2", domains=[domain(schema='<urn:b> <urn:secret> "tenant2" .')])
    publish(client, foreign)
    answer = query(client, p, 'SELECT ?secret WHERE { <urn:a> <urn:link> ?b . ?b <urn:secret> ?secret }')
    assert answer.status_code == 200 and answer.json()["rows"] == []
    assert query(client, p, 'ASK { <urn:b> <urn:secret> ?v }').json()["rows"] == [{"ask": False}]
    assert query(client, p, 'ASK { <urn:b> <urn:secret> ?v }', id=D2).json()["rows"] == [{"ask": True}]


@pytest.mark.parametrize("sparql", [
    'SELECT * WHERE { SERVICE <http://127.0.0.1:9/> { ?s ?p ?o } }',
    'SELECT * WHERE { SERVICE SILENT <file:///etc/passwd> { ?s ?p ?o } }',
    'SELECT * WHERE { GRAPH ?g { ?s ?p ?o } }',
    'SELECT * FROM <http://127.0.0.1:9/data> WHERE { ?s ?p ?o }',
    'SELECT * FROM NAMED <file:///etc/passwd> WHERE { ?s ?p ?o }',
    'SELECT * WHERE { { SELECT * WHERE { SERVICE <http://example.invalid> { ?s ?p ?o } } } }',
    'INSERT DATA { <urn:a> <urn:b> <urn:c> }',
    'LOAD <http://example.invalid>', 'CONSTRUCT { ?s ?p ?o } WHERE { ?s ?p ?o }',
    'DESCRIBE <urn:a>', 'SELECT (<http://example.invalid/function>("x") AS ?x) WHERE {}',
])
def test_sparql_ast_rejects_scope_breakout_and_updates(setup, sparql):
    client, _ = setup
    p = package()
    publish(client, p)
    assert query(client, p, sparql).status_code == 422


def test_ast_allows_keywords_in_literals_and_iris(setup):
    client, _ = setup
    p = package(domains=[domain(schema='<urn:SERVICE> <urn:p> "FROM GRAPH SERVICE" .')])
    publish(client, p)
    result = query(client, p, 'SELECT ?s WHERE { ?s <urn:p> "FROM GRAPH SERVICE" }')
    assert result.status_code == 200 and result.json()["rows"] == [{"s": "urn:SERVICE"}]


def test_result_caps_and_json_types(setup):
    client, _ = setup
    ttl = '\n'.join(f'<urn:s{i}> <urn:p> {i} .' for i in range(205))
    p = package(domains=[domain(schema=ttl)])
    publish(client, p)
    result = query(client, p).json()
    assert result["truncated"] is True and result["total"] == len(result["rows"]) == 200
    values = query(client, p, 'SELECT (true AS ?b) (2.5 AS ?n) ("中文" AS ?s) (1e999 AS ?inf) WHERE {}').json()["rows"][0]
    assert values == {"b": True, "n": 2.5, "s": "中文", "inf": "inf"}
    ask = query(client, p, 'ASK { ?s ?p ?o }').json()
    assert ask["columns"] == ["ask"] and ask["rows"] == [{"ask": True}]


@pytest.mark.parametrize("text", [
    '@prefix owl: <http://www.w3.org/2002/07/owl#> . <urn:x> owl:imports <http://127.0.0.1:9/a> .',
    '@prefix sh: <http://www.w3.org/ns/shacl#> . <urn:s> sh:sparql [ sh:select "SELECT * WHERE {}" ] .',
    '@prefix sh: <http://www.w3.org/ns/shacl#> . <urn:s> sh:js [ sh:jsLibraryURL "file:///etc/passwd" ] .',
    '@prefix sh: <http://www.w3.org/ns/shacl#> . <urn:s> sh:rule [ a sh:TripleRule ] .',
    '{"@context":"http://example.invalid/context"}',
    '<?xml version="1.0"?><!DOCTYPE rdf [<!ENTITY x SYSTEM "file:///etc/passwd">]>',
    'http://example.invalid/document.ttl',
])
def test_remote_executable_and_other_parsers_rejected_everywhere(setup, text):
    client, _ = setup
    p = package(domains=[domain(schema=text)])
    assert client.post(BASE + "/replace", headers=HEADERS, json=p).status_code == 422
    result = client.post("/api/weknora/workspace/validate", headers=HEADERS,
                         json={"schemaTtl": "", "shapesTtl": text})
    assert result.status_code == 422


def test_workspace_basic_constraints_no_data_mode_and_no_persistent_side_effects(setup):
    client, app = setup
    p = package()
    publish(client, p)
    with app.state.published_store.connection() as db:
        before = list(db.iterdump())
    payload = {"schemaTtl": '<urn:Person> a <http://www.w3.org/2002/07/owl#Class> .', "shapesTtl": SHAPES}
    response = client.post("/api/weknora/workspace/validate", headers=HEADERS, json=payload)
    assert response.status_code == 200, response.text
    assert response.json()["validationMode"] == "model_only"
    assert response.json()["status"] == "model-checked"
    assert "no instance" in response.json()["message"].lower()
    for data, expected in [('<urn:alice> a <urn:Person> .', False), ('<urn:alice> a <urn:Person> ; <urn:name> "Alice" .', True)]:
        result = client.post("/api/weknora/workspace/validate", headers=HEADERS, json={**payload, "dataTtl": data})
        assert result.status_code == 200, result.text
        result = result.json()
        assert result["conforms"] is expected
        assert result["source"] == "engine" and result["uri"] == "workspace"
        assert result["validationMode"] == "data"
        if not expected:
            assert result["results"][0]["focus_node"] == "urn:alice"
    malformed = SHAPES.replace("sh:minCount 1", 'sh:minCount "wrong"')
    assert client.post("/api/weknora/workspace/validate", headers=HEADERS,
                       json={**payload, "shapesTtl": malformed}).status_code == 422
    with app.state.published_store.connection() as db:
        assert list(db.iterdump()) == before
    assert app.state.session == {"original": ["untouched"]}


def test_sqlite_atomic_replace_failure_keeps_old_data(tmp_path):
    store = ProjectionStore(tmp_path / "projection.sqlite")
    p = ProjectionPackage(**package())
    store.replace(p)
    with store.connection() as db:
        db.execute("CREATE TRIGGER fail_insert BEFORE INSERT ON domains WHEN NEW.domain_id='" + D2 + "' BEGIN SELECT RAISE(ABORT,'test'); END")
    bad = ProjectionPackage(**package(2, [domain(D2)]))
    with pytest.raises(sqlite3.IntegrityError):
        store.replace(bad)
    assert store.status(p.key) == p.receipt()
    assert store.domain(PublishedQuery(**p.receipt(), domainId=D1, query="ASK {}"))["schemaTtl"] == p.domains[0].schemaTtl


def test_concurrent_generations_and_same_generation_conflicts(tmp_path):
    store = ProjectionStore(tmp_path / "projection.sqlite")
    packages = [ProjectionPackage(**package(i, [domain(schema=f'<urn:{i}> <urn:p> {i} .')])) for i in range(1, 17)]
    barrier = threading.Barrier(len(packages))

    def write(p):
        barrier.wait()
        try:
            return store.replace(p)
        except HTTPException as exc:
            assert exc.status_code == 409

    with ThreadPoolExecutor(max_workers=16) as executor:
        list(executor.map(write, packages))
    assert store.status(packages[-1].key) == packages[-1].receipt()
    same = [ProjectionPackage(**package(17)), ProjectionPackage(**package(17))]
    barrier = threading.Barrier(2)
    with ThreadPoolExecutor(max_workers=2) as executor:
        results = list(executor.map(write, same))
    assert sum(r is not None for r in results) == 1


def test_body_query_domain_and_generation_limits(setup):
    client, _ = setup
    p = package()
    for generation in (0, -1, 2**63, True, "1"):
        assert client.post(BASE + "/replace", headers=HEADERS, json={**p, "generation": generation}).status_code == 422
    too_many = package(domains=[domain(str(uuid4())) for _ in range(257)])
    assert client.post(BASE + "/replace", headers=HEADERS, json=too_many).status_code == 422
    assert client.post(BASE + "/replace", headers=HEADERS, json=package(domains=[domain(), domain()])).status_code == 422
    assert client.post(BASE + "/replace", headers={**HEADERS, "Content-Length": str(MAX_BODY + 1)}, content=b"{}").status_code == 413
    assert client.post(BASE + "/replace", headers=HEADERS, content=(b" " * (MAX_BODY + 1))).status_code == 413
    assert query(client, p, " " * (16 * 1024 + 1)).status_code == 422
    assert client.get(BASE + "/status", headers=HEADERS, params={"key": "weknora-published-999"}).status_code == 404


def test_query_deadline_terminates_worker_and_releases_slot(tmp_path):
    app = make_app(tmp_path / "projection.sqlite")
    with TestClient(app) as client:
        p = package(domains=[domain(schema='\n'.join(f'<urn:s{i}> <urn:p> {i} .' for i in range(100)))])
        publish(client, p)
        before = {c.pid for c in multiprocessing.active_children()}
        start = time.monotonic()
        # Aggregation forces the full cartesian product before the first result.
        response = query(client, p, 'SELECT (COUNT(*) AS ?n) WHERE { ?a ?b ?c . ?d ?e ?f . ?g ?h ?i . ?j ?k ?l }')
        assert response.status_code == 504, response.text
        assert time.monotonic() - start < 4
        assert {c.pid for c in multiprocessing.active_children()} == before
        assert query(client, p, 'ASK { ?s ?p ?o }').status_code == 200


def test_empty_domain_graph_and_component_blank_nodes_are_independent(setup):
    client, _ = setup
    p = package(domains=[domain(schema="")])
    publish(client, p)
    assert query(client, p).json()["rows"] == []
    assert query(client, p, "ASK { ?s ?p ?o }").json()["rows"] == [{"ask": False}]
    p = package(2, [domain(schema='_:same <urn:p> "schema" .', vocab='_:same <urn:q> "vocab" .')])
    publish(client, p)
    result = query(client, p, 'ASK { ?s <urn:p> "schema" ; <urn:q> "vocab" }')
    assert result.json()["rows"] == [{"ask": False}]


def test_utf8_digest_includes_line_separators_and_preserves_domain_order():
    domains = [domain(schema='<urn:a> <urn:p> "中文\\u2028\\u2029<&>" .'), domain(D2)]
    p = ProjectionPackage(**package(domains=domains))
    assert p.computed_hash() == digest(domains)
    assert p.computed_hash() != digest(list(reversed(domains)))
    assert "\\u2028" in compact([[d.schemaTtl for d in p.domains]])


def test_triple_and_result_value_budgets(monkeypatch):
    from published_engine import rdf
    monkeypatch.setattr(rdf, "MAX_TRIPLES", 2)
    with pytest.raises(rdf.Rejected):
        rdf.parse_turtle('<urn:a> <urn:p> 1, 2, 3 .')
    with pytest.raises(rdf.Rejected):
        rdf.check_package([domain(schema='<urn:a> <urn:p> 1, 2 .'), domain(D2, '<urn:b> <urn:p> 3 .')])
    from rdflib import Literal
    with pytest.raises(rdf.Rejected):
        rdf.json_value(Literal("x" * (16 * 1024 + 1)))


def test_query_rechecks_fence_after_concurrent_replace(tmp_path):
    store = ProjectionStore(tmp_path / "projection.sqlite")
    p, new = package(), package(2)
    store.replace(ProjectionPackage(**p))

    class RacingWorker:
        def run(self, operation, payload):
            assert operation == "query"
            store.replace(ProjectionPackage(**new))
            return {"columns": [], "rows": [], "total": 0, "truncated": False}

    with TestClient(make_app(store.path, RacingWorker())) as client:
        assert query(client, p).status_code == 409


def test_spawn_worker_does_not_import_semantica(setup):
    import sys
    client, _ = setup
    p = package()
    publish(client, p)
    assert query(client, p).status_code == 200
    assert not any(name == "semantica" or name.startswith("semantica.") for name in sys.modules)


@pytest.mark.parametrize("sparql", [
    'ASK { FILTER EXISTS { SERVICE ?endpoint { ?s ?p ?o } } }',
    'SELECT * WHERE { { ?s ?p ?o } UNION { GRAPH <urn:g> { ?s ?p ?o } } }',
    'ASK FROM <file:///etc/passwd> { ?s ?p ?o }',
    'PREFIX ext: <http://example.invalid/> SELECT (ext:fetch("x") AS ?v) WHERE {}',
    'SELECT ?s WHERE { ?s ?p ?o } ORDER BY <urn:external>(?s)',
])
def test_narrow_ast_nested_external_execution_audit(sparql):
    from published_engine.rdf import Rejected, safe_query
    with pytest.raises(Rejected):
        safe_query(sparql)


@pytest.mark.parametrize("triple", [
    '<urn:s> <http://www.w3.org/2002/07/owl#imports> <file:///etc/passwd>',
    '<urn:s> sh:imports <http://example.invalid/shapes>',
    '<urn:s> sh:nodeValidator <urn:validator>',
    '<urn:s> sh:propertyValidator <urn:validator>',
    '<urn:s> sh:jsLibraryURL "http://example.invalid/js"',
    '<urn:s> sh:rule [ a sh:TripleRule ]',
    '<urn:s> a sh:SPARQLTargetType',
    '<urn:s> a sh:JSConstraint',
    '<urn:s> a sh:SPARQLFunction',
    '<urn:s> sh:sparql [ sh:select "SELECT * WHERE {}" ]',
])
def test_narrow_shacl_import_js_rule_execution_audit(triple):
    from published_engine.rdf import Rejected, parse_turtle
    with pytest.raises(Rejected):
        parse_turtle('@prefix sh: <http://www.w3.org/ns/shacl#> . ' + triple + ' .')


def test_worker_concurrency_slots_fail_fast():
    pool = WorkerPool(slots=1)
    assert pool._slots.acquire(blocking=False)
    try:
        with pytest.raises(HTTPException) as error:
            pool.run("query", {})
        assert error.value.status_code == 503
    finally:
        pool._slots.release()
