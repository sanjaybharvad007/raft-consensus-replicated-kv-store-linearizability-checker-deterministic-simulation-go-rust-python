"""Three real kvnode processes, with files on disk and kill -9."""
import shutil
import subprocess
import threading
import time

import pytest

from pycheck import cluster
from conftest import ROOT


def put(c, key, value):
    return do(c, {"op": "put", "key": key, "value": value})


def do(c, cmd, attempts=60):
    """Follow redirects until some node answers."""
    target = 0
    for _ in range(attempts):
        outcome, detail = cluster.call(c.ports[target], cmd)
        if outcome == "ok":
            return detail
        target = detail if outcome == "redirect" and detail is not None and detail >= 0 else (target + 1) % c.n
        time.sleep(0.05)
    raise AssertionError(f"no node answered {cmd}")


@pytest.fixture(scope="module")
def cl():
    with cluster.Cluster(fsync=False) as c:
        yield c
