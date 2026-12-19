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

    def run(*args):
        out = subprocess.run(base + [nodes, *args], capture_output=True, text=True)
        assert out.returncode == 0, out.stderr
        return out.stdout.strip()
    key = f"from-{language}"
    assert run("put", key, "5") == "ok"
    assert run("cas", key, "5", "6") == "ok"
    assert run("cas", key, "5", "7") == "fail"
    assert run("get", key) == "6"
    assert do(cl, {"op": "get", "key": key}) == "6", "the Python client sees what the other client wrote"


def test_leader_killed_a_new_one_takes_over_and_nothing_acknowledged_is_lost():
    with cluster.Cluster(fsync=True) as c:
        for i in range(20):
            put(c, f"k{i}", str(i))
        old = c.wait_for_leader()
        c.kill(old)
        new = c.wait_for_leader(not_node=old)
        assert new != old
        assert [do(c, {"op": "get", "key": f"k{i}"}) for i in range(20)] == [str(i) for i in range(20)]
        put(c, "after", "1")
        c.start_node(old)
        deadline = time.time() + 5
        while time.time() < deadline and (c.status(old) or {}).get("commit", 0) < c.status(new)["commit"]:
            time.sleep(0.05)
        assert c.status(old)["commit"] >= c.status(new)["commit"] - 1, "the restarted node should catch up from the new leader"


def test_whole_cluster_restart_keeps_the_data():
    with cluster.Cluster(fsync=True) as c:
        put(c, "durable", "yes")
        for i in range(c.n):
            c.kill(i)
        for i in range(c.n):
            c.start_node(i)
        c.wait_for_leader()
        assert do(c, {"op": "get", "key": "durable"}) == "yes"


def test_minority_cannot_serve():
    with cluster.Cluster(fsync=False) as c:
        put(c, "a", "1")
        leader = c.wait_for_leader()
        for i in range(c.n):
            if i != leader:
                c.kill(i)
        outcome, _ = cluster.call(c.ports[leader], {"op": "put", "key": "a", "value": "2"}, timeout=5)
        assert outcome == "unknown", "a leader without a majority must not acknowledge a write"


def test_history_under_leader_kills_is_linearizable():
    with cluster.Cluster(fsync=False) as c:
        recorder = cluster.Recorder()

        def chaos():
            for _ in range(2):
                time.sleep(0.8)
                victim = c.leader()
                if victim is not None:
                    c.kill(victim)
                    time.sleep(0.5)
                    c.start_node(victim)

        t = threading.Thread(target=chaos)
        t.start()
        cluster.workload(c, recorder, seconds=3.5, clients=4, keys=2)
        t.join()
        assert len(recorder.ops) > 200
        assert cluster.check(recorder.ops)[0][1] == "linearizable"
