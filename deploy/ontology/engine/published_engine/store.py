"""Published-only SQLite state. No imports or references to GraphSession."""
from contextlib import contextmanager
from pathlib import Path
import json
import sqlite3

from fastapi import HTTPException

from .models import compact


class ProjectionStore:
    def __init__(self, path):
        self.path = str(path)
        Path(self.path).parent.mkdir(parents=True, exist_ok=True)
        with self.connection() as db:
            db.execute("PRAGMA journal_mode=WAL")
            db.executescript("""
                CREATE TABLE IF NOT EXISTS projections (
                    key TEXT PRIMARY KEY,
                    generation INTEGER NOT NULL,
                    receipt TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS domains (
                    key TEXT NOT NULL REFERENCES projections(key),
                    domain_id TEXT NOT NULL,
                    body TEXT NOT NULL,
                    PRIMARY KEY (key, domain_id)
                );
            """)

    @contextmanager
    def connection(self):
        db = sqlite3.connect(self.path, timeout=5, isolation_level=None)
        db.execute("PRAGMA foreign_keys=ON")
        db.execute("PRAGMA synchronous=FULL")
        try:
            yield db
        finally:
            db.close()

    def status(self, key):
        with self.connection() as db:
            row = db.execute("SELECT receipt FROM projections WHERE key=?", (key,)).fetchone()
        if row is None:
            raise HTTPException(404, "Published projection not found")
        return json.loads(row[0])

    def replace(self, package):
        receipt = package.receipt()
        with self.connection() as db:
            db.execute("BEGIN IMMEDIATE")
            try:
                current = db.execute(
                    "SELECT generation, receipt FROM projections WHERE key=?", (package.key,)
                ).fetchone()
                if current is not None:
                    if package.generation < current[0]:
                        raise HTTPException(409, "Stale generation")
                    if package.generation == current[0]:
                        if json.loads(current[1]) != receipt:
                            raise HTTPException(409, "Generation already has a different receipt or payload")
                        db.commit()
                        return receipt
                db.execute(
                    "INSERT INTO projections VALUES (?, ?, ?) "
                    "ON CONFLICT(key) DO UPDATE SET generation=excluded.generation, receipt=excluded.receipt",
                    (package.key, package.generation, compact(receipt)),
                )
                db.execute("DELETE FROM domains WHERE key=?", (package.key,))
                db.executemany(
                    "INSERT INTO domains VALUES (?, ?, ?)",
                    [(package.key, d.domainId, compact(d.model_dump())) for d in package.domains],
                )
                db.commit()
            except BaseException:
                db.rollback()
                raise
        return receipt

    def domain(self, request):
        # Receipt and domain body are read in ONE SQLite snapshot. A concurrent
        # replace can never pair an old receipt with a new domain graph.
        with self.connection() as db:
            db.execute("BEGIN")
            try:
                row = db.execute(
                    "SELECT receipt FROM projections WHERE key=?", (request.key,)
                ).fetchone()
                if row is None or json.loads(row[0]) != request.receipt():
                    raise HTTPException(409, "Projection receipt is not current")
                domain = db.execute(
                    "SELECT body FROM domains WHERE key=? AND domain_id=?",
                    (request.key, request.domainId),
                ).fetchone()
                if domain is None:
                    raise HTTPException(404, "Domain is not in this published projection")
                return json.loads(domain[0])
            finally:
                db.rollback()
