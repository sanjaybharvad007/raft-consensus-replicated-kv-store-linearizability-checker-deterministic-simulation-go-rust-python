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

    def kill(self, i: int) -> None:
        """kill -9: no chance to flush anything."""
        p = self.processes[i]
        if p and p.poll() is None:
            p.kill()
            p.wait()
        self.processes[i] = None

    def freeze(self, i: int) -> None:
        self.processes[i].send_signal(signal.SIGSTOP)

    def thaw(self, i: int) -> None:
        self.processes[i].send_signal(signal.SIGCONT)

    def stop(self) -> None:
        for i in range(self.n):
            if self.processes[i] and self.processes[i].poll() is None:
                self.processes[i].send_signal(signal.SIGCONT)
            self.kill(i)

    def __enter__(self):
        try:
            return self.start()
        except BaseException:
            self.stop()
            raise

    def __exit__(self, *exc):
        self.stop()

    def status(self, i: int):
        try:
            conn = http.client.HTTPConnection("127.0.0.1", self.ports[i], timeout=0.5)
            conn.request("GET", "/status")
            out = json.loads(conn.getresponse().read())
            conn.close()
            return out
        except (OSError, http.client.HTTPException, ValueError):
            return None

    def leader(self):
        """The node that says it leads the highest term, or None."""
        best = None
        for i in range(self.n):
            s = self.status(i)
            if s and s["role"] == "leader" and (best is None or s["term"] > best["term"]):
                best = s
        return best["id"] if best else None

    def wait_for_leader(self, timeout: float = 10.0, not_node: int = None) -> int:
        deadline = time.time() + timeout
        while time.time() < deadline:
            leader = self.leader()
            if leader is not None and leader != not_node:
                return leader
            time.sleep(0.01)
        raise TimeoutError("no leader")


def call(port: int, cmd: dict, timeout: float = 4.0) -> tuple:
    """One request to one node: ("ok", result), ("redirect", leader id) or ("unknown", None)."""
    try:
        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=timeout)
        conn.request("POST", "/kv", json.dumps(cmd), {"Content-Type": "application/json"})
        resp = conn.getresponse()
        body = resp.read()
        conn.close()
        if resp.status == 200:
            return "ok", json.loads(body)["result"]
        if resp.status == 409:
            return "redirect", json.loads(body)["leader"]
        return "unknown", None
    except ConnectionRefusedError:
        return "redirect", -1                 # nothing is listening: the request was certainly not taken
    except (OSError, http.client.HTTPException, ValueError):
        return "unknown", None


class Recorder:
    """Collects a history from concurrent client threads. Times are a shared counter, so they are unique and
    an operation that returned before another was invoked always has the smaller number."""

    def __init__(self, run: int = 1):
        self.run, self.lock, self.clock, self.next_id, self.ops = run, threading.Lock(), 0, 0, []

    def invoke(self, client: int, cmd: dict) -> dict:
        with self.lock:
            self.clock += 1
            self.next_id += 1
            op = {"run": self.run, "id": self.next_id, "client": client, "op": cmd["op"], "key": cmd["key"], "value": cmd.get("value", ""), "expect": cmd.get("expect", ""),
                  "invoke": self.clock, "return": -1, "result": "", "wall": time.perf_counter()}
            self.ops.append(op)
            return op

    def complete(self, op: dict, result: str) -> None:
        with self.lock:
            self.clock += 1
            op["return"], op["result"], op["wall_end"] = self.clock, result, time.perf_counter()
