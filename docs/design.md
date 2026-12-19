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
