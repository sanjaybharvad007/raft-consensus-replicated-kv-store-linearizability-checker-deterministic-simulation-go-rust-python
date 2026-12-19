"""The simulator and the checker through their command lines, and the SQL reports on what they produce."""
import subprocess

import pytest

from pycheck import analysis
from conftest import ROOT

SIM = str(ROOT / "build" / "raftsim")


def test_same_seeds_same_bytes(tmp_path):
    for name in ("a", "b"):
        subprocess.run([SIM, "-seeds", "1:20", "-history", str(tmp_path / f"{name}.tsv"), "-stats", str(tmp_path / f"{name}.ndjson")], check=True, capture_output=True)
    assert (tmp_path / "a.tsv").read_bytes() == (tmp_path / "b.tsv").read_bytes()
    assert (tmp_path / "a.ndjson").read_bytes() == (tmp_path / "b.ndjson").read_bytes()
    assert len((tmp_path / "a.ndjson").read_text().splitlines()) == 20


def test_bad_arguments():
    assert subprocess.run([SIM, "-bug", "no-such-bug"], capture_output=True).returncode == 2
    assert subprocess.run([SIM, "-seeds", "5"], capture_output=True).returncode == 2
    assert subprocess.run([str(ROOT / "build" / "lincheck")], capture_output=True).returncode == 2


@pytest.fixture(scope="module")
def con():
    c = analysis.connect()
    analysis.campaign(c, "correct", "1:400")
    analysis.campaign(c, "no-quorum", "1:200", bug="commit-no-quorum")
    analysis.campaign(c, "local-read", "1:600", bug="local-read")
    analysis.campaign(c, "calm", "1:50", drop=0, dup=0, crash_every=0, partition_every=0)
    return c


def test_correct_algorithm_passes_both_detectors(con):
    row = next(r for r in analysis.run(con, "detection") if r["campaign"] == "correct")
    assert (row["runs"], row["by_invariant"], row["by_checker"], row["undecided"], row["first_seed_caught"]) == (400, 0, 0, 0, None)


def test_a_gross_defect_is_caught_by_both(con):
    row = next(r for r in analysis.run(con, "detection") if r["campaign"] == "no-quorum")
    assert row["by_invariant"] > 100 and row["by_checker"] > 5 and row["by_either"] >= row["by_invariant"]
    kinds = {r["invariant"].strip() for r in analysis.run(con, "invariants_broken") if r["campaign"] == "no-quorum"}
    assert kinds <= {"state machine safety", "election safety"} and kinds
