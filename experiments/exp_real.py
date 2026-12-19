"""The same Raft code as real processes: failover time, the cost of fsync, and histories under kill -9."""
import threading
import time

import common
from pycheck import cluster


def failover(trials: int = 15) -> dict:
    """Kill the leader; how long until another node says it leads? Election timeout is 150-300 ms."""
    times = []
    with cluster.Cluster(fsync=False) as c:
        for _ in range(trials):
            old = c.wait_for_leader()
            time.sleep(0.3)
            began = time.perf_counter()
            c.kill(old)
            c.wait_for_leader(not_node=old)
            times.append((time.perf_counter() - began) * 1000)
            c.start_node(old)
            time.sleep(0.5)
    return {"trials": trials, "election_timeout_ms": [150, 300], "median_ms": common.percentile(times, 50), "min_ms": min(times), "max_ms": max(times)}


def throughput(fsync: bool, seconds: float = 5.0) -> dict:
    with cluster.Cluster(fsync=fsync) as c:
        rec = cluster.Recorder()
        cluster.workload(c, rec, seconds, clients=4, keys=4, pause=0)
        done = [o for o in rec.ops if o["return"] >= 0]
        ms = [(o["wall_end"] - o["wall"]) * 1000 for o in done]
        verdict = cluster.check(rec.ops)[0][1]
    return {"fsync": fsync, "clients": 4, "seconds": seconds, "operations": len(done), "operations_per_second": len(done) / seconds,
            "p50_ms": common.percentile(ms, 50), "p99_ms": common.percentile(ms, 99), "verdict": verdict}


def chaos(bug: str = "", seconds: float = 20.0, freeze: bool = False) -> dict:
    """Clients run while the leader is repeatedly killed (or frozen and thawed) and restarted."""
    with cluster.Cluster(fsync=False, bug=bug) as c:
        rec, events = cluster.Recorder(), [0]
        stop = time.time() + seconds

        def breaker():
            while time.time() < stop - 1.5:
                time.sleep(1.0)
                victim = c.leader()
                if victim is None:
                    continue
                events[0] += 1
                if freeze:
                    c.freeze(victim)
                    time.sleep(0.8)
                    c.thaw(victim)
                else:
                    c.kill(victim)
                    time.sleep(0.4)
                    c.start_node(victim)

        t = threading.Thread(target=breaker)
        t.start()
        cluster.workload(c, rec, seconds, clients=4, keys=2, seed=3)
        t.join()
        row = cluster.check(rec.ops)[0]
    return {"defect": bug or "none", "failure": "leader frozen 0.8 s, then resumed" if freeze else "leader killed with kill -9, restarted after 0.4 s", "failures_injected": events[0],
            "operations": len(rec.ops), "unknown_outcomes": sum(o["return"] < 0 for o in rec.ops), "verdict": row[1], "stuck_operation": row[4]}


def main():
    out = {"failover": failover(), "throughput": [throughput(False), throughput(True)],
           "chaos": [chaos(), chaos(freeze=True), chaos(bug="local-read", freeze=True), chaos(bug="volatile-log")]}
    for key in ("failover",):
        print(out[key])
    for row in out["throughput"] + out["chaos"]:
        print(row, flush=True)
    common.save("real", out)


if __name__ == "__main__":
    main()
