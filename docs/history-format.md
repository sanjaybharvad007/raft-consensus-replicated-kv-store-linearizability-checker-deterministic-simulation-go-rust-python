# History format

A history is a text file with one operation per line and ten tab-separated fields. An empty field is
written as `-`. Lines starting with `#` are ignored.

| # | Field | |
|---|---|---|
| 1 | run | histories of different runs can share a file; each run is checked separately |
| 2 | id | unique within the run |
| 3 | client | |
| 4 | op | `put`, `get` or `cas` |
| 5 | key | |
| 6 | value | put: the value written; cas: the new value |
| 7 | expect | cas: the value the key must hold |
| 8 | invoke | when the client sent the operation |
| 9 | return | when the client got the answer; `-1` if it never did |
| 10 | result | put: `ok`; get: the value read (`-` for a key never written); cas: `ok` or `fail` |

`invoke` and `return` are positions on one clock shared by all clients. They must be distinct, and if one
operation's answer arrived before another was sent, its `return` must be the smaller number. The simulator
uses a counter; the harness for real clusters uses a counter behind a lock.

An operation with return `-1` may have taken effect at any time after its invocation, or never.

An operation that a node refused because it was not the leader is not in the history at all: it certainly
did not happen.

```text
1	1	0	put	k0	1	-	1	2	ok
1	2	1	cas	k0	2	1	3	-1	-
1	3	0	get	k0	-	-	4	5	2
```

Here the compare-and-set never returned, and the read that follows shows it took effect.
