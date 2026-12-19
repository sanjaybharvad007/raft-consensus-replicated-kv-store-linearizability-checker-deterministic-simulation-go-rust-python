import { test } from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import type { AddressInfo } from "node:net";
import { NoLeaderError, RaftClient, UnknownOutcomeError } from "../src/client.ts";

type Handler = (body: any, res: http.ServerResponse, req: http.IncomingMessage) => void;

async function serve(handler: Handler): Promise<{ address: string; close: () => Promise<void>; seen: any[] }> {
  const seen: any[] = [];
  const server = http.createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      const body = JSON.parse(raw);
      seen.push(body);
      handler(body, res, req);
    });
  });
  await new Promise<void>((r) => server.listen(0, "127.0.0.1", r));
  return { address: `127.0.0.1:${(server.address() as AddressInfo).port}`, seen, close: async () => { server.closeAllConnections(); await new Promise((r) => server.close(r)); } };
}

const reply = (res: http.ServerResponse, status: number, body: object) => res.writeHead(status, { "Content-Type": "application/json" }).end(JSON.stringify(body));
const noSleep = async () => {};

test("put, get and cas send the right commands and read the results", async () => {
  const node = await serve((body, res) => reply(res, 200, { result: body.op === "get" ? "7" : body.op === "cas" && body.expect !== "7" ? "fail" : "ok" }));
  try {
    const kv = new RaftClient([node.address]);
    await kv.put("a", "7");
    assert.equal(await kv.get("a"), "7");
    assert.equal(await kv.cas("a", "7", "8"), true);
    assert.equal(await kv.cas("a", "1", "8"), false);
    assert.deepEqual(node.seen.map(({ id, ...rest }) => rest), [{ op: "put", key: "a", value: "7" }, { op: "get", key: "a" }, { op: "cas", key: "a", expect: "7", value: "8" }, { op: "cas", key: "a", expect: "1", value: "8" }]);
    assert.equal(new Set(node.seen.map((b) => b.id)).size, 4, "every operation has its own id");
  } finally {
    await node.close();
  }
});

test("a redirect is followed and the leader is remembered", async () => {
  const leader = await serve((_b, res) => reply(res, 200, { result: "ok" }));
  const follower = await serve((_b, res) => reply(res, 409, { leader: 1 }));
  try {
    const kv = new RaftClient([follower.address, leader.address], { sleep: noSleep });
    await kv.put("a", "1");
    await kv.put("a", "2");
    assert.equal(follower.seen.length, 1, "the second operation should go straight to the leader");
    assert.equal(leader.seen.length, 2);
    assert.equal(leader.seen[0].id, follower.seen[0].id, "a redirected command keeps its id");
  } finally {
    await leader.close();
    await follower.close();
  }
});

test("with no leader known the client tries the other nodes and then gives up", async () => {
  const a = await serve((_b, res) => reply(res, 409, { leader: -1 }));
  const b = await serve((_b, res) => reply(res, 409, { leader: -1 }));
  try {
    const kv = new RaftClient([a.address, b.address], { sleep: noSleep, maxAttempts: 6 });
    await assert.rejects(kv.get("a"), NoLeaderError);
    assert.equal(a.seen.length, 3);
    assert.equal(b.seen.length, 3);
  } finally {
    await a.close();
    await b.close();
  }
});

test("a put with no answer is sent again; a compare-and-set is not", async () => {
  let calls = 0;
  const node = await serve((_b, res) => (++calls === 1 ? reply(res, 504, { error: "outcome unknown" }) : reply(res, 200, { result: "ok" })));
  try {
    const kv = new RaftClient([node.address], { sleep: noSleep });
    await kv.put("a", "1");
    assert.equal(calls, 2);
    calls = 0;
    await assert.rejects(kv.cas("a", "1", "2"), UnknownOutcomeError);
    assert.equal(calls, 1, "the compare-and-set must not be repeated");
  } finally {
    await node.close();
  }
});

test("a node that is not listening certainly did not take the command, so even a compare-and-set moves on", async () => {
  const dead = await serve(() => {});
  await dead.close();
  const leader = await serve((_b, res) => reply(res, 200, { result: "ok" }));
  try {
    const kv = new RaftClient([dead.address, leader.address], { sleep: noSleep });
    assert.equal(await kv.cas("a", "1", "2"), true);
  } finally {
    await leader.close();
  }
});

test("a rejected request is an error and is not retried", async () => {
  const node = await serve((_b, res) => reply(res, 400, { error: "need op and key" }));
  try {
    const kv = new RaftClient([node.address], { sleep: noSleep });
    await assert.rejects(kv.put("", "1"), /rejected/);
    assert.equal(node.seen.length, 1);
  } finally {
    await node.close();
  }
});

test("a redirect to the same node or to a node that does not exist does not loop", async () => {
  const node = await serve((_b, res) => reply(res, 409, { leader: 5 }));
  try {
    const kv = new RaftClient([node.address], { sleep: noSleep, maxAttempts: 4 });
    await assert.rejects(kv.get("a"), NoLeaderError);
    assert.equal(kv.requests, 4);
  } finally {
    await node.close();
  }
});
