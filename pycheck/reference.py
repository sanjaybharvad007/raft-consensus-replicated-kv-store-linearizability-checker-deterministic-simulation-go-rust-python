"""A linearizability checker written to be obviously right, not fast.

For each key it tries every order of the operations (and, for operations whose outcome is unknown, every
choice of whether they happened at all), and accepts if some order respects real time and gives every
client the result it saw. It is factorial in the number of operations per key, so it is only usable on
small histories. Its purpose is to be compared with the Rust checker on thousands of them.
"""
import itertools


def parse(text: str) -> list:
    ops = []
    for line in text.splitlines():
        if not line or line.startswith("#"):
            continue
        run, op_id, client, op, key, value, expect, invoke, ret, result = line.split("\t")
        clean = lambda s: "" if s == "-" else s
        ops.append({"run": int(run), "id": int(op_id), "client": int(client), "op": op, "key": key, "value": clean(value), "expect": clean(expect),
                    "invoke": int(invoke), "return": int(ret), "result": clean(result)})
    return ops


def to_tsv(ops: list) -> str:
    dash = lambda s: s if s != "" else "-"
    return "".join(f"{o['run']}\t{o['id']}\t{o['client']}\t{o['op']}\t{o['key']}\t{dash(o['value'])}\t{dash(o['expect'])}\t{o['invoke']}\t{o['return']}\t{dash(o['result'])}\n" for o in ops)


def sequence_is_valid(sequence) -> bool:
    """Run the operations one after another on a register and compare each result with what the client saw."""
    state = ""
    for op in sequence:
        done = op["return"] >= 0
        if op["op"] == "put":
            state = op["value"]
        elif op["op"] == "get":
            if done and op["result"] != state:
                return False
        else:
            matched = state == op["expect"]
            if done and (op["result"] == "ok") != matched:
                return False
            if matched:
                state = op["value"]
    return True
