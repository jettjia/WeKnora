"""Spawn-only execution with bounded JSON Pipe IPC and enforced process death."""
import json
import multiprocessing
import threading
import time

from fastapi import HTTPException

from .models import MAX_ALIGN_ENTITIES, MAX_ALIGN_RESULTS, MAX_IPC, compact


def align_entities(payload, detector_factory=None):
    """Run bounded, stateless semantica deduplication over tenant-built entities."""
    from semantica.deduplication import DuplicateDetector

    if detector_factory is None:
        detector_factory = DuplicateDetector
    entities = payload.get("entities", [])
    if not isinstance(entities, list) or not (2 <= len(entities) <= MAX_ALIGN_ENTITIES):
        raise ValueError("alignment entity budget exceeded")
    threshold = payload.get("threshold", 0.85)
    if not isinstance(threshold, (int, float)) or not 0.0 <= float(threshold) <= 1.0:
        raise ValueError("alignment threshold invalid")
    ids = set()
    normalized = []
    for entity in entities:
        if not isinstance(entity, dict):
            raise ValueError("alignment entity invalid")
        entity_id = entity.get("id")
        if not isinstance(entity_id, str) or not entity_id or entity_id in ids:
            raise ValueError("alignment entity id invalid")
        ids.add(entity_id)
        normalized.append(entity)

    detector = detector_factory(
        similarity_threshold=float(threshold),
        confidence_threshold=0.60,
        max_results=MAX_ALIGN_RESULTS,
    )
    candidates = detector.detect_duplicates(normalized, threshold=float(threshold))
    out = []
    for candidate in candidates:
        first = candidate.entity1
        second = candidate.entity2
        if not isinstance(first, dict) or not isinstance(second, dict):
            raise ValueError("alignment candidate invalid")
        first_id, second_id = first.get("id"), second.get("id")
        if first_id not in ids or second_id not in ids or first_id == second_id:
            raise ValueError("alignment candidate id invalid")
        scores = (float(candidate.similarity_score), float(candidate.confidence))
        if not all(0.0 <= score <= 1.0 for score in scores):
            raise ValueError("alignment score invalid")
        reasons = candidate.reasons if isinstance(candidate.reasons, list) else []
        if len(reasons) > 64:
            reasons = reasons[:64]
        out.append({
            "entity1Id": first_id,
            "entity2Id": second_id,
            "similarityScore": scores[0],
            "confidence": scores[1],
            "reasons": [str(reason)[:128] for reason in reasons if reason is not None],
        })
    return {"threshold": float(threshold), "candidates": out}


def _deny_network(*args, **kwargs):
    raise ValueError("External reads are disabled")


def worker_entry(connection, operation, payload):
    try:
        import resource
        import socket
        import urllib.request

        # Independent of wall-clock cancellation: bound memory/CPU/file output.
        resource.setrlimit(resource.RLIMIT_AS, (512 * 1024 * 1024, 512 * 1024 * 1024))
        resource.setrlimit(resource.RLIMIT_CPU, (8, 9))
        resource.setrlimit(resource.RLIMIT_FSIZE, (0, 0))
        socket.socket.connect = _deny_network
        socket.socket.connect_ex = _deny_network
        socket.create_connection = _deny_network
        socket.getaddrinfo = _deny_network
        urllib.request.urlopen = _deny_network
        from .rdf import check_package
        from .rdf import query_domain, validate_workspace

        handlers = {"replace": check_package, "query": query_domain,
                    "validate": validate_workspace, "align": align_entities}
        value = handlers[operation](payload)
        response = {"ok": True, "value": value}
    except Exception:
        # Never expose input documents, local paths, or parser internals to clients.
        response = {"ok": False, "error": "Invalid or unsupported RDF, SHACL or SPARQL input"}
    try:
        body = compact(response).encode("utf-8")
        if len(body) > MAX_IPC:
            body = b'{"ok":false,"error":"Worker result budget exceeded"}'
        connection.send_bytes(body)
    finally:
        connection.close()


class WorkerPool:
    def __init__(self, slots=2, query_timeout=3.0, validation_timeout=5.0,
                 parse_timeout=10.0, alignment_timeout=10.0):
        self._slots = threading.BoundedSemaphore(slots)
        self.context = multiprocessing.get_context("spawn")
        # Optional lower limits are useful to callers/tests; never allow larger ones.
        self.timeouts = {"query": min(query_timeout, 3.0),
                         "validate": min(validation_timeout, 5.0),
                         "replace": min(parse_timeout, 10.0),
                         "align": min(alignment_timeout, 10.0)}

    def run(self, operation, payload):
        if not self._slots.acquire(blocking=False):
            raise HTTPException(503, "Published worker slots exhausted")
        parent, child = self.context.Pipe(duplex=False)
        process = self.context.Process(target=worker_entry, args=(child, operation, payload), daemon=True)
        started = False
        timer = None
        expired = threading.Event()
        deadline = time.monotonic() + self.timeouts[operation]

        def expire():
            expired.set()
            if process.is_alive():
                process.terminate()

        try:
            process.start()
            started = True
            child.close()
            # poll only guarantees the frame header is readable. A watchdog
            # also bounds recv_bytes if a worker stalls halfway through a frame.
            timer = threading.Timer(max(0, deadline - time.monotonic()), expire)
            timer.daemon = True
            timer.start()
            if not parent.poll(max(0, deadline - time.monotonic())):
                raise HTTPException(504, "Published worker deadline exceeded")
            try:
                result = json.loads(parent.recv_bytes(MAX_IPC))
            except (EOFError, OSError, ValueError):
                if expired.is_set() or time.monotonic() > deadline:
                    raise HTTPException(504, "Published worker deadline exceeded") from None
                raise HTTPException(422, "Published worker failed or exceeded budget") from None
            if time.monotonic() > deadline:
                raise HTTPException(504, "Published worker deadline exceeded")
            if not result.get("ok"):
                raise HTTPException(422, result.get("error", "Published worker rejected input"))
            return result["value"]
        finally:
            if timer is not None:
                timer.cancel()
                timer.join()
            parent.close()
            child.close()
            if started:
                # Do not release the slot while its worker can still execute.
                if process.is_alive():
                    process.terminate()
                process.join(timeout=0.2)
                if process.is_alive():
                    process.kill()
                    process.join()
                process.close()
            self._slots.release()
