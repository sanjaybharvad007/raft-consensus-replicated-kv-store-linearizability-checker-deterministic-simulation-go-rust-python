"""The brute-force reference checker by itself, and against the Rust checker."""
import random

from pycheck import cluster, histories, reference


def h(*rows):
    """rows: (id, op, value, expect, invoke, return, result) on key k."""
    return [{"run": 1, "id": r[0], "client": 0, "op": r[1], "key": "k", "value": r[2], "expect": r[3], "invoke": r[4], "return": r[5], "result": r[6]} for r in rows]


def test_reference_on_cases_small_enough_to_check_by_eye():
    assert reference.is_linearizable(h((1, "put", "1", "", 1, 2, "ok"), (2, "get", "", "", 3, 4, "1")))
    assert not reference.is_linearizable(h((1, "put", "1", "", 1, 2, "ok"), (2, "put", "2", "", 3, 4, "ok"), (3, "get", "", "", 5, 6, "1")))
    assert reference.is_linearizable(h((1, "put", "1", "", 1, 2, "ok"), (2, "put", "2", "", 3, 10, "ok"), (3, "get", "", "", 4, 5, "1")))
    assert not reference.is_linearizable(h((1, "put", "1", "", 1, 2, "ok"), (2, "cas", "2", "1", 3, 10, "ok"), (3, "cas", "3", "1", 4, 9, "ok")))
    assert reference.is_linearizable(h((1, "get", "", "", 1, 2, "")))
