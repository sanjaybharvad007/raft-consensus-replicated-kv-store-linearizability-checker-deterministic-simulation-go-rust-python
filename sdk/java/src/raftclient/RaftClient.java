package raftclient;

import java.net.ConnectException;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * Client for the replicated key-value store, on java.net.http.
 *
 * <p>It follows the leader hint in a 409 answer. A put or a get that gets no answer is sent again; a
 * compare-and-set is not, because it may already have been applied and a second attempt would then report
 * failure for a change this client made. In that case {@link UnknownOutcomeException} is thrown.
 */
public final class RaftClient {
    public static final class UnknownOutcomeException extends RuntimeException {
        private static final long serialVersionUID = 1L;

        UnknownOutcomeException(String message) {
            super(message);
        }
    }

    public static final class NoLeaderException extends RuntimeException {
        private static final long serialVersionUID = 1L;

        NoLeaderException(String message) {
            super(message);
        }
    }

    private static final Pattern RESULT = Pattern.compile("\"result\"\\s*:\\s*\"([^\"\\\\]*)\"");
    private static final Pattern LEADER = Pattern.compile("\"leader\"\\s*:\\s*(-?\\d+)");
    private static final Pattern PLAIN = Pattern.compile("[^\"\\\\\\p{Cntrl}]*");

    private final List<String> nodes;
    private final HttpClient http = HttpClient.newBuilder().version(HttpClient.Version.HTTP_1_1).connectTimeout(Duration.ofSeconds(2)).build();
    private int target = 0;
    private long nextId = 1;
    private int requests = 0;
    public int maxAttempts = 20;
    public long backoffMillis = 50;

    /** @param nodes host:port of every node, in id order: a redirect names the leader by id. */
    public RaftClient(List<String> nodes) {
        if (nodes.isEmpty()) throw new IllegalArgumentException("at least one node address is needed");
        this.nodes = List.copyOf(nodes);
    }

    /** Requests sent so far. */
    public int requests() {
        return requests;
    }

    private static String quoted(String s) {
        // Keys and values are restricted to text that needs no escaping, so that no JSON library is needed.
        if (!PLAIN.matcher(s).matches()) throw new IllegalArgumentException("quotes, backslashes and control characters are not supported: " + s);
        return "\"" + s + "\"";
    }

    private String run(String op, String key, String value, String expect, boolean idempotent) {
        StringBuilder body = new StringBuilder("{\"op\":\"" + op + "\",\"key\":" + quoted(key));
        if (value != null) body.append(",\"value\":").append(quoted(value));
        if (expect != null) body.append(",\"expect\":").append(quoted(expect));
        body.append(",\"id\":").append(nextId++).append("}");
        for (int attempt = 0; attempt < maxAttempts; attempt++) {
            HttpRequest request = HttpRequest.newBuilder(URI.create("http://" + nodes.get(target) + "/kv")).timeout(Duration.ofSeconds(4))
                    .header("Content-Type", "application/json").POST(HttpRequest.BodyPublishers.ofString(body.toString())).build();
            requests++;
            boolean certainlyNotApplied = false;
            try {
                HttpResponse<String> response = http.send(request, HttpResponse.BodyHandlers.ofString());
                if (response.statusCode() == 200) {
                    Matcher m = RESULT.matcher(response.body());
                    if (!m.find()) throw new IllegalStateException("unreadable answer: " + response.body());
                    return m.group(1);
                }
                if (response.statusCode() == 400) throw new IllegalArgumentException("the server rejected the request: " + response.body().strip());
                if (response.statusCode() == 409) {
                    certainlyNotApplied = true;
                    Matcher m = LEADER.matcher(response.body());
                    int leader = m.find() ? Integer.parseInt(m.group(1)) : -1;
                    if (leader >= 0 && leader < nodes.size() && leader != target) {
                        target = leader;
                        continue;
                    }
                }
            } catch (ConnectException e) {
                certainlyNotApplied = true; // nothing was listening: the request was never delivered
            } catch (java.io.IOException e) {
                // sent, and no answer: unknown
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new UnknownOutcomeException("interrupted");
            }
            if (!certainlyNotApplied && !idempotent) {
                throw new UnknownOutcomeException(op + " " + key + ": no answer; it may or may not have been applied");
            }
            target = (target + 1) % nodes.size();
            try {
                Thread.sleep(backoffMillis);
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
            }
        }
        throw new NoLeaderException(op + " " + key + ": no leader answered");
    }

    public void put(String key, String value) {
        run("put", key, value, null, true);
    }

    /** The value, or the empty string if the key was never written. */
    public String get(String key) {
        return run("get", key, null, null, true);
    }

    /** Sets the key to value if it currently holds expect. Returns whether it did. */
    public boolean cas(String key, String expect, String value) {
        return run("cas", key, value, expect, false).equals("ok");
    }
}
