"""Fresh-process acceptance of the installed wheel, never an upstream substitute."""
import asyncio
import copy
import importlib.metadata
import json
import socket
import sys
from pathlib import Path

# The only injected import path is our reviewed wrapper, not downloaded sources.
sys.path.insert(0, sys.argv[1])
sys.path.insert(0, str(Path(__file__).resolve().parent))


def main():
    import os

    # TestClient is in-process. No installed-wheel startup or route may make
    # an actual outbound connection (including model/provider initialization).
    def deny_network(*args, **kwargs):
        raise AssertionError("Real-wheel acceptance must not access the network")
    socket.socket.connect = deny_network
    socket.create_connection = deny_network

    from fastapi.testclient import TestClient
    from semantica import server
    from semantica.context.context_graph import ContextGraph
    from semantica.explorer.dependencies import require_auth
    from semantica.explorer.session import GraphSession
    from published_engine.app import install_published

    assert importlib.metadata.version("semantica") == "0.7.0"
    assert "site-packages" in str(Path(server.__file__).resolve())
    assert server.EXPLORER_AVAILABLE
    app = server.app
    upstream_routes = tuple(app.router.routes)
    lifespan = app.router.lifespan_context
    original_info = asyncio.run(server.root())
    install_published(app, require_auth, Path(sys.argv[2]) / "published.sqlite")
    assert app.router.lifespan_context is lifespan
    assert all(route in app.router.routes for route in upstream_routes)
    from test_published import BASE, HEADERS, SHAPES, domain, package, publish, query, receipt

    with TestClient(app) as client:
        session = app.state.session
        assert isinstance(session, GraphSession)
        assert isinstance(session.graph, ContextGraph)
        session.graph.add_nodes([{"id": "urn:c3:sentinel", "type": "entity",
                                  "properties": {"content": "C3 original graph"}}])
        before_nodes = copy.deepcopy(session.get_nodes(skip=0, limit=100))
        before_edges = copy.deepcopy(session.get_edges(skip=0, limit=100))
        def protected_responses(headers=None):
            return [client.get(BASE + "/capabilities", headers=headers),
                    client.get(BASE + "/status", params={"key": "weknora-published-1"}, headers=headers),
                    client.post(BASE + "/replace", json=package(), headers=headers),
                    client.post(BASE + "/query", json={}, headers=headers),
                    client.post("/api/weknora/workspace/validate", json={}, headers=headers),
                    client.get("/api/graph/stats", headers=headers),
                    client.get("/api/ontology/registry", headers=headers),
                    client.get("/api/vocabulary/schemes", headers=headers),
                    client.post("/api/sparql", json={"query": "ASK {}"}, headers=headers)]

        os.environ.pop("SEMANTICA_API_KEY", None)
        os.environ["SEMANTICA_ALLOW_ANONYMOUS"] = "false"
        assert all(r.status_code == 503 for r in protected_responses())
        os.environ["SEMANTICA_API_KEY"] = "test-key"
        for headers in ({}, {"X-API-Key": "wrong"}):
            assert all(r.status_code == 401 for r in protected_responses(headers))
        assert client.get(BASE + "/capabilities", headers=HEADERS).json() == {"published_projection_v1": True}
        for path in ("/api/graph/stats", "/api/ontology/registry", "/api/vocabulary/schemes"):
            assert any(getattr(r, "path", None) == path for r in upstream_routes), path
            response = client.get(path, headers=HEADERS)
            assert response.status_code == 200, (path, response.text)
        sparql = client.post("/api/sparql", headers=HEADERS, json={"query": "SELECT ?s WHERE { ?s ?p ?o }"})
        assert sparql.status_code == 200, sparql.text
        assert not sparql.json().get("error"), sparql.text
        assert "urn:c3:sentinel" in json.dumps(sparql.json())
        info = client.get("/api/info").json()
        assert {k: v for k, v in info.items() if k != "capabilities"} == {k: v for k, v in original_info.items() if k != "capabilities"}
        assert info["capabilities"] == {**original_info["capabilities"], "published_projection_v1": True}
        p = package()
        publish(client, p)
        assert query(client, p).json()["rows"][0]["s"] == "urn:old"
        bad = package(2, [domain(schema="not valid Turtle {")])
        assert client.post(BASE + "/replace", headers=HEADERS, json=bad).status_code == 422
        assert client.get(BASE + "/status", headers=HEADERS, params={"key": p["key"]}).json() == receipt(p)
        assert query(client, p).json()["rows"][0]["s"] == "urn:old"
        validated = client.post("/api/weknora/workspace/validate", headers=HEADERS, json={"schemaTtl": "", "shapesTtl": SHAPES, "dataTtl": "<urn:alice> a <urn:Person> ."})
        assert validated.status_code == 200, validated.text
        assert validated.json()["conforms"] is False
        new = package(2, [domain(schema='<urn:new> <urn:p> "new" .')])
        publish(client, new)
        assert query(client, p).status_code == 409
        assert query(client, new).json()["rows"] == [{"s": "urn:new", "p": "urn:p", "o": "new"}]
        assert app.state.session is session
        assert session.get_nodes(skip=0, limit=100) == before_nodes
        assert session.get_edges(skip=0, limit=100) == before_edges
        os.environ.pop("SEMANTICA_API_KEY")
        os.environ["SEMANTICA_ALLOW_ANONYMOUS"] = "true"
        assert client.get(BASE + "/capabilities").status_code == 200
        assert client.get("/api/graph/stats").status_code == 200
    print("PASS real-wheel upstream lifespan/session/routes/auth/info and isolated atomic projection")


if __name__ == "__main__":
    main()
