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


def test_basic_operations(cl):
    assert do(cl, {"op": "get", "key": "fresh"}) == ""
    assert put(cl, "a", "1") == "ok"
    assert do(cl, {"op": "cas", "key": "a", "expect": "1", "value": "2"}) == "ok"
    assert do(cl, {"op": "cas", "key": "a", "expect": "1", "value": "3"}) == "fail"
    assert do(cl, {"op": "get", "key": "a"}) == "2"


def test_followers_redirect_to_the_leader(cl):
    leader = cl.wait_for_leader()
    for i in range(cl.n):
        outcome, detail = cluster.call(cl.ports[i], {"op": "get", "key": "a"})
        assert (outcome, detail) == (("ok", "2") if i == leader else ("redirect", leader))


def test_bad_requests_are_refused(cl):
    import http.client
    conn = http.client.HTTPConnection("127.0.0.1", cl.ports[0], timeout=2)
    for body in ('{"op":"delete","key":"a"}', '{"op":"get"}', "not json"):
        conn.request("POST", "/kv", body)
        resp = conn.getresponse()
        resp.read()
        assert resp.status == 400


@pytest.mark.parametrize("language", ["typescript", "java"])
def test_other_language_clients_against_the_real_cluster(cl, language):
    binary = "node" if language == "typescript" else "java"
    if not shutil.which(binary):
        pytest.skip(f"{binary} is not installed")
    base = ["node", str(ROOT / "sdk/typescript/src/cli.ts")] if language == "typescript" else ["java", "-cp", str(ROOT / "build/java"), "raftclient.Cli"]
    nodes = ",".join(cl.addresses)       # in id order: a redirect names the leader by its id, which the client uses as an index
