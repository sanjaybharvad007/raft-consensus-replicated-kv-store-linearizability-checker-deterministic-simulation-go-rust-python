// node src/cli.ts NODES put KEY VALUE | get KEY | cas KEY EXPECT VALUE      (NODES: host:port,host:port,...)
import { RaftClient } from "./client.ts";

const [nodes, op, key, a, b] = process.argv.slice(2);
const kv = new RaftClient((nodes ?? "").split(",").filter(Boolean));
try {
  if (op === "put") {
    await kv.put(key, a);
    console.log("ok");
  } else if (op === "get") console.log(await kv.get(key));
  else if (op === "cas") console.log((await kv.cas(key, a, b)) ? "ok" : "fail");
  else {
    console.error("usage: cli.ts NODES put KEY VALUE | get KEY | cas KEY EXPECT VALUE");
    process.exit(2);
  }
} catch (err) {
  console.error(String(err));
  process.exit(1);
}
