"""Tests for the isolated semantica entity-alignment worker."""
from dataclasses import dataclass
from types import ModuleType, SimpleNamespace
from contextlib import asynccontextmanager

from fastapi import FastAPI, Header, HTTPException
from fastapi.testclient import TestClient

from published_engine.app import install_published
from published_engine.workers import align_entities


@dataclass
class Candidate:
    entity1: dict
    entity2: dict
    similarity_score: float
    confidence: float
    reasons: list


class FakeDetector:
    def __init__(self, **kwargs):
        assert 0.0 <= kwargs["similarity_threshold"] <= 1.0
        self.threshold = kwargs["similarity_threshold"]

    def detect_duplicates(self, entities, threshold=None):
        if threshold is not None:
            assert threshold == self.threshold
        return [
            Candidate(entities[0], entities[1], 0.92, 0.97,
                      ["exact_name_match", "same_type", "1_property_matches"])
        ]


def install_fake_semantica(monkeypatch):
    dedup = ModuleType("semantica.deduplication")
    dedup.DuplicateDetector = FakeDetector
    root = ModuleType("semantica")
    root.deduplication = dedup
    monkeypatch.setitem(__import__("sys").modules, "semantica", root)
    monkeypatch.setitem(__import__("sys").modules, "semantica.deduplication", dedup)


def test_align_entities_returns_bounded_candidate_contract(monkeypatch):
    install_fake_semantica(monkeypatch)
    payload = {
        "threshold": 0.9,
        "entities": [
            {"id": "object-a", "name": "Customer", "type": "domain",
             "properties": {"code": "erp.customer.id"}},
            {"id": "object-b", "name": "Customer", "type": "domain",
             "properties": {"code": "erp.customer.id"}},
        ],
    }

    result = align_entities(payload)

    assert result["threshold"] == 0.9
    assert result["candidates"] == [{
        "entity1Id": "object-a", "entity2Id": "object-b",
        "similarityScore": 0.92, "confidence": 0.97,
        "reasons": ["exact_name_match", "same_type", "1_property_matches"],
    }]


def test_align_entities_rejects_duplicate_ids(monkeypatch):
    install_fake_semantica(monkeypatch)
    payload = {"entities": [
        {"id": "same", "name": "Customer"}, {"id": "same", "name": "Customer"}]}

    try:
        align_entities(payload)
    except ValueError as exc:
        assert "id invalid" in str(exc)
    else:
        raise AssertionError("duplicate ids must be rejected")


def test_published_align_route_uses_worker(monkeypatch, tmp_path):
    class Worker:
        def run(self, operation, payload):
            assert operation == "align"
            assert payload["entities"][0]["id"] == "object-a"
            return {"threshold": payload["threshold"], "candidates": []}

    @asynccontextmanager
    async def lifespan(app):
        yield

    app = FastAPI(lifespan=lifespan)
    app.state.session = {"original": ["untouched"]}

    def auth(x_api_key: str = Header(default="")):
        if x_api_key != "test-key":
            raise HTTPException(401, "bad key")

    install_published(app, auth, tmp_path / "published.sqlite", workers=Worker())
    client = TestClient(app)
    request = {"threshold": 0.8, "entities": [
        {"id": "object-a", "name": "Customer"},
        {"id": "object-b", "name": "Customer"},
    ]}

    response = client.post(
        "/api/weknora/published/align",
        headers={"X-API-Key": "test-key"},
        json=request,
    )

    assert response.status_code == 200, response.text
    assert response.json() == {"threshold": 0.8, "candidates": []}
    assert client.post(
        "/api/weknora/published/align",
        headers={"X-API-Key": "test-key"},
        json={**request, "entities": []},
    ).status_code == 422
