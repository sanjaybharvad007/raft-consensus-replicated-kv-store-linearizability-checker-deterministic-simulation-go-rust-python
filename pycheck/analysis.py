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


def campaign(con, name: str, seeds: str, bug: str = "", check: bool = True, **flags) -> None:
    """Simulate the seeds, check every history, and add both to the database under `name`.

    flags are raftsim options with underscores, for example crash_every=0.
    """
    d = pathlib.Path(tempfile.mkdtemp(prefix="raftsim-"))
    args = [str(ROOT / "build" / "raftsim"), "-seeds", seeds, "-bug", bug, "-stats", str(d / "stats.ndjson"), "-history", str(d / "history.tsv")]
    for key, value in flags.items():
        args += [f"-{key.replace('_', '-')}", str(value)]
    subprocess.run(args, check=True, capture_output=True)
    con.execute("""INSERT INTO runs SELECT run, bug, ticks, elections, max_term, crashes, partitions, messages_sent, messages_dropped, ops_completed, ops_unknown,
                   ops_rejected, leaderless_ticks, committed, invariant, invariant_tick, ? FROM read_json(?, format='newline_delimited',
                   columns={run:'BIGINT', bug:'VARCHAR', ticks:'INTEGER', elections:'INTEGER', max_term:'INTEGER', crashes:'INTEGER', partitions:'INTEGER', messages_sent:'BIGINT',
                   messages_dropped:'BIGINT', ops_completed:'INTEGER', ops_unknown:'INTEGER', ops_rejected:'INTEGER', leaderless_ticks:'INTEGER', committed:'INTEGER',
                   invariant:'VARCHAR', invariant_tick:'INTEGER'})""", [name, str(d / "stats.ndjson")])
    if check:
        out = subprocess.run([str(ROOT / "build" / "lincheck"), str(d / "history.tsv")], capture_output=True, text=True)
        if out.returncode == 2:
            raise RuntimeError(out.stderr)
        (d / "verdicts.tsv").write_text(out.stdout)
        if out.stdout:
            con.execute("""INSERT INTO verdicts SELECT run, verdict, ops, key, stuck_op, ? FROM read_csv(?, delim='\t', header=false,
                           columns={run:'BIGINT', verdict:'VARCHAR', ops:'INTEGER', key:'VARCHAR', stuck_op:'VARCHAR'})""", [name, str(d / "verdicts.tsv")])
        # A run in which no operation was accepted has no history, and an empty history is linearizable.
        con.execute("INSERT INTO verdicts SELECT run, 'linearizable', 0, '-', '-', campaign FROM runs r WHERE campaign = ? AND NOT EXISTS (SELECT 1 FROM verdicts v WHERE v.run = r.run AND v.campaign = r.campaign)", [name])


def run(con, name: str) -> list:
    cur = con.execute(queries()[name])
    cols = [d[0] for d in cur.description]
    return [dict(zip(cols, row)) for row in cur.fetchall()]
