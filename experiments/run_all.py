"""Run every experiment in turn (about eight minutes on two cores). Each writes one file in results/."""
import pathlib
import subprocess
import sys

HERE = pathlib.Path(__file__).resolve().parent
for name in ("exp_checkers", "exp_detection", "exp_election", "exp_real"):
    print(f"== {name}", flush=True)
    subprocess.run([sys.executable, str(HERE / f"{name}.py")], check=True)
