# The planted defects

Each is one line changed in `go/raft/raft.go`, switched on with `-bug NAME`. Each is a mistake that a
plausible implementation could make.

| Name | What is wrong | Which rule of Raft it breaks |
|---|---|---|
| `vote-any-log` | A node votes for a candidate without checking that the candidate's log is at least as up to date as its own | Election restriction: a leader must hold every committed entry |
| `double-vote` | A node votes for a second candidate in a term in which it already voted | One vote per term, hence one leader per term |
| `forget-vote` | The vote is not written to stable storage; after a crash the node can vote again in the same term | The same, across a crash |
| `volatile-log` | The log is not written to stable storage; after a crash the node comes back empty | An acknowledged entry must survive a crash |
| `commit-old-term` | A leader commits an entry of an earlier term once a majority holds it | Figure 8 of the paper: only entries of the leader's own term may be committed by counting |
| `no-truncate` | A follower keeps an entry that conflicts with the leader's instead of removing it and what follows | Log matching |
| `stale-append` | A node accepts entries from a leader whose term is older than its own | A deposed leader must be ignored |
| `local-read` | The leader answers a read from its own state without putting it through the log | A leader may have been replaced without knowing; its state may be stale |
| `commit-no-quorum` | Two of five, or one of three, counts as a majority | Quorum intersection |

`local-read` deserves a note. It is the only one that leaves every node's log and state machine exactly as
the correct algorithm would. Nothing inside the cluster is wrong. A client is simply told something that
is no longer true. It is also a real optimisation that real systems make, with extra machinery (leases, or
a round of heartbeats before answering) that this defect omits.
