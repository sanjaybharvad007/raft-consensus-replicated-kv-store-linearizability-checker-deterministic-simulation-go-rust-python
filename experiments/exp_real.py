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
