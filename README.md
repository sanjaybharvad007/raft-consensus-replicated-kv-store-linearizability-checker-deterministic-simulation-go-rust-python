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
