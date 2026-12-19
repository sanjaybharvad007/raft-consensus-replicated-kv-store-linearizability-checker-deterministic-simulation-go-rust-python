"""Nine defects are planted in the Raft implementation, one at a time. Which detector catches which, how
many runs does it take, and which kinds of failure have to be injected for the defect to show?

Two detectors look at every run:
  invariant  inside the simulator: two leaders in one term, or two nodes applying different entries at one index
  checker    outside: the history of what clients were told is not linearizable
"""
import common
from pycheck import analysis

MAIN, ABLATION = 5000, 1500
FAULTS = {
    "none": dict(drop=0, dup=0, crash_every=0, partition_every=0),
    "loss and duplication": dict(crash_every=0, partition_every=0),
    "crashes": dict(drop=0, dup=0, partition_every=0),
    "partitions": dict(drop=0, dup=0, crash_every=0),
    "all": {},
}
# Faults aimed at the two defects the default mix does not reach: short outages so that a node is back
# within the term it voted in, and five nodes so that an old entry can sit on a bare majority.
TARGETED = {
    "forget-vote": dict(crash_every=40, crash_for=4, election=30, partition_every=0, drop=10),
    "commit-old-term": dict(nodes=5, crash_every=60, crash_for=40, partition_every=150, partition_for=80, drop=10, clients=6, ops=120),
}


def main():
    con = analysis.connect()
    analysis.campaign(con, "correct", "1:20000")
    for bug in common.BUGS:
        analysis.campaign(con, f"main/{bug}", f"1:{MAIN}", bug=bug)
        for label, flags in FAULTS.items():
            analysis.campaign(con, f"ablation/{bug}/{label}", f"1:{ABLATION}", bug=bug, **flags)
        print(bug, flush=True)
    for bug, flags in TARGETED.items():
        analysis.campaign(con, f"targeted/{bug}", "1:20000", bug=bug, **flags)
        analysis.campaign(con, f"targeted-correct/{bug}", "1:5000", **flags)          # the same faults must not trouble the correct algorithm
    rows = {r["campaign"]: r for r in analysis.run(con, "detection")}
    out = {"correct": rows["correct"], "main_runs": MAIN, "ablation_runs": ABLATION, "bugs": [], "targeted": {}, "targeted_flags": TARGETED,
           "invariants_broken": [r for r in analysis.run(con, "invariants_broken") if r["campaign"].startswith("main/")]}
    for bug in common.BUGS:
        out["bugs"].append({"bug": bug, **{k: v for k, v in rows[f"main/{bug}"].items() if k not in ("campaign", "bug")},
                            "caught_by_fault": {label: rows[f"ablation/{bug}/{label}"]["by_either"] for label in FAULTS}})
    for bug in TARGETED:
        out["targeted"][bug] = {"with_defect": rows[f"targeted/{bug}"], "correct_algorithm_same_faults": rows[f"targeted-correct/{bug}"]}
    for b in out["bugs"]:
        print({k: v for k, v in b.items()})
    print(out["correct"])
    for k, v in out["targeted"].items():
        print(k, v)
    common.save("detection", out)


if __name__ == "__main__":
    main()
