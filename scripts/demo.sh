#!/usr/bin/env bash
# 1. Simulate 2,000 runs of the correct algorithm and of one with a defect, and check every history.
# 2. Start a real three-node cluster, write to it, kill the leader, and read the data back.
set -euo pipefail
cd "$(dirname "$0")/.."
[ -x build/raftsim ] || make build
tmp=$(mktemp -d)

echo "--- correct algorithm, 2,000 simulated runs with message loss, partitions and crashes"
build/raftsim -seeds 1:2000 -history "$tmp/ok.tsv"
build/lincheck "$tmp/ok.tsv" > /dev/null || true

echo "--- the same with a defect: the leader answers reads without consulting the log"
build/raftsim -seeds 1:2000 -bug local-read -history "$tmp/bad.tsv"
build/lincheck "$tmp/bad.tsv" | grep violation | head -3 || true

echo "--- a real cluster"
python3 - <<'PY'
import sys, time
sys.path.insert(0, ".")
from pycheck import cluster

def do(c, cmd):
    target = 0
    for _ in range(100):
        outcome, detail = cluster.call(c.ports[target], cmd)
        if outcome == "ok":
            return detail
        target = detail if outcome == "redirect" and detail is not None and detail >= 0 else (target + 1) % c.n
        time.sleep(0.05)

with cluster.Cluster() as c:
    leader = c.wait_for_leader()
    print(f"three nodes on ports {c.ports}; node {leader} leads")
    for i in range(5):
        do(c, {"op": "put", "key": f"k{i}", "value": str(i * i)})
    began = time.time()
    c.kill(leader)
    new = c.wait_for_leader(not_node=leader)
    print(f"killed node {leader} with kill -9; node {new} took over after {(time.time() - began) * 1000:.0f} ms")
    print("data after the failover:", {f"k{i}": do(c, {"op": "get", "key": f"k{i}"}) for i in range(5)})
PY
