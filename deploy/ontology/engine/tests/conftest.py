import sys
from pathlib import Path

# Explicit safe project path supports `python -I -m pytest /absolute/tests`.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
