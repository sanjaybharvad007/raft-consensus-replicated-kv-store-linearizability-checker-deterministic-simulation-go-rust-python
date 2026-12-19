"""Do the two checkers agree, and how fast is the Rust one on the histories the simulator produces?"""
import random
import subprocess
import tempfile
import time

import common
from pycheck import cluster, histories, reference

N = 20000


def main():
    rng = random.Random(11)
    all_ops, expected = [], {}
    began = time.perf_counter()
    for run in range(N):
        ops = histories.generate(rng, max_ops=7, keys=rng.choice([1, 1, 2]))
        for o in ops:
            o["run"] = run
        all_ops += ops
        expected[run] = reference.is_linearizable(ops)
    python_seconds = time.perf_counter() - began
    began = time.perf_counter()
    got = {int(r[0]): r[1] == "linearizable" for r in cluster.check(all_ops)}
    rust_seconds = time.perf_counter() - began

    with tempfile.TemporaryDirectory() as d:
        subprocess.run([str(common.ROOT / "build" / "raftsim"), "-seeds", "1:5000", "-history", f"{d}/h.tsv"], check=True, capture_output=True)
        ops = sum(1 for _ in open(f"{d}/h.tsv"))
        began = time.perf_counter()
        out = subprocess.run([str(common.ROOT / "build" / "lincheck"), f"{d}/h.tsv"], capture_output=True, text=True)
        sim_seconds = time.perf_counter() - began
        subprocess.run([str(common.ROOT / "build" / "raftsim"), "-seeds", "1:200", "-clients", "12", "-ops", "400", "-ticks", "8000", "-keys", "1", "-history", f"{d}/big.tsv"], check=True, capture_output=True)
        big_ops = sum(1 for _ in open(f"{d}/big.tsv"))
        began = time.perf_counter()
        big = subprocess.run([str(common.ROOT / "build" / "lincheck"), f"{d}/big.tsv"], capture_output=True, text=True)
        big_seconds = time.perf_counter() - began
    common.save("checkers", {
        "histories": N, "linearizable_by_reference": sum(expected.values()), "disagreements": sum(got[r] != expected[r] for r in expected),
        "operations": len(all_ops), "reference_seconds": python_seconds, "rust_seconds_including_process_start": rust_seconds,
        "simulated": {"runs": 5000, "operations": ops, "seconds": sim_seconds, "operations_per_second": ops / sim_seconds, "summary": out.stderr.strip()},
        "wide": {"runs": 200, "clients": 12, "keys": 1, "operations": big_ops, "seconds": big_seconds, "summary": big.stderr.strip()},
    })


if __name__ == "__main__":
    main()
