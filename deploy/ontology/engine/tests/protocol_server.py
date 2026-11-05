"""Local Go->Python protocol test server; no Semantica installation required.

Run with the isolated venv Python -I and this file's absolute path.
Only test authentication/upstream info are faked; RDF, SQLite and workers are real.
"""
import argparse
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))


def main():
    import hmac
    import uvicorn
    from fastapi import FastAPI, Header, HTTPException
    from published_engine.app import install_published

    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--db", required=True)
    parser.add_argument("--port", type=int, default=18001)
    parser.add_argument("--api-key", default="test-key")
    options = parser.parse_args()
    app = FastAPI()

    def auth(x_api_key: str = Header(default="")):
        if not hmac.compare_digest(x_api_key, options.api_key):
            raise HTTPException(401, "Invalid test key")

    @app.get("/api/info")
    def info():
        return {"name": "Semantica protocol test upstream", "version": "0.7.0",
                "status": "active", "capabilities": {"agent_memory": False}}

    @app.get("/{full_path:path}")
    def catchall(full_path):
        raise HTTPException(404, "Test upstream catchall")

    install_published(app, auth, options.db)
    uvicorn.run(app, host="127.0.0.1", port=options.port, workers=1)


if __name__ == "__main__":
    main()
