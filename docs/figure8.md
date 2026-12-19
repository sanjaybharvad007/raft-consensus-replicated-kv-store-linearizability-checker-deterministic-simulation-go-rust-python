# Figure 8, step by step

`go/raft/figure8_test.go` plays out the scenario from Figure 8 of the Raft paper on five nodes, numbered
0 to 4. This page follows the test. Because a new leader here always appends an entry of its own term,
the indexes are one higher than in the paper's drawing.

## The steps

| Step | What happens | Logs afterwards (index: term) |
|---|---|---|
| a | Node 0 wins term 1 and its first entry reaches everyone. A client's command `x` is appended at index 2 and reaches node 1 only | 0 and 1: `1:1 2:1`; 2, 3, 4: `1:1` |
| b | Node 0 is cut off. Node 4 wins term 2 with the votes of 2 and 3, appends its own entry at index 2, and is cut off before sending it | 4: `1:1 2:2` |
| c | Node 0 returns and wins term 3 with the votes of 1 and 2. It brings node 2 up to index 2, then is cut off | 0 and 1: `1:1 2:1 3:3`; 2: `1:1 2:1` |
| d | Node 4 returns. Its last entry is of term 2; nodes 2 and 3 have nothing newer than term 1, so they vote for it. It replaces index 2 on them with its own entry | 2, 3, 4: `1:1 2:2 3:4` |

## Where the defect bites

After step c, the command `x` (index 2, term 1) is on nodes 0, 1 and 2: three of five. It looks committed.
It is not safe, because node 4 can still win an election, as step d shows, and node 4 does not have it.

The rule in the paper: a leader may only conclude that an entry is committed by counting replicas if the
entry is from the leader's own term. Node 0's own entry (index 3, term 3) is on two nodes only, so nothing
is committed in step c.

With the `commit-old-term` defect, node 0 counts three copies of index 2 and commits it. It applies `x`
and would tell the client the write succeeded. After step d, three nodes hold a different entry at index 2
and apply that. Two nodes have applied different commands at the same index: the state machines have
diverged, and an acknowledged write is gone.

## Why random testing misses it

The scenario needs, in order: a leader that replicates to exactly one follower before being cut off; a
second leader elected by the other three that writes locally and is cut off before replicating at all; the
first leader re-elected and cut off again after replicating the old entry to one more node but before its
new entry reaches a majority; and the second leader elected a second time. Each of those is unlikely and
they must happen in sequence without any other event disturbing the logs in between.
