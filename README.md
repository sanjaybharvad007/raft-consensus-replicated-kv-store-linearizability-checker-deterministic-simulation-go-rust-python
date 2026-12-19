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

### 3. Seven of nine defects fall to random fault injection, at very different rates

Each defect was run 5,000 times under the default fault mix. Two detectors looked at every run: the
simulator's internal invariants, and the checker.

![Runs in which each defect was caught](results/figures/detection.png)

| Defect | Caught by invariants | Caught by checker | First seed that caught it |
|---|---|---|---|
| `commit-no-quorum` | 4,274 | 592 | 1 |
| `double-vote` | 2,083 | 5 | 1 |
| `vote-any-log` | 1,913 | 321 | 1 |
| `volatile-log` | 713 | 53 | 9 |
| `no-truncate` | 686 | 47 | 13 |
| `stale-append` | 194 | 2 | 38 |
| `local-read` | **0** | 29 | 90 |
| `forget-vote` | 0 | 0 | not in 5,000 |
| `commit-old-term` | 0 | 0 | not in 5,000 |

Two things stand out.

**The internal invariants are the stronger detector by a wide margin, and they are blind to one defect.**
Wherever both detectors fired, the invariants fired in every run the checker did and many more: an
inconsistency inside the cluster usually does not reach a client within sixty operations. But
`local-read`, a leader answering reads from its own memory, breaks nothing inside the cluster. Every log
agrees and every state machine is right. Only a client is told something stale, and only the checker,
which reads what clients were told, can know. It did so in 29 runs of 5,000.

**Detection rate says little about severity.** `stale-append` and `local-read` each lose or misreport
data, and each shows in under 4% of runs.

### 4. The last two defects: one needs aimed faults, the other needs a script

`forget-vote` (the vote is not persisted) only matters if a node crashes after voting and is back within
the same term. With crashes lasting 120 ticks and terms lasting 20 to 40, that almost never happens. With
outages shortened to 4 ticks and crashes every 40, it was caught in 65 of 20,000 runs, first at seed 230.
The correct algorithm passed 5,000 runs under the same faults.

`commit-old-term` was never caught: not in 5,000 default runs, not in 7,500 runs of the fault ablation,
not in 20,000 runs on five nodes with faults chosen for it. This is the mistake that Figure 8 of the Raft
paper exists to warn about. It needs three elections in a particular order with particular messages lost
between them, and then a fourth.

`go/raft/figure8_test.go` writes that sequence out by hand. With the defect, a node commits a client's
write, tells the client so, and three other nodes then agree on a log in which the write never happened.
With the correct algorithm the same sequence is harmless. A script of about thirty steps found what 32,500
random runs did not.

### 5. Without injected faults, seven of nine defects are invisible

1,500 runs per cell; the number is runs in which either detector fired.

| Defect | No faults | Loss and duplication | Crashes | Partitions | All |
|---|---|---|---|---|---|
| `commit-no-quorum` | 512 | 530 | 879 | 859 | 1,280 |
| `double-vote` | 286 | 298 | 521 | 512 | 602 |
| `vote-any-log` | 0 | 1 | 12 | 302 | 607 |
| `volatile-log` | 0 | 0 | 100 | 0 | 215 |
| `no-truncate` | 0 | 0 | 0 | 109 | 206 |
| `stale-append` | 0 | 0 | 0 | 16 | 57 |
| `local-read` | 0 | 0 | 1 | 2 | 11 |
| `forget-vote` | 0 | 0 | 0 | 0 | 0 |
| `commit-old-term` | 0 | 0 | 0 | 0 | 0 |

Six of these defects never showed in a test that only loses and duplicates messages, and a seventh showed once. Partitions
are what expose defects in the log, because they are what let two parts of a cluster make progress apart.
Every row is highest with all faults together: the kinds of failure compound.

### 6. Killing the leader of a real cluster did not find the defects

The same Raft code as three real processes, four concurrent clients, twenty seconds.

| Defect planted | Failure injected | Times | Operations | Outcome unknown | History |
|---|---|---|---|---|---|
| none | leader killed with `kill -9`, restarted | 14 | 6,021 | 51 | linearizable |
| none | leader frozen for 0.8 s, then resumed | 11 | 3,816 | 18 | linearizable |
| `local-read` | leader frozen for 0.8 s, then resumed | 11 | 6,231 | 11 | linearizable |
| `volatile-log` | leader killed with `kill -9`, restarted | 13 | 4,761 | 52 | linearizable |

The last two rows are the result. A leader that answers reads from memory was frozen while the others
elected a replacement, and resumed: exactly the situation in which it serves stale data. In eleven tries,
no client happened to read from it in the instant before it learned it had been replaced. A node that
loses its whole log on restart was killed thirteen times and the cluster never showed it, presumably because
the other two nodes still had the data each time.

The simulator caught `volatile-log` in 713 of 5,000 runs and `local-read` in 29. A test that kills
processes on one machine controls when a failure starts, and has no control over the microseconds that
decide whether a defect shows.

### 7. Election timeout: too short is far worse than too long

Simulated, 1,000 runs per setting, messages delayed 1 to 6 ticks, a crash about every 600 ticks.

![Election timeout against availability](results/figures/election_timeout.png)

| Election timeout (ticks) | Time without a leader | Terms per run | Operations completed per run |
|---|---|---|---|
| 3 | 40.0% | 482 | 388 |
| 6 | 2.8% | 11.4 | 710 |
| 10 | 2.4% | 5.5 | 703 |
| 20 | 3.3% | 4.1 | 685 |
| 40 | 5.3% | 3.6 | 664 |
| 80 | 8.6% | 3.0 | 648 |
| 160 | 15.7% | 2.9 | 597 |

A node waits between the timeout and twice the timeout before standing for election. At 3 ticks, shorter
than a message can take, nodes depose healthy leaders continuously: 482 terms in 4,000 ticks. From 6 ticks
up the system works, and availability then falls slowly as a dead leader takes longer to notice. The best
setting here, 10 ticks, is about twice the longest message delay.

### 8. The real cluster

| | |
|---|---|
| New leader after `kill -9` of the old one | 185 ms median (131 to 270 ms over 15 kills); the election timeout is 150 to 300 ms |
| Throughput, 4 clients, no fsync | 331 operations/s, median 10.7 ms |
| Throughput, 4 clients, fsync | 269 operations/s, median 13.5 ms |

These are slow, for a known reason: the server rewrites its whole state file on every change and sends
every message as its own HTTP request. The fsync is to a container's file system and says nothing about a
real disk. The server exists to show that the simulated code also runs for real, and it was not tuned.

## What did not work

- **My first draft of the follower's commit rule.** A delayed request could move the commit index
  backwards. Found by reading, fixed, and pinned by a unit test.
- **Random testing against `commit-old-term`.** Finding 4. I expected five nodes and more partitions to be
  enough. They were not.
- **Process-level fault injection as a way to find defects.** Finding 6.
- **Status 421 for "not the leader".** 421 Misdirected Request describes the situation exactly, and
  `fetch()` in Node silently resends a request that gets a 421. Every redirected request from the
  TypeScript client arrived twice, which the client's tests caught by counting requests on a fake server.
  The server now answers 409.
- **A checker test with 40 overlapping writes.** The search is exponential in the number of operations
  that overlap on one key, and 40 was far beyond it. The test now uses 14 and the limitation is stated.
- **Retrying every failed request in the clients.** A compare-and-set that gets no answer may have been
  applied; sent again, it reports failure for a change the client itself made. Both clients retry only
  puts and gets.

## Limitations

- **No log compaction, snapshots or membership changes.** The log grows without bound.
- **Reads go through the log.** Correct and slow. Leases or read-index are not implemented.
- **Retries are not deduplicated by the server.** A put sent twice is applied twice. That is harmless for
  the final value and means a retried put can overwrite a later write by another client. A production
  store attaches a client id and sequence number and applies each command once.
- **The server is unoptimised**: whole-file persistence, one HTTP request per message, no batching.
- **Simulation is not proof.** 30,000 clean runs did not find `commit-old-term`; some other defect could
  be hiding the same way. Model checking (for example TLA+) explores interleavings exhaustively for small
  configurations and was not done.
- **The simulator's faults are independent and random.** It has no notion of clock skew, slow disks, or a
  node that is alive and answering very slowly.
- **The checker is exponential** in the number of concurrent operations per key. It is given a limit on
  search states and answers "unknown" beyond it; no history in these experiments hit the limit.
- **Histories are short**: about 45 operations per simulated run. Longer runs would catch slow-burning
  inconsistencies more often and cost more to check.
- **The checker models one register per key.** It does not model transactions or multi-key operations.
- **The Java client accepts only text that needs no JSON escaping.**
- **Each experiment was run once.** Simulated results are exactly repeatable; real-cluster timings are not.

## What was not run

- The GitHub Actions workflow.
- Any real network, and any machine other than this one. All "real cluster" results are three processes
  on localhost.
- Jepsen, Porcupine or Knossos, for comparison with the checker here.
- TLA+ or any other model checker.
- Clusters larger than five nodes; runs longer than 8,000 ticks or 20 seconds.
- A real disk under fsync.
- macOS and Windows.
- The TypeScript client is not type-checked (Node runs it by stripping types).

## Reproducing the numbers

```bash
make build
python experiments/run_all.py     # about eight minutes; writes results/*.json
python scripts/report.py          # redraws results/figures/*.png
```

| File | Experiment | Findings |
|---|---|---|
| `results/checkers.json` | `experiments/exp_checkers.py` | 2 |
| `results/detection.json` | `experiments/exp_detection.py` | 1, 3, 4, 5 |
| `results/election.json` | `experiments/exp_election.py` | 7 |
| `results/real.json` | `experiments/exp_real.py` | 6, 8 |

Every simulated number is a function of the seeds and will come out the same. To look at one run:
`build/raftsim -seeds 90:90 -bug local-read -history one.tsv`.

## Layout

```text
go/raft/           the algorithm; unit tests; the Figure 8 script
go/sim/            deterministic simulator
go/cmd/raftsim/    run many seeds, write histories and statistics
go/cmd/kvnode/     real server
checker/           Rust linearizability checker (library and command-line tool)
pycheck/           Python: reference checker, history generator, real-cluster harness, campaign runner
sdk/typescript/    TypeScript client
sdk/java/          Java client
sql/               schema.sql, analysis.sql
tests/             pytest: checkers, simulation and SQL, real cluster
experiments/       one script per experiment
scripts/           report.py (figures), demo.sh
results/           JSON written by the experiments, figures
docs/              design, the nine defects, history format
```

## Testing

`make test` runs all of it.

| Suite | Tests | What it covers |
|---|---|---|
| Go (`go test`) | 19 | Elections, replication, majorities, vote rules, log repair, commit rules, restart; Figure 8 with and without the defect; simulator determinism and 400 seeded runs |
| Rust (`cargo test`) | 12 | Stale reads, concurrent reads and writes, compare-and-set, unknown outcomes, independent keys, memoisation, the state limit, bad input |
| TypeScript (`node --test`) | 7 | Redirects, no leader, what is retried and what is not, refused connections |
| Java (main-based) | 8 | The same, against the JDK's HTTP server |
| Python (`pytest`) | 22 | Reference checker; Rust against reference on 2,000 histories; simulator and checker through their command lines; SQL reports; a real cluster: operations, redirects, both other clients, leader kill, full restart, minority, history under kills |
| **Total** | **68** | |

## References

- Ongaro, Ousterhout. *In Search of an Understandable Consensus Algorithm.* USENIX ATC 2014. Figure 8 is in section 5.4.2.
- Herlihy, Wing. *Linearizability: A Correctness Condition for Concurrent Objects.* TOPLAS 1990.
- Wing, Gong. *Testing and Verifying Concurrent Objects.* JPDC 1993.
- Lowe. *Testing for Linearizability.* Concurrency and Computation, 2017.
- Kingsbury. *Jepsen* analyses, jepsen.io. The treatment of operations with unknown outcomes follows them.
- FoundationDB. *Testing Distributed Systems with Deterministic Simulation.* Strange Loop 2014.

## License

MIT
