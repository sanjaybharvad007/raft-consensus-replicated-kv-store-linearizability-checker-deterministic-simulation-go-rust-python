// raftsim runs many seeded simulations and writes their histories and statistics.
//
//	raftsim -seeds 1:1000 -bug commit-old-term -history h.ndjson -stats s.ndjson
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"raftkv/raft"
	"raftkv/sim"
)

func main() {
	o := sim.Defaults()
	seeds := flag.String("seeds", "1:100", "first:last seed, inclusive")
	bug := flag.String("bug", "", "defect to plant; see docs/bugs.md")
	history := flag.String("history", "", "write every operation of every run to this file, tab-separated (see docs/history-format.md)")
	stats := flag.String("stats", "", "write one line of statistics per run to this file")
	flag.IntVar(&o.Nodes, "nodes", o.Nodes, "nodes in the cluster")
	flag.IntVar(&o.Clients, "clients", o.Clients, "concurrent clients")
	flag.IntVar(&o.Keys, "keys", o.Keys, "keys the clients use")
	flag.IntVar(&o.Ticks, "ticks", o.Ticks, "length of a run")
	flag.IntVar(&o.MaxOps, "ops", o.MaxOps, "operations per run")
	flag.IntVar(&o.ElectionTicks, "election", o.ElectionTicks, "election timeout is between this and twice this")
	flag.IntVar(&o.HeartbeatTicks, "heartbeat", o.HeartbeatTicks, "ticks between heartbeats")
	flag.IntVar(&o.MaxDelay, "delay", o.MaxDelay, "largest message delay in ticks")
	flag.IntVar(&o.DropPercent, "drop", o.DropPercent, "percent of messages lost")
	flag.IntVar(&o.DupPercent, "dup", o.DupPercent, "percent of messages delivered twice")
	flag.IntVar(&o.CrashEvery, "crash-every", o.CrashEvery, "mean ticks between crashes; 0 = none")
	flag.IntVar(&o.CrashFor, "crash-for", o.CrashFor, "mean ticks a node stays down")
	flag.IntVar(&o.PartitionEvery, "partition-every", o.PartitionEvery, "mean ticks between partitions; 0 = none")
	flag.IntVar(&o.PartitionFor, "partition-for", o.PartitionFor, "mean ticks a partition lasts")
	flag.Parse()

	first, last, ok := strings.Cut(*seeds, ":")
	from, err1 := strconv.ParseInt(first, 10, 64)
	to, err2 := strconv.ParseInt(last, 10, 64)
	if !ok || err1 != nil || err2 != nil || to < from {
		fmt.Fprintln(os.Stderr, "-seeds must be first:last")
		os.Exit(2)
	}
	o.Bug = raft.Bug(*bug)
	known := o.Bug == raft.NoBug
	for _, b := range raft.AllBugs {
		known = known || b == o.Bug
	}
	if !known {
		fmt.Fprintf(os.Stderr, "unknown bug %q; known: %v\n", *bug, raft.AllBugs)
		os.Exit(2)
	}
	open := func(path string) *bufio.Writer {
		if path == "" {
			return nil
		}
		f, err := os.Create(path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return bufio.NewWriterSize(f, 1<<20)
	}
	hw, sw := open(*history), open(*stats)
	violations := 0
	for seed := from; seed <= to; seed++ {
		o.Seed = seed
		ops, st := sim.Run(o)
		if st.Invariant != "" {
			violations++
		}
		if hw != nil {
			for _, op := range ops {
				hw.WriteString(op.TSV())
			}
		}
		if sw != nil {
			line, _ := json.Marshal(st)
			sw.Write(line)
			sw.WriteByte('\n')
		}
	}
	if hw != nil {
		hw.Flush()
	}
	if sw != nil {
		sw.Flush()
	}
	fmt.Printf("%d runs, %d broke an internal invariant\n", to-from+1, violations)
}
