# Changelog

## 1.0.0

- Raft as a deterministic state machine in Go: elections, replication, commitment, nine switchable defects.
- Deterministic simulator: message loss, delay, duplication, partitions, crashes; clients; internal invariants.
- Linearizability checker in Rust; brute-force reference checker in Python; the two compared on generated histories.
- Real server over HTTP with atomic persistence; harness that kills and freezes real processes.
- TypeScript and Java clients with leader discovery and safe retry rules.
- SQL reports on DuckDB over simulation campaigns.
- Four experiments with results and figures.
