package sim

import (
	"reflect"
	"testing"

	"raftkv/raft"
)

func TestSameSeedSameRun(t *testing.T) {
	o := Defaults()
	o.Seed = 42
	h1, s1 := Run(o)
	h2, s2 := Run(o)
	if !reflect.DeepEqual(h1, h2) || s1 != s2 {
		t.Fatal("two runs with one seed differ")
	}
	o.Seed = 43
	if h3, _ := Run(o); reflect.DeepEqual(h1, h3) {
		t.Fatal("two seeds gave the same history")
	}
}

func TestCorrectAlgorithmKeepsItsInvariantsUnderEveryFault(t *testing.T) {
	o := Defaults()
	for o.Seed = 1; o.Seed <= 300; o.Seed++ {
		if _, st := Run(o); st.Invariant != "" {
			t.Fatalf("seed %d at tick %d: %s", o.Seed, st.InvariantTick, st.Invariant)
		}
	}
}

func TestFiveNodesAndHeavierFaults(t *testing.T) {
	o := Defaults()
	o.Nodes, o.DropPercent, o.DupPercent, o.CrashEvery, o.PartitionEvery = 5, 15, 10, 150, 200
	for o.Seed = 1; o.Seed <= 100; o.Seed++ {
		if _, st := Run(o); st.Invariant != "" {
			t.Fatalf("seed %d: %s", o.Seed, st.Invariant)
		}
	}
}

func TestWithoutFaultsEveryOperationCompletes(t *testing.T) {
	o := Defaults()
	o.DropPercent, o.DupPercent, o.CrashEvery, o.PartitionEvery, o.Seed = 0, 0, 0, 0, 5
	history, st := Run(o)
	if st.OpsUnknown != 0 || st.Elections != 1 || st.Crashes != 0 || st.MessagesDropped != 0 || len(history) < 20 {
		t.Fatalf("%+v", st)
	}
	for _, op := range history {
		if op.Return <= op.Invoke {
			t.Fatalf("operation %d returns at %d, invoked at %d", op.ID, op.Return, op.Invoke)
		}
	}
}

func TestHistoryTimesAreUniqueAndOneClientNeverOverlapsItself(t *testing.T) {
	o := Defaults()
	o.Seed = 9
	history, _ := Run(o)
	seen := map[int64]bool{}
	last := map[int]Op{}
	for _, op := range history {
		for _, at := range []int64{op.Invoke, op.Return} {
			if at >= 0 && seen[at] {
				t.Fatalf("time %d used twice", at)
			}
			seen[at] = true
		}
		if prev, ok := last[op.Client]; ok && prev.Return >= 0 && prev.Return > op.Invoke {
			t.Fatalf("client %d started operation %d before %d returned", op.Client, op.ID, prev.ID)
		}
		last[op.Client] = op
	}
}

func TestAPlantedDefectIsCaughtByTheInvariants(t *testing.T) {
	o := Defaults()
	o.Bug = raft.CommitNoQuorum
	for o.Seed = 1; o.Seed <= 50; o.Seed++ {
		if _, st := Run(o); st.Invariant != "" {
			return
		}
	}
	t.Fatal("counting a minority as a majority went unnoticed for 50 seeds")
}

func TestTSV(t *testing.T) {
	op := Op{Run: 3, ID: 7, Client: 1, Op: "cas", Key: "k0", Value: "2", Expect: "1", Invoke: 10, Return: -1}
	if got := op.TSV(); got != "3\t7\t1\tcas\tk0\t2\t1\t10\t-1\t-\n" {
		t.Fatalf("%q", got)
	}
}
