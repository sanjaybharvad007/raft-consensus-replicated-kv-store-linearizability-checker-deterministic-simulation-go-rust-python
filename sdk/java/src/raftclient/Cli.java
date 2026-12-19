package raftclient;

import java.util.Arrays;

/** java -cp build/java raftclient.Cli NODES put KEY VALUE | get KEY | cas KEY EXPECT VALUE */
public final class Cli {
    public static void main(String[] args) {
        try {
            RaftClient kv = new RaftClient(Arrays.asList(args[0].split(",")));
            switch (args[1]) {
                case "put" -> {
                    kv.put(args[2], args[3]);
                    System.out.println("ok");
                }
                case "get" -> System.out.println(kv.get(args[2]));
                case "cas" -> System.out.println(kv.cas(args[2], args[3], args[4]) ? "ok" : "fail");
                default -> throw new ArrayIndexOutOfBoundsException();
            }
        } catch (ArrayIndexOutOfBoundsException e) {
            System.err.println("usage: Cli NODES put KEY VALUE | get KEY | cas KEY EXPECT VALUE");
            System.exit(2);
        } catch (RuntimeException e) {
            System.err.println(e.getClass().getSimpleName() + ": " + e.getMessage());
            System.exit(1);
        }
    }
}
