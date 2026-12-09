"""Install independent routes ahead of Semantica's catchall; never touch session."""
import inspect
import os

from fastapi import APIRouter, Depends, FastAPI, HTTPException, Query
from fastapi.exceptions import RequestValidationError
from fastapi.routing import APIRoute
from starlette.concurrency import run_in_threadpool
from starlette.responses import JSONResponse

from .models import (AlignmentRequest, CAPABILITY, MAX_BODY, ProjectionPackage,
                     PublishedQuery, WorkspaceValidation, valid_key)
from .store import ProjectionStore
from .workers import WorkerPool


class PublishedRoute(APIRoute):
    """Redact validation failures on these routes only, never upstream routes."""
    def get_route_handler(self):
        original = super().get_route_handler()

        async def validated(request):
            try:
                return await original(request)
            except RequestValidationError as exc:
                # Pydantic's input/ctx/msg may contain complete queries or RDF.
                # Unknown JSON property names can also appear in loc; redact
                # those while keeping declared field names and array offsets.
                fields = {"body", "query", "header", "path", "cookie", "key",
                          "generation", "versionId", "version", "snapshotHash",
                          "payloadHash", "domains", "domainId", "schemaTtl",
                          "vocabTtl", "shapesTtl", "dataTtl", "x-api-key"}
                errors = [{"error": "Invalid request", "loc": [
                    part if type(part) is int or part in fields else "field"
                    for part in error.get("loc", ())
                ]} for error in exc.errors()[:32]]
                return JSONResponse(status_code=422, content={"detail": errors})

        return validated


class PublishedBodyLimit:
    def __init__(self, app):
        self.app = app

    async def __call__(self, scope, receive, send):
        if scope["type"] != "http" or not scope["path"].startswith("/api/weknora/"):
            return await self.app(scope, receive, send)
        headers = dict(scope.get("headers", []))
        try:
            length = int(headers.get(b"content-length", b"0"))
        except ValueError:
            return await JSONResponse({"detail": "Invalid Content-Length"}, 400)(scope, receive, send)
        if length < 0 or length > MAX_BODY:
            return await JSONResponse({"detail": "Body exceeds 16 MiB"}, 413)(scope, receive, send)
        body = bytearray()
        while True:
            message = await receive()
            if message["type"] == "http.disconnect":
                return
            body.extend(message.get("body", b""))
            if len(body) > MAX_BODY:
                return await JSONResponse({"detail": "Body exceeds 16 MiB"}, 413)(scope, receive, send)
            if not message.get("more_body", False):
                break
        delivered = False

        async def bounded_receive():
            nonlocal delivered
            if not delivered:
                delivered = True
                return {"type": "http.request", "body": bytes(body), "more_body": False}
            return await receive()

        await self.app(scope, bounded_receive, send)


def install_published(app: FastAPI, require_auth, db_path=None, workers=None):
    if getattr(app.state, "published_store", None) is not None:
        raise RuntimeError("Published routes already installed")
    store = ProjectionStore(db_path or os.environ.get(
        "PUBLISHED_PROJECTION_DB", "/data/published/projections.sqlite"))
    workers = workers or WorkerPool()
    app.state.published_store = store
    app.state.published_workers = workers
    router = APIRouter(prefix="/api/weknora", dependencies=[Depends(require_auth)],
                       route_class=PublishedRoute)

    @router.get("/published/capabilities")
    def capabilities():
        return {CAPABILITY: True}

    @router.get("/published/status")
    def status(key: str = Query(...)):
        try:
            valid_key(key)
        except ValueError as exc:
            raise HTTPException(422, str(exc)) from None
        return store.status(key)

    @router.post("/published/replace")
    def replace(package: ProjectionPackage):
        if package.computed_hash() != package.payloadHash:
            raise HTTPException(422, "payloadHash does not match transmitted domains")
        # No transaction or persistent graph change until EVERY component parses.
        workers.run("replace", [d.model_dump() for d in package.domains])
        return store.replace(package)

    @router.post("/published/query")
    def query(request: PublishedQuery):
        domain = store.domain(request)
        result = workers.run("query", {"domain": domain, "query": request.query})
        # A replacement during an expensive query must not return a response
        # advertising a receipt that is already stale when execution finishes.
        if store.status(request.key) != request.receipt():
            raise HTTPException(409, "Projection changed during query")
        return {**request.receipt(), "domainId": request.domainId, **result}

    @router.post("/published/align")
    def align(request: AlignmentRequest):
        return workers.run("align", request.model_dump())

    @router.post("/workspace/validate")
    def validate(request: WorkspaceValidation):
        return workers.run("validate", request.model_dump())

    # Preserve upstream /api/info handler and its complete capabilities result.
    info = next((route for route in app.router.routes
                 if getattr(route, "path", None) == "/api/info" and
                 "GET" in (getattr(route, "methods", None) or set())), None)
    additions = APIRouter()
    if info is not None:
        original_info = info.endpoint

        @additions.get("/api/info")
        async def extended_info():
            if inspect.iscoroutinefunction(original_info):
                result = await original_info()
            else:
                result = await run_in_threadpool(original_info)
            result = dict(result)
            capabilities = result.get("capabilities", {})
            if isinstance(capabilities, dict):
                result["capabilities"] = {**capabilities, CAPABILITY: True}
            elif isinstance(capabilities, list):
                result["capabilities"] = list(dict.fromkeys([*capabilities, CAPABILITY]))
            else:
                # Do not silently overwrite an unknown upstream capability format.
                raise RuntimeError("Unsupported upstream capabilities format")
            return result

    @additions.get("/healthz", include_in_schema=False)
    def healthz():
        return {"status": "healthy"}

    # Prepend instead of include_router-at-end: upstream SPA route also catches
    # GET /api/weknora/*. Original route objects, lifespan and session survive.
    additions.include_router(router)
    app.router.routes[0:0] = additions.routes
    app.openapi_schema = None
    app.add_middleware(PublishedBodyLimit)
    return app
