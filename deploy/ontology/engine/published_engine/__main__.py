"""Single-worker deployment entry point. Spawned RDF workers never import upstream."""
import os


def main():
    import uvicorn
    from semantica.server import app
    from semantica.explorer.dependencies import require_auth
    from .app import install_published

    install_published(app, require_auth)
    uvicorn.run(app, host=os.environ.get("SEMANTICA_HOST", "127.0.0.1"),
                port=int(os.environ.get("SEMANTICA_PORT", "8000")), workers=1)


if __name__ == "__main__":
    main()
