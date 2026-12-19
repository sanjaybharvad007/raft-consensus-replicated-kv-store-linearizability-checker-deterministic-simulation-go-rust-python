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
