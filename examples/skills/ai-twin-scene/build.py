#!/usr/bin/env python3
"""Package this skill for the WeKnora skill catalog.

    python build.py

Output: dist/ai-twin-scene.zip with SKILL.md at the archive root.
"""

import shutil
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent
OUT = ROOT / "dist" / "ai-twin-scene.zip"
EXCLUDE_DIRS = {"dist", "__pycache__", ".git"}
EXCLUDE_FILES = {"build.py"}


def main() -> None:
    OUT.parent.mkdir(parents=True, exist_ok=True)
    if OUT.exists():
        OUT.unlink()
    with zipfile.ZipFile(OUT, "w", zipfile.ZIP_DEFLATED) as zf:
        for path in sorted(ROOT.rglob("*")):
            if not path.is_file():
                continue
            rel = path.relative_to(ROOT)
            if any(part in EXCLUDE_DIRS for part in rel.parts):
                continue
            if rel.as_posix() in EXCLUDE_FILES:
                continue
            if path.suffix == ".zip":
                continue
            zf.write(path, rel.as_posix())
    print(f"built {OUT} ({OUT.stat().st_size} bytes)")
    print("upload this zip in Settings > Skills > Catalog, then install it to the agent's sandbox config")


if __name__ == "__main__":
    main()