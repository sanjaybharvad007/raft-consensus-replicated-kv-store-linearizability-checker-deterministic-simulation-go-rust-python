"""Random small histories for comparing the two checkers.

Half are produced by actually running operations against a register at random instants inside their
intervals, so they are linearizable by construction; the other half then have one result altered, which
usually (not always) makes them non-linearizable. Neither checker is told which is which.
"""
import random


def generate(rng: random.Random, max_ops: int = 7, keys: int = 1) -> list:
    n = rng.randint(1, max_ops)
    events = []
    for i in range(n):
        start = rng.uniform(0, 10)
        events.append({"i": i, "start": start, "end": start + rng.uniform(0.1, 6), "key": f"k{rng.randrange(keys)}"})
    for e in events:
        e["at"] = rng.uniform(e["start"], e["end"])                       # the instant the operation takes effect
    state, ops = {}, {}
    for e in sorted(events, key=lambda e: e["at"]):
        kind = rng.choice(["put", "get", "cas"])
        value, expect, current = str(rng.randint(1, 3)), str(rng.randint(1, 3)), state.get(e["key"], "")
        if kind == "put":
            state[e["key"]], result, expect = value, "ok", ""
        elif kind == "get":
            result, value, expect = current, "", ""
        else:
            result = "ok" if current == expect else "fail"
            if result == "ok":
                state[e["key"]] = value
        ops[e["i"]] = {"op": kind, "key": e["key"], "value": value, "expect": expect, "result": result}
    # Turn real-valued times into distinct integers.
    stamps = sorted([(e["start"], e["i"], "invoke") for e in events] + [(e["end"], e["i"], "return") for e in events])
    times = {(i, which): t + 1 for t, (_, i, which) in enumerate(stamps)}
    out = []
    for e in events:
        o = ops[e["i"]]
        out.append({"run": 1, "id": e["i"] + 1, "client": e["i"], **o, "invoke": times[(e["i"], "invoke")], "return": times[(e["i"], "return")]})
    for o in out:
        if rng.random() < 0.15:                                             # the client never heard back
            o["return"], o["result"] = -1, ""
    if rng.random() < 0.5:                                                  # corrupt one result
        done = [o for o in out if o["return"] >= 0 and o["op"] != "put"]
        if done:
            o = rng.choice(done)
            o["result"] = ({"ok": "fail", "fail": "ok"}[o["result"]] if o["op"] == "cas" else rng.choice([v for v in ["", "1", "2", "3"] if v != o["result"]]))
    return sorted(out, key=lambda o: o["invoke"])
