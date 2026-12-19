"""Run simulation campaigns and load their results into DuckDB."""
import pathlib
import re
import subprocess
import tempfile

import duckdb

ROOT = pathlib.Path(__file__).resolve().parents[1]


def queries() -> dict:
    parts = re.split(r"^-- name: (\w+)\s*$", (ROOT / "sql" / "analysis.sql").read_text(), flags=re.M)
    return {name: body.strip() for name, body in zip(parts[1::2], parts[2::2])}


def connect() -> duckdb.DuckDBPyConnection:
    con = duckdb.connect()
    con.execute((ROOT / "sql" / "schema.sql").read_text())
    return con
