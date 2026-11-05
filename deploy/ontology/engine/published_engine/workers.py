"""Spawn-only execution with bounded JSON Pipe IPC and enforced process death."""
import json
import multiprocessing
import threading
import time

from fastapi import HTTPException

from .models import MAX_IPC, compact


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
        from .rdf import check_package, query_domain, validate_workspace

        handlers = {"replace": check_package, "query": query_domain, "validate": validate_workspace}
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
    def __init__(self, slots=2, query_timeout=3.0, validation_timeout=5.0, parse_timeout=10.0):
        self._slots = threading.BoundedSemaphore(slots)
        self.context = multiprocessing.get_context("spawn")
        # Optional lower limits are useful to callers/tests; never allow larger ones.
        self.timeouts = {"query": min(query_timeout, 3.0),
                         "validate": min(validation_timeout, 5.0),
                         "replace": min(parse_timeout, 10.0)}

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
