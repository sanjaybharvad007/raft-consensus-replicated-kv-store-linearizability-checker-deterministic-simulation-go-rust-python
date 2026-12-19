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
