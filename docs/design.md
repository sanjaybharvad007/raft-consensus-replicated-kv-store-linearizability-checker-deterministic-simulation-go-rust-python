# Design

## One implementation, two worlds

`go/raft` contains the algorithm and nothing else: no threads, no timers, no sockets, no files. A node is
given ticks, messages and proposals, and gives back messages to send, state to persist and commands that
have been applied. Two callers drive it:

- `go/sim` runs a whole cluster in one thread from one random seed. It owns the clock, the network and the
  disks, so it can lose, delay, duplicate and reorder any message, cut the network in two, and crash any
  node between any two steps. A run of 3,000 ticks takes about a millisecond and a half and is exactly repeatable.
- `go/cmd/kvnode` is a real server. Its ticks come from a timer, its messages from HTTP, and its
  persistent state goes to a file.

What the simulator tests is therefore the code that runs in production, and not a model of it.

## Persist, then send

After every step the caller must store the node's persistent state (term, vote, log) before sending any
message the step produced. A vote that is sent and then forgotten in a crash can be given twice. An
acknowledgement that is sent for an entry not yet on disk can lead to an entry being committed and then
lost. Both callers do this in one place: `collect` in the simulator, `flush` in the server.

## What the simulator checks

Two properties, at every step, by looking inside the nodes:

- **Election safety**: no two nodes lead the same term.
- **State machine safety**: no two nodes apply different entries at the same index.

These are the properties the Raft paper proves. They are cheap to check and they catch most defects
quickly. They cannot see what clients were told.

## What the checker checks

`checker/` sees only the history: what each client asked, when, and what it was told. It decides whether
some sequential execution explains all of it. The search is described at the top of `checker/src/lib.rs`.
Its cost grows with the number of operations that overlap in time on one key, not with the length of the
history, which is why histories here use several clients and few keys.

The checker knows nothing about Raft. It would check any store with these three operations.

## Clients and unknown outcomes

When a request gets no answer, the command may or may not have been applied. Three places have to treat
this honestly:

- The history: the operation stays, with no return time, and the checker considers both possibilities.
- The clients: a put or a get is sent again; a compare-and-set is not (see the comment in
  `sdk/typescript/src/client.ts`).
- The server: if the entry at the index it proposed turns out to belong to another term, the proposal was
  overwritten, and the server answers 504 and not an error that would suggest "certainly not applied".

A request refused with 409 (not the leader) or by a closed port certainly did not happen and is retried
freely.

## What is left out

Log compaction and snapshots, membership changes, batching of client commands, read leases, and
pre-vote. The server rewrites its whole state file on every change, which is simple and correct and makes
it slow once the log is long.
