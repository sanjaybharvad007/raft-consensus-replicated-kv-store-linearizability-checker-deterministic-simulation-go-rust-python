"""A real cluster of kvnode processes, real clients, and real failures (kill -9, freeze)."""
import http.client
import json
import pathlib
import signal
import socket
import subprocess
import tempfile
import threading
import time

ROOT = pathlib.Path(__file__).resolve().parents[1]


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Cluster:
    def __init__(self, nodes: int = 3, fsync: bool = True, bug: str = "", tick_ms: int = 10, election: int = 15, heartbeat: int = 3):
        self.n, self.fsync, self.bug, self.tick_ms, self.election, self.heartbeat = nodes, fsync, bug, tick_ms, election, heartbeat
        self.ports = [free_port() for _ in range(nodes)]
        self.dir = pathlib.Path(tempfile.mkdtemp(prefix="raftkv-"))
        self.processes = [None] * nodes

    @property
    def addresses(self) -> list:
        return [f"127.0.0.1:{p}" for p in self.ports]

    def start_node(self, i: int) -> None:
        binary = ROOT / "build" / "kvnode"
        if not binary.exists():
            raise OSError(f"{binary} not found: run `make build` first")
        peers = ",".join(f"{k}=127.0.0.1:{p}" for k, p in enumerate(self.ports))
        args = [str(binary), "-id", str(i), "-peers", peers, "-data", str(self.dir / f"n{i}"), "-tick-ms", str(self.tick_ms), "-election", str(self.election),
                "-heartbeat", str(self.heartbeat), f"-fsync={'true' if self.fsync else 'false'}", "-bug", self.bug]
        self.processes[i] = subprocess.Popen(args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    def start(self) -> "Cluster":
        for i in range(self.n):
            self.start_node(i)
        self.wait_for_leader()
        return self
