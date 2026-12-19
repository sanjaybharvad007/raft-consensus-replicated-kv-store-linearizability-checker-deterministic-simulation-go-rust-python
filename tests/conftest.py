import pathlib
import sys

import pytest

ROOT = pathlib.Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))


def pytest_sessionstart(session):
    missing = [p for p in ("raftsim", "kvnode", "lincheck", "java/raftclient/Cli.class") if not (ROOT / "build" / p).exists()]
    if missing:
        pytest.exit(f"build/ lacks {missing}: run `make build` before the tests", returncode=2)
