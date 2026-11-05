"""Opt-in installed-wheel/production-entrypoint acceptance.

Run with WEKNORA_REAL_WHEEL=1 python -I -m pytest /absolute/engine/tests.
All upstream imports happen in fresh subprocesses to keep standalone worker
isolation tests meaningful. No fake app, session, auth, or upstream modules.
"""
import os
from pathlib import Path
import socket
import subprocess
import sys
import time
from contextlib import contextmanager

import httpx
import pytest

from test_published import BASE, D1, domain, package, receipt

pytestmark = pytest.mark.skipif(os.environ.get("WEKNORA_REAL_WHEEL") != "1",
                                reason="requires actual installed Semantica wheel")
ENGINE = Path(__file__).resolve().parents[1]


def isolated_env(tmp_path):
    return {"PATH": os.defpath, "HOME": str(tmp_path), "TMPDIR": str(tmp_path),
            "OPENBLAS_NUM_THREADS": "1", "OMP_NUM_THREADS": "1",
            "HF_HUB_OFFLINE": "1", "TRANSFORMERS_OFFLINE": "1",
            "SEMANTICA_ALLOW_ANONYMOUS": "false",
            "SEMANTICA_PROVENANCE_DB": str(tmp_path / "provenance.sqlite")}


def test_installed_wheel_upstream_assembly(tmp_path):
    result = subprocess.run(
        [sys.executable, "-I", str(ENGINE / "tests/real_wheel_acceptance.py"),
         str(ENGINE), str(tmp_path)], cwd=tmp_path, env=isolated_env(tmp_path),
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=90)
    assert result.returncode == 0, result.stdout
    assert "PASS real-wheel" in result.stdout


def limit_server_resources():
    import resource
    resource.setrlimit(resource.RLIMIT_AS, (2 * 1024**3, 2 * 1024**3))
    resource.setrlimit(resource.RLIMIT_CPU, (90, 95))
    resource.setrlimit(resource.RLIMIT_FSIZE, (64 * 1024**2, 64 * 1024**2))
    resource.setrlimit(resource.RLIMIT_NOFILE, (256, 256))


@contextmanager
def production_server(tmp_path, db, api_key="c3-loopback-test-key"):
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    env = {**isolated_env(tmp_path), "SEMANTICA_HOST": "127.0.0.1",
           "SEMANTICA_PORT": str(port), "SEMANTICA_API_KEY": api_key,
           "PUBLISHED_PROJECTION_DB": str(db)}
    # -I excludes CWD/PYTHONPATH. Add only the reviewed wrapper then run exactly
    # its production module, preserving __main__ spawn-worker behavior.
    bootstrap = "import sys,runpy; sys.path.insert(0,sys.argv[1]); runpy.run_module('published_engine',run_name='__main__')"
    with (tmp_path / "production.log").open("a+") as log:
        process = subprocess.Popen([sys.executable, "-I", "-c", bootstrap, str(ENGINE)],
                                   cwd=tmp_path, env=env, stdout=log, stderr=log,
                                   preexec_fn=limit_server_resources)
        try:
            with httpx.Client(base_url=f"http://127.0.0.1:{port}", trust_env=False,
                              timeout=15, headers={"X-API-Key": api_key}) as client:
                deadline = time.monotonic() + 45
                while time.monotonic() < deadline:
                    if process.poll() is not None:
                        break
                    try:
                        if client.get("/healthz").status_code == 200:
                            yield client
                            return
                    except httpx.TransportError:
                        pass
                    time.sleep(0.1)
                log.seek(0)
                pytest.fail("Production entrypoint did not start:\n" + log.read())
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)


def test_production_entrypoint_restart_retains_projection_and_fence(tmp_path):
    db = tmp_path / "published.sqlite"
    p = package()
    empty = package(3, [])
    with production_server(tmp_path, db) as client:
        for path in ("/api/graph/stats", "/api/ontology/registry", "/api/vocabulary/schemes"):
            response = client.get(path)
            assert response.status_code == 200, response.text
        assert client.get("/api/info").json()["capabilities"]["published_projection_v1"] is True
        assert client.post(BASE + "/replace", json=p).json() == receipt(p)
        q = {**receipt(p), "domainId": D1, "query": "SELECT ?s WHERE { ?s ?p ?o }"}
        response = client.post(BASE + "/query", json=q)
        assert response.status_code == 200, response.text
        assert response.json()["rows"] == [{"s": "urn:old"}]
        bad = package(2, [domain(schema="invalid Turtle {")])
        assert client.post(BASE + "/replace", json=bad).status_code == 422
        assert client.get(BASE + "/status", params={"key": p["key"]}).json() == receipt(p)
    with production_server(tmp_path, db) as client:
        assert client.get(BASE + "/status", params={"key": p["key"]}).json() == receipt(p)
        assert client.post(BASE + "/query", json=q).json()["rows"] == [{"s": "urn:old"}]
        assert client.post(BASE + "/replace", json=empty).json() == receipt(empty)
    with production_server(tmp_path, db) as client:
        assert client.get(BASE + "/status", params={"key": empty["key"]}).json() == receipt(empty)
        assert client.post(BASE + "/replace", json=p).status_code == 409
        assert client.post(BASE + "/replace", json=empty).json() == receipt(empty)
        assert client.post(BASE + "/query", json={**q, **receipt(empty)}).status_code == 404
