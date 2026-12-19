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


def test_reference_treats_an_unknown_outcome_as_maybe():
    base = [(1, "put", "1", "", 1, 2, "ok"), (2, "put", "2", "", 3, -1, "")]
    assert reference.is_linearizable(h(*base, (3, "get", "", "", 10, 11, "1")))
    assert reference.is_linearizable(h(*base, (3, "get", "", "", 10, 11, "2")))
    assert not reference.is_linearizable(h(*base, (3, "get", "", "", 10, 11, "3")))
    assert not reference.is_linearizable(h((1, "put", "1", "", 1, 2, "ok"), (3, "get", "", "", 3, 4, "2"), (2, "put", "2", "", 5, -1, "")))


def test_tsv_round_trip():
    ops = h((1, "cas", "2", "1", 3, -1, ""), (2, "get", "", "", 4, 5, ""))
    assert reference.parse(reference.to_tsv(ops)) == ops
    assert reference.to_tsv(ops).splitlines()[0] == "1\t1\t0\tcas\tk\t2\t1\t3\t-1\t-"


def test_generator_makes_both_kinds_and_is_repeatable():
    a = [histories.generate(random.Random(5)) for _ in range(3)]
    b = [histories.generate(random.Random(5)) for _ in range(3)]
    assert a == b
    rng = random.Random(1)
    verdicts = [reference.is_linearizable(histories.generate(rng)) for _ in range(300)]
    assert 60 < sum(verdicts) < 270


def test_rust_checker_agrees_with_the_reference_on_generated_histories():
    rng = random.Random(7)
    all_ops, expected = [], {}
    for run in range(2000):
        ops = histories.generate(rng, max_ops=7, keys=rng.choice([1, 1, 2]))
        for o in ops:
            o["run"] = run
        all_ops += ops
        expected[run] = reference.is_linearizable(ops)
    got = {int(row[0]): row[1] == "linearizable" for row in cluster.check(all_ops)}
    assert got == expected
    assert 400 < sum(expected.values()) < 1800


def test_rust_checker_names_the_operation_that_cannot_be_placed():
    rows = cluster.check(h((1, "put", "1", "", 1, 2, "ok"), (2, "put", "2", "", 3, 4, "ok"), (3, "get", "", "", 5, 6, "1")))
    assert rows == [("1", "violation", "3", "k", "3")]
