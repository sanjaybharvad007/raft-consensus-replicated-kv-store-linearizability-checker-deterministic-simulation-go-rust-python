# Raft consensus: a replicated key-value store, a deterministic simulator and a linearizability checker

A Raft implementation is easy to get almost right. This project builds one and then builds the machinery
to find out whether it is right:

- **Raft in Go**, written as a pure state machine with no threads, clocks or sockets.
- **A deterministic simulator** that runs a whole cluster from one random seed and injects message loss,
  delay, duplication, network partitions and crashes: about 700 complete runs per second.
- **A linearizability checker in Rust** that looks only at what clients were told and decides whether any
  correct store could have said it.
- **Nine deliberate defects** in the Raft code, each one line, to measure what the machinery catches.
- **A real server** running the same Raft code over HTTP with state on disk, a harness that kills its
  processes, and **clients in TypeScript and Java**.

Everything in this file was measured on one machine with 2 CPU cores.

## Results in one table

| Question | Measured answer |
|---|---|
| Does the correct implementation survive? | 30,000 simulated runs under every fault: no invariant broken, every history linearizable |
| Do the Rust checker and a brute-force Python checker agree? | On 20,000 of 20,000 generated histories (12,575 linearizable, 7,425 not) |
| How many of nine planted defects does random fault injection find? | 7 within 5,000 runs each; an 8th with faults tuned for it (65 of 20,000 runs); the 9th never, in 32,500 runs |
| What finds the 9th? | A scripted test of about thirty steps: the scenario of Figure 8 in the Raft paper |
| Which detector matters? | Internal invariants caught 6 defects, in up to 85% of runs. One defect, stale reads, was caught only by the checker, in 0.6% of runs |
| Which faults matter? | With no faults injected, 7 of 9 defects never show. Partitions expose the most |
| Do crude real-world faults find the defects? | No. Killing or freezing the leader of a real cluster 11 to 14 times found neither of the two defects tried |
| Election timeout | Shorter than the message delay: 40% of the time without a leader. The best setting was about twice the longest delay |
| Real cluster failover | A new leader 185 ms (median) after `kill -9`, with a 150-300 ms election timeout |

## Contents

1. [Technologies](#technologies)
2. [Quick start](#quick-start)
3. [How it fits together](#how-it-fits-together)
4. [Findings](#findings)
5. [What did not work](#what-did-not-work)
6. [Limitations](#limitations)
7. [What was not run](#what-was-not-run)
8. [Reproducing the numbers](#reproducing-the-numbers)
9. [Layout](#layout)
10. [Testing](#testing)
11. [References](#references)

## Technologies

| Technology | Used for | Run here? |
|---|---|---|
| Go | Raft state machine, deterministic simulator, real server | Yes, 19 tests, also under the race detector |
| Rust | Linearizability checker (Wing-Gong search with memoisation) | Yes, 12 tests |
| Python | Reference checker, history generator, real-cluster harness, experiments | Yes, 22 tests |
| TypeScript on Node 22 | Client with leader discovery and safe retries | Yes, 7 tests; not type-checked |
| Java 21 | Client on `java.net.http` | Yes, 8 tests |
| SQL on DuckDB | Reports over simulation campaigns | Yes |
| Raft | Leader election, log replication, commitment | Implemented; no snapshots or membership changes |
| Deterministic simulation testing | Finding rare interleavings repeatably | Yes |
| Linearizability checking | Verifying what clients observed | Yes |
| Fault injection on processes | `kill -9`, `SIGSTOP` | Yes |
| Mutation testing | Nine planted defects | Yes |
| HTTP and JSON | Transport between real nodes and clients | Yes |
| Atomic file replacement and `fsync` | Durable state | Yes; the file system here is a container's, so the fsync numbers are not a disk's |
| `go test`, `cargo test`, `node --test`, pytest | Test runners | Yes |
| Make and Bash | Build and demo | Yes |
| matplotlib | Figures | Yes |
| GitHub Actions | CI workflow | **Written, not run** |

## Quick start

Needs Go 1.22+, a Rust toolchain, a JDK 17+, Node 22.18+ and Python 3.10+.

```bash
pip install -r requirements.txt
make build              # simulator and server (Go), checker (Rust), Java client -> build/
make test               # every suite in every language
bash scripts/demo.sh    # simulate with and without a defect, then kill the leader of a real cluster
```

Simulating and checking by hand:

```bash
build/raftsim -seeds 1:2000 -bug local-read -history h.tsv -stats s.ndjson
build/lincheck h.tsv | grep violation
# 90   violation   51   k0   57        run 90: operation 57 on key k0 cannot be explained
```

A real cluster:

```bash
P=0=127.0.0.1:7000,1=127.0.0.1:7001,2=127.0.0.1:7002
for i in 0 1 2; do build/kvnode -id $i -peers $P -data /tmp/raft-n$i & done
curl -d '{"op":"put","key":"a","value":"1","id":1}' 127.0.0.1:7000/kv     # {"result":"ok"}  or  409 {"leader":2}
```

```ts
const kv = new RaftClient(["127.0.0.1:7000", "127.0.0.1:7001", "127.0.0.1:7002"]);
await kv.put("a", "1");
await kv.cas("a", "1", "2");   // true
```

## How it fits together

```text
                     ┌──────────────── go/raft: the algorithm, as a pure state machine ───────────────┐
                     │                                                                                │
        go/sim: one thread, one seed                                              go/cmd/kvnode: timer, HTTP, file
        clock, network, disks and failures are simulated                          one real process per node
                     │                                                                                │
         history.tsv + stats.ndjson                                        Python harness: clients, kill -9, freeze
                     │                                                                                │
                     └──────────► checker (Rust): is the history linearizable? ◄──────────────────────┘
                                          │
                              DuckDB: sql/analysis.sql
```

The same Raft code runs on both sides. [docs/design.md](docs/design.md) explains why that matters and
what each part checks. [docs/bugs.md](docs/bugs.md) lists the nine defects.
[docs/history-format.md](docs/history-format.md) defines the file the checker reads.

## Findings

### 1. The correct implementation: 30,000 runs, nothing found

20,000 runs under the default mix (5% of messages lost, 3% duplicated, delays of 1 to 6 ticks, partitions
and crashes every few hundred ticks) and 10,000 under two harsher mixes. No run broke an internal
invariant and every history was linearizable. On average a run saw 6.8 crashes, 4.7 partitions and 6
leader changes, and left the clients not knowing the outcome of 17% of their operations.

This is evidence, not proof. Finding 4 shows a defect that this many runs do not reach.

Two rules in how a follower handles an `AppendEntries` request that arrives late or twice are easy to get
wrong, and each has a unit test: it must not shorten its log when an older, shorter request arrives after
a newer one, and it must not move its commit index backwards or past what the request vouches for. My
first draft had the second one wrong. I found it by reading the code before the simulator existed, so I
cannot say whether the simulator would have.

### 2. Two independently written checkers agree

The Rust checker is the one everything else relies on, so it was checked against a second one: a
brute-force checker in Python that tries every order of the operations. They were given 20,000 small
generated histories, about half of them with one result deliberately altered.

| | |
|---|---|
| Histories | 20,000 (80,609 operations) |
| Linearizable according to the reference | 12,575 |
| Disagreements | 0 |
| Reference checker | 3.1 s |
| Rust checker | 0.12 s, including starting the process |

On the simulator's own histories the Rust checker handles 1.4 million operations per second (5,000 runs,
221,768 operations, 0.16 s).
