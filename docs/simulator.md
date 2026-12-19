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
