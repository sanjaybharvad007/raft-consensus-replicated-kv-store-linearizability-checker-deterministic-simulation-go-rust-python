# The simulator

## A run

`sim.Run(options)` builds a cluster and advances it one tick at a time. In each tick:

1. **Failures.** Crashed nodes whose time is up restart from their persistent state. With the configured
   probabilities, a random node crashes, or the network splits into two random groups, or a split heals.
2. **Delivery.** Everything due at this tick is delivered: messages between nodes (unless the receiver is
   down or on the other side of a split), client requests, and replies to clients.
3. **Clocks.** Every live node gets one tick.
4. **Collection.** For every live node: store its persistent state if it changed, put its outgoing
   messages on the wire, and answer the clients whose commands it applied. The invariants are checked here.
5. **Clients.** Idle clients may start an operation; waiting clients may give up.

A message put on the wire is lost with the drop probability, delivered twice with the duplication
probability, and otherwise arrives 1 to `MaxDelay` ticks later. Since delays are drawn independently,
messages overtake each other.

## Options

| Flag of `raftsim` | Default | |
|---|---|---|
| `-nodes` | 3 | |
| `-clients` | 4 | |
| `-keys` | 2 | fewer keys means more overlapping operations per key, which is harder on the store and on the checker |
| `-ticks` | 3000 | length of a run |
| `-ops` | 60 | operations issued per run, counting those refused by non-leaders |
| `-election` | 20 | a node waits between this and twice this before standing |
| `-heartbeat` | 4 | |
| `-delay` | 6 | longest message delay |
| `-drop` | 5 | percent of messages lost |
| `-dup` | 3 | percent delivered twice |
| `-crash-every` | 400 | mean ticks between crashes; 0 for none |
| `-crash-for` | 120 | mean ticks a node stays down |
| `-partition-every` | 500 | mean ticks between partitions; 0 for none |
| `-partition-for` | 150 | mean ticks a partition lasts |
| `-bug` | none | see [bugs.md](bugs.md) |

## What a crash means

A crashed node loses everything except its persistent state as last stored in step 4. With the
`forget-vote` and `volatile-log` defects, part of that is thrown away too. Requests the node had accepted
and not yet answered are never answered; their clients time out and record an unknown outcome.

## Statistics

One JSON line per run: elections, highest term, crashes, partitions, messages sent and dropped,
operations completed, unknown and refused, ticks without any live leader, entries committed, and the
first invariant broken, if any.
