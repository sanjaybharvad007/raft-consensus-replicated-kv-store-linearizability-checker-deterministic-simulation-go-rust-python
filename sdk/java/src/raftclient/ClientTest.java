package raftclient;

import com.sun.net.httpserver.HttpServer;

import java.io.IOException;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.function.Function;

/** Tests without a framework: `java -cp build/java raftclient.ClientTest`. Exits non-zero on failure. */
public final class ClientTest {
    private static int passed = 0;
    private static final List<String> failures = new ArrayList<>();

    private interface Body {
        void run() throws Exception;
    }

    private static void test(String name, Body body) {
        try {
            body.run();
            passed++;
        } catch (Throwable t) {
            failures.add(name + ": " + t);
        }
    }

    private static void check(boolean condition, String what) {
        if (!condition) throw new AssertionError(what);
    }

    /** A fake node: answers each request with the "status body" string the function returns, and records the requests. */
    private static final class Fake implements AutoCloseable {
        final HttpServer server;
        final List<String> seen = Collections.synchronizedList(new ArrayList<>());

        Fake(Function<String, String> answer) throws IOException {
            server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
            server.createContext("/kv", exchange -> {
                String body = new String(exchange.getRequestBody().readAllBytes(), StandardCharsets.UTF_8);
                seen.add(body);
                String[] parts = answer.apply(body).split(" ", 2);
                byte[] data = parts[1].getBytes(StandardCharsets.UTF_8);
                exchange.sendResponseHeaders(Integer.parseInt(parts[0]), data.length);
                exchange.getResponseBody().write(data);
                exchange.close();
            });
            server.start();
        }

        String address() {
            return "127.0.0.1:" + server.getAddress().getPort();
        }

        @Override
        public void close() {
            server.stop(0);
        }
    }

    private static RaftClient client(String... nodes) {
        RaftClient kv = new RaftClient(List.of(nodes));
        kv.backoffMillis = 0;
        return kv;
    }

    public static void main(String[] args) {
        test("put, get and cas send the right commands and read the results", () -> {
            try (Fake node = new Fake(body -> body.contains("\"get\"") ? "200 {\"result\":\"7\"}" : body.contains("\"expect\":\"1\"") ? "200 {\"result\":\"fail\"}" : "200 {\"result\":\"ok\"}")) {
                RaftClient kv = client(node.address());
                kv.put("a", "7");
                check(kv.get("a").equals("7"), "get");
                check(kv.cas("a", "7", "8"), "cas that matches");
                check(!kv.cas("a", "1", "8"), "cas that does not match");
                check(node.seen.get(0).equals("{\"op\":\"put\",\"key\":\"a\",\"value\":\"7\",\"id\":1}"), node.seen.get(0));
                check(node.seen.get(2).equals("{\"op\":\"cas\",\"key\":\"a\",\"value\":\"8\",\"expect\":\"7\",\"id\":3}"), node.seen.get(2));
            }
        });
        test("an unwritten key reads as the empty string", () -> {
            try (Fake node = new Fake(body -> "200 {\"result\":\"\"}")) {
                check(client(node.address()).get("nothing").isEmpty(), "empty");
            }
        });
        test("a redirect is followed and the leader is remembered", () -> {
            try (Fake leader = new Fake(body -> "200 {\"result\":\"ok\"}"); Fake follower = new Fake(body -> "409 {\"leader\":1}")) {
                RaftClient kv = client(follower.address(), leader.address());
                kv.put("a", "1");
                kv.put("a", "2");
                check(follower.seen.size() == 1 && leader.seen.size() == 2, "follower " + follower.seen.size() + ", leader " + leader.seen.size());
                check(leader.seen.get(0).equals(follower.seen.get(0)), "a redirected command is sent unchanged, with its id");
            }
        });
        test("with no leader known the client tries the other nodes and then gives up", () -> {
            try (Fake a = new Fake(body -> "409 {\"leader\":-1}"); Fake b = new Fake(body -> "409 {\"leader\":-1}")) {
                RaftClient kv = client(a.address(), b.address());
                kv.maxAttempts = 6;
                try {
                    kv.get("a");
                    throw new AssertionError("no exception");
                } catch (RaftClient.NoLeaderException expected) {
                    check(a.seen.size() == 3 && b.seen.size() == 3, "attempts should alternate");
                }
            }
        });
        test("a put with no answer is sent again; a compare-and-set is not", () -> {
            int[] calls = {0};
            try (Fake node = new Fake(body -> ++calls[0] == 1 ? "504 {\"error\":\"outcome unknown\"}" : "200 {\"result\":\"ok\"}")) {
                RaftClient kv = client(node.address());
                kv.put("a", "1");
                check(calls[0] == 2, "the put should have been repeated");
                calls[0] = 0;
                try {
                    kv.cas("a", "1", "2");
                    throw new AssertionError("no exception");
                } catch (RaftClient.UnknownOutcomeException expected) {
                    check(calls[0] == 1, "the compare-and-set must not be repeated");
                }
            }
        });
        test("a node that is not listening certainly did not take the command", () -> {
            Fake dead = new Fake(body -> "200 {}");
            String gone = dead.address();
            dead.close();
            try (Fake leader = new Fake(body -> "200 {\"result\":\"ok\"}")) {
                check(client(gone, leader.address()).cas("a", "1", "2"), "the compare-and-set should move on to the live node");
            }
        });
        test("text that would need escaping is refused before anything is sent", () -> {
            try (Fake node = new Fake(body -> "200 {\"result\":\"ok\"}")) {
                RaftClient kv = client(node.address());
                for (String bad : new String[] {"a\"b", "a\\b", "a\nb"}) {
                    try {
                        kv.put("k", bad);
                        throw new AssertionError("accepted " + bad);
                    } catch (IllegalArgumentException expected) {
                        // good
                    }
                }
                check(node.seen.isEmpty() && kv.requests() == 0, "nothing should have been sent");
            }
        });
        test("a rejected request is an error and is not retried", () -> {
            try (Fake node = new Fake(body -> "400 {\"error\":\"need op and key\"}")) {
                RaftClient kv = client(node.address());
                try {
                    kv.put("", "1");
                    throw new AssertionError("no exception");
                } catch (IllegalArgumentException expected) {
                    check(node.seen.size() == 1, "sent " + node.seen.size() + " times");
                }
            }
        });

        System.out.println(passed + " passed, " + failures.size() + " failed");
        failures.forEach(f -> System.out.println("FAILED " + f));
        System.exit(failures.isEmpty() ? 0 : 1);
    }
}
