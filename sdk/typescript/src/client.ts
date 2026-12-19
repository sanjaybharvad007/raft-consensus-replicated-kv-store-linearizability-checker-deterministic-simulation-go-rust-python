// Client for the replicated key-value store.
//
//   const kv = new RaftClient(["127.0.0.1:7000", "127.0.0.1:7001", "127.0.0.1:7002"]);   // node 0, node 1, node 2: in id order
//   await kv.put("a", "1");
//   await kv.cas("a", "1", "2");     // true
//   await kv.get("a");               // "2"
//
// The client finds the leader by following the hint in a 409 answer. (The server first answered 421
// Misdirected Request, which describes the situation exactly. fetch() resends a request by itself when it
// gets a 421, so every redirect was delivered twice. 409 has no such behaviour attached.) The part that needs care is what to
// do when a request gets no answer: the command may or may not have been applied. Sending a put or a get
// again is harmless. Sending a compare-and-set again is not: if the first one was applied, the second
// fails and the caller is told "the value was not what you expected" about a change it made itself. So
// puts and gets are retried, and a compare-and-set with no answer raises UnknownOutcomeError.

export class UnknownOutcomeError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "UnknownOutcomeError";
  }
}

export class NoLeaderError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "NoLeaderError";
  }
}

export interface Options {
  /** How many requests one operation may make, redirects and retries together. Default 20. */
  maxAttempts?: number;
  /** Wait between attempts when no leader is known. Default 50 ms. */
  backoffMs?: number;
  requestTimeoutMs?: number;
  fetch?: typeof fetch;
  sleep?: (ms: number) => Promise<void>;
}

type Outcome = { kind: "ok"; result: string } | { kind: "redirect"; leader: number } | { kind: "unknown" } | { kind: "refused" };

export class RaftClient {
  private readonly nodes: string[];
  private readonly options: Options;
  private target = 0;
  private nextId = 1;
  /** Requests sent, for tests and curiosity. */
  requests = 0;

  constructor(nodes: string[], options: Options = {}) {
    if (nodes.length === 0) throw new Error("at least one node address is needed");
    this.nodes = nodes;
    this.options = options;
  }

  private async send(node: number, body: object): Promise<Outcome> {
    this.requests++;
    const doFetch = this.options.fetch ?? fetch;
    try {
      const response = await doFetch(`http://${this.nodes[node]}/kv`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(this.options.requestTimeoutMs ?? 4000),
      });
      if (response.status === 200) return { kind: "ok", result: ((await response.json()) as { result: string }).result };
      if (response.status === 409) return { kind: "redirect", leader: ((await response.json()) as { leader: number }).leader };
      if (response.status === 400) throw new Error(`the server rejected the request: ${await response.text()}`);
      return { kind: "unknown" };
    } catch (err) {
      if (err instanceof Error && err.message.startsWith("the server rejected")) throw err;
      // A connection that was refused never delivered the request. Anything else may have.
      const code = (err as { cause?: { code?: string } }).cause?.code;
      return code === "ECONNREFUSED" ? { kind: "refused" } : { kind: "unknown" };
    }
  }

  private async run(command: { op: string; key: string; value?: string; expect?: string }, idempotent: boolean): Promise<string> {
    const sleep = this.options.sleep ?? ((ms: number) => new Promise<void>((r) => setTimeout(r, ms)));
    const body = { ...command, id: this.nextId++ };
    for (let attempt = 0; attempt < (this.options.maxAttempts ?? 20); attempt++) {
      const outcome = await this.send(this.target, body);
      if (outcome.kind === "ok") return outcome.result;
      if (outcome.kind === "redirect" && outcome.leader >= 0 && outcome.leader < this.nodes.length && outcome.leader !== this.target) {
        this.target = outcome.leader;
        continue;
      }
      if (outcome.kind === "unknown" && !idempotent) {
        throw new UnknownOutcomeError(`${command.op} ${command.key}: no answer; it may or may not have been applied`);
      }
      this.target = (this.target + 1) % this.nodes.length; // no leader known, or this node is gone: try the next
      await sleep(this.options.backoffMs ?? 50);
    }
    throw new NoLeaderError(`${command.op} ${command.key}: no leader answered`);
  }

  async put(key: string, value: string): Promise<void> {
    await this.run({ op: "put", key, value }, true);
  }

  /** The value, or the empty string if the key was never written. */
  async get(key: string): Promise<string> {
    return this.run({ op: "get", key }, true);
  }

  /** Sets the key to `value` if it currently holds `expect`. Returns whether it did. */
  async cas(key: string, expect: string, value: string): Promise<boolean> {
    return (await this.run({ op: "cas", key, expect, value }, false)) === "ok";
  }
}
