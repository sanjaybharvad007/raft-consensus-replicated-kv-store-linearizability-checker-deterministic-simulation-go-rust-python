package raft

import "testing"

// The scenario of Figure 8 in the Raft paper, step by step, on five nodes.
//
// Random fault injection did not find the commit-old-term defect in 32,500 runs (see the README). This
// test reaches it in about thirty deliberate steps: the defect needs one particular sequence of three
// elections with the right messages lost in between, and nothing about that sequence is likely.
type scripted struct {
	t       *testing.T
	bug     Bug
	nodes   []*Node
	applied []map[int]Entry // per node: index -> the entry it applied there
}

func newScripted(t *testing.T, bug Bug) *scripted {
	s := &scripted{t: t, bug: bug}
	for i := 0; i < 5; i++ {
		s.nodes = append(s.nodes, New(s.config(i), Persistent{}))
		s.applied = append(s.applied, map[int]Entry{})
	}
	return s
}

func (s *scripted) config(id int) Config {
	return Config{ID: id, Peers: []int{0, 1, 2, 3, 4}, ElectionTicks: 10, HeartbeatTicks: 50, Seed: int64(id), Bug: s.bug, MaxBatchEntries: 1}
}

func (s *scripted) record(id int) {
	for _, a := range s.nodes[id].TakeApplied() {
		s.applied[id][a.Index] = Entry{Term: a.Term, Cmd: a.Cmd}
	}
}

// talk delivers what `from` has to say to each of `to`, and their answers back, until they are done.
// Messages to anyone else are lost.
func (s *scripted) talk(from int, to ...int) { s.talkRounds(20, from, to...) }

// talkRounds is talk cut short after a number of exchanges, as when the sender loses its connection.
func (s *scripted) talkRounds(rounds int, from int, to ...int) {
	allowed := map[int]bool{}
	for _, id := range to {
		allowed[id] = true
	}
	for round := 0; round < rounds; round++ {
		out := s.nodes[from].TakeMessages()
		if len(out) == 0 {
			break
		}
		for _, m := range out {
			if !allowed[m.To] {
				continue
			}
			s.nodes[m.To].Step(m)
			s.record(m.To)
			for _, reply := range s.nodes[m.To].TakeMessages() {
				if reply.To == from {
					s.nodes[from].Step(reply)
				}
			}
		}
		s.record(from)
	}
}

// elect restarts a node from its persistent state, lets its election timer run out, and gives it the votes of `voters`.
func (s *scripted) elect(id int, voters ...int) {
	saved, _ := s.nodes[id].TakePersistent()
	s.nodes[id] = New(s.config(id), Crash(saved, NoBug))
	// A first attempt can fail because the voters already voted in that term; the node then stands again.
	for attempt := 0; attempt < 3 && s.nodes[id].Role() != Leader; attempt++ {
		term := s.nodes[id].Term()
		for s.nodes[id].Term() == term {
			s.nodes[id].Tick()
		}
		for _, m := range s.nodes[id].TakeMessages() {
			for _, v := range voters {
				if m.To == v {
					s.nodes[v].Step(m)
					for _, reply := range s.nodes[v].TakeMessages() {
						if reply.To == id {
							s.nodes[id].Step(reply)
						}
					}
				}
			}
		}
	}
	if s.nodes[id].Role() != Leader {
		s.t.Fatalf("node %d did not win term %d with votes from %v", id, s.nodes[id].Term(), voters)
	}
}

func runFigure8(t *testing.T, bug Bug) *scripted {
	s := newScripted(t, bug)
	x := Command{Op: "put", Key: "k", Value: "x", ID: 1}

	// (a) Node 0 leads term 1. Its first entry reaches everyone; the client's command reaches only node 1.
	s.elect(0, 1, 2)
	s.talk(0, 1, 2, 3, 4)
	if _, _, ok := s.nodes[0].Propose(x); !ok {
		t.Fatal("node 0 should lead")
	}
	s.talk(0, 1)
	// (b) Node 0 is cut off. Node 4 wins term 2 with nodes 2 and 3, writes its own entry at index 2, and
	//     is cut off before telling anyone.
	s.elect(4, 2, 3)
	s.nodes[4].TakeMessages()
	// (c) Node 0 returns and wins term 3 with nodes 1 and 2. It brings node 2 up to index 2: the command
	//     x, an entry of term 1, is now on three of five nodes. Its own term-3 entry is on two.
	//     Then it is cut off: two exchanges, the first refused by node 2 (which lacks index 2), the second
	//     delivering index 2.
	s.elect(0, 1, 2)
	s.talkRounds(2, 0, 1, 2)
	s.nodes[0].TakeMessages()
	if e, _ := s.nodes[2].EntryAt(2); e.Cmd.ID != 1 || s.nodes[2].LastIndex() != 2 {
		t.Fatalf("setup: node 2 should hold x at index 2 and nothing after it; last index %d", s.nodes[2].LastIndex())
	}
	return s
}

func (s *scripted) finish() {
	// (d) Node 0 is cut off again. Node 4 returns: its last entry is of term 2, newer than what nodes 2
	//     and 3 have, so they vote for it. It overwrites index 2 on them with its own entry.
	s.elect(4, 2, 3)
	s.talk(4, 2, 3)
	for i := 0; i < 50; i++ { // the next heartbeat tells the followers how far the leader has committed
		s.nodes[4].Tick()
	}
	s.talk(4, 2, 3)
}

func TestFigure8CorrectAlgorithmDoesNotCommitTheOldEntry(t *testing.T) {
	s := runFigure8(t, NoBug)
	if s.nodes[0].Commit() >= 2 {
		t.Fatal("x is an entry of an earlier term: holding it on a majority is not enough to commit it")
	}
	s.finish()
	for id := range s.nodes {
		for index, e := range s.applied[id] {
			for other := range s.nodes {
				if o, ok := s.applied[other][index]; ok && o != e {
					t.Fatalf("nodes %d and %d applied different entries at index %d", id, other, index)
				}
			}
		}
	}
	if e := s.applied[2][2]; e.Cmd.Op != "noop" || e.Term != 2 {
		t.Fatalf("node 2 should have applied node 4's entry at index 2, got %+v", e)
	}
	if _, ok := s.applied[0][2]; ok {
		t.Fatal("node 0 should not have applied index 2")
	}
}

func TestFigure8DefectAppliesTwoDifferentEntriesAtOneIndex(t *testing.T) {
	s := runFigure8(t, CommitOldTerm)
	if e := s.applied[0][2]; e.Cmd.ID != 1 {
		t.Fatalf("with the defect node 0 should have committed and applied x at index 2, got %+v", e)
	}
	s.finish()
	if e := s.applied[2][2]; e.Cmd.Op != "noop" || e.Term != 2 {
		t.Fatalf("node 2 should then have applied node 4's entry at index 2, got %+v", e)
	}
	// Node 0 told its client that x was written. Three other nodes now agree that it never was.
}
